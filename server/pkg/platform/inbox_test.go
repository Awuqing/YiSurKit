package platform

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func deliverMessages(t *testing.T, app *Server) {
	t.Helper()
	if err := app.scheduleMessages(ctx); err != nil {
		t.Fatal(err)
	}
	queue := app.messages().queue
	for i := 0; i < 100; i++ {
		batch, err := queue.Claim(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(batch) == 0 {
			return
		}
		msg := batch[0]
		if err = app.dispatchNotice(ctx, msg.Message); err != nil {
			t.Fatal(err)
		}
		if err = queue.Ack(ctx, msg); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("队列未清空")
}

func TestMessageCenter(t *testing.T) {
	var mail, sms, backup, webhook, push int
	key := random(32)
	t.Setenv("YISURKIT_NOTIFY_SMS_BACKUP_RECEIPT_KEY", key)
	t.Setenv("YISURKIT_NOTIFY_WEBHOOK_RECEIPT_KEY", random(32))
	now := time.Date(2031, 3, 8, 13, 0, 0, 0, time.UTC)
	cfg := newConfig(t)
	cfg.Modules = []string{"messages", "organization", "federation"}
	cfg.Clock = func() time.Time { return now }
	const address = "notice@example.test"
	const phone = "13813139130"
	cfg.Senders = map[string]notify.Sender{
		"email": notify.SenderFunc(func(_ context.Context, m notify.Message) error {
			if m.To != address || m.Subject != "Welcome" || m.Body != "Hello Alice" || !m.HTML || m.Attachment == nil || string(m.Attachment.Data) != "report" {
				t.Fatal("邮件参数未按模板送达")
			}
			mail++
			return nil
		}),
		"sms": notify.SenderFunc(func(_ context.Context, m notify.Message) error {
			if m.To != phone {
				t.Fatal("错误的短信接收人")
			}
			sms++
			return notify.ErrDelivery
		}),
		"sms_backup": notify.SenderFunc(func(_ context.Context, m notify.Message) error {
			if m.Attempt != 2 {
				t.Fatal("备用渠道未收到真实投递序号")
			}
			backup++
			return nil
		}),
		"webhook": notify.SenderFunc(func(_ context.Context, m notify.Message) error {
			webhook++
			if m.Attempt != webhook {
				t.Fatal("补发序号未递增")
			}
			return notify.ErrUnknown
		}),
		"push": notify.SenderFunc(func(_ context.Context, m notify.Message) error {
			if m.To != "local-device" {
				t.Fatal("设备错误")
			}
			push++
			return nil
		}),
	}
	if driver, dsn := os.Getenv("YISURKIT_MESSAGES_TEST_DRIVER"), os.Getenv("YISURKIT_MESSAGES_TEST_DSN"); driver != "" || dsn != "" {
		if driver != "mysql" && driver != "postgres" || dsn == "" {
			t.Fatal("请使用隔离空库")
		}
		cfg.Database = ""
		cfg.RequireEmptyDatabase = true
		cfg.DatabaseOptions = storage.Options{Driver: storage.Dialect(driver), DSN: dsn}
	}
	app := must(Open(ctx, cfg))
	defer app.Close()
	admin := &federationBrowser{t: t, app: app}
	member := &federationBrowser{t: t, app: app}
	admin.sms(owner, "", 200)
	user := member.sms(phone, "", 200)
	member.send("GET", "/v1/messages", nil, 403, nil)
	member.send("PUT", "/v1/session/email", member.email(address, "bind"), 200, nil)
	var prefs p.NoticePreferences
	member.send("GET", "/v1/inbox/settings", nil, 200, &prefs)
	if !prefs.MailReady || prefs.PhoneReady || prefs.PushReady {
		t.Fatal("联系方式未按验证状态提供")
	}
	settings := prefs.Settings
	settings.Language = "en-US"
	settings.PushToken = "local-device"
	settings.Phone = owner
	settings.Rules = []p.NoticeRule{{Kind: "*", Channels: []string{"inbox", "sms", "email", "push", "webhook"}}}
	member.send("PUT", "/v1/inbox/settings", settings, 400, nil)
	settings.Phone = phone
	member.send("PUT", "/v1/inbox/settings", settings, 200, &prefs)
	if prefs.Settings.Phone != "" || prefs.Settings.PushToken != "" || !prefs.PhoneReady || !prefs.PushReady {
		t.Fatal("已绑定的联系方式不应回显原文")
	}
	member.send("PUT", "/v1/inbox/settings", settings, 409, nil)
	var file p.File
	admin.send("POST", "/v1/files", p.Upload{Name: "月报.txt", Data: []byte("report")}, 200, &file)
	var draft p.NoticeTemplate
	template := p.NoticeTemplate{Key: "new_user", Kind: "news", Subject: "欢迎", Body: "你好 {{name}}", Variables: []string{"name"},
		Variants: []p.NoticeVariant{{Language: "en-US", Channel: "email", Subject: "Welcome", Body: "Hello {{name}}"}}}
	admin.send("POST", "/v1/messages/templates", template, 200, &draft)
	if draft.Version != 1 || draft.Published {
		t.Fatal("草稿保存失败")
	}
	preview := p.NoticePreview{Template: draft, Language: "en-US", Channel: "email"}
	admin.send("POST", "/v1/messages/preview", preview, 400, nil)
	preview.Values = []p.NoticeValue{{Name: "name", Value: "Alice"}}
	var text p.NoticeVariant
	admin.send("POST", "/v1/messages/preview", preview, 200, &text)
	if text.Body != "Hello Alice" {
		t.Fatal("模板变量或多语种覆盖无效")
	}
	draft.Published = true
	admin.send("POST", "/v1/messages/templates", draft, 200, &template)
	if template.Version != 2 || !template.Published {
		t.Fatal("模板发布失败")
	}
	admin.send("POST", "/v1/messages/templates", draft, 409, nil)
	in := p.AnnouncementInput{EventID: identity.ID(), Kind: template.Kind, Audience: "user", Recipients: []string{user.User.ID}, Channels: settings.Rules[0].Channels, Template: template.Key, Version: template.Version, Values: preview.Values, Target: "/tasks", HTML: true, Attachment: file.ID, Pinned: true, Confirm: true, Priority: 1}
	var plan, dup p.Announcement
	admin.send("POST", "/v1/messages", in, 200, &plan)
	admin.send("POST", "/v1/messages", in, 200, &dup)
	if dup.ID != plan.ID || plan.Sent != 1 || plan.Unconfirmed != 1 {
		t.Fatal("消息去重或确认统计错误")
	}
	in.Priority = 2
	admin.send("POST", "/v1/messages", in, 409, nil)
	var box p.Notices
	member.send("GET", "/v1/inbox?word=Alice&kind=news&unread=true", nil, 200, &box)
	if box.Total != 1 || !box.Items[0].Confirm || !box.Items[0].Pinned || box.Items[0].Body != "你好 Alice" {
		t.Fatal("收件箱消息不正确")
	}
	id := box.Items[0].ID
	admin.send("PUT", "/v1/inbox/"+id, p.NoticeAction{Action: "read"}, 409, nil)
	member.send("PUT", "/v1/inbox/"+id, p.NoticeAction{Action: "archive"}, 409, nil)
	member.send("PUT", "/v1/inbox/batch", p.NoticeAction{Action: "read", IDs: []string{id}}, 200, nil)
	var unread p.NoticeCount
	member.send("GET", "/v1/inbox/count", nil, 200, &unread)
	if unread.Unread != 0 {
		t.Fatal("已读消息仍计入未读")
	}
	deliveries := "/v1/messages/deliveries?noticeId=" + plan.ID
	var rows p.NoticeDeliveries
	admin.send("GET", deliveries+"&unconfirmed=true", nil, 200, &rows)
	if rows.Total != 1 || rows.Items[0].UserID != user.User.ID {
		t.Fatal("未确认人员错误")
	}
	member.send("PUT", "/v1/inbox/"+id, p.NoticeAction{Action: "confirm"}, 200, nil)
	admin.send("GET", deliveries+"&unconfirmed=true", nil, 200, &rows)
	if rows.Total != 0 {
		t.Fatal("确认后仍被列为未确认")
	}
	deliverMessages(t, app)
	if mail != 1 || sms != 1 || webhook != 1 || push != 1 || backup != 0 {
		t.Fatalf("首次投递次数 %d %d %d %d %d", mail, sms, webhook, push, backup)
	}
	now = now.Add(31 * time.Second)
	deliverMessages(t, app)
	if backup != 1 || mail != 1 || sms != 1 || webhook != 1 {
		t.Fatal("重试范围或备用渠道错误")
	}
	admin.send("GET", deliveries, nil, 200, &rows)
	if rows.Total != 5 || len(rows.Stats) != 5 {
		t.Fatal("投递统计错误")
	}
	relay := &federationBrowser{t: t, app: app}
	now = now.Add(7 * time.Second)
	const callback = "/v1/messages/receipts"
	var stale p.DeliveryReceipt
	for _, row := range rows.Items {
		switch row.Channel {
		case "sms":
			if row.Route != "sms_backup" || row.Attempts != 2 || row.State != "submitted" {
				t.Fatal("备用网关明细错误")
			}
			in := p.DeliveryReceipt{ID: row.ID, Route: row.Route, Attempt: row.Attempts, State: "delivered", CostMicros: 17, Timestamp: now.Unix()}
			in.Signature = receiptSignature(in, []byte(key))
			other := in
			other.CostMicros++
			relay.send("POST", callback, other, 403, nil)
			other = in
			other.Timestamp -= 301
			other.Signature = receiptSignature(other, []byte(key))
			relay.send("POST", callback, other, 403, nil)
			other = in
			other.Route = "webhook"
			other.Signature = receiptSignature(other, app.messages().receiptKeys["webhook"])
			relay.send("POST", callback, other, 409, nil)
			relay.send("POST", callback, in, 200, nil)
			relay.send("POST", callback, in, 200, nil)
			in.State = "failed"
			in.Signature = receiptSignature(in, []byte(key))
			relay.send("POST", callback, in, 409, nil)
		case "webhook":
			if row.State != "unknown" {
				t.Fatal("结果未知不应自动补发")
			}
			path := "/v1/messages/deliveries/" + row.ID
			stale = p.DeliveryReceipt{ID: row.ID, Route: row.Route, Attempt: row.Attempts, State: "delivered", Timestamp: now.Unix()}
			stale.Signature = receiptSignature(stale, app.messages().receiptKeys["webhook"])
			admin.send("PUT", path, p.DeliveryAction{Action: "resend"}, 409, nil)
			admin.send("PUT", path, p.DeliveryAction{Action: "failed"}, 200, nil)
			admin.send("PUT", path, p.DeliveryAction{Action: "resend"}, 200, nil)
		case "email":
			admin.send("PUT", "/v1/messages/deliveries/"+row.ID, p.DeliveryAction{Action: "delivered", CostMicros: 18}, 200, nil)
		}
	}
	deliverMessages(t, app)
	if webhook != 2 {
		t.Fatal("手动补发未执行")
	}
	relay.send("POST", callback, stale, 409, nil)
	stale.Attempt = 2
	stale.Signature = receiptSignature(stale, app.messages().receiptKeys["webhook"])
	relay.send("POST", callback, stale, 200, nil)
	admin.send("GET", deliveries+"&channel=sms", nil, 200, &rows)
	if rows.Total != 1 || len(rows.Stats) != 1 || rows.Stats[0].Attempts != 2 || rows.Stats[0].ReceiptSeconds != 7 || rows.Stats[0].Receipts != 1 ||
		rows.Items[0].Reason != "relay" || rows.Items[0].State != "delivered" || rows.Items[0].ReceiptAt != now.Unix() || rows.Items[0].CostMicros != 17 {
		t.Fatal("回执统计、费用累计或重复去重不正确")
	}
	admin.send("DELETE", "/v1/messages/"+plan.ID, nil, 200, nil)
	member.send("GET", "/v1/inbox", nil, 200, &box)
	if box.Total != 0 {
		t.Fatal("撤回没有生效")
	}

	settings = prefs.Settings
	settings.QuietStart, settings.QuietEnd = "19:00", "06:00"
	member.send("PUT", "/v1/inbox/settings", settings, 200, &prefs)
	announcement := p.AnnouncementInput{EventID: identity.ID(), Kind: "notice", Audience: "role", Recipients: []string{user.User.Role}, Channels: []string{"inbox"}, Subject: "维护", Body: "例行维护", SendAt: now.Unix() + 60, ExpiresAt: now.Unix() + 86400, Repeat: 1, Interval: 120}
	admin.send("POST", "/v1/messages", announcement, 200, &plan)
	if plan.State != "scheduled" {
		t.Fatal("定时公告状态错误")
	}
	now = now.Add(70 * time.Second)
	deliverMessages(t, app)
	now = now.Add(125 * time.Second)
	deliverMessages(t, app)
	member.send("GET", "/v1/inbox/count", nil, 200, &unread)
	if unread.Unread != 0 {
		t.Fatal("免打扰时段投递了普通公告")
	}
	now = now.Add(10 * time.Hour)
	member.sms(phone, "", 200)
	deliverMessages(t, app)
	member.send("GET", "/v1/inbox/count", nil, 200, &unread)
	if unread.Unread != 2 {
		t.Fatal("跨午夜免打扰后未恢复周期消息")
	}
	member.send("PUT", "/v1/inbox/all", p.NoticeAction{Action: "read"}, 200, nil)
	now = now.Add(15 * time.Hour)
	member.sms(phone, "", 200)
	admin.sms(owner, "", 200)
	member.send("GET", "/v1/inbox", nil, 200, &box)
	if box.Total != 0 {
		t.Fatal("过期消息仍然可见")
	}

	alarm := p.AnnouncementInput{EventID: identity.ID(), Kind: "alarm", Audience: "self", Channels: []string{"inbox"}, Subject: "告警", Body: "空间不足", AlertKey: "storage", SuppressSeconds: 600}
	admin.send("POST", "/v1/messages", alarm, 200, &plan)
	alarm.EventID = identity.ID()
	admin.send("POST", "/v1/messages", alarm, 200, &dup)
	if plan.ID != dup.ID || dup.Merged != 1 {
		t.Fatal("告警抑制未生效")
	}
	alarm.EventID, alarm.Recovered, alarm.Subject = identity.ID(), true, "恢复"
	admin.send("POST", "/v1/messages", alarm, 200, &dup)
	if plan.ID == dup.ID {
		t.Fatal("恢复消息被抑制")
	}
	alarm.EventID, alarm.Target = identity.ID(), "https://external.example"
	admin.send("POST", "/v1/messages", alarm, 400, nil)
	var protected string
	if err := app.db.QueryRowContext(ctx, "SELECT phone_box FROM kit_message_settings WHERE user_id=?", user.User.ID).Scan(&protected); err != nil || strings.Contains(protected, phone) {
		t.Fatal("不应明文保存手机号")
	}
}
