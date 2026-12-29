package jobs

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const activeStates = "('running','pausing','cancelling')"

func (e *Engine) maintain(ctx context.Context, tx *sql.Tx, now int64) error {
	if now-e.lastBeat >= 5 || e.lastBeat == 0 {
		if _, err := tx.ExecContext(ctx, "DELETE FROM kit_job_nodes WHERE node_id=? OR last_seen<=?", e.node, now-leaseSeconds); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO kit_job_nodes(node_id,last_seen) VALUES(?,?)", e.node, now); err != nil {
			return err
		}
	}
	items, err := storage.List(ctx, tx, "SELECT payload FROM kit_job_queue WHERE (state IN "+activeStates+" AND lease_until<=?) OR (state='queued' AND wait_until<=?) OR (expires_at>0 AND expires_at<=?) ORDER BY seq_no LIMIT 128", []any{now, now, now}, scanJSON[record])
	if err != nil {
		return err
	}
	for _, r := range items {
		switch {
		case r.ExpiresAt > 0:
			// 到期移除任务结果和产物引用，保留原始过期时间供 UI 提示、审计和幂等。
			r.Result, r.FileID = "", ""
			if _, err = tx.ExecContext(ctx, "UPDATE kit_job_queue SET expires_at=0,payload=? WHERE id=?", encode(r), r.ID); err != nil {
				return err
			}
			if err = change(ctx, tx); err != nil {
				return err
			}
			continue
		case r.State == Queued:
			r.ErrorCode, r.Detail = "wait_timeout", ""
			r.WaitTimeouts++
			r.LastWaitTimeout = now
			if r.Spec.WaitPolicy != "retry" || !r.retry(now) {
				r.terminal(TimedOut, now)
			}
		default:
			r.ErrorCode, r.Detail = "lease_expired", ""
			a := r.attempt(now*1000, "interrupted", true)
			if err = writeAttempt(ctx, tx, r.ID, a); err != nil {
				return err
			}
			r.DurationMs += a.DurationMs
			r.Token, r.LeaseUntil = "", 0
			switch r.State {
			case Cancelling:
				r.terminal(Cancelled, now)
			case Pausing:
				r.State = Paused
			default:
				r.queue(now)
			}
		}
		if err = r.save(ctx, tx); err != nil {
			return err
		}
	}
	return nil
}

// claim 在 settings 互斥区内一次最多领取 8 项，兼顾其他执行节点。已离线的指定节点可由在线节点接管。
func (e *Engine) claim(ctx context.Context, tx *sql.Tx, capacity int, now int64) ([]record, error) {
	var running int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_job_queue WHERE state IN "+activeStates).Scan(&running); err != nil {
		return nil, err
	}
	free := min(8, capacity-running)
	out := make([]record, 0, max(0, free))
	for range free {
		r, err := scanJSON[record](tx.QueryRowContext(ctx, `SELECT q.payload FROM kit_job_queue q
 WHERE q.state='queued' AND q.ready_at<=? AND q.wait_until>?
 AND (q.desired_node='' OR q.desired_node=? OR NOT EXISTS(SELECT 1 FROM kit_job_nodes n WHERE n.node_id=q.desired_node AND n.last_seen>?))
 AND (q.parallelism=0 OR (SELECT COUNT(*) FROM kit_job_queue busy WHERE busy.schedule_key=q.schedule_key AND busy.state IN ('running','pausing','cancelling'))<q.parallelism)
 ORDER BY q.priority DESC,COALESCE(NULLIF(q.sort_no,0),q.seq_no) LIMIT 1`, now, now, e.node, now-leaseSeconds))
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return nil, err
		}
		r.State, r.Node, r.Token = Running, e.node, uid()
		r.StartedMs = e.now().UnixMilli()
		r.StartedAt, r.LeaseUntil = now, now+leaseSeconds
		r.Attempt++
		r.ErrorCode, r.Detail = "", ""
		if err = r.save(ctx, tx); err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO kit_job_attempts(job_id,attempt,payload) VALUES(?,?,?)", r.ID, r.Attempt, encode(r.attempt(0, Running, false))); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// Tick 由宿主工作循环调用。只在调用线程中做有限批次的调度和领取，处理器异步执行。
func (e *Engine) Tick(ctx context.Context) error {
	e.tickMu.Lock()
	defer e.tickMu.Unlock()
	if e.stopping {
		return context.Canceled
	}
	now := e.now().Unix()
	var jobs []record
	err := e.write(ctx, func(tx *sql.Tx) error {
		c, err := e.guard(ctx, tx)
		if err != nil {
			return err
		}
		if err = e.maintain(ctx, tx, now); err != nil {
			return err
		}
		if err = e.scheduleDue(ctx, tx, now); err != nil {
			return err
		}
		jobs, err = e.claim(ctx, tx, c.Limit, now)
		return err
	})
	if err != nil {
		return err
	}
	if now-e.lastBeat >= 5 || e.lastBeat == 0 {
		e.lastBeat = now
	}
	for _, r := range jobs {
		run, cancel := context.WithTimeout(ctx, time.Duration(r.Spec.TimeoutSeconds)*time.Second)
		e.mu.Lock()
		e.active[r.Token] = cancel
		e.mu.Unlock()
		e.workers.Add(1)
		go e.run(run, cancel, r)
	}
	return nil
}

// Stop 取消运行中的方法，等待租约与中断日志落盘。方法必须遵守 context。
func (e *Engine) Stop() {
	e.tickMu.Lock()
	e.stopping = true
	e.tickMu.Unlock()
	e.mu.Lock()
	for _, cancel := range e.active {
		cancel()
	}
	e.mu.Unlock()
	e.workers.Wait()
}

// Wait 等待当前领取的这一批结束。调用时宿主应先停止新的 Tick。
func (e *Engine) Wait() { e.workers.Wait() }

func (e *Engine) heartbeat(ctx context.Context, r record, cancel context.CancelFunc) {
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			var state string
			var deadline int64
			if err := e.db.QueryRowContext(ctx, "SELECT state,lease_until FROM kit_job_queue WHERE id=?", r.ID).Scan(&state, &deadline); err != nil || state != Running || deadline <= e.now().Unix() {
				cancel()
				return
			}
			if deadline-e.now().Unix() > leaseSeconds/2 {
				continue
			}
			err := e.write(ctx, func(tx *sql.Tx) error {
				current, x := e.owner(ctx, tx, r.ID, r.Token)
				if x != nil {
					return x
				}
				if current.State != Running {
					return ErrLease
				}
				current.LeaseUntil = e.now().Unix() + leaseSeconds
				_, x = tx.ExecContext(ctx, "UPDATE kit_job_queue SET lease_until=?,payload=? WHERE id=?", current.LeaseUntil, encode(current), current.ID)
				return x
			})
			if err != nil {
				cancel()
				return
			}
		}
	}
}

func (e *Engine) execute(ctx context.Context, r record) (out Result, err error) {
	defer func() {
		if recover() != nil {
			out = Result{}
			err = &Failure{Code: "panic"}
		}
	}()
	m, ok := e.methods[r.Method]
	if !ok || e.validate(&r.Spec) != nil {
		return Result{}, &Failure{Code: "method_unavailable"}
	}
	return m.Run(ctx, &Execution{job: r.JobItem, token: r.Token, engine: e})
}

func (e *Engine) run(ctx context.Context, cancel context.CancelFunc, r record) {
	defer e.workers.Done()
	defer func() {
		e.mu.Lock()
		delete(e.active, r.Token)
		e.mu.Unlock()
		e.Wake()
	}()
	var finish func(bool)
	if e.observe != nil {
		ctx, finish = e.observe(ctx, r.Parent, "jobs."+r.Method)
	}
	done := make(chan struct{})
	go func() { defer close(done); e.heartbeat(ctx, r, cancel) }()
	result, err := e.execute(ctx, r)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	cancel()
	<-done
	end, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	// 存储暂时不可用时保留租约，过期后由其他节点接管，旧 token 无权再提交。
	stored := e.finish(end, r, result, err)
	if finish != nil {
		finish(err == nil && stored == nil)
	}
}

func (e *Engine) finish(ctx context.Context, claimed record, result Result, runErr error) error {
	return e.write(ctx, func(tx *sql.Tx) error {
		r, err := e.owner(ctx, tx, claimed.ID, claimed.Token)
		if err != nil {
			return err
		}
		if !validText(result.Summary, 4096) || result.FileID != "" && !validID(result.FileID) {
			runErr = &Failure{Code: "invalid_result"}
		}
		if parent := cluster.Headers(ctx).Get("Traceparent"); len(parent) == 55 {
			r.TraceID = parent[3:35]
			r.Parent = parent
		}
		ms := e.now().UnixMilli()
		now := ms / 1000
		state := Succeeded
		switch {
		case r.State == Cancelling:
			state = Cancelled
		case r.State == Pausing:
			state = Paused
		case errors.Is(runErr, context.DeadlineExceeded):
			state = TimedOut
			r.ErrorCode = "execution_timeout"
		case errors.Is(runErr, context.Canceled):
			state = "interrupted"
			r.ErrorCode = "interrupted"
		case runErr != nil:
			state = Failed
			r.failure(runErr)
		}
		a := r.attempt(ms, state, true)
		r.DurationMs += a.DurationMs
		if err = writeAttempt(ctx, tx, r.ID, a); err != nil {
			return err
		}
		r.Token, r.LeaseUntil = "", 0
		switch state {
		case Paused:
			r.State = Paused
		case "interrupted":
			r.queue(now)
		case TimedOut, Failed:
			if state == TimedOut && r.Spec.TimeoutPolicy == "fail" || !r.retry(now) {
				r.terminal(state, now)
			}
		case Succeeded:
			r.Result, r.FileID = result.Summary, result.FileID
			r.terminal(state, now)
		default:
			r.terminal(state, now)
		}
		return r.save(ctx, tx)
	})
}
