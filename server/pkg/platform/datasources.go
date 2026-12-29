package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	ds "github.com/Awuqing/YiSurKit/server/pkg/datasources"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/secret"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerModule(moduleSpec{Key: "datasources", Title: "数据源与缓存", Description: "管理只读连接、数据集、缓存和编号", Permissions: []p.Permission{{Key: "datasources.read", Name: "读取角色已授权的数据集"}}, Menus: []p.Menu{
		moduleMenu("datasources", "kit_resources", "数据源与缓存", "Data sources", "datasources.read", 66),
	}, Routes: []route{
		endpoint("SourceCatalog", "GET", "/datasources", "datasources.read", "列出有权使用的数据集及字段", sourceCatalog),
		endpoint("SourceProbe", "POST", "/datasources/probe", "owner", "只读测试别名并核对部署清单", sourceProbe),
		endpoint("SourceSave", "PUT", "/datasources/nodes/{key}", "owner", "保存数据源别名和连接池配置", sourceSave),
		endpoint("SourceDatasetSave", "PUT", "/datasources/sets/{key}", "owner", "设置投影、查询参数及角色范围", sourceDatasetSave),
		endpoint("SourcePreview", "POST", "/datasources/sets/{key}/preview", "datasources.read", "在授权范围内预览数据集", sourcePreview),
		endpoint("SourceUsage", "GET", "/datasources/usage", "owner", "连接池健康、缓存分类及查询记录", sourceUsage),
		endpoint("SourceTrends", "GET", "/datasources/trends", "owner", "按天或小时统计数据集查询及慢查询来源", sourceTrends),
		endpoint("SequenceRules", "GET", "/datasources/sequences", "owner", "业务编号规则", sequenceRules),
		endpoint("SaveSequenceRule", "PUT", "/datasources/sequences/{key}", "owner", "保存业务编号规则", saveSequence),
		once(endpoint("IssueNumber", "POST", "/datasources/sequences/{key}/issue", "owner", "按规则分配一个业务编号", issueNumber)),
		endpoint("SourcePurge", "POST", "/datasources/cache", "owner", "让指定数据集的缓存失效", sourcePurge),
	}, Setup: setupSources, Stop: func(s *Server) { s.sourceStore().pools.Close() }, Worker: pruneSources})
}

const sourceSchema = `CREATE TABLE kit_source_nodes(
 node_key VARCHAR(64) PRIMARY KEY,settings TEXT NOT NULL,revision BIGINT NOT NULL
);
CREATE TABLE kit_source_sets(
 set_key VARCHAR(64) PRIMARY KEY,node_key VARCHAR(64) NOT NULL,settings TEXT NOT NULL,
 revision BIGINT NOT NULL,cache_epoch BIGINT NOT NULL,FOREIGN KEY(node_key) REFERENCES kit_source_nodes(node_key)
);
CREATE TABLE kit_source_runs(
 id VARCHAR(64) PRIMARY KEY,node_key VARCHAR(64) NOT NULL,set_key VARCHAR(64) NOT NULL,actor_id VARCHAR(128) NOT NULL,
 purpose VARCHAR(24) NOT NULL,state VARCHAR(24) NOT NULL,row_count_n INTEGER NOT NULL,elapsed_ms BIGINT NOT NULL,created_at BIGINT NOT NULL
);
CREATE INDEX kit_sources_time ON kit_source_runs(created_at,set_key);
CREATE TABLE kit_source_cache(
 ref_key VARCHAR(64) PRIMARY KEY,set_key VARCHAR(64) NOT NULL,cache_epoch BIGINT NOT NULL,
 byte_count BIGINT NOT NULL,expires_at BIGINT NOT NULL
);
CREATE INDEX kit_sources_expiry ON kit_source_cache(expires_at);
CREATE INDEX kit_sources_prefix ON kit_source_cache(set_key,cache_epoch);`

type sourceStore struct {
	pools *ds.Pools
	box   *secret.Box
}

func (s *Server) sourceStore() *sourceStore {
	store, _ := s.modules["datasources"].(*sourceStore)
	return store
}
func setupSources(ctx context.Context, s *Server) error {
	pools, e := ds.NewPoolsWithProviders(s.env, s.cfg.SourceProviders...)
	if e != nil {
		return e
	}
	box, e := secret.New(s.auth.Secret, "dataset_cache")
	if e != nil {
		return e
	}
	if e = migrateModule(ctx, s, "datasources", sourceSchema+ds.SequenceSchema, sourceAnalysisSchema); e != nil {
		return e
	}
	s.modules["datasources"] = &sourceStore{pools: pools, box: box}
	return nil
}

func sourceError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ds.ErrConfig), errors.Is(err, ds.ErrInput), errors.Is(err, ds.ErrSchema), errors.Is(err, ds.ErrSize):
		return fail(422, "source_invalid", err.Error())
	default:
		return fail(503, "source_unavailable", ds.ErrOffline.Error())
	}
}
func scanNode(row scanner) (out p.SourceNode, err error) {
	var raw string
	if err = row.Scan(&raw); err != nil {
		return
	}
	err = json.Unmarshal([]byte(raw), &out)
	return
}
func sourceNode(ctx context.Context, r reader, key string) (p.SourceNode, error) {
	return scanNode(r.QueryRowContext(ctx, "SELECT settings FROM kit_source_nodes WHERE node_key=?", key))
}

type sourceSpec struct {
	node  p.SourceNode
	set   p.SourceDataset
	epoch int64
}

const selectSources = `SELECT n.settings,d.settings,d.cache_epoch FROM kit_source_sets d JOIN kit_source_nodes n ON d.node_key=n.node_key`

func scanSource(row scanner) (out sourceSpec, err error) {
	var source, set string
	if err = row.Scan(&source, &set, &out.epoch); err != nil {
		return
	}
	if err = json.Unmarshal([]byte(source), &out.node); err == nil {
		err = json.Unmarshal([]byte(set), &out.set)
	}
	return
}
func (c *request) sourceRole(roles []string) bool {
	return c.session.Owner || slices.Contains(roles, c.session.Role.Key)
}
func (c *request) sourceAccess(spec sourceSpec, purpose string) (sourceSpec, bool) {
	if !spec.node.Enabled || !spec.set.Enabled || !c.allowed("datasources.read") || !c.sourceRole(spec.node.Roles) || !c.sourceRole(spec.set.Roles) {
		return spec, false
	}
	if purpose != "preview" && !spec.set.Designer || purpose == "export" && !spec.set.Export {
		return spec, false
	}
	cols := []p.SourceColumn{}
	for _, col := range spec.set.Columns {
		if len(col.Roles) == 0 || c.sourceRole(col.Roles) {
			col.Roles = nil
			cols = append(cols, col)
		}
	}
	spec.set.Columns = cols
	return spec, len(cols) > 0
}
func (c *request) getSource(key, purpose string) (sourceSpec, error) {
	var spec sourceSpec
	if c.s.sourceStore() == nil || !ds.Alias(key) || !c.allowed("datasources.read") {
		return spec, denied
	}
	spec, e := scanSource(c.s.db.QueryRowContext(c.ctx(), selectSources+" WHERE d.set_key=?", key))
	if errors.Is(e, sql.ErrNoRows) {
		return spec, denied
	}
	if e != nil {
		return spec, e
	}
	allowed, ok := c.sourceAccess(spec, purpose)
	if !ok {
		return spec, denied
	}
	return allowed, nil
}
func sourceCatalog(c *request, _ p.Empty) (p.SourceCatalog, error) {
	out := p.SourceCatalog{Nodes: []p.SourceNode{}, Datasets: []p.SourceDataset{}, Roles: []p.SourceOption{}}
	ctx, db := c.ctx(), c.s.db
	sets, e := storage.List(ctx, db, selectSources+" ORDER BY d.set_key", nil, scanSource)
	if e != nil {
		return out, e
	}
	for _, spec := range sets {
		if c.session.Owner {
			out.Datasets = append(out.Datasets, spec.set)
			continue
		}
		visible, ok := c.sourceAccess(spec, "preview")
		if !ok {
			continue
		}
		v := visible.set
		out.Datasets = append(out.Datasets, p.SourceDataset{Key: v.Key, Title: v.Title, Enabled: true, Columns: v.Columns, Designer: v.Designer})
	}
	if !c.session.Owner {
		return out, nil
	}
	out.Drivers = c.s.sourceStore().pools.Drivers()
	out.Nodes, e = storage.List(ctx, db, "SELECT settings FROM kit_source_nodes ORDER BY node_key", nil, scanNode)
	if e != nil {
		return out, e
	}
	out.Roles, e = storage.List(ctx, db, `SELECT "key",name FROM kit_roles ORDER BY "key"`, nil, func(r scanner) (v p.SourceOption, e error) { e = r.Scan(&v.Key, &v.Title); return })
	return out, e
}
func sourceRoles(ctx context.Context, tx *sql.Tx, lists ...[]string) error {
	known, e := storage.List(ctx, tx, `SELECT "key" FROM kit_roles`, nil, scanOxsID)
	if e != nil {
		return e
	}
	for _, roles := range lists {
		if len(roles) > 48 {
			return bad("roles")
		}
		for _, key := range roles {
			if !slices.Contains(known, key) {
				return bad("roles")
			}
		}
	}
	return nil
}
func sourceProbe(c *request, in p.SourceNode) (p.SourceProbe, error) {
	if e := c.limit("probe:"+c.session.User.ID, 40, 60); e != nil {
		return p.SourceProbe{}, e
	}
	out, e := c.s.sourceStore().pools.Probe(c.ctx(), in)
	return out, sourceError(e)
}
func sourceSave(c *request, in p.SourceNode) (p.SourceNode, error) {
	var out p.SourceNode
	if in.Key != c.path("key") || in.Revision < 0 || !textOK(in.Title, 80) || c.s.sourceStore().pools.CheckNode(in) != nil {
		return out, sourceError(ds.ErrConfig)
	}
	if in.Enabled {
		if _, e := sourceProbe(c, in); e != nil {
			return out, e
		}
	}
	ctx := c.ctx()
	out, e := mutate(c, nil, in.Key, func(tx *sql.Tx) (p.SourceNode, error) {
		if e := sourceRoles(ctx, tx, in.Roles); e != nil {
			return in, e
		}
		in.Revision++
		if in.Revision == 1 {
			var count int
			if e := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_source_nodes").Scan(&count); e != nil {
				return in, e
			}
			if count >= 16 {
				return in, fail(422, "source_limit", "最多允许 16 个数据源")
			}
			return in, revisionUpdated(tx.ExecContext(ctx, "INSERT INTO kit_source_nodes(node_key,settings,revision) VALUES(?,?,?)", in.Key, encoded(in), in.Revision))
		}
		if e := revisionUpdated(tx.ExecContext(ctx, "UPDATE kit_source_nodes SET settings=?,revision=? WHERE node_key=? AND revision=?", encoded(in), in.Revision, in.Key, in.Revision-1)); e != nil {
			return in, e
		}
		_, e := tx.ExecContext(ctx, "UPDATE kit_source_sets SET cache_epoch=cache_epoch+1 WHERE node_key=?", in.Key)
		return in, e
	})
	if e == nil {
		c.s.sourceStore().pools.Drop(in.Key)
	}
	return out, e
}
func sourceDatasetSave(c *request, in p.SourceDataset) (p.SourceDataset, error) {
	var out p.SourceDataset
	if in.Key != c.path("key") || !ds.Alias(in.Key) || !ds.Alias(in.Node) || in.Revision < 0 || !textOK(in.Title, 80) || in.CacheSeconds < 0 || in.CacheSeconds > 3600 || len(in.Columns) == 0 || len(in.Columns) > 24 || in.Export && !in.Designer || len(encoded(in)) > 48<<10 {
		return out, sourceError(ds.ErrInput)
	}
	roles := [][]string{in.Roles}
	for _, col := range in.Columns {
		if !textOK(col.Title, 60) || !secret.ValidMask(col.Mask) || col.Mask != "" && col.Filter {
			return out, bad("title")
		}
		roles = append(roles, col.Roles)
	}
	ctx := c.ctx()
	node, e := sourceNode(ctx, c.s.db, in.Node)
	if e != nil {
		return out, e
	}
	if in.Enabled {
		if !node.Enabled {
			return out, fail(422, "source_disabled", "请先启用数据源")
		}
		call, cancel := context.WithTimeout(ctx, time.Duration(node.Timeout)*time.Second)
		defer cancel()
		conn, e := c.s.sourceStore().pools.Get(call, node)
		if e != nil {
			return out, sourceError(e)
		}
		if e = conn.Check(call, &in); e != nil {
			return out, sourceError(e)
		}
	}
	return mutate(c, nil, in.Key, func(tx *sql.Tx) (p.SourceDataset, error) {
		current, e := sourceNode(ctx, tx, in.Node)
		if e != nil {
			return out, e
		}
		if node.Revision != current.Revision {
			return out, identity.ErrRevision
		}
		if e := sourceRoles(ctx, tx, roles...); e != nil {
			return out, e
		}
		in.Revision++
		if in.Revision == 1 {
			var count int
			if e := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_source_sets").Scan(&count); e != nil {
				return in, e
			}
			if count >= 128 {
				return in, fail(422, "source_limit", "最多允许 128 个数据集")
			}
			return in, revisionUpdated(tx.ExecContext(ctx, "INSERT INTO kit_source_sets(set_key,node_key,settings,revision,cache_epoch) VALUES(?,?,?,?,1)", in.Key, in.Node, encoded(in), in.Revision))
		}
		return in, revisionUpdated(tx.ExecContext(ctx, "UPDATE kit_source_sets SET node_key=?,settings=?,revision=?,cache_epoch=cache_epoch+1 WHERE set_key=? AND revision=?", in.Node, encoded(in), in.Revision, in.Key, in.Revision-1))
	})
}
