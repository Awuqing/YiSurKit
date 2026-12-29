package platform

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/secret"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 仅缓存已开通的实例。每次入口先检查平台授权，变更后下次请求重新加载。
// 锁按租户划分，同一实例的普通请求可并行，切换实例时等待当前请求结束。
type tenantManager struct {
	platform *Server
	box      *secret.Box
	root     string
	gates    sync.Map
	running  atomic.Bool
}
type tenantGate struct {
	mu       sync.RWMutex
	service  *Server
	revision int64
	last     atomic.Int64
	inflight atomic.Int64
}

func (m *tenantManager) gate(key string) *tenantGate {
	v, _ := m.gates.LoadOrStore(key, &tenantGate{})
	return v.(*tenantGate)
}
func (g *tenantGate) reset() {
	if g.service != nil {
		_ = g.service.Close()
		g.service = nil
	}
	g.revision = 0
}
func (m *tenantManager) close() {
	m.gates.Range(func(_, v any) bool {
		g := v.(*tenantGate)
		g.mu.Lock()
		g.reset()
		g.mu.Unlock()
		return true
	})
}
func (m *tenantManager) dir(r tenantRecord) string {
	return filepath.Join(m.root, r.Key, "instances", r.store)
}
func (m *tenantManager) options(r tenantRecord) storage.Options {
	opt := storage.Options{Driver: storage.Dialect(r.Driver), MaxOpenConns: 8, MaxIdleConns: 2, ConnMaxIdleTime: 3 * time.Minute}
	if opt.Driver == storage.SQLite {
		opt.DSN = filepath.Join(m.dir(r), "system.db")
		opt.MaxOpenConns, opt.MaxIdleConns = 1, 1
	} else {
		opt.DSN = m.dsn(r.Key, r.ref)
	}
	return opt
}
func (m *tenantManager) open(ctx context.Context, r tenantRecord, fresh bool) (*Server, error) {
	if !tenantPattern.MatchString(r.Key) || filepath.Base(r.store) != r.store || len(r.store) < 16 || r.instance == "" {
		return nil, errTenantUnavailable
	}
	raw, err := m.box.Open(r.sealed, r.Key+"/"+r.instance)
	if err != nil {
		return nil, err
	}
	opt := m.options(r)
	if opt.DSN == "" {
		return nil, errTenantUnavailable
	}
	if !fresh && opt.Driver == storage.SQLite {
		st, e := os.Lstat(opt.DSN)
		if e != nil || !st.Mode().IsRegular() {
			return nil, errTenantUnavailable
		}
	}
	s := m.platform
	files, err := blob.NewLocal(filepath.Join(m.dir(r), "files"))
	if err != nil {
		return nil, err
	}
	modules, err := s.tenantFeatures(slices.Clone(r.Modules), r.Limits)
	if err != nil {
		return nil, err
	}
	secret := []byte(identity.MAC(s.auth.Secret, "tenant-secret/"+r.instance))
	cfg := Config{DatabaseOptions: opt, AdminPhone: string(raw), Secret: secret, Local: s.cfg.Local, Files: files,
		DataDir: m.dir(r), BasePath: "/t/" + r.Key, Origin: s.cfg.Origin, TenantKey: r.Key, tenantName: r.Name, tenantID: r.instance,
		Clock: s.cfg.Clock, Senders: s.cfg.Senders, Tasks: s.cfg.Tasks, Limits: r.Limits, Modules: modules,
		RequireEmptyDatabase: fresh, quota: func(ctx context.Context) error { return m.use(ctx, r) }}
	// 独立的业务扩展只向租户安装已编译、明确允许的模块。本机工作区不会传递下去。
	for _, ext := range s.cfg.Extensions {
		if ext.Tenant {
			cfg.Extensions = append(cfg.Extensions, ext)
		}
	}
	app, err := Open(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := storage.Write(ctx, app.db, func(tx *sql.Tx) error {
		var epoch int64
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM kit_instance WHERE instance_id=?"+lockRow(app.db), r.instance).Scan(&epoch); err != nil {
			return err
		}
		if epoch > r.Revision {
			return conflict
		}
		if epoch == r.Revision {
			return nil
		}
		// 降级、暂停后恢复和回档均使已有登录和未使用的登录验证码失效。
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE challenges SET consumed=1 WHERE consumed=0"); err != nil {
			return err
		}
		if app.cfg.active["federation"] {
			if _, err := tx.ExecContext(ctx, "DELETE FROM kit_fed_pending"); err != nil {
				return err
			}
		}
		return identity.Updated(tx.ExecContext(ctx, "UPDATE kit_instance SET revision=? WHERE instance_id=? AND revision=?", r.Revision, r.instance, epoch))
	}); err != nil {
		app.Close()
		return nil, err
	}
	return app, nil
}
func (g *tenantGate) load(ctx context.Context, m *tenantManager, r tenantRecord) (*Server, error) {
	if g.service == nil || g.revision != r.Revision {
		if g.revision > r.Revision {
			return nil, conflict
		}
		g.reset()
		app, err := m.open(ctx, r, false)
		if err != nil {
			return nil, err
		}
		g.service, g.revision = app, r.Revision
	}
	g.last.Store(m.platform.now())
	return g.service, nil
}
func (m *tenantManager) use(ctx context.Context, r tenantRecord) error {
	now := m.platform.now()
	day := now / 86400
	// 数据库条件更新让多副本共享日额度。先以旧日期计算用量，兼容 MySQL 从左到右赋值。
	res, err := m.platform.db.ExecContext(ctx, `UPDATE kit_tenants SET requests=CASE WHEN request_day=? THEN requests+1 ELSE 1 END,request_day=?
 WHERE tenant_key=? AND state='active' AND revision=? AND maintenance='' AND (expires_at=0 OR expires_at>?) AND (request_day<>? OR requests<? OR ?=0)`, day, day, r.Key, r.Revision, now, day, r.Limits.DailyRequests, r.Limits.DailyRequests)
	if err != nil {
		return errTenantUnavailable
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return errTenantQuota
	}
	return nil
}
func (m *tenantManager) serve(w http.ResponseWriter, req *http.Request, id string) {
	key, path, ok := strings.Cut(strings.TrimPrefix(req.URL.Path, "/t/"), "/")
	if !ok || !tenantPattern.MatchString(key) || !strings.HasPrefix(path, "v1/") || !strings.HasPrefix(req.URL.EscapedPath(), "/t/"+key+"/v1/") {
		writeProblem(w, id, missing)
		return
	}
	ctx := req.Context()
	r, err := m.record(ctx, key)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			err = errTenantUnavailable
		}
		writeProblem(w, id, err)
		return
	}
	if r.view(m.platform.now()).State != "active" {
		writeProblem(w, id, errTenantSuspended)
		return
	}
	if r.maintenance != "" {
		writeProblem(w, id, errTenantUnavailable)
		return
	}
	g := m.gate(key)
	n := g.inflight.Add(1)
	defer g.inflight.Add(-1)
	if max := r.Limits.Concurrency; max > 0 && n > int64(max) {
		writeProblem(w, id, limited)
		return
	}
	g.mu.RLock()
	if g.service == nil || g.revision != r.Revision {
		g.mu.RUnlock()
		g.mu.Lock()
		_, err = g.load(ctx, m, r)
		g.mu.Unlock()
		if err != nil {
			writeProblem(w, id, errTenantUnavailable)
			return
		}
		g.mu.RLock()
	}
	defer g.mu.RUnlock()
	if g.service == nil || g.revision != r.Revision {
		writeProblem(w, id, errTenantUnavailable)
		return
	}
	g.last.Store(m.platform.now())
	http.StripPrefix("/t/"+key, g.service).ServeHTTP(w, req)
}

// 平台只为有执行需求的租户打开连接池，短租约协调多副本。单租户故障不阻塞其他实例。
func (m *tenantManager) poll(ctx context.Context) {
	now := m.platform.now()
	m.gates.Range(func(_, v any) bool {
		g := v.(*tenantGate)
		if g.last.Load() < now-180 && g.mu.TryLock() {
			if g.last.Load() < now-180 {
				g.reset()
			}
			g.mu.Unlock()
		}
		return true
	})
	list, err := storage.List(ctx, m.platform.db, selectTenant+` WHERE state='active' AND maintenance='' AND (expires_at=0 OR expires_at>?) AND next_task<=? ORDER BY next_task,tenant_key LIMIT 32`, []any{now, now}, scanTenant)
	if err != nil {
		return
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for _, r := range list {
		if ctx.Err() != nil {
			break
		}
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			res, err := m.platform.db.ExecContext(ctx, "UPDATE kit_tenants SET next_task=? WHERE tenant_key=? AND revision=? AND state='active' AND maintenance='' AND next_task<=?", now+60, r.Key, r.Revision, now)
			if err != nil {
				return
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return
			}
			g := m.gate(r.Key)
			g.mu.Lock()
			child, err := g.load(ctx, m, r)
			g.mu.Unlock()
			if err != nil {
				return
			}
			g.mu.RLock()
			defer g.mu.RUnlock()
			if g.service != child {
				return
			}
			run, cancel := context.WithTimeout(ctx, 50*time.Second)
			defer cancel()
			if r.ExpiresAt > 0 {
				var end context.CancelFunc
				run, end = context.WithTimeout(run, time.Duration(r.ExpiresAt-m.platform.now())*time.Second)
				defer end()
			}
			_, _ = child.RunDue(run)
			child.runPlugins(run)
			var due sql.NullInt64
			if child.db.QueryRowContext(ctx, "SELECT min(next_at) FROM kit_tasks WHERE enabled=1").Scan(&due) != nil {
				return
			}
			next := now + 300
			if due.Valid && due.Int64 < next {
				next = max(now+1, due.Int64)
			}
			next = child.nextPlugin(ctx, next)
			_, _ = m.platform.db.ExecContext(ctx, "UPDATE kit_tenants SET next_task=? WHERE tenant_key=? AND revision=? AND next_task=?", next, r.Key, r.Revision, now+60)
		}()
	}
	wg.Wait()
}
