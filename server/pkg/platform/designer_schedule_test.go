package platform

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestDesignerSchedule(t *testing.T) {
	now := time.Date(2027, 3, 7, 14, 29, 0, 0, time.UTC)
	cfg := newConfig(t)
	cfg.Modules = []string{"designer", "messages"}
	cfg.Clock = func() time.Time { return now }
	var sent []notify.Message
	sender := notify.SenderFunc(func(_ context.Context, m notify.Message) error {
		sent = append(sent, m)
		return nil
	})
	cfg.Senders = map[string]notify.Sender{"push": sender, "sms": sender, "webhook": sender, "dingtalk": sender}
	s := must(Open(ctx, cfg))
	defer s.Close()
	me := oxsLogin(t, s, owner)
	const path = "/v1/designer/docs/staff_counts"
	report := p.DesignerDocument{Key: "staff_counts", Title: "内部人事统计", Kind: "report", Charts: []p.DesignerChart{
		{Key: "staff", Title: "在册人数", Kind: "metric", Source: "users", Aggregate: "count"},
	}}
	me.call("PUT", path, p.DesignerSave{Document: report, Publish: true}, nil, 200)
	subscribe := func(in p.DesignerSubscription, status int) {
		t.Helper()
		me.call("PUT", path+"/subscription", in, nil, status)
	}
	catalog := func() p.DesignerItem {
		t.Helper()
		var v p.DesignerCatalog
		me.call("GET", "/v1/designer", nil, &v, 200)
		if len(v.Items) != 1 || v.Items[0].Key != report.Key {
			t.Fatal("报表目录缺少订阅对象")
		}
		return v.Items[0]
	}
	subscribe(p.DesignerSubscription{Minutes: 60}, 200)
	if v := catalog(); v.Minutes != 60 || v.NextAt != now.Add(time.Hour).Unix() {
		t.Fatal("仅传分钟数的旧订阅未按原间隔执行")
	}
	subscribe(p.DesignerSubscription{Minutes: 1440, At: "00:05", Timezone: "Asia/Shanghai"}, 200)
	if catalog().NextAt != time.Date(2027, 3, 7, 16, 5, 0, 0, time.UTC).Unix() {
		t.Fatal("未按上海时区计算次日触发时间")
	}

	const device = "schedule-personal-device"
	settings := p.NoticeSettings{Language: "zh-CN", Timezone: "Asia/Shanghai", PushToken: device, Rules: []p.NoticeRule{
		{Kind: "designer", Channels: []string{"inbox", "sms", "webhook", "dingtalk"}},
	}}
	var prefs p.NoticePreferences
	me.call("PUT", "/v1/inbox/settings", settings, &prefs, 200)
	// 分别覆盖未注册、未绑定、未订阅以及已启用但不属于个人的渠道。
	for _, channel := range []string{"email", "sms", "push", "webhook", "dingtalk"} {
		subscribe(p.DesignerSubscription{Minutes: 60, Reminders: []string{channel}}, 400)
	}
	prefs.Settings.Rules = []p.NoticeRule{{Kind: "designer", Channels: []string{"inbox", "push"}}}
	me.call("PUT", "/v1/inbox/settings", prefs.Settings, nil, 200)
	weekly := p.DesignerSubscription{Minutes: 10080, At: "09:30", Weekday: 7, Timezone: "America/New_York", Reminders: []string{"push"}}
	subscribe(weekly, 200)
	v := catalog()
	if v.Subscription == nil || v.Subscription.At != weekly.At || v.Subscription.Weekday != 7 || v.Subscription.Timezone != weekly.Timezone ||
		!slices.Equal(v.Subscription.Reminders, weekly.Reminders) || v.NextAt != now.Add(time.Minute).Unix() {
		t.Fatal("未保存每周日纽约时间的个人订阅")
	}
	runDesigner(ctx, s)
	deliverMessages(t, s)
	if len(sent) != 0 {
		t.Fatal("报表提醒提前投递")
	}
	now = now.Add(time.Minute)
	runDesigner(ctx, s)
	runDesigner(ctx, s)
	deliverMessages(t, s)
	checkSummary := func() {
		t.Helper()
		var count int
		const query = "SELECT COUNT(*) FROM kit_inbox WHERE user_id=? AND kind='designer' AND body LIKE ?"
		if err := s.db.QueryRowContext(ctx, query, me.session.User.ID, "%在册人数%").Scan(&count); err != nil || count != 1 {
			t.Fatal("站内应仅收到一份报表摘要", err, count)
		}
	}
	checkSummary()
	if len(sent) != 1 || sent[0].To != device || sent[0].Body == "" {
		t.Fatal("外部提醒应仅向本人投递一次")
	}
	if text := sent[0].Subject + sent[0].Body; strings.Contains(text, report.Title) || strings.Contains(text, report.Charts[0].Title) {
		t.Fatal("外部提醒不能含报表名称或指标")
	}
	// 纽约次周已进入夏令时，本地 09:30 对应的 UTC 时间提前一小时。
	next := time.Date(2027, 3, 14, 13, 30, 0, 0, time.UTC)
	if catalog().NextAt != next.Unix() {
		t.Fatal("跨夏令时后未保持本地触发时间")
	}
	subscribe(p.DesignerSubscription{}, 200)
	if v := catalog(); v.Subscription != nil || v.NextAt != 0 || v.Minutes != 0 {
		t.Fatal("退订后仍有订阅配置")
	}
	now = next
	runDesigner(ctx, s)
	deliverMessages(t, s)
	checkSummary()
	if len(sent) != 1 {
		t.Fatal("退订后仍发送提醒")
	}
}

func TestDesignerSMSMapping(t *testing.T) {
	now := time.Date(2027, 3, 8, 9, 0, 0, 0, time.UTC)
	cfg := newConfig(t)
	cfg.Modules = []string{"designer", "messages"}
	cfg.Clock = func() time.Time { return now }
	var sent []notify.Message
	cfg.Senders = map[string]notify.Sender{"sms": notify.SenderFunc(func(_ context.Context, m notify.Message) error {
		sent = append(sent, m)
		return nil
	})}
	s := must(Open(ctx, cfg))
	defer s.Close()
	me := oxsLogin(t, s, owner)
	tpl := p.NoticeTemplate{Key: "designer_ready", Kind: "designer", Subject: "报表提醒", Body: "请在收件箱查看本期报表。", Published: true}
	me.call("POST", "/v1/messages/templates", tpl, &tpl, 200)
	var versions p.NoticeTemplates
	me.call("GET", "/v1/messages/templates/designer_ready/versions", nil, &versions, 200)
	if versions.Total != 1 || len(versions.Items) != 1 || !versions.Items[0].Published || versions.Items[0].Version != tpl.Version {
		t.Fatal("缺少报表提醒的已发布模板")
	}
	binding := p.SMSMapping{Route: "sms", Template: tpl.Key, Version: tpl.Version, Enabled: true, Vendor: "aliyun", Signature: "演练", ProviderID: "SMS_REPORT"}
	me.call("POST", "/v1/messages/sms", binding, &binding, 200)
	me.call("PUT", "/v1/inbox/settings", p.NoticeSettings{Language: "zh-CN", Timezone: "UTC", Phone: owner, Rules: []p.NoticeRule{{Kind: "designer", Channels: []string{"inbox", "sms"}}}}, nil, 200)
	check := func(want bool) {
		t.Helper()
		var prefs p.NoticePreferences
		var catalog p.DesignerCatalog
		me.call("GET", "/v1/inbox/settings", nil, &prefs, 200)
		me.call("GET", "/v1/designer", nil, &catalog, 200)
		if slices.Contains(prefs.ReportChannels, "sms") != want || slices.Contains(catalog.Reminders, "sms") != want {
			t.Fatal("个人偏好与订阅页应随短信模板映射同步变更", want)
		}
	}
	check(true)
	const path = "/v1/designer/docs/daily_users"
	doc := p.DesignerDocument{Key: "daily_users", Kind: "report", Title: "人员统计", Charts: []p.DesignerChart{{Key: "staff", Kind: "metric", Title: "在册人数", Source: "users", Aggregate: "count"}}}
	me.call("PUT", path, p.DesignerSave{Document: doc, Publish: true}, nil, 200)
	sub := p.DesignerSubscription{Minutes: 1440, At: "09:01", Timezone: "UTC", Reminders: []string{"sms"}}
	me.call("PUT", path+"/subscription", sub, nil, 200)
	now = now.Add(time.Minute)
	runDesigner(ctx, s)
	deliverMessages(t, s)
	if len(sent) != 1 || sent[0].To != owner || sent[0].Body != tpl.Body || sent[0].SMS == nil || sent[0].SMS.Template != binding.ProviderID || sent[0].SMS.Signature != binding.Signature {
		t.Fatal("报表短信未按专用正文、厂商模板与签名投递")
	}
	binding.Enabled = false
	me.call("POST", "/v1/messages/sms", binding, nil, 200)
	check(false)
	me.call("PUT", path+"/subscription", sub, nil, 400)
	now = now.Add(24 * time.Hour)
	runDesigner(ctx, s)
	deliverMessages(t, s)
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_inbox WHERE user_id=? AND kind='designer' AND body LIKE ?", me.session.User.ID, "%在册人数%").Scan(&count); err != nil || count != 2 || len(sent) != 1 {
		t.Fatal("停用映射后应保留站内摘要并停止短信提醒", err, count, len(sent))
	}
}
