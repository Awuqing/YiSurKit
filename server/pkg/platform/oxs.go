package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/oxs"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerModule(moduleSpec{Key: "oxs", Title: "存储", Description: "按存储配置上传文件，管理版本、共享和移交", Menus: []p.Menu{
		{Key: "oxs", Component: "oxs", Path: "/oxs", Parent: "kit_resources", Title: "存储策略", TitleEn: "Storage", Permission: "owner", Enabled: true, Position: 60},
		{Key: "oxs_media", Component: "oxs_media", Path: "/media", Parent: "kit_resources", Title: "媒体库", TitleEn: "Media library", Permission: "files", Enabled: true, Position: 61},
	}, Routes: []route{
		endpoint("OxsStatus", "GET", "/oxs", "owner", "查看存储策略、空间及流量", handleOxsStatus),
		endpoint("OxsPolicy", "PUT", "/oxs", "owner", "保存存储节点和路由规则", handleOxsPolicy),
		endpoint("OxsProbe", "POST", "/oxs/nodes/{key}/probe", "owner", "检查节点读写及清理能力", handleOxsProbe),
		endpoint("OxsMigrate", "POST", "/oxs/migrate", "owner", "校验并迁移下一个文件", handleOxsMigrate),
		endpoint("OxsAssets", "GET", "/oxs/media", "files", "按目录和分类查看文件", handleOxsAssets),
		endpoint("OxsChange", "POST", "/oxs/media/change", "files", "批量管理文件和版本", handleOxsChange),
		endpoint("OxsRead", "GET", "/oxs/media/{id}/part", "files", "按片下载或预览文件", handleOxsRead),
		endpoint("OxsReferences", "GET", "/oxs/media/{id}/references", "files", "核对文件关联对象和公开状态", handleOxsReferences),
		endpoint("OxsBegin", "POST", "/oxs/uploads", "files", "创建或续传分片会话", handleOxsBegin),
		endpoint("OxsPart", "PUT", "/oxs/uploads/{id}/part", "files", "保存并校验分片", handleOxsPart),
		endpoint("OxsFinish", "POST", "/oxs/uploads/{id}/finish", "files", "校验并发布完整文件", handleOxsFinish),
		endpoint("OxsAbort", "DELETE", "/oxs/uploads/{id}", "files", "取消上传并回收分片", handleOxsAbort),
		endpoint("OxsShare", "POST", "/oxs/media/{id}/share", "files", "生成或撤销限次临时链接", handleOxsShare),
		endpoint("OxsFolders", "GET", "/oxs/folders", "files", "查看个人目录及其默认权限", handleOxsFolders),
		endpoint("OxsFolder", "POST", "/oxs/folders", "files", "设置个人目录、权限和移动目录", handleOxsFolder),
		endpoint("OxsTicket", "POST", "/oxs/ticket", "files", "创建或查看同账号扫码上传凭证", handleOxsTicket),
	}, Setup: setupOxs})
}

// 物理位置与文件信息分开。旧数据无附加记录，始终从 Config.Files 按原键读取。
const oxsSchema = `CREATE TABLE kit_oxs_policy(
 singleton INTEGER PRIMARY KEY, revision BIGINT NOT NULL, settings TEXT NOT NULL
);
CREATE TABLE kit_oxs_media(
 file_id VARCHAR(128) PRIMARY KEY, node_alias VARCHAR(64) NOT NULL, object_key VARCHAR(128) NOT NULL, loc_json TEXT NOT NULL,
 module_key VARCHAR(64) NOT NULL DEFAULT 'files', media_type VARCHAR(128) NOT NULL DEFAULT '',
 folder_path VARCHAR(256) NOT NULL DEFAULT '', category VARCHAR(64) NOT NULL DEFAULT '',
 access_mode VARCHAR(16) NOT NULL DEFAULT 'scope', subject_key VARCHAR(128) NOT NULL DEFAULT '',
 ref_text VARCHAR(128) NOT NULL DEFAULT '', trashed_at BIGINT NOT NULL DEFAULT 0, expires_at BIGINT NOT NULL DEFAULT 0,
 parent_id VARCHAR(128) NOT NULL DEFAULT '', revision BIGINT NOT NULL DEFAULT 1
);
CREATE INDEX kit_oxs_shared ON kit_oxs_media(object_key);
CREATE INDEX kit_oxs_node ON kit_oxs_media(node_alias);
CREATE INDEX kit_oxs_parent ON kit_oxs_media(parent_id);
CREATE TABLE kit_oxs_uploads(
 upload_id VARCHAR(128) PRIMARY KEY, owner_id VARCHAR(128) NOT NULL, signature VARCHAR(64) NOT NULL,
 payload TEXT NOT NULL, node_alias VARCHAR(64) NOT NULL, loc_json TEXT NOT NULL, media_type VARCHAR(128) NOT NULL,
 size_bytes BIGINT NOT NULL, expires_at BIGINT NOT NULL, reused_id VARCHAR(128) NOT NULL, policy_rev BIGINT NOT NULL
);
CREATE INDEX kit_oxs_upload_owner ON kit_oxs_uploads(owner_id,signature);
CREATE TABLE kit_oxs_parts(
 upload_id VARCHAR(128) NOT NULL, part_idx INTEGER NOT NULL, object_key VARCHAR(128) NOT NULL, checksum VARCHAR(64) NOT NULL,
 PRIMARY KEY(upload_id,part_idx)
);
CREATE TABLE kit_oxs_traffic(
 day_key VARCHAR(10) NOT NULL, node_alias VARCHAR(64) NOT NULL, requests BIGINT NOT NULL, incoming BIGINT NOT NULL, outgoing BIGINT NOT NULL,
 PRIMARY KEY(day_key,node_alias)
);
CREATE TABLE kit_oxs_links(
 token_hash VARCHAR(64) PRIMARY KEY, file_id VARCHAR(128) NOT NULL, revision BIGINT NOT NULL, expires_at BIGINT NOT NULL,
 uses_left INTEGER NOT NULL, preview_only INTEGER NOT NULL
);
CREATE INDEX kit_oxs_links_file ON kit_oxs_links(file_id);`

type oxsStore struct {
	*Server
	oxs.Resolver
}

func setupOxs(ctx context.Context, s *Server) error {
	if s.embedded {
		return nil
	}
	schema := oxsSchema
	if storage.DialectFor(s.db) == storage.MySQL {
		schema = strings.ReplaceAll(schema, "\n);", "\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;")
	}
	if err := migrateModule(ctx, s, "oxs", schema, oxsFolderSchema); err != nil {
		return err
	}
	x := s.wrapFiles()
	s.mountNative("OxsPublicDownload", x.public)
	return nil
}

func (s *Server) wrapFiles() *oxsStore {
	x := &oxsStore{s, oxs.Resolver{Base: s.cfg.Files, Dir: s.cfg.DataDir, Tenant: s.cfg.TenantKey, Env: s.env}}
	s.modules["oxs"] = x
	s.cfg.Files = x
	return x
}

// 下架功能入口不能绕过原文件的 ACL 或丢失定位信息。未安装过模块的站点不创建或访问 OXS 表。
func (s *Server) attachFileStore(ctx context.Context) error {
	if s.embedded || s.oxs() != nil {
		return nil
	}
	history := true
	if storage.DialectFor(s.db) == storage.SQLite {
		if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='kit_migrations')").Scan(&history); err != nil {
			return err
		}
	}
	if history {
		var installed bool
		if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_migrations WHERE module=? AND version=1 AND LENGTH(digest)>0)", "kit.oxs").Scan(&installed); err != nil {
			return err
		}
		if installed {
			s.wrapFiles()
			return nil
		}
	}
	s.cfg.Files = oxs.Scope(s.cfg.Files, s.cfg.TenantKey)
	return nil
}
func (s *Server) oxs() *oxsStore { x, _ := s.modules["oxs"].(*oxsStore); return x }

var (
	storageOffline = fail(503, "storage_unavailable", "存储节点不可用，请检查连接和权限")
	mediaInvalid   = fail(422, "invalid_file", "文件名、大小、类型或校验值不符合要求")
	oxsFull        = fail(409, "storage_quota", "存储配额或单文件上限不足")
)

func oxsPolicy(ctx context.Context, db reader) (p.OxsPolicy, error) {
	var raw string
	o := oxs.Initial()
	err := db.QueryRowContext(ctx, "SELECT settings FROM kit_oxs_policy WHERE singleton=1").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return o, nil
	}
	if err != nil {
		return o, err
	}
	err = json.Unmarshal([]byte(raw), &o)
	return o, err
}
func handleOxsPolicy(c *request, in p.OxsPolicy) (p.OxsPolicy, error) {
	x := c.s.oxs()
	if err := x.Validate(in); err != nil {
		return p.OxsPolicy{}, fail(422, "storage_policy", err.Error())
	}
	if in.Nodes == nil {
		in.Nodes = []p.OxsNode{}
	}
	if in.Rules == nil {
		in.Rules = []p.OxsRule{}
	}
	if in.Quotas == nil {
		in.Quotas = []p.OxsQuota{}
	}
	return mutate(c, in, "oxs", func(tx *sql.Tx) (p.OxsPolicy, error) {
		old, err := oxsPolicy(c.ctx(), tx)
		if err != nil {
			return in, err
		}
		if in.Revision != old.Revision {
			return in, conflict
		}
		for _, n := range old.Nodes {
			next, ok := oxs.Node(in, n.Alias)
			n.Capacity, next.Capacity = 0, 0
			if ok && next == n {
				continue
			}
			var busy bool
			err = tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_oxs_media WHERE node_alias=?) OR EXISTS(SELECT 1 FROM kit_oxs_uploads WHERE node_alias=?)", n.Alias, n.Alias).Scan(&busy)
			if err != nil {
				return in, err
			}
			if busy {
				return in, fail(409, "node_in_use", "节点尚有文件、待清理对象或上传任务，请先迁移并清理")
			}
		}
		in.Revision++
		if old.Revision == 0 {
			_, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_oxs_policy(singleton,revision,settings) VALUES(1,?,?)", in.Revision, encoded(in))
		} else {
			err = revisionUpdated(tx.ExecContext(c.ctx(), "UPDATE kit_oxs_policy SET settings=?,revision=? WHERE singleton=1 AND revision=?", encoded(in), in.Revision, old.Revision))
		}
		return in, err
	})
}
func handleOxsStatus(c *request, _ p.Empty) (p.OxsStatus, error) {
	var out p.OxsStatus
	x := c.s.oxs()
	ctx := c.ctx()
	o, err := oxsPolicy(ctx, x.db)
	if err != nil {
		return out, err
	}
	out.Policy, out.Tenant, out.Driver = o, x.Tenant, x.cfg.FileDriver
	out.Scanner = x.env("OXS_CLAMD_SOCKET") != ""
	today := time.Unix(c.now(), 0).UTC()
	out.Through = today.Format(time.DateOnly)
	spaces, err := storage.List(ctx, x.db, `SELECT node_alias,SUM(copies),SUM(copies*bytes_used),SUM(bytes_used) FROM
  (SELECT COALESCE(m.node_alias,'default') AS node_alias,COALESCE(m.object_key,f.id) AS stored_key,
  COUNT(*) AS copies,MAX(f.size) AS bytes_used FROM kit_files f LEFT JOIN kit_oxs_media m ON m.file_id=f.id
  GROUP BY COALESCE(m.node_alias,'default'),COALESCE(m.object_key,f.id)) objects GROUP BY node_alias`, nil,
		func(row scanner) (v p.OxsSpace, e error) {
			e = row.Scan(&v.Node, &v.Files, &v.Bytes, &v.Physical)
			return
		})
	if err != nil {
		return out, err
	}
	base, _ := oxs.Node(o, oxs.Default)
	for _, n := range append([]p.OxsNode{base}, o.Nodes...) {
		v := p.OxsSpace{Node: n.Alias}
		if i := slices.IndexFunc(spaces, func(u p.OxsSpace) bool { return u.Node == n.Alias }); i >= 0 {
			v = spaces[i]
		}
		v.Capacity = n.Capacity
		if n.Driver == "local" {
			v.FreeDisk = oxs.FreeDisk(filepath.Join(x.Dir, "oxs", n.Alias))
		}
		out.Space = append(out.Space, v)
	}
	out.Traffic, err = storage.List(ctx, x.db, `SELECT day_key,node_alias,requests,incoming,outgoing FROM kit_oxs_traffic WHERE day_key>=? AND day_key<=? ORDER BY day_key DESC,node_alias`,
		[]any{today.AddDate(0, 0, -29).Format(time.DateOnly), out.Through},
		func(row scanner) (v p.OxsTraffic, e error) {
			e = row.Scan(&v.Day, &v.Node, &v.Reads, &v.Incoming, &v.Outgoing)
			return
		})
	return out, err
}
func handleOxsProbe(c *request, _ p.Empty) (p.OxsProbe, error) {
	var out p.OxsProbe
	if err := c.limit("oxs-probe:"+c.session.User.ID, 30, 60); err != nil {
		return out, err
	}
	o, err := oxsPolicy(c.ctx(), c.s.db)
	if err != nil {
		return out, err
	}
	n, ok := oxs.Node(o, c.path("key"))
	if !ok {
		return out, missing
	}
	start := time.Now()
	out.Node = n.Alias
	out.Stage = c.s.oxs().Probe(c.ctx(), n, random(24))
	out.Elapsed = time.Since(start).Milliseconds()
	return mutate(c, nil, n.Alias, func(*sql.Tx) (p.OxsProbe, error) { return out, nil })
}

func (x *oxsStore) usage(ctx context.Context, tx *sql.Tx, node string, read, in, out int64) error {
	day := time.Unix(x.now(), 0).UTC().Format(time.DateOnly)
	q := `INSERT INTO kit_oxs_traffic(day_key,node_alias,requests,incoming,outgoing) VALUES(?,?,?,?,?)
  ON CONFLICT(day_key,node_alias) DO UPDATE SET requests=kit_oxs_traffic.requests+excluded.requests,
  incoming=kit_oxs_traffic.incoming+excluded.incoming,outgoing=kit_oxs_traffic.outgoing+excluded.outgoing`
	if storage.DialectFor(x.db) == storage.MySQL {
		q = `INSERT INTO kit_oxs_traffic(day_key,node_alias,requests,incoming,outgoing) VALUES(?,?,?,?,?)
   ON DUPLICATE KEY UPDATE requests=requests+VALUES(requests),incoming=incoming+VALUES(incoming),outgoing=outgoing+VALUES(outgoing)`
	}
	_, err := tx.ExecContext(ctx, q, day, node, read, in, out)
	return err
}

func (x *oxsStore) Put(ctx context.Context, key string, data []byte) error {
	return oxs.Scope(x.Base, x.Tenant).Put(ctx, key, data)
}
func (x *oxsStore) Get(ctx context.Context, key string) ([]byte, error) {
	loc, err := location(ctx, x.db, key)
	if err != nil {
		return nil, err
	}
	return x.ReadSmall(ctx, loc)
}
func location(ctx context.Context, db reader, id string) (oxs.Location, error) {
	var raw string
	err := db.QueryRowContext(ctx, "SELECT loc_json FROM kit_oxs_media WHERE file_id=?", id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return oxs.Base(id), nil
	}
	if err != nil {
		return oxs.Location{}, err
	}
	var loc oxs.Location
	if err = json.Unmarshal([]byte(raw), &loc); err != nil || len(loc.Keys) == 0 {
		return loc, oxs.ErrCorrupt
	}
	return loc, nil
}
func addLocation(ctx context.Context, tx *sql.Tx, id string, loc oxs.Location) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO kit_oxs_media(file_id,node_alias,object_key,loc_json) VALUES(?,?,?,?)`, id, loc.Node.Alias, loc.Keys[0], encoded(loc))
	return err
}

// 排队的是逻辑文件。只有最后一份引用消失后才清理实体，失败时保留清单以便重试。
func (x *oxsStore) Delete(ctx context.Context, id string) error {
	var loc oxs.Location
	err := storage.Write(ctx, x.db, func(tx *sql.Tx) error {
		if err := x.lockSystem(ctx, tx); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_files WHERE id=?)", id).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return conflict
		}
		current, err := location(ctx, tx, id)
		if err != nil {
			return err
		}
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_oxs_media WHERE object_key=? AND file_id<>?)", current.Keys[0], id).Scan(&exists); err != nil {
			return err
		}
		if exists {
			_, err = tx.ExecContext(ctx, "DELETE FROM kit_oxs_media WHERE file_id=?", id)
			return err
		}
		loc = current
		return nil
	})
	if err != nil || len(loc.Keys) == 0 {
		return err
	}
	if err = x.Remove(ctx, loc); err != nil {
		return err
	}
	_, err = x.db.ExecContext(ctx, "DELETE FROM kit_oxs_media WHERE file_id=?", id)
	return err
}

func queueLocation(ctx context.Context, tx *sql.Tx, loc oxs.Location) error {
	if len(loc.Keys) == 0 {
		return nil
	}
	id := random(20)
	if err := addLocation(ctx, tx, id, loc); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO kit_removed_files(id) VALUES(?)", id)
	return err
}

var _ blob.Store = (*oxsStore)(nil)
