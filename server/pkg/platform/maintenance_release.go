package platform

import (
	"context"
	"database/sql"
	"maps"
	"slices"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const releaseSchema = `
CREATE TABLE kit_release_head(
 singleton INTEGER PRIMARY KEY, seq BIGINT NOT NULL, release_name VARCHAR(80) NOT NULL, build_rev VARCHAR(64) NOT NULL
);
INSERT INTO kit_release_head(singleton,seq,release_name,build_rev) VALUES(1,0,'','');
CREATE TABLE kit_release_history(
 id VARCHAR(64) PRIMARY KEY, seq BIGINT NOT NULL UNIQUE, event_kind VARCHAR(16) NOT NULL,
 previous_name VARCHAR(80) NOT NULL,release_name VARCHAR(80) NOT NULL,build_rev VARCHAR(64) NOT NULL,
 created_at BIGINT NOT NULL, check_id VARCHAR(64) NOT NULL DEFAULT ''
);
CREATE TABLE kit_maintenance_sweeps(
 id VARCHAR(64) PRIMARY KEY, created_at BIGINT NOT NULL, cutoff BIGINT NOT NULL,pruned INTEGER NOT NULL,
 task_count INTEGER NOT NULL,restored_at BIGINT NOT NULL DEFAULT 0
);
CREATE TABLE kit_maintenance_runs(
 batch_id VARCHAR(64) NOT NULL, id VARCHAR(128) NOT NULL, task VARCHAR(128) NOT NULL, state VARCHAR(64) NOT NULL,
 started BIGINT NOT NULL,ended BIGINT NOT NULL,processed BIGINT NOT NULL,error_code VARCHAR(128) NOT NULL,
 PRIMARY KEY (batch_id,id), FOREIGN KEY(batch_id) REFERENCES kit_maintenance_sweeps(id)
);
CREATE INDEX kit_maintenance_runs_due ON kit_runs(ended,id);
`

// 启动时仅记录实际加载的版本与构建。用户输入的目标版本只作为预检标签。
func (s *Server) observeRelease(ctx context.Context) error {
	info := s.releaseInfo()
	return storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		return s.storeRelease(ctx, tx, identity.ID(), "observed", info.Version, info.Revision, "")
	})
}

func (s *Server) storeRelease(ctx context.Context, tx *sql.Tx, id, kind, target, build, check string) error {
	var seq int64
	var previous, revision string
	if err := tx.QueryRowContext(ctx, "SELECT seq,release_name,build_rev FROM kit_release_head WHERE singleton=1"+lockRow(s.db)).Scan(&seq, &previous, &revision); err != nil {
		return err
	}
	current := previous
	if kind == "observed" {
		if previous == target && revision == build {
			return nil
		}
		current, revision = target, build
	} else {
		if previous != s.releaseInfo().Version || target == previous {
			return conflict
		}
		build = revision
	}
	seq++
	if _, err := tx.ExecContext(ctx, "INSERT INTO kit_release_history(id,seq,event_kind,previous_name,release_name,build_rev,created_at,check_id) VALUES(?,?,?,?,?,?,?,?)", id, seq, kind, previous, target, build, s.now(), check); err != nil {
		return err
	}
	return identity.Updated(tx.ExecContext(ctx, "UPDATE kit_release_head SET seq=?,release_name=?,build_rev=? WHERE singleton=1", seq, current, revision))
}

const historySQL = `SELECT h.id,h.seq,h.event_kind,h.previous_name,h.release_name,h.build_rev,h.created_at,
 coalesce(b.snapshot_id,''),coalesce(b.state,'observed'),coalesce(b.reason,''),h.check_id
 FROM kit_release_history h LEFT JOIN kit_backup_runs b ON h.id=b.id`

func scanRelease(row scanner) (v p.ReleaseEvent, err error) {
	err = row.Scan(&v.ID, &v.Sequence, &v.Kind, &v.Previous, &v.Version, &v.Revision, &v.CreatedAt, &v.Snapshot, &v.State, &v.Reason, &v.CheckID)
	return
}
func releaseHistory(c *request, in p.Page) (v p.ReleaseEvents, err error) {
	v.Items, v.Total, err = page(c, in, historySQL+" ORDER BY h.seq DESC", nil, scanRelease)
	return
}

func preflightUpgrade(c *request, in p.ReleaseTarget) (p.BackupRun, error) {
	if !releaseLabel.MatchString(in.Version) || in.Version == c.s.releaseInfo().Version {
		return p.BackupRun{}, bad("version")
	}
	return enqueueMaintenance(c, "preflight", c.path("id"), in.Version, "")
}
func prepareRollback(c *request, in p.BackupDrill) (p.BackupRun, error) {
	check, err := scanRelease(c.s.db.QueryRowContext(c.ctx(), historySQL+" WHERE h.id=? AND h.event_kind='preflight' AND b.state='succeeded'", c.path("id")))
	if err != nil {
		return p.BackupRun{}, err
	}
	if check.Snapshot != in.Confirm || in.Confirm == "" || c.s.maintenance().drillDir == "" {
		return p.BackupRun{}, bad("confirm")
	}
	if check.Previous != c.s.releaseInfo().Version || check.Revision != c.s.releaseInfo().Revision {
		return p.BackupRun{}, fail(409, "prior_release_required", "请使用升级前的程序，在隔离环境恢复原版本快照")
	}
	return enqueueMaintenance(c, "rollback", check.Snapshot, check.Version, check.ID)
}

// 预检在受限后台任务中完整重读快照，再对照当前数据库、模块和已完成的恢复演练。
func (s *Server) checkRelease(ctx context.Context, run p.BackupRun, manifest backupManifest) string {
	var expires int64
	var restored bool
	err := s.db.QueryRowContext(ctx, `SELECT b.expires_at, EXISTS(SELECT 1 FROM kit_backup_runs d
 WHERE d.kind='drill' AND d.state='succeeded' AND d.snapshot_id=b.id AND d.digest=b.digest)
 FROM kit_backup_runs b WHERE b.id=? AND b.state='succeeded' AND b.digest=?`, run.Snapshot, run.Digest).Scan(&expires, &restored)
	if err != nil {
		return "missing"
	}
	if expires <= s.now() {
		return "expired"
	}
	if !restored {
		return "drill_required"
	}
	hash, err := migrationHash(ctx, s.db)
	if err != nil || hash != manifest.MigrationHash || !slices.Equal(manifest.Modules, slices.Sorted(maps.Keys(s.cfg.active))) {
		return "schema"
	}
	layout, err := recordTables(ctx, s.db)
	if err != nil || encoded(layout) != encoded(manifest.Layout) {
		return "schema"
	}
	return ""
}
