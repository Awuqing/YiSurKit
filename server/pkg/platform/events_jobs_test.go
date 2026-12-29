package platform

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/events"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

// 从业务接口提交到同库事务消费、排队、领取和执行。测试只在独立空库中创建自己的探针表。
func TestOperationsEventJobs(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_OPERATIONS_TEST")
	fail := true
	f := start(t, func(c *Config) {
		if opts.Driver != "" {
			c.Database, c.DatabaseOptions, c.RequireEmptyDatabase = "", opts, true
		}
		c.Modules = []string{"jobs", "tickets", "events", "observability", "invoice"}
		c.Limits.Jobs = 1
		c.Plugins = []Plugin{{Key: "invoice", Title: "事务消费验证", Version: "1", Requires: []string{"tickets", "events"},
			Listeners: []events.Listener{{Name: "OpenTicket", ConsumeTx: func(ctx context.Context, tx *sql.Tx, e events.Event) error {
				if _, err := tx.ExecContext(ctx, "INSERT INTO ops_consumed VALUES(?)", e.ID); err != nil {
					return err
				}
				if fail {
					return errors.New("不得写入日志的正文")
				}
				return nil
			}}}}}
	})
	must(f.app.db.Exec("CREATE TABLE ops_consumed(event_id VARCHAR(64) PRIMARY KEY)"))
	f.clock.Add(61)
	admin := moduleLogin(t, f.url, owner)
	var preview p.JobTimes
	admin.call(t, "POST", "/v1/jobs/preview", encoded(p.JobRule{Kind: "interval", IntervalSeconds: 60}), 200, &preview)
	if len(preview.Times) != 5 || preview.Times[4] != f.clock.Load()+300 {
		t.Fatal("预览没有使用服务时钟")
	}
	admin.call(t, "POST", "/v1/jobs/preview", encoded(p.JobRule{Kind: "once", At: f.clock.Load()}), 400, nil)
	admin.call(t, "POST", "/v1/jobs/preview", encoded(p.JobRule{Kind: "cron", Expression: "0 9 * * 1-5", Timezone: "Asia/Shanghai"}), 200, &preview)
	for _, stamp := range preview.Times {
		if time.Unix(stamp, 0).UTC().Hour() != 1 {
			t.Fatal("没有正确转换时区")
		}
	}
	spec := p.JobSpec{Method: "system_summary", Queue: "stats", Priority: 40}
	binding := p.EventJob{Key: "summary", Event: "OpenTicket", Version: 1, Enabled: true, Spec: spec}
	bad := binding
	bad.Version = 2
	admin.call(t, "PUT", "/v1/events/jobs", encoded(bad), 400, nil)
	admin.call(t, "PUT", "/v1/events/jobs", encoded(binding), 200, &binding)
	directory := must(f.admin.EventDirectory(ctx))
	if len(directory.Jobs) != 1 || len(directory.Fields) != 6 || !directory.JobsEnabled {
		t.Fatal("订阅或事件结构缺失")
	}
	key := "manual-1"
	manual := must(f.admin.SubmitJob(ctx, p.JobSubmit{Spec: spec, IdempotencyKey: key}))
	ticket := must(f.admin.OpenTicket(ctx, p.OpenTicket{Category: "分类", Subject: "测试", Body: "内容"}))
	history := must(f.admin.EventHistory(ctx, p.EventSearch{Source: "tickets", Resource: ticket.ID}))
	if history.Total != 2 || history.Items[0].TraceID == "" {
		t.Fatal("事件未关联来源与追踪号", history)
	}
	ev := history.Items[0]
	q := f.app.events().queue
	deliveries := must(q.Claim(ctx, 10))
	if len(deliveries) != 2 {
		t.Fatal("缺少投递记录")
	}
	for _, d := range deliveries {
		var results p.EventAttempts
		item := history.Items[0]
		if item.ID != d.Key {
			item = history.Items[1]
		}
		if item.Consumer == "plugin/invoice" {
			if f.app.deliverEvent(ctx, d.Message) == nil {
				t.Fatal("事务消费没有报错")
			}
			var n int
			checkEventErr(t, f.app.db.QueryRow("SELECT COUNT(*) FROM ops_consumed").Scan(&n))
			if n != 0 {
				t.Fatal("失败的异步事务未回滚")
			}
			fail = false
		}
		checkEventErr(t, f.app.deliverEvent(ctx, d.Message))
		checkEventErr(t, f.app.deliverEvent(ctx, d.Message))
		checkEventErr(t, q.Ack(ctx, d))
		admin.call(t, "GET", "/v1/events/deliveries/"+d.Key+"/attempts", "", 200, &results)
		if results.Total == 0 || results.Items[0].Result != "sent" || strings.Contains(encoded(results), "正文") {
			t.Fatal("消费状态异常")
		}
		if item.Consumer == "plugin/invoice" && (results.Total != 2 || results.Items[1].Result != "failed") {
			t.Fatal("事务重试记录错误")
		}
		if item.Consumer == "job/summary" && (results.Total != 1 || results.Items[0].JobID == "") {
			t.Fatal("没有关联任务")
		}
	}
	items := must(f.admin.JobQueue(ctx, p.JobQuery{Source: "event"}))
	if items.Total != 1 {
		t.Fatal("重复入队", items.Total)
	}
	eventJob := items.Items[0]
	if eventJob.EventResource != ticket.ID || eventJob.EventVersion != 1 || eventJob.EventID != ev.EventID || eventJob.TraceID != ev.TraceID {
		t.Fatal("事件元数据不完整", eventJob)
	}
	route := p.JobRouting{Node: "offline", Queue: "daily", Priority: 40, Position: "front", Revision: eventJob.Revision}
	path := "/v1/jobs/queue/" + eventJob.ID + "/routing"
	var routed p.JobItem
	admin.call(t, "PUT", path, encoded(route), 200, &routed)
	admin.call(t, "PUT", path, encoded(route), 409, nil)
	if routed.Spec.Queue != "daily" || must(f.admin.JobQueue(ctx, p.JobQuery{})).Items[0].ID != routed.ID {
		t.Fatal("同优先级置顶失败")
	}
	checkEventErr(t, f.app.Jobs().Tick(ctx))
	f.app.Jobs().Wait()
	job := must(f.admin.JobDetail(ctx, eventJob.ID))
	if job.Job.State != "succeeded" || job.Job.Node == "offline" || job.Job.TraceID != ev.TraceID || must(f.admin.JobDetail(ctx, manual.ID)).Job.State != "queued" {
		t.Fatal("节点接管或执行顺序异常", job)
	}
	got := map[string]p.TraceEntry{}
	for _, v := range f.app.observer().traces.Recent(ev.TraceID) {
		got[v.Operation] = v
	}
	if got["OpenTicket"].SpanID == "" || got["jobs.system_summary"].Kind != "consumer" || got["jobs.system_summary"].ParentID == "" {
		t.Fatal("请求到后台消费的链路中断", got)
	}
	relation := false
	for _, v := range f.app.observer().traces.Recent(ev.TraceID) {
		if v.Operation == "events.OpenTicket" && v.ParentID == got["OpenTicket"].SpanID && v.SpanID == got["jobs.system_summary"].ParentID {
			relation = true
		}
	}
	if !relation {
		t.Fatal("任务缺少事件父跨度")
	}
	// 入队前已停用的规则不允许追溯执行。
	must(f.admin.OpenTicket(ctx, p.OpenTicket{Category: "分类", Subject: "停用前", Body: "内容"}))
	binding.Enabled = false
	admin.call(t, "PUT", "/v1/events/jobs", encoded(binding), 200, &binding)
	for _, d := range must(q.Claim(ctx, 10)) {
		checkEventErr(t, f.app.deliverEvent(ctx, d.Message))
		checkEventErr(t, q.Ack(ctx, d))
	}
	if must(f.admin.JobQueue(ctx, p.JobQuery{Source: "event"})).Total != 1 || must(f.admin.EventHistory(ctx, p.EventSearch{Consumer: "job/summary", State: "skipped"})).Total != 1 {
		t.Fatal("旧版订阅仍然生效")
	}
}
