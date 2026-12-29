package platform

import (
	"bufio"
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/jobs"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
)

func TestJobPlatform(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_JOBS_TEST")
	t.Setenv("YISURKIT_JOBS_NODE", "job-worker")
	f := start(t, func(cfg *Config) {
		if opts.Driver != "" {
			cfg.Database, cfg.DatabaseOptions = "", opts
		}
		cfg.Modules = []string{"jobs"}
		cfg.Limits.Jobs = 2
		cfg.Tasks = map[string]TaskHandler{"sample": {Async: &jobs.Method{
			Definition: p.JobMethod{Name: "示例业务方法"},
			Run: func(ctx context.Context, x *jobs.Execution) (jobs.Result, error) {
				return jobs.Result{Summary: "完成"}, x.Progress(ctx, 4, 4)
			},
		}}}
	})
	if !slices.ContainsFunc(f.session.Menus, func(m p.Menu) bool { return m.Key == "jobs" }) {
		t.Fatal("缺少任务中心入口")
	}
	admin := f.admin
	status := must(admin.JobOverview(ctx))
	if status.Maximum != 2 || len(status.Methods) != 2 || must(admin.Tasks(ctx, p.Page{})).Total != 1 {
		t.Fatal("任务注册错误", status)
	}
	_, err := admin.ConfigureJobs(ctx, p.JobConcurrency{Revision: status.Concurrency.Revision, Limit: 3})
	wantCode(t, err, "invalid_job")
	must(admin.ConfigureJobs(ctx, p.JobConcurrency{Revision: status.Concurrency.Revision, Limit: 1}))
	user, _ := f.login("19900000007")
	_, err = user.JobOverview(ctx)
	wantCode(t, err, "forbidden")
	invalid := p.JobSubmit{Spec: p.JobSpec{Method: "not_registered"}, IdempotencyKey: sdk.NewKey()}
	_, err = admin.SubmitJob(ctx, invalid)
	wantCode(t, err, "invalid_job")
	schedule := must(admin.SaveJobSchedule(ctx, "summary", p.JobSchedule{Name: "每日统计", Kind: "cron", Timezone: "Asia/Shanghai", Expression: "15 8 * * *", Spec: p.JobSpec{Method: "system_summary", Arguments: `{"files":true}`}, Enabled: true}))
	if schedule.NextAt <= f.clock.Load() || must(admin.JobSchedules(ctx, p.Page{})).Total != 1 {
		t.Fatal("计划时间", schedule)
	}
	manual := p.JobTrigger{IdempotencyKey: sdk.NewKey(), Revision: schedule.Revision}
	j := must(admin.TriggerJobSchedule(ctx, "summary", manual))
	if must(admin.TriggerJobSchedule(ctx, "summary", manual)).ID != j.ID {
		t.Fatal("重复触发")
	}
	must(admin.DeleteJobSchedule(ctx, "summary", p.Revision{Revision: schedule.Revision}))
	if must(admin.JobQueue(ctx, p.JobQuery{Schedule: "summary"})).Total != 1 {
		t.Fatal("删除计划不应删除已入队任务")
	}
	input := p.JobSubmit{Spec: p.JobSpec{Method: "sample", Queue: "exports", Priority: 90}, IdempotencyKey: sdk.NewKey()}
	task := must(admin.SubmitJob(ctx, input))
	control := func(action string, tgt p.JobItem) p.JobItem {
		return must(admin.ControlJobs(ctx, p.JobControl{Action: action, Targets: []p.JobTarget{{ID: tgt.ID, Revision: tgt.Revision}}})).Items[0]
	}
	paused := control("pause", task)
	if paused.State != "paused" || control("resume", paused).State != "queued" {
		t.Fatal("暂停或继续失败")
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	f.clock.Add(61)
	client := moduleLogin(t, f.url, owner)
	req := must(http.NewRequestWithContext(reqCtx, "GET", f.url+"/v1/jobs/events", nil))
	resp := must(client.client.Do(req))
	defer resp.Body.Close()
	stream := bufio.NewScanner(resp.Body)
	if resp.StatusCode != 200 || !stream.Scan() || !strings.HasPrefix(stream.Text(), "data: ") {
		t.Fatal("进度推送无法连接", resp.StatusCode)
	}
	first := stream.Text()
	worker, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- f.app.RunWorker(worker) }()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	var updated bool
	for stream.Scan() {
		if strings.HasPrefix(stream.Text(), "data: ") && stream.Text() != first {
			updated = true
			break
		}
	}
	if !updated {
		t.Fatal("没有收到任务状态推送", stream.Err())
	}
	for _, id := range []string{j.ID, task.ID} {
		for {
			current := must(admin.JobDetail(ctx, id))
			if current.Job.State == "succeeded" && len(current.Attempts) == 1 && current.Job.Processed == current.Job.Total && current.Job.Result != "" && current.Job.Node == "job-worker" {
				break
			}
			if reqCtx.Err() != nil {
				t.Fatal("未正常执行", current)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if must(admin.JobOverview(ctx)).Succeeded != 2 {
		t.Fatal("统计有误")
	}
}

func TestJobStreamPolicyChange(t *testing.T) {
	f := start(t, func(cfg *Config) { cfg.Modules = []string{"jobs", "gateway"} })
	f.clock.Add(61)
	user := moduleLogin(t, f.url, owner)
	deadline, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req := must(http.NewRequestWithContext(deadline, "GET", f.url+"/v1/jobs/events", nil))
	resp := must(user.client.Do(req))
	defer resp.Body.Close()
	stream := bufio.NewScanner(resp.Body)
	if resp.StatusCode != 200 || !stream.Scan() || !strings.HasPrefix(stream.Text(), "data: ") {
		t.Fatal("任务订阅没有建立")
	}
	must(f.admin.SetEndpoint(ctx, "JobEvents", p.EndpointRule{Name: "JobEvents", Disabled: true}))
	must(f.admin.SubmitJob(ctx, p.JobSubmit{Spec: p.JobSpec{Method: "system_summary", Arguments: `{"files":true}`}, IdempotencyKey: sdk.NewKey()}))
	for stream.Scan() {
		if strings.HasPrefix(stream.Text(), "data: ") {
			t.Fatal("暂停订阅后仍传递任务变更")
		}
	}
	if err := stream.Err(); err != nil {
		t.Fatal("订阅没有正常中止", err)
	}
}
