package platform

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/maintenance"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const backupTimeout = 30 * time.Minute

func stopMaintenance(s *Server) {
	x := s.maintenance()
	x.mu.Lock()
	x.stopped = true
	done := x.done
	if done != nil {
		x.cancel()
	}
	x.mu.Unlock()
	if done != nil {
		<-done
	}
}
func processMaintenance(ctx context.Context, s *Server) {
	x := s.maintenance()
	if x == nil || x.vault == nil {
		return
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.stopped || x.done != nil {
		return
	}
	var due bool
	now := s.now()
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kit_backup_plan WHERE enabled=1 AND next_at<=?)
 OR EXISTS(SELECT 1 FROM kit_backup_runs WHERE state='queued' OR (state='running' AND started_at<=?))`, now, now-int64(backupTimeout/time.Second)-60).Scan(&due); err != nil || !due {
		return
	}
	work, cancel := context.WithTimeout(ctx, backupTimeout)
	done := make(chan struct{})
	x.done, x.cancel = done, cancel
	go func() {
		defer func() {
			cancel()
			x.mu.Lock()
			x.done, x.cancel = nil, nil
			close(done)
			x.mu.Unlock()
		}()
		_ = s.runMaintenance(work)
	}()
}
func (s *Server) backupFailure(ctx context.Context, tx *sql.Tx, id string) error {
	if !s.cfg.active["messages"] {
		return nil
	}
	var owner string
	if err := tx.QueryRowContext(ctx, "SELECT id FROM users WHERE phone_key=?", s.auth.OwnerKey()).Scan(&owner); err != nil {
		return err
	}
	return s.inbox(ctx, tx, owner, "alert", "维护任务未完成", "请在维护与备份中检查任务 "+id+" 的失败原因。", "/maintenance")
}
func (s *Server) claimBackup(ctx context.Context) (v p.BackupRun, err error) {
	now := s.now()
	err = storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		if e := s.lockSystem(ctx, tx); e != nil {
			return e
		}
		// 超时任务只记失败，尤其不能在结果不明时重复执行恢复。
		active, e := scanBackup(tx.QueryRowContext(ctx, backupSQL+" WHERE state IN ('queued','running') ORDER BY created_at,id LIMIT 1"))
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if active.State == "running" {
			if active.StartedAt+int64(backupTimeout/time.Second)+60 > now {
				return nil
			}
			if _, e = tx.ExecContext(ctx, `UPDATE kit_backup_runs SET state='failed',ended_at=?,reason='interrupted' WHERE id=? AND state='running'`, now, active.ID); e != nil {
				return e
			}
			return s.backupFailure(ctx, tx, active.ID)
		}
		if active.State == "queued" {
			v = active
		} else {
			plan, e := readBackupPlan(ctx, tx)
			if e != nil || !plan.Enabled || plan.NextAt > now {
				return e
			}
			v, e = enqueueBackup(ctx, tx, p.BackupRun{ID: random(20), State: "queued", Kind: "create", CreatedAt: now, Scheduled: true}, plan)
			if e != nil {
				return e
			}
			if e = identity.Updated(tx.ExecContext(ctx, `UPDATE kit_backup_plan SET next_at=? WHERE singleton=1 AND revision=?`, now+int64(plan.Hours)*3600, plan.Revision)); e != nil {
				return e
			}
			if e = identity.Audit(ctx, tx, "system", "ScheduledBackup", v.ID, v.ID, now); e != nil {
				return e
			}
		}
		v.State, v.StartedAt = "running", now
		return identity.Updated(tx.ExecContext(ctx, "UPDATE kit_backup_runs SET state='running',started_at=? WHERE id=? AND state='queued'", now, v.ID))
	})
	return
}
func (s *Server) runMaintenance(ctx context.Context) error {
	v, err := s.claimBackup(ctx)
	if err != nil || v.ID == "" {
		return err
	}
	result := s.executeMaintenance(ctx, &v)
	if ctx.Err() != nil && result != "" {
		result = "interrupted"
	}
	v.State = "succeeded"
	if result != "" {
		v.State = "failed"
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return storage.Write(finish, s.db, func(tx *sql.Tx) error {
		if err := identity.Updated(tx.ExecContext(finish, `UPDATE kit_backup_runs SET state=?,reason=?,ended_at=?,byte_size=?,digest=?,tables_count=?,
    records_count=?,files_count=?,file_bytes=? WHERE id=? AND state='running'`, v.State, result, s.now(), v.Bytes, v.Digest, v.Tables, v.Records, v.Files, v.FileBytes, v.ID)); err != nil {
			return err
		}
		if result != "" {
			return s.backupFailure(finish, tx, v.ID)
		}
		return nil
	})
}
func (s *Server) executeMaintenance(ctx context.Context, v *p.BackupRun) (result string) {
	defer func() {
		if recover() != nil {
			result = "interrupted"
		}
	}()
	switch v.Kind {
	case "create":
		seal, err := s.sealBackup(ctx, v.ID)
		if err != nil {
			return "snapshot"
		}
		v.Bytes, v.Digest = seal.Bytes, seal.SHA256
	case "verify", "drill", "preflight", "rollback":
		source, err := scanBackup(s.db.QueryRowContext(ctx, backupSQL+" WHERE id=? AND state='succeeded' AND kind='create'", v.Snapshot))
		if err != nil {
			return "missing"
		}
		v.Bytes, v.Digest = source.Bytes, source.Digest
	default:
		return "invalid"
	}
	manifest, err := s.readBackup(ctx, v.Snapshot, maintenance.Seal{Bytes: v.Bytes, SHA256: v.Digest}, nil)
	if err != nil {
		return "integrity"
	}
	v.Tables, v.Records, v.Files, v.FileBytes = len(manifest.Layout), manifest.Records, manifest.Files, manifest.FileBytes
	if v.Kind == "preflight" {
		return s.checkRelease(ctx, *v, manifest)
	}
	if v.Kind == "drill" || v.Kind == "rollback" {
		return s.drill(ctx, *v, manifest)
	}
	return ""
}
