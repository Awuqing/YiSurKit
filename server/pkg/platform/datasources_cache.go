package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/cache"
	ds "github.com/Awuqing/YiSurKit/server/pkg/datasources"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func sourcePrefix(key string) string   { return "dataset:" + key + ":" }
func sourceCacheKey(ref string) string { return "kit.dataset.v1:" + ref }

// 只缓存无筛选首屏和完整报表数据。授权、用途、连接、投影及版本都参与命名。
func (c *request) sourceRef(spec sourceSpec, conn *ds.Connection, purpose string, in p.SourceRequest) string {
	if spec.set.CacheSeconds == 0 || len(in.Filters) != 0 || in.Offset != 0 || purpose == "export" {
		return ""
	}
	return identity.MAC(c.s.auth.Secret, encoded([]any{"datasources/v1", c.s.cfg.TenantKey, conn.Version(), spec.epoch, spec.set, c.session.User.ID, c.session.Role.Key, purpose, in.Limit}))
}

func (s *Server) sourceCached(ctx context.Context, ref string) (p.SourcePage, bool) {
	if ref == "" {
		return p.SourcePage{}, false
	}
	data, hit, e := s.cfg.Cache.Get(ctx, sourceCacheKey(ref))
	if e != nil || !hit {
		return p.SourcePage{}, false
	}
	plain, e := s.sourceStore().box.Open(string(data), ref)
	var out p.SourcePage
	if e != nil || json.Unmarshal(plain, &out) != nil {
		return p.SourcePage{}, false
	}
	out.Cached = true
	return out, true
}

func (s *Server) rememberSource(ctx context.Context, spec sourceSpec, ref string, page p.SourcePage) {
	if ref == "" || page.Cached {
		return
	}
	data, e := json.Marshal(page)
	if e != nil || len(data) > 192<<10 {
		return
	}
	value, e := s.sourceStore().box.Seal(data, ref)
	if e != nil || len(value) > cache.MaxValueBytes {
		return
	}
	// 为同一客户端的限流计数和业务锁保留空间。
	if size, local := s.cfg.Cache.LocalUsage(); local && size+int64(len(value)) > 4<<20 {
		return
	}
	expires := s.now() + int64(spec.set.CacheSeconds)
	e = storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		var epoch int64
		if e := tx.QueryRowContext(ctx, "SELECT cache_epoch FROM kit_source_sets WHERE set_key=?"+lockRow(s.db), spec.set.Key).Scan(&epoch); e != nil {
			return e
		}
		if epoch != spec.epoch {
			return identity.ErrRevision
		}
		if _, e := tx.ExecContext(ctx, "DELETE FROM kit_source_cache WHERE ref_key=?", ref); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, "INSERT INTO kit_source_cache(ref_key,set_key,cache_epoch,byte_count,expires_at) VALUES(?,?,?,?,?)", ref, spec.set.Key, epoch, len(value), expires)
		return e
	})
	if e != nil {
		return
	}
	if e = s.cfg.Cache.Set(ctx, sourceCacheKey(ref), []byte(value), time.Duration(spec.set.CacheSeconds)*time.Second); e != nil {
		_, _ = s.db.ExecContext(ctx, "DELETE FROM kit_source_cache WHERE ref_key=? AND expires_at=?", ref, expires)
	}
}

func sourcePreview(c *request, in p.SourceRequest) (p.SourcePage, error) {
	if in.Limit == 0 {
		in.Limit = 20
	}
	if in.Limit > 100 || in.Limit < 1 || in.Offset < 0 || in.Offset > 10000 {
		return p.SourcePage{}, sourceError(ds.ErrInput)
	}
	spec, e := c.getSource(c.path("key"), "preview")
	if e != nil {
		return p.SourcePage{}, e
	}
	return c.querySource(spec, "preview", in)
}

func (c *request) querySource(spec sourceSpec, purpose string, in p.SourceRequest) (out p.SourcePage, err error) {
	if e := c.limit("datasource:"+c.session.User.ID, 180, 60); e != nil {
		return out, e
	}
	start := time.Now()
	state := "error"
	defer func() {
		_, _ = c.s.db.ExecContext(c.ctx(), `INSERT INTO kit_source_runs(id,node_key,set_key,actor_id,purpose,state,row_count_n,elapsed_ms,created_at)
 VALUES(?,?,?,?,?,?,?,?,?)`, identity.ID(), spec.node.Key, spec.set.Key, c.session.User.ID, purpose, state, len(out.Rows), time.Since(start).Milliseconds(), c.now())
	}()
	ctx, cancel := context.WithTimeout(c.ctx(), time.Duration(spec.node.Timeout)*time.Second)
	defer cancel()
	conn, e := c.s.sourceStore().pools.Get(ctx, spec.node)
	if e != nil {
		return out, sourceError(e)
	}
	ref := c.sourceRef(spec, conn, purpose, in)
	page, hit := c.s.sourceCached(ctx, ref)
	if !hit {
		page, e = conn.Query(ctx, spec.set, c.session.User.ID, in)
		if e != nil {
			return out, sourceError(e)
		}
	}
	// 查询期间停用、变更投影或清理缓存，均禁止把旧结果返回给访问者。
	current, e := c.getSource(spec.set.Key, purpose)
	if e != nil {
		return out, e
	}
	if current.epoch != spec.epoch || current.node.Revision != spec.node.Revision {
		return out, identity.ErrRevision
	}
	if hit {
		state = "hit"
	} else {
		state = "read"
		c.s.rememberSource(ctx, spec, ref, page)
	}
	return page, nil
}

func sourcePurge(c *request, in p.SourcePurge) (p.SourceInvalidation, error) {
	var out p.SourceInvalidation
	key := strings.TrimSuffix(strings.TrimPrefix(in.Prefix, "dataset:"), ":")
	if !ds.Alias(key) || in.Prefix != sourcePrefix(key) {
		return out, bad("prefix")
	}
	ctx := c.ctx()
	// 先原子切换所有进程读取的版本。仅回收该数据集旧版本的受管键，不扫描共享 Redis。
	epoch, e := mutate(c, nil, in.Prefix, func(tx *sql.Tx) (int64, error) {
		if e := revisionUpdated(tx.ExecContext(ctx, `UPDATE kit_source_sets SET cache_epoch=cache_epoch+1 WHERE set_key=?`, key)); e != nil {
			return 0, e
		}
		var epoch int64
		e := tx.QueryRowContext(ctx, "SELECT cache_epoch FROM kit_source_sets WHERE set_key=?", key).Scan(&epoch)
		return epoch, e
	})
	if e != nil {
		return out, e
	}
	keys, e := storage.List(ctx, c.s.db, "SELECT ref_key FROM kit_source_cache WHERE set_key=? AND cache_epoch<? LIMIT 257", []any{key, epoch}, scanOxsID)
	if e != nil {
		return p.SourceInvalidation{Pending: true}, nil
	}
	if len(keys) > 256 {
		out.Pending = true
		keys = keys[:256]
	}
	for _, ref := range keys {
		if e := c.s.cfg.Cache.Delete(ctx, sourceCacheKey(ref)); e != nil {
			out.Pending = true
			break
		}
		if _, e := c.s.db.ExecContext(ctx, "DELETE FROM kit_source_cache WHERE ref_key=? AND set_key=? AND cache_epoch<?", ref, key, epoch); e != nil {
			out.Pending = true
			break
		}
		out.Removed++
	}
	return out, nil
}

func pruneSources(ctx context.Context, s *Server) {
	// 只清理已过期的缓存索引，使用日志由系统自己的保留策略管理。
	_, _ = s.db.ExecContext(ctx, "DELETE FROM kit_source_cache WHERE expires_at<=?", s.now())
}
func sourceUsage(c *request, _ p.Empty) (out p.SourceUsage, err error) {
	ctx, db := c.ctx(), c.s.db
	nodes, e := storage.List(ctx, db, "SELECT settings FROM kit_source_nodes ORDER BY node_key", nil, scanNode)
	if e != nil {
		return out, e
	}
	out.Nodes = make([]p.SourceHealth, len(nodes))
	var group sync.WaitGroup
	for i, node := range nodes {
		out.Nodes[i] = p.SourceHealth{Key: node.Key, MaxOpen: node.MaxOpen}
		if !node.Enabled {
			continue
		}
		group.Add(1)
		go func() {
			defer group.Done()
			h := &out.Nodes[i]
			start := time.Now()
			check, cancel := context.WithTimeout(ctx, time.Duration(node.Timeout)*time.Second)
			defer cancel()
			conn, e := c.s.sourceStore().pools.Get(check, node)
			if e == nil {
				h.Healthy = conn.Ping(check) == nil
				stats := conn.Stats()
				h.Open, h.InUse, h.Idle = stats.OpenConnections, stats.InUse, stats.Idle
				h.WaitCount, h.WaitMs = stats.WaitCount, stats.WaitDuration.Milliseconds()
			}
			h.LatencyMs = time.Since(start).Milliseconds()
		}()
	}
	group.Wait()
	stats := c.s.cfg.Cache.Stats(ctx)
	out.Backend, out.Healthy, out.LatencyMs, out.Connections = stats.Backend, stats.Healthy, stats.LatencyMs, int(stats.Connections)
	out.MemoryBytes = -1
	if n, ok := c.s.cfg.Cache.LocalUsage(); ok {
		out.MemoryBytes = n
	} else if n, ok := c.s.cfg.Cache.MemoryUsage(ctx); ok {
		out.MemoryBytes = n
	}
	out.Groups, e = storage.List(ctx, db, `SELECT d.settings,COALESCE(a.count_n,0),COALESCE(a.bytes_n,0),COALESCE(b.requests_n,0),COALESCE(b.hits_n,0),COALESCE(b.slow_n,0),COALESCE(b.fail_n,0)
 FROM kit_source_sets d LEFT JOIN (
 SELECT set_key,cache_epoch,COUNT(*) AS count_n,SUM(byte_count) AS bytes_n FROM kit_source_cache WHERE expires_at>? GROUP BY set_key,cache_epoch
 ) a ON a.set_key=d.set_key AND a.cache_epoch=d.cache_epoch LEFT JOIN (
 SELECT set_key,COUNT(*) AS requests_n,SUM(CASE WHEN state='hit' THEN 1 ELSE 0 END) AS hits_n,SUM(CASE WHEN elapsed_ms>=500 THEN 1 ELSE 0 END) AS slow_n,SUM(CASE WHEN state='error' THEN 1 ELSE 0 END) AS fail_n
 FROM kit_source_runs WHERE created_at>=? GROUP BY set_key
 ) b ON b.set_key=d.set_key ORDER BY d.set_key`, []any{c.now(), c.now() - 86400}, func(r scanner) (v p.SourceCacheGroup, e error) {
		var raw string
		if e = r.Scan(&raw, &v.Keys, &v.Bytes, &v.Requests, &v.Hits, &v.Slow, &v.Errors); e != nil {
			return
		}
		var d p.SourceDataset
		if e = json.Unmarshal([]byte(raw), &d); e == nil {
			v.Title, v.Prefix, v.Seconds = d.Title, sourcePrefix(d.Key), d.CacheSeconds
		}
		return
	})
	if e != nil {
		return out, e
	}
	out.Runs, e = storage.List(ctx, db, `SELECT node_key,set_key,purpose,state,row_count_n,elapsed_ms,created_at FROM kit_source_runs ORDER BY created_at DESC,id DESC LIMIT 100`, nil, func(r scanner) (v p.SourceRun, e error) {
		e = r.Scan(&v.Node, &v.Dataset, &v.Purpose, &v.State, &v.Count, &v.DurationMs, &v.CreatedAt)
		return
	})
	return out, e
}
