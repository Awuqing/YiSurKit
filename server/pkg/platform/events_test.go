package platform

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/events"
	"github.com/Awuqing/YiSurKit/server/pkg/outbox"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestEventLifecycle(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_EVENTS_TEST")
	key := bytes.Repeat([]byte("k"), 32)
	seen := make(chan events.Event, 4)
	sink := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || strings.Contains(string(body), "私密") {
			t.Error("事件包含原文")
		}
		ev, err := events.Verify(r.Header, body, key, time.Now())
		if err != nil {
			t.Error(err)
		}
		seen <- ev
		w.WriteHeader(202)
	}))
	defer sink.Close()
	var blocked, fail atomic.Bool
	var calls atomic.Int32
	f := start(t, func(cfg *Config) {
		if opts.Driver != "" {
			cfg.Database = ""
			cfg.DatabaseOptions = opts
			cfg.RequireEmptyDatabase = true
		}
		cfg.Webhooks = map[string]events.Target{"billing": {URL: sink.URL, Secret: key, Transport: sink.Client().Transport}}
		cfg.Plugins = []Plugin{{Key: "delivery", Title: "业务事件测试", Version: "1", Requires: []string{"tickets", "events"},
			Events: []events.Definition{{Name: "ShipmentCreated", Title: "创建交付", Version: 2}},
			Listeners: []events.Listener{{Name: "OpenTicket", BeforeCommit: func(ctx context.Context, tx *sql.Tx, event events.Event) error {
				var id string
				if e := tx.QueryRowContext(ctx, "SELECT id FROM kit_tickets WHERE id=?", event.ResourceID).Scan(&id); e != nil {
					return e
				}
				if blocked.Load() {
					return Invalid("unavailable")
				}
				return nil
			}, Deliver: func(ctx context.Context, event events.Event) error {
				calls.Add(1)
				if fail.Load() {
					return errors.New("请重试")
				}
				return nil
			}}},
		}}
	})
	a := f.admin
	directory := must(a.EventDirectory(ctx))
	if len(directory.Targets) != 1 || strings.Contains(encoded(directory), sink.URL) {
		t.Fatal("接收地址元数据不正确")
	}
	hook := must(a.SaveSubscription(ctx, p.Hook{Target: "billing", Event: "OpenTicket", Enabled: true}))
	in := p.OpenTicket{Subject: "私密标题", Category: "分类", Body: "私密正文"}
	blocked.Store(true)
	if _, err := a.OpenTicket(ctx, in); err == nil {
		t.Fatal("未拦截失败事务")
	}
	if must(a.Tickets(ctx, p.TicketQuery{})).Total != 0 || must(a.EventHistory(ctx, p.EventSearch{})).Total != 0 {
		t.Fatal("业务写入和事件未同时回滚")
	}
	blocked.Store(false)
	ticket := must(a.OpenTicket(ctx, in))
	q := f.app.events().queue
	first := must(q.Claim(ctx, 10))
	if len(first) != 2 {
		t.Fatal("投递数量", len(first))
	}
	fail.Store(true)
	var failed outbox.Delivery
	for _, d := range first {
		if err := f.app.deliverEvent(ctx, d.Message); err != nil {
			failed = d
			checkEventErr(t, q.Fail(ctx, d))
			continue
		}
		checkEventErr(t, f.app.deliverEvent(ctx, d.Message))
		checkEventErr(t, q.Ack(ctx, d))
	}
	if failed.Key == "" || calls.Load() != 1 || len(seen) != 1 || (<-seen).ResourceID != ticket.ID {
		t.Fatal("订阅或重复投递控制错误")
	}
	// 通过调整本地队列的下次可领取时间，验证重试与人工补偿。
	for attempt := 1; attempt < 5; attempt++ {
		must(f.app.db.ExecContext(ctx, "UPDATE kit_outbox SET ready_at=0 WHERE topic=? AND event_key=?", eventTopic, failed.Key))
		d := must(q.Claim(ctx, 1))[0]
		if f.app.deliverEvent(ctx, d.Message) == nil {
			t.Fatal("提前成功")
		}
		checkEventErr(t, q.Fail(ctx, d))
	}
	history := must(a.EventHistory(ctx, p.EventSearch{State: "dead"}))
	if history.Total != 1 || history.Items[0].Attempts != 5 {
		t.Fatalf("未隔离失败事件 %+v", history)
	}
	must(a.RetryDelivery(ctx, failed.Key))
	_, err := a.RetryDelivery(ctx, failed.Key)
	wantCode(t, err, "revision_conflict")
	fail.Store(false)
	d := must(q.Claim(ctx, 1))[0]
	checkEventErr(t, f.app.deliverEvent(ctx, d.Message))
	checkEventErr(t, q.Ack(ctx, d))
	if must(a.EventHistory(ctx, p.EventSearch{State: "sent"})).Total != 3 || calls.Load() != 6 {
		t.Fatal("投递成功记录有误")
	}
	var trail int
	checkEventErr(t, f.app.db.QueryRow("SELECT COUNT(*) FROM kit_event_attempts WHERE delivery_id=?", failed.Key).Scan(&trail))
	if trail != 7 {
		t.Fatal("失败、重试和补偿投递未完整保留", trail)
	}
	must(a.OpenTicket(ctx, in))
	hook.Enabled = false
	must(a.SaveSubscription(ctx, hook))
	for _, delivery := range must(q.Claim(ctx, 10)) {
		checkEventErr(t, f.app.deliverEvent(ctx, delivery.Message))
		checkEventErr(t, q.Ack(ctx, delivery))
	}
	if len(seen) != 0 || must(a.EventHistory(ctx, p.EventSearch{State: "skipped"})).Total != 1 {
		t.Fatal("关闭的订阅仍然收到消息")
	}
	c := &request{r: httptest.NewRequest("POST", "/v1/plugins/delivery/books", nil), s: f.app, id: "test-delivery", op: Operation{Path: "/v1/plugins/delivery/books"}}
	checkEventErr(t, storage.Write(ctx, f.app.db, func(tx *sql.Tx) error { return (Call{request: c}).Emit(tx, "ShipmentCreated", "SHIP0001") }))
	if must(a.EventHistory(ctx, p.EventSearch{Event: "ShipmentCreated"})).Items[0].Version != 2 {
		t.Fatal("自定义事件版本错误")
	}
	// 模拟目标配置暂时缺失的节点。不能静默丢弃活跃订阅。
	must(a.SaveSubscription(ctx, p.Hook{Target: "billing", Event: "ShipmentCreated", Enabled: true}))
	x := f.app.events()
	installed := x.targets
	x.targets = nil
	checkEventErr(t, storage.Write(ctx, f.app.db, func(tx *sql.Tx) error { return (Call{request: c}).Emit(tx, "ShipmentCreated", "SHIP0002") }))
	missing := must(q.Claim(ctx, 1))
	if len(missing) != 1 || !errors.Is(f.app.deliverEvent(ctx, missing[0].Message), events.ErrInvalid) {
		t.Fatal("缺少目标时没有保留原始投递")
	}
	checkEventErr(t, q.Fail(ctx, missing[0]))
	result := must(a.EventAttempts(ctx, missing[0].Key, p.Page{}))
	if result.Total != 1 || result.Items[0].Result != "unavailable" {
		t.Fatal("缺少接收端未记录不可用原因")
	}
	x.targets = installed
	must(f.app.db.ExecContext(ctx, "UPDATE kit_outbox SET ready_at=0 WHERE topic=? AND event_key=?", eventTopic, missing[0].Key))
	again := must(q.Claim(ctx, 1))[0]
	checkEventErr(t, f.app.deliverEvent(ctx, again.Message))
	checkEventErr(t, q.Ack(ctx, again))
	if len(seen) != 1 || (<-seen).ResourceID != "SHIP0002" {
		t.Fatal("目标恢复后没有投递此前的事件")
	}
}
func checkEventErr(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
