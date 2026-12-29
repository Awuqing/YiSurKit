package jobs

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

var ctx = context.Background()

func testDB(t *testing.T, external bool) *sql.DB {
	t.Helper()
	opts := storage.Options{Driver: storage.SQLite, DSN: filepath.Join(t.TempDir(), "queue.db")}
	if external {
		driver, dsn := storage.Dialect(os.Getenv("YISURKIT_JOBS_TEST_DRIVER")), os.Getenv("YISURKIT_JOBS_TEST_DSN")
		if driver != "" || dsn != "" {
			if dsn == "" || driver != storage.MySQL && driver != storage.PostgreSQL {
				t.Fatal("任务测试需指定独立的 MySQL 或 PostgreSQL 空库")
			}
			opts = storage.Options{Driver: driver, DSN: dsn}
		}
	}
	db, err := storage.OpenApplication(ctx, opts)
	if err != nil {
		t.Fatal("无法连接测试库")
	}
	t.Cleanup(func() { db.Close() })
	if opts.Driver != storage.SQLite {
		q := "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=current_schema()"
		if opts.Driver == storage.MySQL {
			q = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()"
		}
		var count int
		if db.QueryRow(q).Scan(&count) != nil || count != 0 {
			t.Fatal("请指定独立空库")
		}
	}
	return db
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newEngine(t *testing.T, db *sql.DB, node string, clock *atomic.Int64, run func(context.Context, *Execution) (Result, error)) *Engine {
	t.Helper()
	e := must(Open(ctx, Options{DB: db, Node: node, Clock: func() time.Time { return time.Unix(clock.Load(), 0) }, Methods: []Method{{
		Definition: p.JobMethod{Key: "report", Name: "统计", Parameters: []p.JobParameter{{Name: "rows", Kind: "integer", Required: true}}}, Run: run,
	}}}))
	t.Cleanup(e.Stop)
	return e
}

func spec() p.JobSpec {
	return p.JobSpec{Method: "report", Arguments: `{"rows":5}`, RetentionSeconds: 60}
}

func TestJobDatabase(t *testing.T) {
	db := testDB(t, true)
	_, err := db.Exec("CREATE TABLE test_job_count (id INTEGER PRIMARY KEY)")
	check(t, err)
	var clock atomic.Int64
	clock.Store(1785000000)
	var calls atomic.Int32
	run := func(ctx context.Context, x *Execution) (Result, error) {
		calls.Add(1)
		var args struct {
			Rows int64 `json:"rows"`
		}
		if err := x.Decode(&args); err != nil {
			return Result{}, err
		}
		if err := x.Progress(ctx, args.Rows, args.Rows); err != nil {
			return Result{}, err
		}
		if err := x.Once(ctx, "apply", func(tx *sql.Tx) error {
			if x.Job().Source == "event" {
				_, e := tx.ExecContext(ctx, "INSERT INTO test_job_count VALUES(1)")
				return e
			}
			return nil
		}); err != nil {
			return Result{}, err
		}
		if x.Job().Source == "event" && x.Job().Attempt == 1 {
			return Result{}, errors.New("private-token")
		}
		return Result{Summary: "完成", FileID: "file_1"}, nil
	}
	a := newEngine(t, db, "node-a", &clock, run)
	b := newEngine(t, db, "node-b", &clock, run)
	in := p.JobSubmit{Spec: spec(), IdempotencyKey: "invoice-1"}
	if err := a.write(ctx, func(tx *sql.Tx) error {
		if _, err := a.EnqueueTx(ctx, tx, in, "invoice.created"); err != nil {
			return err
		}
		return ErrConflict
	}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if got := must(a.Overview(ctx)); got.Waiting != 0 {
		t.Fatal("事务已回滚但任务仍存在")
	}
	in.Spec.Retries = 1
	in.Spec.RetrySeconds = 5
	job := must(a.Enqueue(ctx, in, "invoice.created"))
	if must(b.Enqueue(ctx, in, "invoice.created")).ID != job.ID {
		t.Fatal("跨节点投递未去重")
	}
	in.Spec.Priority = 4
	if _, err = b.Enqueue(ctx, in, "invoice.created"); !errors.Is(err, ErrConflict) {
		t.Fatal("相同幂等键接受不同参数")
	}
	tickBoth := func() {
		var wg sync.WaitGroup
		for _, e := range []*Engine{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := e.Tick(ctx); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		a.Wait()
		b.Wait()
	}
	tickBoth()
	detail := must(a.Detail(ctx, job.ID))
	if detail.Job.State != Queued || detail.Job.ReadyAt != clock.Load()+5 || detail.Job.ErrorCode != "method_failed" || detail.Job.Detail != "" || calls.Load() != 1 || len(detail.Attempts) != 1 {
		t.Fatal(detail, calls.Load())
	}
	clock.Add(5)
	tickBoth()
	detail = must(b.Detail(ctx, job.ID))
	if detail.Job.State != Succeeded || len(detail.Attempts) != 2 || detail.Job.Processed != 5 || detail.Job.Total != 5 || detail.Job.Result != "完成" || calls.Load() != 2 {
		t.Fatal(detail)
	}
	var count int
	check(t, db.QueryRow("SELECT COUNT(*) FROM test_job_count").Scan(&count))
	if count != 1 {
		t.Fatal("事务副作用重复", count)
	}
	clock.Add(60)
	tickBoth()
	detail = must(b.Detail(ctx, job.ID))
	if detail.Job.Result != "" || detail.Job.FileID != "" {
		t.Fatal("过期结果仍可见")
	}
	schedule := p.JobSchedule{Key: "daily", Name: "测试调度", Kind: "interval", IntervalSeconds: 10, Enabled: true, Overlap: "queue", Missed: "all", Spec: spec()}
	check(t, a.write(ctx, func(tx *sql.Tx) error {
		schedule, err = a.SaveSchedule(ctx, tx, schedule.Key, schedule)
		return err
	}))
	clock.Add(30)
	tickBoth()
	for range 2 {
		check(t, a.Tick(ctx))
		a.Wait()
	}
	list := must(a.List(ctx, p.JobQuery{Schedule: schedule.Key, Limit: 20}))
	if list.Total != 3 || calls.Load() != 5 {
		t.Fatal("调度遗漏或重复", list.Total, calls.Load())
	}
	obs := must(b.Overview(ctx))
	if obs.Running != 0 || obs.Succeeded != 4 || obs.SuccessRate != 10000 || len(obs.Nodes) != 2 {
		t.Fatal(obs)
	}
	check(t, a.write(ctx, func(tx *sql.Tx) error {
		_, x := a.Configure(ctx, tx, p.JobConcurrency{Revision: 1, Limit: 1})
		return x
	}))
	if got := must(b.Overview(ctx)); got.Concurrency.Limit != 1 {
		t.Fatal("并发配置未生效")
	}
	if x := must(a.Schedules(ctx, p.Page{Limit: 10})); x.Total != 1 || x.Items[0].NextAt != clock.Load()+10 {
		t.Fatal(x)
	}
	check(t, b.write(ctx, func(tx *sql.Tx) error { return b.DeleteSchedule(ctx, tx, schedule.Key, schedule.Revision) }))
	if got := must(b.Schedules(ctx, p.Page{Limit: 10})); got.Total != 0 {
		t.Fatal(got)
	}
	// 模拟执行节点在领取提交后崩溃。新节点只能在原租约过期后接管。
	lost := must(a.Enqueue(ctx, p.JobSubmit{IdempotencyKey: "lost", Spec: spec()}, ""))
	var token record
	check(t, a.write(ctx, func(tx *sql.Tx) error {
		_, err := a.guard(ctx, tx)
		if err != nil {
			return err
		}
		items, err := a.claim(ctx, tx, 1, clock.Load())
		if err != nil {
			return err
		}
		token = items[0]
		return nil
	}))
	check(t, b.Tick(ctx))
	b.Wait()
	if calls.Load() != 5 {
		t.Fatal("有效租约被提前接管")
	}
	clock.Add(31)
	check(t, b.Tick(ctx))
	b.Wait()
	detail = must(b.Detail(ctx, lost.ID))
	if detail.Job.State != Succeeded || detail.Job.Node != "node-b" || len(detail.Attempts) != 2 || detail.Attempts[1].State != "interrupted" {
		t.Fatal(detail)
	}
	if err = a.finish(ctx, token, Result{Summary: "过期写入"}, nil); !errors.Is(err, ErrLease) {
		t.Fatal("过期节点覆盖新结果", err)
	}
}

func TestRules(t *testing.T) {
	now := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	next := must(rule(p.JobSchedule{Kind: "cron", Expression: "30 9 * * *", Timezone: "Asia/Shanghai"}))
	if got := next(now.Unix()); got != now.Unix()+5400 {
		t.Fatal("Cron 时区错误", got)
	}
	once := must(rule(p.JobSchedule{Kind: "once", At: now.Unix() + 5}))
	if once(now.Unix()) != now.Unix()+5 || once(now.Unix()+5) != 0 {
		t.Fatal("指定时间重复触发")
	}
	for _, s := range []p.JobSchedule{{Kind: "cron", Expression: "* * * * * *"}, {Kind: "cron", Expression: "* * * * *", Timezone: "no-such-zone"}, {Kind: "interval", IntervalSeconds: 1}, {Kind: "shell"}} {
		if _, e := rule(s); !errors.Is(e, ErrInvalid) {
			t.Fatal("无效调度规则", s)
		}
	}
}

func TestManualSkipOverlap(t *testing.T) {
	var clock atomic.Int64
	clock.Store(1785000000)
	e := newEngine(t, testDB(t, false), "local", &clock, func(context.Context, *Execution) (Result, error) { return Result{}, nil })
	check(t, e.write(ctx, func(tx *sql.Tx) error {
		s, err := e.SaveSchedule(ctx, tx, "daily", p.JobSchedule{Name: "日报", Kind: "interval", IntervalSeconds: 10, Enabled: true, Overlap: "skip", Spec: spec()})
		if err != nil {
			return err
		}
		input := p.JobTrigger{IdempotencyKey: "first", Revision: s.Revision}
		job, err := e.Trigger(ctx, tx, s.Key, input, "operator")
		if err != nil {
			return err
		}
		if got, err := e.Trigger(ctx, tx, s.Key, input, "operator"); err != nil || got.ID != job.ID {
			t.Fatal("重复提交未返回原任务")
		}
		input.IdempotencyKey = "overlap"
		if _, err := e.Trigger(ctx, tx, s.Key, input, "operator"); !errors.Is(err, ErrConflict) {
			t.Fatal("跳过策略未拒绝新的重叠任务")
		}
		return nil
	}))
}
func TestControls(t *testing.T) {
	db := testDB(t, false)
	var clock atomic.Int64
	clock.Store(1785000000)
	entered := make(chan struct{}, 1)
	e := newEngine(t, db, "local", &clock, func(ctx context.Context, x *Execution) (Result, error) {
		if x.Job().Attempt == 1 {
			entered <- struct{}{}
			<-ctx.Done()
			return Result{}, ctx.Err()
		}
		return Result{}, nil
	})
	control := func(action string, jobs ...p.JobItem) error {
		in := p.JobControl{Action: action}
		for _, j := range jobs {
			in.Targets = append(in.Targets, p.JobTarget{ID: j.ID, Revision: j.Revision})
		}
		return e.write(ctx, func(tx *sql.Tx) error { _, err := e.Control(ctx, tx, in); return err })
	}
	for _, args := range []string{"{}", `{"rows":1,"rows":2}`, `{"rows":"bad"}`, `{"rows":1,"command":"forbidden"}`} {
		invalid := spec()
		invalid.Arguments = args
		if _, err := e.Enqueue(ctx, p.JobSubmit{IdempotencyKey: "bad", Spec: invalid}, ""); !errors.Is(err, ErrInvalid) {
			t.Fatal("参数校验失败")
		}
	}
	j := must(e.Enqueue(ctx, p.JobSubmit{IdempotencyKey: "1", Spec: spec()}, ""))
	second := must(e.Enqueue(ctx, p.JobSubmit{IdempotencyKey: "2", Spec: spec()}, ""))
	if !errors.Is(control("pause", j, j), ErrConflict) || must(e.Detail(ctx, j.ID)).Job.State != Queued {
		t.Fatal("批量操作非原子")
	}
	check(t, control("pause", second))
	check(t, e.Tick(ctx))
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("未执行")
	}
	check(t, control("pause", must(e.Detail(ctx, j.ID)).Job))
	e.Wait()
	paused := must(e.Detail(ctx, j.ID)).Job
	if paused.State != Paused {
		t.Fatal(paused)
	}
	check(t, control("resume", paused))
	check(t, control("cancel", must(e.Detail(ctx, second.ID)).Job))
	check(t, e.Tick(ctx))
	e.Wait()
	if must(e.Detail(ctx, j.ID)).Job.State != Succeeded || must(e.Detail(ctx, second.ID)).Job.State != Cancelled {
		t.Fatal("控制操作失败")
	}
	check(t, control("retry", must(e.Detail(ctx, second.ID)).Job))
	clock.Add(86401)
	check(t, e.Tick(ctx))
	e.Wait()
	if must(e.Detail(ctx, second.ID)).Job.State != TimedOut {
		t.Fatal("等待超时未生效")
	}
}
