package platform

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
	"github.com/Awuqing/YiSurKit/server/pkg/events"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/monitor"
	"github.com/Awuqing/YiSurKit/server/pkg/outbox"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerModule(moduleSpec{Key: "events", Title: "事件订阅", Description: "订阅业务事件，追踪投递与重试", Menus: []p.Menu{moduleMenu("events", "kit_security", "事件订阅", "Events", "owner", 50)},
		Routes: []route{
			endpoint("EventDirectory", "GET", "/events/directory", "owner", "可订阅的事件和接收端", eventDirectory),
			endpoint("SaveSubscription", "PUT", "/events/subscriptions", "owner", "订阅或停用已登记的回调", saveSubscription),
			endpoint("EventHistory", "GET", "/events/deliveries", "owner", "按事件或请求查看处理记录", eventHistory),
			endpoint("EventAttempts", "GET", "/events/deliveries/{id}/attempts", "owner", "逐次查看事件处理记录", eventAttempts),
			endpoint("SaveEventJob", "PUT", "/events/jobs", "owner", "绑定事件到已注册的任务", saveEventJob),
			endpoint("RetryDelivery", "POST", "/events/deliveries/{id}", "owner", "重新投递隔离的事件", retryEvent),
		}, Setup: setupEvents, Worker: consumeEvents, Stop: stopEvents})
}

const eventTopic = "kit.events"
const eventSchema = `CREATE TABLE kit_webhooks(
 event_name VARCHAR(128) NOT NULL,receiver VARCHAR(64) NOT NULL,enabled INTEGER NOT NULL,revision BIGINT NOT NULL,
 PRIMARY KEY(event_name,receiver)
);
CREATE TABLE kit_events(
 id VARCHAR(64) PRIMARY KEY,event_name VARCHAR(128) NOT NULL,event_version INTEGER NOT NULL,resource_id VARCHAR(191) NOT NULL,
 request_id VARCHAR(128) NOT NULL,created_at BIGINT NOT NULL
);
CREATE INDEX kit_events_time ON kit_events(created_at);
CREATE INDEX kit_events_request ON kit_events(request_id);
CREATE TABLE kit_event_deliveries(
 id VARCHAR(64) PRIMARY KEY,event_id VARCHAR(64) NOT NULL,consumer VARCHAR(96) NOT NULL,subscription_revision BIGINT NOT NULL,
 attempts INTEGER NOT NULL,status_code INTEGER NOT NULL,last_at BIGINT NOT NULL,outcome VARCHAR(16) NOT NULL,
 UNIQUE(event_id,consumer),FOREIGN KEY(event_id) REFERENCES kit_events(id) ON DELETE CASCADE
);
CREATE INDEX kit_deliveries_event ON kit_event_deliveries(event_id);`

type eventRuntime struct {
	queue       *outbox.Queue
	definitions map[string]events.Definition
	targets     map[string]events.Target
	owners      map[string]string
	listeners   map[string]map[string]events.Listener
	mu          sync.Mutex
	stopped     bool
	cancel      context.CancelFunc
	done        chan struct{}
}

func (s *Server) events() *eventRuntime { x, _ := s.modules["events"].(*eventRuntime); return x }

func setupEvents(ctx context.Context, s *Server) error {
	x := &eventRuntime{targets: map[string]events.Target{}, definitions: map[string]events.Definition{}, listeners: map[string]map[string]events.Listener{}, owners: map[string]string{}}
	for key, dst := range s.cfg.Webhooks {
		x.targets[key] = dst
	}
	for _, key := range strings.Fields(strings.ReplaceAll(s.env("WEBHOOKS"), ",", " ")) {
		prefix := "WEBHOOK_" + strings.ToUpper(key)
		if _, exists := x.targets[key]; exists {
			return errors.New("回调目标重复")
		}
		x.targets[key] = events.Target{URL: s.env(prefix + "_URL"), Secret: []byte(s.env(prefix + "_SECRET"))}
	}
	for name, t := range x.targets {
		if !validKey(name) || t.Validate() != nil {
			return events.ErrInvalid
		}
		t.Secret = slices.Clone(t.Secret)
		x.targets[name] = t
	}
	// 只发布明确选择的业务事件。登录、凭据、密钥和用户提交的正文不进入事件流。
	for _, op := range s.operations() {
		switch op.Name {
		case "SaveArticle", "PublishArticle", "RestoreArticle", "OpenTicket", "UpdateTicket", "CreateUser", "ChangeAccess", "ChangeRole", "GrantRole", "WithdrawGrant", "SaveUnit", "StartWorkflow", "DesignerSubmit", "DesignerChange", "SaveJobSchedule", "TriggerJobSchedule":
			x.definitions[op.Name] = events.Definition{Name: op.Name, Title: op.Summary, Version: 1}
		}
	}
	if s.cfg.active["workflow"] {
		for name, title := range map[string]string{"WorkflowApproved": "审批通过", "WorkflowRejected": "审批驳回", "WorkflowWithdrawn": "申请撤回"} {
			x.definitions[name] = events.Definition{Name: name, Title: title, Version: 1}
		}
	}
	for _, pl := range s.cfg.pluginOrder {
		for _, event := range pl.Events {
			if !opName.MatchString(event.Name) || event.Version < 1 || event.Version > 9999 || !textOK(event.Title, 96) || x.definitions[event.Name].Name != "" || slices.ContainsFunc(s.operations(), func(op Operation) bool { return op.Name == event.Name }) {
				return errors.New("事件定义无效或冲突")
			}
			x.definitions[event.Name] = event
			x.owners[event.Name] = pl.Key
		}
	}
	for _, pl := range s.cfg.pluginOrder {
		for _, v := range pl.Listeners {
			if x.definitions[v.Name].Name == "" || v.BeforeCommit == nil && v.Deliver == nil && v.ConsumeTx == nil || v.Deliver != nil && v.ConsumeTx != nil {
				return errors.New("订阅了未启用的事件或缺少处理函数")
			}
			if x.listeners[v.Name] == nil {
				x.listeners[v.Name] = map[string]events.Listener{}
			}
			if _, exists := x.listeners[v.Name][pl.Key]; exists {
				return errors.New("重复注册事件监听器")
			}
			x.listeners[v.Name][pl.Key] = v
		}
	}
	if err := migrateModule(ctx, s, "events", eventSchema, eventTrackingSchema); err != nil {
		return err
	}
	q, err := outbox.Open(ctx, s.db, eventTopic, outbox.Options{Lease: 30 * time.Second, RetryDelay: 10 * time.Second, MaxFailures: 5})
	if err != nil {
		return err
	}
	x.queue = q
	s.modules["events"] = x
	s.publisher = x.emit
	return nil
}

var eventResource = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,191}$`)

func (x *eventRuntime) emit(c *request, tx *sql.Tx, name, reference string) error {
	def, ok := x.definitions[name]
	if !ok {
		return nil
	}
	if !eventResource.MatchString(reference) {
		if x.owners[name] != "" {
			return bad("resource")
		}
		reference = ""
	}
	ev := events.Event{ID: identity.ID(), Name: name, Version: def.Version, ResourceID: reference, RequestID: c.id, CreatedAt: c.now()}
	if _, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_events VALUES(?,?,?,?,?,?)", ev.ID, name, ev.Version, ev.ResourceID, ev.RequestID, ev.CreatedAt); err != nil {
		return err
	}
	parent := cluster.Headers(c.ctx()).Get("Traceparent")
	if _, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_event_origins VALUES(?,?,?)", ev.ID, x.source(name), parent); err != nil {
		return err
	}
	send := func(consumer string, revision int64, sync bool, duration time.Duration) error {
		id := identity.ID()
		status, attempts, last := "", 0, int64(0)
		if sync {
			status, attempts, last = "sent", 1, c.now()
		}
		if _, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_event_deliveries VALUES(?,?,?,?,?,0,?,?)", id, ev.ID, consumer, revision, attempts, last, status); err != nil {
			return err
		}
		if sync {
			return insertEventAttempt(c.ctx(), tx, id, p.EventAttempt{Number: 1, Result: "sent", DurationMs: duration.Milliseconds(), CreatedAt: last})
		}
		return x.queue.Enqueue(c.ctx(), tx, id, []byte(encoded(ev)))
	}
	// 同步处理按插件依赖顺序执行，失败时业务写入和排队记录一起回滚。
	for _, p := range c.s.cfg.pluginOrder {
		l, ok := x.listeners[name][p.Key]
		if !ok {
			continue
		}
		if l.BeforeCommit != nil {
			start := time.Now()
			child, finish := monitor.Child(c.ctx(), "events.sync."+p.Key, "internal")
			err := invokeListener(func() error { return l.BeforeCommit(child, tx, ev) })
			finish(err == nil)
			if err != nil {
				return err
			}
			if err := send("sync/"+p.Key, 0, true, time.Since(start)); err != nil {
				return err
			}
		}
		if l.Deliver != nil || l.ConsumeTx != nil {
			if err := send("plugin/"+p.Key, 0, false, 0); err != nil {
				return err
			}
		}
	}
	if c.s.Jobs() != nil {
		list, err := storage.List(c.ctx(), tx, "SELECT event_name,binding_key,enabled,revision FROM kit_event_jobs WHERE event_name=? AND event_version=? AND enabled=1", []any{name, ev.Version}, scanHook)
		if err != nil {
			return err
		}
		for _, v := range list {
			if err = send("job/"+v.Target, v.Revision, false, 0); err != nil {
				return err
			}
		}
	}
	// 配置缺失不等于取消订阅。仍登记交付，待接收端恢复后按原事件重试或人工补偿。
	list, err := storage.List(c.ctx(), tx, "SELECT event_name,receiver,enabled,revision FROM kit_webhooks WHERE event_name=? AND enabled=1", []any{name}, scanHook)
	if err != nil {
		return err
	}
	for _, v := range list {
		if err = send("webhook/"+v.Target, v.Revision, false, 0); err != nil {
			return err
		}
	}
	return nil
}
func scanHook(r scanner) (v p.Hook, e error) {
	e = r.Scan(&v.Event, &v.Target, &v.Enabled, &v.Revision)
	return
}
func eventDirectory(c *request, _ p.Empty) (out p.EventDirectory, err error) {
	x := c.s.events()
	out.Fields = []p.EventField{
		{Name: "id", Type: "string", Description: "事件编号，接收端按此去重"},
		{Name: "name", Type: "string", Description: "事件类型"},
		{Name: "version", Type: "integer", Description: "结构版本"},
		{Name: "resourceId", Type: "string", Description: "可选业务资源引用，不含业务正文"},
		{Name: "requestId", Type: "string", Description: "原始请求编号"},
		{Name: "createdAt", Type: "integer", Description: "发生时间，Unix 秒"},
	}
	out.Jobs = []p.EventJob{}
	out.JobsEnabled = c.s.Jobs() != nil && c.allowed("jobs.read")
	if out.JobsEnabled {
		out.Jobs, err = storage.List(c.ctx(), c.s.db, "SELECT binding_key,event_name,event_version,enabled,revision,payload FROM kit_event_jobs ORDER BY event_name,binding_key", nil, scanEventJob)
		if err != nil {
			return out, err
		}
	}
	out.Items = []p.EventMetadata{}
	out.Targets = []string{}
	for name, def := range x.definitions {
		item := p.EventMetadata{Source: x.source(name), Name: name, Title: def.Title, Version: def.Version, Consumers: []string{}}
		for k, l := range x.listeners[name] {
			if l.BeforeCommit != nil {
				item.Consumers = append(item.Consumers, "sync/"+k)
			}
			if l.Deliver != nil || l.ConsumeTx != nil {
				item.Consumers = append(item.Consumers, "plugin/"+k)
			}
		}
		for _, j := range out.Jobs {
			if j.Enabled && j.Event == name && j.Version == def.Version {
				item.Consumers = append(item.Consumers, "job/"+j.Key)
			}
		}
		slices.Sort(item.Consumers)
		out.Items = append(out.Items, item)
	}
	slices.SortFunc(out.Items, func(a, b p.EventMetadata) int { return strings.Compare(a.Name, b.Name) })
	for k := range x.targets {
		out.Targets = append(out.Targets, k)
	}
	slices.Sort(out.Targets)
	out.Subscriptions, err = storage.List(c.ctx(), c.s.db, "SELECT event_name,receiver,enabled,revision FROM kit_webhooks ORDER BY event_name,receiver", nil, scanHook)
	for i := range out.Items {
		item := &out.Items[i]
		for _, h := range out.Subscriptions {
			if h.Enabled && h.Event == item.Name {
				item.Consumers = append(item.Consumers, "webhook/"+h.Target)
			}
		}
	}
	return
}
func saveSubscription(c *request, in p.Hook) (p.Hook, error) {
	if err := c.confirmedLogin(); err != nil {
		return p.Hook{}, err
	}
	x := c.s.events()
	if !validKey(in.Target) || !opName.MatchString(in.Event) || in.Revision < 0 || in.Enabled && (x.definitions[in.Event].Name == "" || x.targets[in.Target].URL == "") || !in.Enabled && in.Revision == 0 {
		return p.Hook{}, bad("subscription")
	}
	return mutate(c, nil, in.Target, func(tx *sql.Tx) (p.Hook, error) {
		var r sql.Result
		var err error
		if in.Revision == 0 {
			r, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_webhooks VALUES(?,?,1,1)", in.Event, in.Target)
		} else {
			r, err = tx.ExecContext(c.ctx(), "UPDATE kit_webhooks SET enabled=?,revision=revision+1 WHERE event_name=? AND receiver=? AND revision=?", in.Enabled, in.Event, in.Target, in.Revision)
		}
		in.Revision++
		return in, revisionUpdated(r, err)
	})
}
