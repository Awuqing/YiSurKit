package platform

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 每次成功装配只登记发生变化的模块。卸载保留历史、迁移和业务数据。
const moduleHistorySchema = `CREATE TABLE kit_module_log(
 id VARCHAR(64) PRIMARY KEY,module_key VARCHAR(64) NOT NULL,title VARCHAR(256) NOT NULL,
 action VARCHAR(20) NOT NULL,prior_version VARCHAR(64) NOT NULL,version_text VARCHAR(64) NOT NULL,
 revision BIGINT NOT NULL,created_at BIGINT NOT NULL,
 UNIQUE(module_key,revision)
);
CREATE INDEX kit_module_log_date ON kit_module_log(created_at,id);`

type installedModule struct {
	key, title, version, action string
	revision                    int64
}

func lastModuleChanges(ctx context.Context, db reader) (map[string]installedModule, error) {
	rows, err := db.QueryContext(ctx, `SELECT m.module_key,m.title,m.version_text,m.action,m.revision FROM kit_module_log m JOIN
 (SELECT module_key,MAX(revision) AS latest FROM kit_module_log GROUP BY module_key) h
 ON h.module_key=m.module_key AND h.latest=m.revision`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	last := map[string]installedModule{}
	for rows.Next() {
		var v installedModule
		if err = rows.Scan(&v.key, &v.title, &v.version, &v.action, &v.revision); err != nil {
			return nil, err
		}
		last[v.key] = v
	}
	return last, rows.Err()
}
func moduleVersion(v string) string { return "v" + strings.TrimPrefix(v, "v") }
func checkModuleVersions(items []p.ModuleInfo, last map[string]installedModule) error {
	for _, v := range items {
		if prev, ok := last[v.Key]; ok && v.Enabled && semver.Compare(moduleVersion(v.Version), moduleVersion(prev.version)) < 0 {
			return fmt.Errorf("模块 %s 已安装 %s，不能以更低版本 %s 启动", v.Key, prev.version, v.Version)
		}
	}
	return nil
}
func (s *Server) prepareModules(ctx context.Context) error {
	if err := migrateModule(ctx, s, "module_history", moduleHistorySchema); err != nil {
		return err
	}
	last, err := lastModuleChanges(ctx, s.db)
	if err != nil {
		return err
	}
	return checkModuleVersions(s.moduleInventory(), last)
}
func (s *Server) recordModules(ctx context.Context) error {
	items := s.moduleInventory()
	return storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		if e := s.lockSystem(ctx, tx); e != nil {
			return e
		}
		last, err := lastModuleChanges(ctx, tx)
		if err != nil {
			return err
		}
		if err = checkModuleVersions(items, last); err != nil {
			return err
		}
		now := s.now()
		record := func(prev installedModule, key, title, version, action string) error {
			_, e := tx.ExecContext(ctx, "INSERT INTO kit_module_log(id,module_key,title,action,prior_version,version_text,revision,created_at) VALUES(?,?,?,?,?,?,?,?)", identity.ID(), key, title, action, prev.version, version, prev.revision+1, now)
			return e
		}
		for _, v := range items {
			prev := last[v.Key]
			delete(last, v.Key)
			action, version := "", v.Version
			switch {
			case !v.Enabled:
				if prev.action == "" || prev.action == "disable" || prev.action == "uninstall" {
					continue
				}
				action, version = "disable", prev.version
			case prev.action == "" || prev.action == "uninstall":
				action = "install"
			case prev.version != v.Version:
				action = "upgrade"
			case prev.action == "disable":
				action = "enable"
			default:
				continue
			}
			if err = record(prev, v.Key, v.Name, version, action); err != nil {
				return err
			}
		}
		for _, prev := range last {
			if prev.action != "uninstall" {
				if err = record(prev, prev.key, prev.title, prev.version, "uninstall"); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func moduleHistory(c *request, in p.ModuleHistoryQuery) (out p.ModuleChanges, err error) {
	q := "SELECT id,module_key,title,action,prior_version,version_text,created_at FROM kit_module_log"
	var args []any
	if in.Module != "" {
		if !validKey(in.Module) {
			return out, bad("module")
		}
		q += " WHERE module_key=?"
		args = append(args, in.Module)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY created_at DESC,revision DESC,id DESC", args, func(r scanner) (v p.ModuleChange, e error) {
		e = r.Scan(&v.ID, &v.Key, &v.Name, &v.Action, &v.Previous, &v.Version, &v.At)
		return
	})
	return
}
