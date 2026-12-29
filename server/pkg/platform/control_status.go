package platform

import (
	"context"
	"database/sql"
	"slices"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const controlStatusSchema = `CREATE TABLE kit_config_epoch(id INTEGER PRIMARY KEY, revision BIGINT NOT NULL);
INSERT INTO kit_config_epoch(id,revision) VALUES(1,0);
CREATE TABLE kit_config_nodes(node_key VARCHAR(64) PRIMARY KEY, revision BIGINT NOT NULL, observed_at BIGINT NOT NULL);
CREATE INDEX kit_config_seen ON kit_config_nodes(observed_at);`

func (s *Server) configRevision(ctx context.Context) (int64, error) {
	var version int64
	err := s.db.QueryRowContext(ctx, "SELECT revision FROM kit_config_epoch WHERE id=1").Scan(&version)
	return version, err
}

// 参数和字典在读取时从系统库取最新值。站点配置刷新成功后再报告已观察到的提交版本。
func (s *Server) observeControls(ctx context.Context) error {
	x := s.controls()
	version, err := s.configRevision(ctx)
	if err != nil {
		return err
	}
	if _, err = s.readControls(ctx, s.db, true); err != nil {
		return err
	}
	now := s.now()
	err = storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		// 同一进程的手工检查和定时刷新可能重叠，不能把较新的记录改回旧值。
		if err := s.lockSystem(ctx, tx); err != nil {
			return err
		}
		var prior int64
		e := tx.QueryRowContext(ctx, "SELECT revision FROM kit_config_nodes WHERE node_key=?", x.node).Scan(&prior)
		switch {
		case e == sql.ErrNoRows:
			_, e = tx.ExecContext(ctx, "INSERT INTO kit_config_nodes(node_key,revision,observed_at) VALUES(?,?,?)", x.node, version, now)
		case e == nil && prior <= version:
			_, e = tx.ExecContext(ctx, "UPDATE kit_config_nodes SET revision=?,observed_at=? WHERE node_key=?", version, now, x.node)
		}
		if e != nil {
			return e
		}
		_, e = tx.ExecContext(ctx, "DELETE FROM kit_config_nodes WHERE observed_at<?", now-86400)
		return e
	})
	if err == nil {
		x.heartbeat.Store(now)
	}
	return err
}

func refreshControls(ctx context.Context, s *Server) {
	if s.now()-s.controls().heartbeat.Load() >= 15 {
		_ = s.observeControls(ctx)
	}
}
func configStatus(c *request, _ p.Empty) (out p.ConfigStatus, err error) {
	s := c.s
	out.Environment = s.cfg.Environment
	if err = s.observeControls(c.ctx()); err != nil {
		return
	}
	if out.Revision, err = s.configRevision(c.ctx()); err != nil {
		return
	}
	out.Nodes, err = storage.List(c.ctx(), s.db, "SELECT node_key,revision,observed_at FROM kit_config_nodes ORDER BY observed_at DESC,node_key LIMIT 500", nil, func(row scanner) (v p.ConfigNode, e error) {
		e = row.Scan(&v.ID, &v.Revision, &v.ObservedAt)
		v.Current = v.ID == s.controls().node
		v.Online = c.now()-v.ObservedAt < 45
		return
	})
	return
}

// ReadConfig 供已装配的服务读取运行参数。返回快照的版本可用于业务侧缓存比较。
func (s *Server) ReadConfig(ctx context.Context, kind, key string) (p.Config, error) {
	if !validKey(key) || !slices.Contains([]string{"parameter", "dictionary", "setting"}, kind) {
		return p.Config{}, bad("config")
	}
	return scanConfig(s.db.QueryRowContext(ctx, `SELECT kind,"key",value,revision FROM kit_config WHERE kind=? AND "key"=?`, kind, key))
}

func (c *request) checkPreferences(v p.Preferences) error {
	if !slices.Contains([]string{"", "locale", "en-US", "de-DE", "fr-FR", "zh-CN"}, v.NumberFormat) ||
		!slices.Contains([]string{"", "side", "wide"}, v.Layout) || len(v.HiddenColumns) > 18 {
		return bad("preferences")
	}
	columns := []string{"users.id", "users.role", "users.unit", "users.state", "users.created", "roles.scope", "roles.permissions", "directory.access", "directory.position", "directory.state", "audit.actor", "audit.object", "audit.result"}
	for i, key := range v.HiddenColumns {
		if !slices.Contains(columns, key) || slices.Contains(v.HiddenColumns[:i], key) {
			return bad("hiddenColumns")
		}
	}
	if v.Homepage == "" {
		return nil
	}
	menus, err := visibleMenus(c.ctx(), c.s.db, c.allowed, c.menuActive)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(menus, func(m p.Menu) bool { return m.Key == v.Homepage && m.Component != "" }) {
		return bad("homepage")
	}
	site, err := c.s.readControls(c.ctx(), c.s.db, true)
	if err != nil {
		return err
	}
	for _, r := range site.Rules {
		if r.Key == v.Homepage && (r.External != "" || r.Hidden) {
			return bad("homepage")
		}
	}
	return nil
}
