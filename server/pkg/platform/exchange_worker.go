package platform

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/exchange"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 每个批次执行前按会话引用加载实时身份。后台检查不能延长用户会话。
func (x *exchangeStore) verify(c *request, db reader, job p.ExchangeJob, spec exchangeSpec) error {
	ctx := c.ctx()
	v, e := x.auth.LookupSession(ctx, db, job.Actor, spec.Session)
	if e != nil {
		return e
	}
	if x.checkSession != nil {
		if e = x.checkSession(c, db, v); e != nil {
			return e
		}
	}
	actor, e := x.policy.Load(ctx, db, v)
	if e != nil {
		return e
	}
	actor, _, e = x.resolveRoles(ctx, db, actor)
	if e != nil {
		return e
	}
	stamp, e := exchangeAccess(actor, job.Resource, job.Kind, spec.Plan.Columns)
	if e != nil || stamp != spec.Permission {
		return denied
	}
	c.actor, c.login = actor, v
	c.session = p.Session{User: actor.User, Role: actor.Role, Owner: actor.Owner}
	return nil
}

type exchangeExec interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func exchangeProgress(ctx context.Context, db exchangeExec, job p.ExchangeJob) error {
	return revisionUpdated(db.ExecContext(ctx, "UPDATE kit_exchange_jobs SET done_rows=?,total_rows=?,error_rows=?,skip_rows=? WHERE id=? AND job_state='running'", job.Done, job.Rows, job.Errors, job.Skipped, job.ID))
}

func runExchange(ctx context.Context, s *Server) {
	x := s.exchange()
	if x == nil {
		return
	}
	now := s.now()
	if x.cleanupAt.Load() <= now {
		if err := x.cleanupExchange(ctx); err == nil {
			x.cleanupAt.Store(now + 60)
		}
	}
	job, err := scanExchange(s.db.QueryRowContext(ctx, exchangeSelect+"job_state='queued' AND expires_at>? ORDER BY created_at,id LIMIT 1", now))
	if err != nil {
		return
	}
	// 多个执行器并发查看同一任务时仅成功更新状态的一方执行。
	err = revisionUpdated(s.db.ExecContext(ctx, "UPDATE kit_exchange_jobs SET job_state='running',started_at=?,changed_at=?,revision=revision+1 WHERE id=? AND job_state='queued'", now, now, job.ID))
	if err != nil {
		return
	}
	job.StartedAt = now
	run, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	spec, err := x.spec(run, s.db, job.ID)
	if err == nil {
		err = x.executeExchange(run, &job, spec)
	}
	complete, done := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer done()
	_ = x.finishExchange(complete, job, spec, err)
}
func (x *exchangeStore) executeExchange(ctx context.Context, job *p.ExchangeJob, spec exchangeSpec) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("exchange: interrupted")
		}
	}()
	req := (&http.Request{}).WithContext(ctx)
	c := &request{s: x.Server, id: job.ID, r: req, ip: spec.IP, op: Operation{Name: "Session", Permission: "owner"}}
	if err = x.verify(c, x.db, *job, spec); err != nil {
		return err
	}
	writer := x.writer(ctx, job.ID)
	if job.Kind == "import" {
		err = x.importFile(c, job, spec, writer)
	} else {
		err = x.export(c, job, spec, writer)
	}
	if err != nil {
		return err
	}
	if err = x.verify(c, x.db, *job, spec); err != nil {
		return err
	}
	return writer.complete(job)
}

func (x *exchangeStore) finishExchange(ctx context.Context, job p.ExchangeJob, spec exchangeSpec, cause error) error {
	now := x.now()
	job.State = "completed"
	if job.Errors != 0 {
		job.State = "partial"
	}
	job.ExpiresAt = 0
	if job.ResultSize > 0 {
		job.ExpiresAt = now + int64(spec.Hours)*3600
	}
	if cause != nil {
		job.State = "failed"
		job.ResultDigest, job.ResultSize, job.ExpiresAt = "", 0, 0
		switch {
		case errors.Is(cause, identity.ErrExpired), errors.Is(cause, denied), errors.Is(cause, unauthorized), errors.Is(cause, identity.ErrForbidden):
			job.Failure = "执行时会话或授权已失效"
		case errors.Is(cause, exchange.ErrLimit), errors.Is(cause, exchange.ErrFormat), errors.Is(cause, exchange.ErrFields):
			job.Failure = cause.Error()
		case errors.Is(cause, context.Canceled), errors.Is(cause, context.DeadlineExceeded):
			job.Failure = "执行中断或超时，请核对已处理行数"
		default:
			job.Failure = "执行失败，请核对已处理行数并重新提交"
		}
	}
	return storage.Write(ctx, x.db, func(tx *sql.Tx) error {
		if err := x.lockSystem(ctx, tx); err != nil {
			return err
		}
		keep := job.ResultSize > 0
		if err := revisionUpdated(tx.ExecContext(ctx, `UPDATE kit_exchange_jobs SET job_state=?,ended_at=?,expires_at=?,changed_at=?,
   total_rows=?,done_rows=?,skip_rows=?,error_rows=?,failure=?,result_size=?,result_digest=?,revision=revision+1,
   sealed_spec=CASE WHEN ? THEN sealed_spec ELSE '' END WHERE id=? AND job_state='running'`,
			job.State, now, job.ExpiresAt, now, job.Rows, job.Done, job.Skipped, job.Errors, job.Failure, job.ResultSize, job.ResultDigest, keep, job.ID)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM kit_exchange_parts WHERE job_id=? AND (part_kind='in' OR ?=0)", job.ID, job.ResultSize); err != nil {
			return err
		}
		return identity.Audit(ctx, tx, job.Actor, "ExchangeFinished", job.ID, job.ID, now)
	})
}
