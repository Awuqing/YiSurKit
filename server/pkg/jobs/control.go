package jobs

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func (r *record) terminal(state string, now int64) {
	r.State = state
	r.EndedAt = now
	r.ExpiresAt = now + r.Spec.RetentionSeconds
	r.LeaseUntil, r.WaitUntil = 0, 0
	r.Token = ""
}

func (r *record) queue(ready int64) {
	r.State = Queued
	r.ReadyAt = ready
	r.WaitUntil = ready + r.Spec.WaitSeconds
	r.LeaseUntil, r.EndedAt, r.ExpiresAt = 0, 0, 0
	r.Token, r.Node = "", ""
}

func (r *record) control(action string, now int64) error {
	switch action {
	case "pause":
		switch r.State {
		case Queued:
			r.State = Paused
		case Running:
			r.State = Pausing
		default:
			return ErrConflict
		}
	case "cancel":
		switch r.State {
		case Queued, Paused:
			r.terminal(Cancelled, now)
		case Running, Pausing:
			r.State = Cancelling
		default:
			return ErrConflict
		}
	case "resume":
		if r.State != Paused {
			return ErrConflict
		}
		r.queue(max(now, r.ReadyAt))
	case "retry":
		if !slices.Contains([]string{Failed, TimedOut, Cancelled}, r.State) {
			return ErrConflict
		}
		r.Failures = 0
		r.ErrorCode, r.Detail = "", ""
		r.queue(now)
	default:
		return ErrInvalid
	}
	return nil
}

// Control 要么全部生效，要么全部回滚。对运行中的任务先请求中断，再等待方法退出。
func (e *Engine) Control(ctx context.Context, tx *sql.Tx, in p.JobControl) (p.JobItems, error) {
	if len(in.Targets) == 0 || len(in.Targets) > 100 {
		return p.JobItems{}, ErrInvalid
	}
	if _, err := e.guard(ctx, tx); err != nil {
		return p.JobItems{}, err
	}
	now := e.now().Unix()
	out := p.JobItems{Total: len(in.Targets)}
	for _, target := range in.Targets {
		r, err := e.find(ctx, tx, target.ID)
		if err != nil {
			return p.JobItems{}, err
		}
		if target.Revision != r.Revision {
			return p.JobItems{}, ErrConflict
		}
		if err = r.control(in.Action, now); err != nil {
			return p.JobItems{}, err
		}
		if err = r.save(ctx, tx); err != nil {
			return p.JobItems{}, err
		}
		out.Items = append(out.Items, r.view(now))
	}
	return out, nil
}

// Route 仅调整未执行的任务。原提交的幂等指纹、可执行时间、等待截止时间和计划并发限制均保持。
func (e *Engine) Route(ctx context.Context, tx *sql.Tx, id string, in p.JobRouting) (p.JobItem, error) {
	if !validKey(in.Queue) || in.Priority < 0 || in.Priority > 100 || in.Node != "" && !validID(in.Node) || !slices.Contains([]string{"keep", "front", "back"}, in.Position) {
		return p.JobItem{}, ErrInvalid
	}
	if _, err := e.guard(ctx, tx); err != nil {
		return p.JobItem{}, err
	}
	r, err := e.find(ctx, tx, id)
	if err != nil {
		return p.JobItem{}, err
	}
	if r.Revision != in.Revision || r.State != Queued && r.State != Paused {
		return p.JobItem{}, ErrConflict
	}
	r.Spec.Node, r.Spec.Queue, r.Spec.Priority = in.Node, in.Queue, in.Priority
	if err = r.save(ctx, tx); err != nil {
		return p.JobItem{}, err
	}
	sign := 0
	if in.Position == "front" {
		sign = -1
	} else if in.Position == "back" {
		sign = 1
	}
	_, err = tx.ExecContext(ctx, `UPDATE kit_job_queue SET desired_node=?,queue_name=?,priority=?,
        sort_no=CASE WHEN ?=0 THEN sort_no ELSE ?*(SELECT change_no FROM kit_job_settings WHERE singleton=1) END WHERE id=?`, in.Node, in.Queue, in.Priority, sign, sign, id)
	return r.view(e.now().Unix()), err
}

func (e *Engine) Overview(ctx context.Context) (o p.JobOverview, err error) {
	o.Maximum = e.maximum
	o.Methods = make([]p.JobMethod, 0, len(e.methods))
	for _, m := range e.methods {
		o.Methods = append(o.Methods, m.Definition)
	}
	slices.SortFunc(o.Methods, func(a, b p.JobMethod) int {
		if a.Key < b.Key {
			return -1
		}
		if a.Key > b.Key {
			return 1
		}
		return 0
	})
	if err = e.db.QueryRowContext(ctx, "SELECT capacity,revision,change_no FROM kit_job_settings WHERE singleton=1").Scan(&o.Concurrency.Limit, &o.Concurrency.Revision, &o.Change); err != nil {
		return
	}
	o.Concurrency.Limit = min(o.Concurrency.Limit, o.Maximum)
	var duration int64
	err = e.db.QueryRowContext(ctx, `SELECT
 COUNT(CASE WHEN state='queued' THEN 1 END),
 COUNT(CASE WHEN state IN ('running','pausing','cancelling') THEN 1 END),
 COUNT(CASE WHEN state='paused' THEN 1 END),
 COUNT(CASE WHEN state='succeeded' THEN 1 END),
 COUNT(CASE WHEN state='failed' THEN 1 END),
 COUNT(CASE WHEN state='timed_out' THEN 1 END),
 COALESCE(MIN(CASE WHEN state='queued' THEN created_at END),0),
 COALESCE(SUM(CASE WHEN state IN ('succeeded','failed','timed_out') THEN duration_ms ELSE 0 END),0)
 FROM kit_job_queue`).Scan(&o.Waiting, &o.Running, &o.Paused, &o.Succeeded, &o.Failed, &o.TimedOut, &o.OldestAt, &duration)
	if err != nil {
		return
	}
	if n := o.Succeeded + o.Failed + o.TimedOut; n > 0 {
		o.AverageMs = duration / int64(n)
		o.SuccessRate = o.Succeeded * 10000 / n
	}
	o.Nodes, err = storage.List(ctx, e.db, `SELECT n.node_id,n.last_seen,
 (SELECT COUNT(*) FROM kit_job_queue q WHERE q.node_id=n.node_id AND q.state IN ('running','pausing','cancelling'))
 FROM kit_job_nodes n WHERE n.last_seen>? ORDER BY n.node_id`, []any{e.now().Unix() - leaseSeconds}, func(row storage.Scanner) (n p.JobNode, err error) {
		err = row.Scan(&n.ID, &n.LastSeen, &n.Running)
		return
	})
	return
}

// Next 返回下一处需要唤醒队列的时间。活跃执行始终在下一秒检查控制请求。
func (e *Engine) Next(ctx context.Context, next int64) int64 {
	var due sql.NullInt64
	now := e.now().Unix()
	if err := e.db.QueryRowContext(ctx, `SELECT MIN(due_at) FROM (
 SELECT MIN(next_at) AS due_at FROM kit_job_schedules WHERE next_at>0
 UNION ALL SELECT MIN(ready_at) FROM kit_job_queue WHERE state='queued'
 UNION ALL SELECT MIN(lease_until) FROM kit_job_queue WHERE state IN ('running','pausing','cancelling')
 UNION ALL SELECT MIN(expires_at) FROM kit_job_queue WHERE expires_at>0
 ) AS deadlines`).Scan(&due); err != nil {
		return min(next, now+1)
	}
	if due.Valid {
		return min(next, max(now+1, due.Int64))
	}
	return next
}

func (r record) attempt(now int64, state string, done bool) p.JobAttempt {
	item := p.JobAttempt{Number: r.Attempt, Node: r.Node, StartedAt: r.StartedAt, Processed: r.Processed, Total: r.Total, State: state, ErrorCode: r.ErrorCode, Detail: r.Detail}
	if done {
		item.EndedAt = now / 1000
		item.DurationMs = max(0, now-r.StartedMs)
	}
	return item
}

func writeAttempt(ctx context.Context, tx *sql.Tx, id string, a p.JobAttempt) error {
	_, err := tx.ExecContext(ctx, "UPDATE kit_job_attempts SET payload=? WHERE job_id=? AND attempt=?", encode(a), id, a.Number)
	return err
}

func (e *Engine) owner(ctx context.Context, tx *sql.Tx, id, token string) (record, error) {
	if _, err := e.guard(ctx, tx); err != nil {
		return record{}, err
	}
	r, err := e.find(ctx, tx, id)
	if err != nil {
		return r, err
	}
	if r.Token == "" || r.Token != token || r.LeaseUntil <= e.now().Unix() {
		return r, ErrLease
	}
	return r, nil
}

func (r *record) retry(now int64) bool {
	if r.Failures >= r.Spec.Retries {
		return false
	}
	delay := r.Spec.RetrySeconds
	if r.Spec.Backoff == "exponential" {
		delay = min(86400, delay<<r.Failures)
	}
	r.Failures++
	r.queue(now + delay)
	return true
}

func (r *record) failure(err error) {
	r.ErrorCode, r.Detail = "method_failed", ""
	var reason *Failure
	if errors.As(err, &reason) && reason != nil && validKey(reason.Code) && validText(reason.Detail, 1024) {
		r.ErrorCode, r.Detail = reason.Code, reason.Detail
	}
}
