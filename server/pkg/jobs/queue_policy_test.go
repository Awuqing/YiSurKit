package jobs

import (
	"context"
	"database/sql"
	"strings"
	"sync/atomic"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestJobUpgradeAndTimeouts(t *testing.T) {
	db := testDB(t, false)
	// 使用已发布的第一版表和记录，验证来源与完成时间回填。
	check(t, storage.Migrate(ctx, db, "kit.jobs", storage.Migration{Version: 1, SQL: strings.ReplaceAll(schema, "{{opt}}", "")}))
	old := record{JobItem: p.JobItem{ID: "v1", Source: "manual", State: Failed, EndedAt: 12}}
	_, err := db.Exec("INSERT INTO kit_job_queue VALUES('v1','v1',0,'report','default','',0,0,'','failed','',0,0,0,1,0,0,?)", encode(old))
	check(t, err)
	var clock atomic.Int64
	clock.Store(1800000000)
	e := newEngine(t, db, "first", &clock, func(ctx context.Context, x *Execution) (Result, error) {
		return Result{}, context.DeadlineExceeded
	})
	if got := must(e.List(ctx, p.JobQuery{Source: "manual", Limit: 10})); got.Total != 1 || got.Items[0].ID != "v1" {
		t.Fatal("升级丢失原始任务", got)
	}
	var ended int64
	check(t, db.QueryRow("SELECT ended_at FROM kit_job_queue WHERE id='v1'").Scan(&ended))
	if ended != 12 {
		t.Fatal("升级未回填时间", ended)
	}
	s := spec()
	s.Retries, s.WaitPolicy, s.TimeoutPolicy, s.WaitSeconds, s.RetrySeconds = 3, "retry", "fail", 2, 5
	j := must(e.Enqueue(ctx, p.JobSubmit{Spec: s, IdempotencyKey: "wait"}, ""))
	clock.Add(3)
	check(t, e.Tick(ctx))
	e.Wait()
	deferred := must(e.Detail(ctx, j.ID))
	if deferred.Job.State != Queued || deferred.Job.WaitTimeouts != 1 || deferred.Job.ReadyAt != clock.Load()+5 || deferred.Job.Attempt != 0 {
		t.Fatal("等待超时重试没有按需退避", deferred)
	}
	clock.Add(5)
	check(t, e.Tick(ctx))
	e.Wait()
	completed := must(e.Detail(ctx, j.ID))
	if completed.Job.State != TimedOut || len(completed.Attempts) != 1 || completed.Job.ErrorCode != "execution_timeout" {
		t.Fatal("执行超时后应终止", completed)
	}
	s.WaitPolicy, s.TimeoutPolicy = "fail", "retry"
	j = must(e.Enqueue(ctx, p.JobSubmit{Spec: s, IdempotencyKey: "run"}, ""))
	check(t, e.Tick(ctx))
	e.Wait()
	if v := must(e.Detail(ctx, j.ID)); v.Job.State != Queued || v.Job.ReadyAt != clock.Load()+5 || v.Job.Attempt != 1 {
		t.Fatal("运行中超时没有重试", v)
	}
	clock.Add(8)
	check(t, e.Tick(ctx))
	e.Wait()
	if v := must(e.Detail(ctx, j.ID)); v.Job.State != TimedOut || v.Job.ErrorCode != "wait_timeout" {
		t.Fatal("等待超时后应终止", v)
	}
}

func TestJobRoutingOrder(t *testing.T) {
	db := testDB(t, false)
	var clock atomic.Int64
	clock.Store(1800000000)
	e := newEngine(t, db, "first", &clock, func(context.Context, *Execution) (Result, error) { return Result{}, nil })
	a := p.JobSubmit{Spec: spec(), IdempotencyKey: "a"}
	j := must(e.Enqueue(ctx, a, ""))
	second := must(e.Enqueue(ctx, p.JobSubmit{Spec: spec(), IdempotencyKey: "b"}, ""))
	check(t, e.write(ctx, func(tx *sql.Tx) error {
		_, err := e.Route(ctx, tx, j.ID, p.JobRouting{Queue: "other", Position: "back", Revision: j.Revision})
		return err
	}))
	if got := must(e.List(ctx, p.JobQuery{Limit: 10})); got.Total != 2 || got.Items[0].ID != second.ID {
		t.Fatal("移至队尾未生效", got)
	}
	if duplicate := must(e.Enqueue(ctx, a, "")); duplicate.ID != j.ID || duplicate.Spec.Queue != "other" {
		t.Fatal("调序破坏请求幂等", duplicate)
	}
}
