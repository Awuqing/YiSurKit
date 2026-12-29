package platform

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/jobs"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func init() {
	registerModule(moduleSpec{
		Key: "jobs", Title: "任务中心", Description: "安排任务、管理队列和查看执行进度",
		Permissions: []p.Permission{
			{Key: "jobs.read", Name: "查看调度、队列与执行记录", Global: true},
			{Key: "jobs.manage", Name: "管理任务调度和执行并发", Global: true},
			{Key: "jobs.execute", Name: "触发已注册任务", Global: true},
			{Key: "jobs.control", Name: "暂停、继续、取消和重试任务", Global: true},
		},
		Menus: []p.Menu{moduleMenu("jobs", "kit_ops", "任务中心", "Job center", "jobs.read", 35)},
		Routes: []route{
			endpoint("JobOverview", "GET", "/jobs/overview", "jobs.read", "查看注册方法、执行节点和队列指标", handleJobOverview),
			endpoint("JobSchedules", "GET", "/jobs/schedules", "jobs.read", "定时任务列表", handleJobSchedules),
			endpoint("PreviewJobSchedule", "POST", "/jobs/preview", "jobs.manage", "预览未来五次执行时间", previewJobSchedule),
			endpoint("RouteJob", "PUT", "/jobs/queue/{id}/routing", "jobs.control", "调整等待任务的队列、优先级、节点及顺序", routeJob),
			endpoint("SaveJobSchedule", "PUT", "/jobs/schedules/{key}", "jobs.manage", "创建或修改任务调度", handleSaveJobSchedule),
			endpoint("DeleteJobSchedule", "DELETE", "/jobs/schedules/{key}", "jobs.manage", "删除任务调度，保留已发出的执行记录", handleDeleteJobSchedule),
			endpoint("TriggerJobSchedule", "POST", "/jobs/schedules/{key}/trigger", "jobs.execute", "手动触发已启用的定时任务", handleTriggerJobSchedule),
			endpoint("JobQueue", "GET", "/jobs/queue", "jobs.read", "查看异步任务与执行状态", handleJobQueue),
			endpoint("SubmitJob", "POST", "/jobs/queue", "jobs.execute", "按幂等键提交异步任务", handleSubmitJob),
			endpoint("JobDetail", "GET", "/jobs/queue/{id}", "jobs.read", "查看任务进度、结果与每次执行记录", handleJobDetail),
			endpoint("ControlJobs", "POST", "/jobs/control", "jobs.control", "批量暂停、继续、取消或重试任务", handleControlJobs),
			endpoint("ConfigureJobs", "PUT", "/jobs/concurrency", "jobs.manage", "设置所有节点共享的并发上限", handleConfigureJobs),
		},
		Setup:  setupJobs,
		Worker: func(ctx context.Context, s *Server) { _ = s.Jobs().Tick(ctx) },
		Stop: func(s *Server) {
			if q := s.Jobs(); q != nil {
				q.Stop()
			}
		},
		Next: func(ctx context.Context, s *Server, next int64) int64 { return s.Jobs().Next(ctx, next) },
	})
}

// Jobs 返回当前实例的任务队列。未启用模块或嵌入宿主时返回 nil。
func (s *Server) Jobs() *jobs.Engine {
	q, _ := s.modules["jobs"].(*jobs.Engine)
	return q
}

func setupJobs(ctx context.Context, s *Server) error {
	methods := []jobs.Method{{
		Definition: p.JobMethod{Key: "system_summary", Name: "系统统计", Description: "统计账号数量，可同时汇总文件总数与字节数。", Parameters: []p.JobParameter{{Name: "files", Kind: "boolean", Description: "是否包含文件统计"}}},
		Run: func(ctx context.Context, x *jobs.Execution) (jobs.Result, error) {
			var in struct {
				Files bool `json:"files"`
			}
			if err := x.Decode(&in); err != nil {
				return jobs.Result{}, err
			}
			var count, files, size int64
			if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&count); err != nil {
				return jobs.Result{}, err
			}
			result := map[string]int64{"users": count}
			if in.Files {
				if err := x.Progress(ctx, 1, 2); err != nil {
					return jobs.Result{}, err
				}
				if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*),COALESCE(SUM(size),0) FROM kit_files").Scan(&files, &size); err != nil {
					return jobs.Result{}, err
				}
				result["files"], result["bytes"] = files, size
			}
			total := int64(1)
			if in.Files {
				total = 2
			}
			return jobs.Result{Summary: encoded(result)}, x.Progress(ctx, total, total)
		},
	}}
	for key, h := range s.cfg.Tasks {
		if h.Async == nil {
			continue
		}
		method := *h.Async
		if method.Definition.Key != "" && method.Definition.Key != key {
			return jobs.ErrInvalid
		}
		method.Definition.Key = key
		methods = append(methods, method)
	}
	q, err := jobs.Open(ctx, jobs.Options{DB: s.db, Clock: s.cfg.Clock, Methods: methods, Node: s.env("JOBS_NODE"), Maximum: s.cfg.Limits.Jobs, Wake: s.Wake, Observe: s.observeWork})
	if err != nil {
		return err
	}
	s.modules["jobs"] = q
	if s.streamEndpoint() {
		s.mountNative("JobEvents", s.jobEvents)
	}
	return nil
}

// 只推送变更序号，客户端使用受权限校验的常规接口重新读取数据。
// 定期重连重新验证会话，关闭页面时自动停止查询。
func (s *Server) jobEvents(w http.ResponseWriter, r *http.Request) {
	c := s.newRequest(w, r, nativeRoutes["JobEvents"].op)
	if err := c.authorize(); err != nil {
		writeProblem(w, c.id, err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		w.WriteHeader(http.StatusNotImplemented)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	finish := s.TrackConnection("sse", r.Header.Get("Last-Event-ID") != "")
	reason := "error"
	defer func() {
		if r.Context().Err() != nil {
			reason = "client"
		}
		finish(reason)
	}()
	ctl := http.NewResponseController(w)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var last int64 = -1
	for n := 0; n < 45; n++ {
		change, err := s.Jobs().Change(c.ctx())
		if err != nil {
			return
		}
		if change != last || n%10 == 0 {
			if n > 0 && (c.authenticate(s.db) != nil || !c.streamAllowed()) {
				reason = "complete"
				return
			}
			_ = ctl.SetWriteDeadline(time.Now().Add(5 * time.Second))
		}
		if change != last {
			if _, err = fmt.Fprintf(w, "data: %d\nid: %d\n\n", change, change); err != nil {
				return
			}
			last = change
			flusher.Flush()
		} else if n%10 == 0 {
			if _, err = fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
	reason = "complete"
}

func jobMutation[T any](c *request, target string, fn func(*sql.Tx) (T, error)) (T, error) {
	result, err := mutate(c, nil, target, func(tx *sql.Tx) (T, error) {
		if !c.allowed("jobs.read") {
			var zero T
			return zero, denied
		}
		return fn(tx)
	})
	switch {
	case errors.Is(err, jobs.ErrInvalid):
		err = fail(400, "invalid_job", jobs.ErrInvalid.Error())
	case errors.Is(err, jobs.ErrConflict):
		err = fail(409, "job_conflict", jobs.ErrConflict.Error())
	case err == nil:
		c.s.Wake()
	}
	return result, err
}

func previewJobSchedule(c *request, in p.JobRule) (p.JobTimes, error) {
	if !c.allowed("jobs.read") {
		return p.JobTimes{}, denied
	}
	result, err := c.s.Jobs().Preview(in)
	if err != nil {
		return result, fail(400, "invalid_job_rule", "请核对调度时间、时区和表达式，至少需要一个未来的触发点")
	}
	return result, nil
}
func routeJob(c *request, in p.JobRouting) (p.JobItem, error) {
	id := c.path("id")
	return jobMutation(c, id, func(tx *sql.Tx) (p.JobItem, error) { return c.s.Jobs().Route(c.ctx(), tx, id, in) })
}

func handleJobOverview(c *request, _ p.Empty) (p.JobOverview, error) {
	return c.s.Jobs().Overview(c.ctx())
}
func handleJobSchedules(c *request, in p.Page) (p.JobSchedules, error) {
	return c.s.Jobs().Schedules(c.ctx(), in)
}
func handleJobQueue(c *request, in p.JobQuery) (p.JobItems, error) {
	return c.s.Jobs().List(c.ctx(), in)
}
func handleJobDetail(c *request, _ p.Empty) (p.JobDetail, error) {
	return c.s.Jobs().Detail(c.ctx(), c.path("id"))
}
func handleSaveJobSchedule(c *request, in p.JobSchedule) (p.JobSchedule, error) {
	return jobMutation(c, c.path("key"), func(tx *sql.Tx) (p.JobSchedule, error) {
		return c.s.Jobs().SaveSchedule(c.ctx(), tx, c.path("key"), in)
	})
}
func handleDeleteJobSchedule(c *request, in p.Revision) (p.Empty, error) {
	return jobMutation(c, c.path("key"), func(tx *sql.Tx) (p.Empty, error) {
		return p.Empty{}, c.s.Jobs().DeleteSchedule(c.ctx(), tx, c.path("key"), in.Revision)
	})
}
func handleTriggerJobSchedule(c *request, in p.JobTrigger) (p.JobItem, error) {
	return jobMutation(c, c.path("key"), func(tx *sql.Tx) (p.JobItem, error) {
		return c.s.Jobs().Trigger(c.ctx(), tx, c.path("key"), in, c.session.User.ID)
	})
}
func handleSubmitJob(c *request, in p.JobSubmit) (p.JobItem, error) {
	return jobMutation(c, in.Spec.Method, func(tx *sql.Tx) (p.JobItem, error) { return c.s.Jobs().Submit(c.ctx(), tx, in, c.session.User.ID) })
}
func handleControlJobs(c *request, in p.JobControl) (p.JobItems, error) {
	target := "jobs"
	if len(in.Targets) > 0 {
		target = in.Targets[0].ID
	}
	return jobMutation(c, target, func(tx *sql.Tx) (p.JobItems, error) { return c.s.Jobs().Control(c.ctx(), tx, in) })
}
func handleConfigureJobs(c *request, in p.JobConcurrency) (p.JobConcurrency, error) {
	return jobMutation(c, "jobs", func(tx *sql.Tx) (p.JobConcurrency, error) { return c.s.Jobs().Configure(c.ctx(), tx, in) })
}
