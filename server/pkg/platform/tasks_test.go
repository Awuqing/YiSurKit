package platform

import (
	"context"
	"errors"
	"strings"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestTaskHistory(t *testing.T) {
	f := start(t, func(cfg *Config) {
		cfg.Tasks = map[string]TaskHandler{"report": {IntervalSeconds: 60, Run: func(context.Context) (int, error) { return 0, errors.New("private") }}}
	})
	must(f.admin.ConfigureTask(ctx, "cleanup", p.TaskChange{Revision: 1, Enabled: false, IntervalSeconds: 60}))
	ok, err := f.app.RunDue(ctx)
	var taskErr *TaskError
	if !ok || !errors.As(err, &taskErr) || taskErr.Code != "task_failed" {
		t.Fatal(err)
	}
	failed := must(f.admin.Runs(ctx, p.Page{})).Items[0]
	if failed.ErrorCode != "task_failed" || failed.State != "failed" || strings.Contains(encoded(failed), "private") {
		t.Fatal("任务错误记录未脱敏")
	}
	task := must(f.admin.ConfigureTask(ctx, "cleanup", p.TaskChange{Revision: 2, Enabled: false, IntervalSeconds: 10}))
	_, err = f.admin.Schedule(ctx, "cleanup", p.Revision{Revision: task.Revision})
	wantCode(t, err, "task_busy")
	task = must(f.admin.ConfigureTask(ctx, "cleanup", p.TaskChange{Revision: task.Revision, Enabled: true, IntervalSeconds: 60}))
	must(f.admin.Schedule(ctx, "cleanup", p.Revision{Revision: task.Revision}))
	if !must(f.app.RunDue(ctx)) {
		t.Fatal("提前执行未生效")
	}
	if len(must(f.admin.Tasks(ctx, p.Page{})).Items) != 2 {
		t.Fatal("任务缺失")
	}
}
func TestInterruptedLeaseAndTaskPanic(t *testing.T) {
	f := start(t, func(cfg *Config) {
		cfg.Tasks = map[string]TaskHandler{"archive": {IntervalSeconds: 120, Run: func(context.Context) (int, error) { panic("private") }}}
	})
	if _, err := f.app.db.Exec("INSERT INTO kit_runs(id,task,state,started) VALUES('old','archive','running',1); UPDATE kit_tasks SET run_id='old',lease_until=2,next_at=-1 WHERE key='archive'"); err != nil {
		t.Fatal(err)
	}
	_, err := f.app.RunDue(ctx)
	var taskErr *TaskError
	if !errors.As(err, &taskErr) || taskErr.Code != "task_failed" {
		t.Fatal(err)
	}
	histories := must(f.admin.Runs(ctx, p.Page{}))
	if histories.Total != 2 || histories.Items[0].State != "failed" || histories.Items[1].State != "interrupted" {
		t.Fatal("任务租约未恢复")
	}
	if !must(f.app.RunDue(ctx)) {
		t.Fatal("故障阻塞其他任务")
	}
}
