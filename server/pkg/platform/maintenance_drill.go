package platform

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"

	"github.com/Awuqing/YiSurKit/server/pkg/access"
	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/cache"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/maintenance"
	"github.com/Awuqing/YiSurKit/server/pkg/monitor"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

var drillID = regexp.MustCompile(`^[A-Za-z0-9_-]{27}$`)

// 演练只向全新的目录和空库写入。HTTP 请求从不接受 DSN、目录或 SQL。
func (s *Server) drill(ctx context.Context, v p.BackupRun, manifest backupManifest) string {
	x := s.maintenance()
	if x.drillDir == "" || !drillID.MatchString(v.ID) || x.target.Driver != manifest.Driver {
		return "target"
	}
	if err := os.MkdirAll(x.drillDir, 0700); err != nil {
		return "target"
	}
	if st, err := os.Lstat(x.drillDir); err != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 {
		return "target"
	}
	dir := filepath.Join(x.drillDir, v.ID)
	if err := os.Mkdir(dir, 0700); err != nil {
		return "target"
	}
	opts := x.target
	if opts.Driver == storage.SQLite {
		opts.DSN = filepath.Join(dir, "service.db")
	}
	db, err := storage.OpenApplication(ctx, opts)
	if err != nil {
		return "target"
	}
	defer db.Close()
	reason := "target"
	err = storage.WithSchemaLock(ctx, db, func() error {
		if err := emptyDrillDB(ctx, db); err != nil {
			return err
		}
		files, err := blob.NewLocal(filepath.Join(dir, "files"))
		if err != nil {
			return err
		}
		reason = "schema"
		if err = s.prepareDrill(ctx, db, dir, files); err != nil {
			return err
		}
		layout, err := recordTables(ctx, db)
		if err != nil || encoded(layout) != encoded(manifest.Layout) {
			return maintenance.ErrInvalid
		}
		hash, err := migrationHash(ctx, db)
		if err != nil || hash != manifest.MigrationHash {
			return maintenance.ErrInvalid
		}
		reason = "restore"
		return storage.Write(ctx, db, func(tx *sql.Tx) error {
			dest := &drillTarget{tx: tx, files: files, layout: layout, oxs: s.oxs() != nil || s.cfg.active["oxs"]}
			got, err := s.readBackup(ctx, v.Snapshot, maintenance.Seal{Bytes: v.Bytes, SHA256: v.Digest}, dest)
			if err != nil {
				return err
			}
			if got.Records != v.Records || got.Files != v.Files || got.FileBytes != v.FileBytes {
				return maintenance.ErrInvalid
			}
			var mode, owner string
			var local []byte
			if err = tx.QueryRowContext(ctx, "SELECT mode,owner_key,local_secret FROM kit_environment").Scan(&mode, &owner, &local); err != nil {
				return err
			}
			key := s.cfg.Secret
			if got.Local {
				key = local
			}
			if (mode == "local") != got.Local || mode != "production" && mode != "local" || owner == "" || len(key) < 32 || got.Site != identity.MAC(key, "maintenance/"+v.Snapshot) {
				return maintenance.ErrInvalid
			}
			if s.db != nil && owner != s.auth.OwnerKey() {
				return maintenance.ErrInvalid
			}
			// 即使误把连接切换到演练库，正常的启动入口也会拒绝服务。
			if err = identity.Updated(tx.ExecContext(ctx, "UPDATE kit_environment SET mode='drill'")); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "UPDATE kit_backup_plan SET enabled=0,next_at=0"); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE kit_backup_runs SET state='failed',reason='interrupted',ended_at=? WHERE state IN ('running','queued')`, s.now()); err != nil {
				return err
			}
			if manifest.Driver == storage.SQLite {
				var status string
				if err = tx.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&status); err != nil || status != "ok" {
					return maintenance.ErrInvalid
				}
				if err = tx.QueryRowContext(ctx, "PRAGMA foreign_key_check").Scan(&status); !errors.Is(err, sql.ErrNoRows) {
					return maintenance.ErrInvalid
				}
			}
			return nil
		})
	})
	if err != nil {
		return reason
	}
	var ok bool
	if err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kit_environment e JOIN users u ON e.owner_key=u.phone_key WHERE e.mode='drill')`).Scan(&ok); err != nil || !ok {
		return "restore"
	}
	return ""
}

func emptyDrillDB(ctx context.Context, db *sql.DB) error {
	var q string
	switch storage.DialectFor(db) {
	case storage.SQLite:
		q = `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*')`
	case storage.MySQL:
		q = `SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE())
   OR EXISTS(SELECT 1 FROM information_schema.routines WHERE routine_schema=DATABASE())
   OR EXISTS(SELECT 1 FROM information_schema.events WHERE event_schema=DATABASE())`
	case storage.PostgreSQL:
		q = `SELECT EXISTS(SELECT 1 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname !~ '^pg_' AND n.nspname<>'information_schema')
   OR EXISTS(SELECT 1 FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname !~ '^pg_' AND n.nspname<>'information_schema')`
	default:
		return maintenance.ErrInvalid
	}
	var occupied bool
	if err := db.QueryRowContext(ctx, q).Scan(&occupied); err != nil || occupied {
		return maintenance.ErrInvalid
	}
	return nil
}

// 只运行当前程序受信任的数据库安装逻辑，不开放网络监听，不启动插件、消息投递或任何任务。
func (s *Server) prepareDrill(ctx context.Context, db *sql.DB, dir string, files blob.Store) error {
	cfg := s.cfg
	cfg.Project, cfg.Cache, cfg.Files, cfg.FileDriver, cfg.DataDir = nil, cache.NewLocal(), files, "local", dir
	cfg.Database, cfg.DatabaseOptions = "", storage.Options{}
	cfg.Senders = maps.Clone(cfg.Senders)
	if s.env("NOTIFY_SMTP_BACKUP_ADDR") != "" {
		delete(cfg.Senders, "email_backup")
	}
	defer cfg.Cache.Close()
	mode := "production"
	if cfg.Local {
		mode = "local"
	}
	auth := &identity.Store{DB: db, Secret: cfg.Secret, AdminPhone: cfg.AdminPhone, Local: cfg.Local, Clock: cfg.Clock}
	if err := installDatabase(ctx, db, mode, Definition{}, auth, true); err != nil {
		return err
	}
	// 与单系统首次安装一样创建部署环境标记。导入阶段由原快照替换初始数据。
	if err := cfg.selectEnvironment(); err != nil {
		return err
	}
	if err := cfg.bindEnvironment(ctx, db); err != nil {
		return err
	}
	if err := identity.Updated(db.ExecContext(ctx, "UPDATE kit_environment SET mode='drill'")); err != nil {
		return err
	}
	app := &Server{db: db, cfg: cfg, auth: auth, policy: &access.Engine{}, metrics: &monitor.Metrics{}, mux: http.NewServeMux(), modules: map[string]any{}, wake: make(chan struct{}, 1)}
	defer app.stopModules()
	if err := app.setupModules(ctx); err != nil {
		return err
	}
	for _, pl := range cfg.pluginOrder {
		if pl.Schema != nil {
			if err := storage.Migrate(ctx, db, "plugin."+pl.Key, pl.Schema(storage.DialectFor(db))...); err != nil {
				return err
			}
		}
	}
	for _, ext := range cfg.Extensions {
		if err := ext.Migrate(ctx, db); err != nil {
			return err
		}
	}
	return nil
}
