package platform

import (
	"context"
	"database/sql"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func retentionWorker(parent context.Context, s *Server) {
	now := s.now()
	x := s.retention()
	next := x.next.Load()
	if now < next || !x.next.CompareAndSwap(next, now+60) {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	// 无到期任务时只读，不争用业务写锁。
	var expire bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_record_archive WHERE expires_at>0 AND expires_at<=? AND purged_at=0)", now).Scan(&expire); err != nil {
		return
	}
	if expire {
		_ = storage.Write(ctx, s.db, func(tx *sql.Tx) error {
			if err := s.lockSystem(ctx, tx); err != nil {
				return err
			}
			ids, err := storage.List(ctx, tx, "SELECT id FROM kit_record_archive WHERE expires_at>0 AND expires_at<=? AND purged_at=0 ORDER BY expires_at,id LIMIT 100", []any{now}, func(r scanner) (v string, e error) { e = r.Scan(&v); return })
			if err != nil || len(ids) == 0 {
				return err
			}
			if err = expireCopies(ctx, tx, now, ids); err != nil {
				return err
			}
			return identity.AuditWithID(ctx, tx, identity.ID(), "", "ExpireCopies", ids[0], "", now)
		})
	}
	for _, kind := range []string{"article", "ticket"} {
		if !s.canArchive(kind) {
			continue
		}
		rule, err := s.readRetention(ctx, s.db, kind)
		if err != nil || !rule.Automatic || rule.NextRun > now {
			continue
		}
		err = storage.Write(ctx, s.db, func(tx *sql.Tx) error {
			if e := s.lockSystem(ctx, tx); e != nil {
				return e
			}
			state, e := s.readRetention(ctx, tx, kind)
			if e != nil || !state.Automatic || state.NextRun > now || state.Revision != rule.Revision {
				return e
			}
			result, e := s.captureRecords(ctx, tx, protocol.ArchiveRange{Kind: kind}, state.RetentionRule, "")
			if e != nil {
				return e
			}
			delay := int64(3600)
			if result.More {
				delay = 60
			}
			if e = identity.Updated(tx.ExecContext(ctx, `UPDATE kit_record_policies SET next_run=?,last_run=?,last_state='success' WHERE kind=? AND revision=?`, now+delay, now, kind, rule.Revision)); e != nil {
				return e
			}
			if result.Count > 0 {
				return identity.AuditWithID(ctx, tx, identity.ID(), "", "AutoArchive", kind, "", now)
			}
			return nil
		})
		if err != nil {
			_, _ = s.db.ExecContext(ctx, `UPDATE kit_record_policies SET next_run=?,last_run=?,last_state='failed' WHERE kind=? AND revision=? AND next_run<=?`, now+300, now, kind, rule.Revision, now)
		}
	}
}
