package platform

import (
	"context"
	"database/sql"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"sync"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/maintenance"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerModule(moduleSpec{Key: "maintenance", Title: "系统维护与备份", Description: "管理数据备份、验证恢复和检查系统更新",
		Menus: []p.Menu{moduleMenu("maintenance", "kit_ops", "维护与备份", "Maintenance", "owner", 70)},
		Routes: []route{
			endpoint("PreviewMaintenanceCleanup", "GET", "/maintenance/cleanup", "owner", "预览过期记录和历史任务归档清单", previewMaintenanceCleanup),
			endpoint("RunMaintenanceCleanup", "POST", "/maintenance/cleanup", "owner", "按已确认的清单清理过期授权并归档任务记录", runMaintenanceCleanup),
			endpoint("CleanupHistory", "GET", "/maintenance/cleanup/history", "owner", "查看维护清理批次", cleanupHistory),
			endpoint("RestoreMaintenanceRuns", "POST", "/maintenance/cleanup/{id}/restore", "owner", "将已归档的定时任务记录放回历史列表", restoreMaintenanceRuns),
			endpoint("ReleaseHistory", "GET", "/maintenance/releases", "owner", "查看实际版本、升级预检和回退演练记录", releaseHistory),
			endpoint("PreflightUpgrade", "POST", "/maintenance/backups/{id}/preflight", "owner", "校验升级前的快照、演练和迁移状态", preflightUpgrade),
			endpoint("PrepareRollback", "POST", "/maintenance/releases/{id}/rollback", "owner", "登记升级失败，使用原版本恢复至隔离环境", prepareRollback),
			endpoint("MaintenanceInfo", "GET", "/maintenance", "owner", "运行版本、迁移记录和备份计划", maintenanceInfo),
			endpoint("SaveBackupPlan", "PUT", "/maintenance/plan", "owner", "设置备份周期和建议保留期", saveBackupPlan),
			endpoint("BackupHistory", "GET", "/maintenance/backups", "owner", "备份和恢复演练记录", backupHistory),
			endpoint("CreateBackup", "POST", "/maintenance/backups", "owner", "创建加密快照", createBackup),
			endpoint("VerifyBackup", "POST", "/maintenance/backups/{id}/verify", "owner", "重新校验备份和文件清单", verifyBackup),
			endpoint("DrillBackup", "POST", "/maintenance/backups/{id}/drill", "owner", "在独立空库和新文件目录恢复并校验", drillBackup),
		},
		Setup: setupMaintenance, Worker: processMaintenance, Stop: stopMaintenance})
}

const maintenanceSchema = `
CREATE TABLE kit_backup_plan(
 singleton INTEGER PRIMARY KEY, enabled INTEGER NOT NULL, period_hours INTEGER NOT NULL, retain_days INTEGER NOT NULL,
 next_at BIGINT NOT NULL, revision BIGINT NOT NULL
);
INSERT INTO kit_backup_plan(singleton,enabled,period_hours,retain_days,next_at,revision) VALUES(1,0,24,30,0,1);
CREATE TABLE kit_backup_runs(
 id VARCHAR(64) PRIMARY KEY, snapshot_id VARCHAR(64) NOT NULL, kind VARCHAR(16) NOT NULL, scheduled INTEGER NOT NULL,
 state VARCHAR(16) NOT NULL, reason VARCHAR(32) NOT NULL DEFAULT '', created_at BIGINT NOT NULL, started_at BIGINT NOT NULL DEFAULT 0,
 ended_at BIGINT NOT NULL DEFAULT 0, expires_at BIGINT NOT NULL, byte_size BIGINT NOT NULL DEFAULT 0, digest VARCHAR(64) NOT NULL DEFAULT '',
 tables_count INTEGER NOT NULL DEFAULT 0, records_count BIGINT NOT NULL DEFAULT 0, files_count INTEGER NOT NULL DEFAULT 0,
 file_bytes BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX kit_backup_created ON kit_backup_runs(created_at,id);
CREATE INDEX kit_backup_due ON kit_backup_runs(state,started_at);
`
const planSQL = "SELECT enabled,period_hours,retain_days,next_at,revision FROM kit_backup_plan WHERE singleton=1"
const backupSQL = `SELECT id,snapshot_id,kind,scheduled,state,reason,created_at,started_at,ended_at,expires_at,byte_size,digest,
 tables_count,records_count,files_count,file_bytes FROM kit_backup_runs`

type maintenanceRuntime struct {
	vault    *maintenance.Vault
	drillDir string
	target   storage.Options
	mu       sync.Mutex
	cancel   context.CancelFunc
	done     chan struct{}
	stopped  bool
}

func setupMaintenance(ctx context.Context, s *Server) error {
	if err := migrateModule(ctx, s, "maintenance", maintenanceSchema, releaseSchema); err != nil {
		return err
	}
	x := &maintenanceRuntime{}
	s.modules["maintenance"] = x
	if s.cfg.Mode != Single || s.cfg.TenantKey != "" {
		return nil
	}
	x.vault, _ = maintenance.Open(s.env("BACKUP_DIR"), []byte(s.env("BACKUP_KEY")))
	s.configureDrill(x, storage.DialectFor(s.db))
	return s.observeRelease(ctx)
}
func (s *Server) configureDrill(x *maintenanceRuntime, driver storage.Dialect) {
	dir := s.env("BACKUP_DRILL_DIR")
	if x.vault == nil || !filepath.IsAbs(dir) || filepath.Dir(filepath.Clean(dir)) == filepath.Clean(dir) {
		return
	}
	opts := storage.Options{Driver: driver, DSN: s.env("BACKUP_DRILL_DSN")}
	if driver == storage.SQLite {
		if opts.DSN != "" {
			return
		}
	} else if opts.Validate() != nil {
		return
	}
	x.drillDir, x.target = filepath.Clean(dir), opts
}
func (s *Server) maintenance() *maintenanceRuntime {
	x, _ := s.modules["maintenance"].(*maintenanceRuntime)
	return x
}
func readBackupPlan(ctx context.Context, db reader) (v p.BackupPlan, err error) {
	err = db.QueryRowContext(ctx, planSQL).Scan(&v.Enabled, &v.Hours, &v.RetainDays, &v.NextAt, &v.Revision)
	return
}
func scanBackup(row scanner) (v p.BackupRun, err error) {
	err = row.Scan(&v.ID, &v.Snapshot, &v.Kind, &v.Scheduled, &v.State, &v.Reason, &v.CreatedAt, &v.StartedAt, &v.EndedAt, &v.ExpiresAt, &v.Bytes, &v.Digest, &v.Tables, &v.Records, &v.Files, &v.FileBytes)
	return
}
func backupHistory(c *request, in p.Page) (v p.BackupRuns, err error) {
	v.Items, v.Total, err = page(c, in, backupSQL+" ORDER BY created_at DESC,id DESC", nil, scanBackup)
	return
}

var releaseLabel = regexp.MustCompile(`^[a-zA-Z0-9_.+-]{1,80}$`)
var revisionLabel = regexp.MustCompile(`^[a-f0-9]{12,64}$`)

func (s *Server) releaseInfo() (v p.MaintenanceInfo) {
	v.Driver, v.Version, v.GoVersion, v.StartedAt = string(storage.DialectFor(s.db)), "dev", runtime.Version(), s.started
	if info, ok := debug.ReadBuildInfo(); ok {
		if releaseLabel.MatchString(info.Main.Version) {
			v.Version = info.Main.Version
		}
		for _, kv := range info.Settings {
			switch kv.Key {
			case "vcs.revision":
				if revisionLabel.MatchString(kv.Value) {
					v.Revision = kv.Value[:12]
				}
			case "vcs.time":
				if _, e := time.Parse(time.RFC3339, kv.Value); e == nil {
					v.BuildTime = kv.Value
				}
			}
		}
	}
	if label := s.env("RELEASE_VERSION"); releaseLabel.MatchString(label) {
		v.Version = label
	}
	return
}
func maintenanceInfo(c *request, _ p.Empty) (v p.MaintenanceInfo, err error) {
	s := c.s
	x := s.maintenance()
	v = s.releaseInfo()
	v.Ready, v.DrillReady, v.Alerts = x.vault != nil, x.drillDir != "", s.cfg.active["messages"]
	if v.Plan, err = readBackupPlan(c.ctx(), s.db); err != nil {
		return
	}
	if err = s.db.QueryRowContext(c.ctx(), `SELECT COUNT(*) FROM kit_backup_runs WHERE state='succeeded' AND kind='create' AND expires_at<=?`, c.now()).Scan(&v.Expired); err != nil {
		return
	}
	v.History, err = storage.List(c.ctx(), s.db, `SELECT module,version,applied_at,LENGTH(digest)=32 FROM kit_migrations ORDER BY applied_at DESC,module,version DESC`, nil, func(row scanner) (m p.MigrationStatus, e error) {
		e = row.Scan(&m.Module, &m.Version, &m.AppliedAt, &m.Complete)
		if !releaseLabel.MatchString(m.Module) {
			m.Module = "module"
		}
		return
	})
	return
}
func saveBackupPlan(c *request, in p.BackupPlan) (p.BackupPlan, error) {
	if in.Hours < 1 || in.Hours > 24*30 || in.RetainDays < 1 || in.RetainDays > 3650 {
		return p.BackupPlan{}, bad("plan")
	}
	if in.Enabled && c.s.maintenance().vault == nil {
		return p.BackupPlan{}, conflict
	}
	return mutate(c, nil, "maintenance", func(tx *sql.Tx) (p.BackupPlan, error) {
		in.NextAt = 0
		if in.Enabled {
			in.NextAt = c.now() + int64(in.Hours)*3600
		}
		err := identity.Updated(tx.ExecContext(c.ctx(), `UPDATE kit_backup_plan SET enabled=?,period_hours=?,retain_days=?,next_at=?,revision=revision+1 WHERE singleton=1 AND revision=?`, in.Enabled, in.Hours, in.RetainDays, in.NextAt, in.Revision))
		in.Revision++
		return in, err
	})
}
func createBackup(c *request, _ p.Empty) (p.BackupRun, error) { return queueBackup(c, "create", "") }
func verifyBackup(c *request, _ p.Empty) (p.BackupRun, error) {
	return queueBackup(c, "verify", c.path("id"))
}
func drillBackup(c *request, in p.BackupDrill) (p.BackupRun, error) {
	if c.s.maintenance().drillDir == "" || in.Confirm == "" || in.Confirm != c.path("id") {
		return p.BackupRun{}, bad("confirm")
	}
	return queueBackup(c, "drill", in.Confirm)
}
func queueBackup(c *request, kind, id string) (p.BackupRun, error) {
	return enqueueMaintenance(c, kind, id, "", "")
}
func enqueueMaintenance(c *request, kind, id, target, check string) (p.BackupRun, error) {
	if c.s.maintenance().vault == nil {
		return p.BackupRun{}, fail(409, "backup_disabled", "请先配置独立备份目录和密钥")
	}
	if err := c.limit("backup:"+c.login.UserID, 20, 60); err != nil {
		return p.BackupRun{}, err
	}
	run := p.BackupRun{ID: random(20), Kind: kind, Snapshot: id, CreatedAt: c.now(), State: "queued"}
	v, err := mutate(c, nil, run.ID, func(tx *sql.Tx) (p.BackupRun, error) {
		plan, err := readBackupPlan(c.ctx(), tx)
		if err != nil {
			return run, err
		}
		if kind != "create" {
			var ok bool
			if err = tx.QueryRowContext(c.ctx(), `SELECT EXISTS(SELECT 1 FROM kit_backup_runs WHERE id=? AND kind='create' AND state='succeeded')`, id).Scan(&ok); err != nil {
				return run, err
			}
			if !ok {
				return run, missing
			}
		}
		var active bool
		if err = tx.QueryRowContext(c.ctx(), `SELECT EXISTS(SELECT 1 FROM kit_backup_runs WHERE state IN ('queued','running'))`).Scan(&active); err != nil {
			return run, err
		}
		if active {
			return run, fail(409, "backup_busy", "已有维护任务，请等待本次任务结束")
		}
		if kind == "preflight" || kind == "rollback" {
			if err = c.confirmedLogin(); err != nil {
				return run, err
			}
			if err = c.s.storeRelease(c.ctx(), tx, run.ID, kind, target, "", check); err != nil {
				return run, err
			}
		}
		return enqueueBackup(c.ctx(), tx, run, plan)
	})
	if err == nil {
		c.s.Wake()
	}
	return v, err
}
func enqueueBackup(ctx context.Context, tx *sql.Tx, v p.BackupRun, plan p.BackupPlan) (p.BackupRun, error) {
	if v.Kind == "create" {
		v.Snapshot = v.ID
		v.ExpiresAt = v.CreatedAt + int64(plan.RetainDays)*86400
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO kit_backup_runs(id,snapshot_id,kind,scheduled,state,created_at,expires_at) VALUES(?,?,?,?,?,?,?)`, v.ID, v.Snapshot, v.Kind, v.Scheduled, v.State, v.CreatedAt, v.ExpiresAt)
	return v, err
}
