package platform

import (
	"context"
	"strings"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestPushDefaultOwnership(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"messages"}
	if opts := systemTestOptions(t, "YISURKIT_PUSH_OWNER_TEST"); opts.Driver != "" {
		cfg.Database = ""
		cfg.RequireEmptyDatabase = true
		cfg.DatabaseOptions = opts
	}
	delivered := 0
	cfg.Senders = map[string]notify.Sender{"push": notify.SenderFunc(func(_ context.Context, m notify.Message) error { delivered++; return nil })}
	app := must(Open(ctx, cfg))
	defer app.Close()
	me := &federationBrowser{app: app, t: t}
	me.sms(owner, "", 200)
	other := &federationBrowser{app: app, t: t}
	second := other.sms("13881000374", "", 200)
	const device = "test-default"
	setting := p.NoticeSettings{Language: "zh-CN", Timezone: "Asia/Shanghai", PushToken: device, Rules: []p.NoticeRule{{Kind: "*", Channels: []string{"push"}}}}
	me.send("PUT", "/v1/inbox/settings", setting, 200, nil)
	other.send("PUT", "/v1/inbox/settings", setting, 409, nil)
	other.send("POST", "/v1/inbox/devices", p.PushRegistration{Name: "备用", Platform: "ios", Token: device}, 409, nil)
	// 模拟旧版默认设备密文的重复绑定，升级后两边均暂停，用户清除绑定后可正常使用。
	keys := must(app.contactKeys())
	box := must(keys.Seal(second.User.ID+":push", device))
	setting.PushToken = ""
	must(app.db.ExecContext(ctx, "INSERT INTO kit_message_settings(user_id,preferences,phone_box,push_box) VALUES(?,?,'',?)", second.User.ID, encoded(setting), box))
	if err := app.indexDefaultPush(ctx); err != nil {
		t.Fatal(err)
	}
	input := p.AnnouncementInput{Audience: "self", Kind: "notice", Subject: "演练", Body: "验证接收人", Channels: []string{"push"}}
	send := func() {
		input.EventID = identity.ID()
		me.send("POST", "/v1/messages", input, 200, nil)
		deliverMessages(t, app)
	}
	send()
	if delivered != 0 {
		t.Fatal("重复归属的标识不得继续投递")
	}
	setting.ClearPush = true
	other.send("PUT", "/v1/inbox/settings", setting, 200, nil)
	send()
	if delivered != 1 {
		t.Fatal("解除冲突后应恢复投递")
	}
}
func TestPushDevicesAndDraft(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"messages"}
	var sends []notify.Message
	cfg.Senders = map[string]notify.Sender{"push": notify.SenderFunc(func(_ context.Context, m notify.Message) error { sends = append(sends, m); return nil })}
	if opts := systemTestOptions(t, "YISURKIT_PUSH_TEST"); opts.Driver != "" {
		cfg.Database = ""
		cfg.RequireEmptyDatabase = true
		cfg.DatabaseOptions = opts
	}
	app := must(Open(ctx, cfg))
	defer app.Close()
	me := &federationBrowser{app: app, t: t}
	me.sms(owner, "", 200)
	other := &federationBrowser{app: app, t: t}
	other.sms("13881000374", "", 200)
	const devices = "/v1/inbox/devices"
	var first, second p.PushDevice
	item := p.PushRegistration{Name: "工作机", Platform: "ios", Token: "local-device-value-1"}
	me.send("POST", devices, item, 200, &first)
	other.send("POST", devices, item, 409, nil)
	other.send("DELETE", devices+"/"+first.ID, p.Revision{Revision: first.Revision}, 409, nil)
	item.Name, item.Platform, item.Token = "备用机", "android", "local-device-value-2"
	me.send("POST", devices, item, 200, &second)
	var pref p.NoticePreferences
	me.send("GET", "/v1/inbox/settings", nil, 200, &pref)
	if len(pref.Devices) != 2 || strings.Contains(encoded(pref), "local-device-value") {
		t.Fatal("推送设备列表错误或回显了收件标识")
	}
	pref.Settings.Rules = []p.NoticeRule{{Kind: "*", Channels: []string{"push", "inbox"}}}
	me.send("PUT", "/v1/inbox/settings", pref.Settings, 200, nil)
	sample := p.NoticeTest{EventID: identity.ID(), NoticePreview: p.NoticePreview{Template: p.NoticeTemplate{Key: "preview", Kind: "news", Subject: "周报", Body: "欢迎", Variants: []p.NoticeVariant{{Language: "en-US", Channel: "push", Subject: "Report", Body: "Hello"}}}, Channel: "push", Language: "en-US"}}
	const path = "/v1/messages/templates/test"
	var v, dup p.Announcement
	me.send("POST", path, sample, 200, &v)
	me.send("POST", path, sample, 200, &dup)
	if v.ID != dup.ID || v.Audience != "self" {
		t.Fatal("试发未限制到本人或事件去重失败")
	}
	sample.Template.Body = "另一个版本"
	me.send("POST", path, sample, 409, nil)
	var templates p.NoticeTemplates
	me.send("GET", "/v1/messages/templates", nil, 200, &templates)
	if templates.Total != 0 {
		t.Fatal("试发不应发布或保存草稿")
	}
	me.send("DELETE", devices+"/"+second.ID, p.Revision{Revision: second.Revision}, 200, nil)
	item.ID, item.Revision, item.Token = first.ID, first.Revision, "local-device-value-new"
	me.send("POST", devices, item, 200, &first)
	me.send("POST", devices, item, 409, nil)
	deliverMessages(t, app)
	if len(sends) != 1 || sends[0].To != item.Token || sends[0].Body != "Hello" {
		t.Fatal("未复核撤销、更新的推送标识或试发语言")
	}
	var rows p.NoticeDeliveries
	me.send("GET", "/v1/messages/deliveries?channel=push&noticeId="+v.ID, nil, 200, &rows)
	if rows.Total != 2 || len(rows.Stats) != 2 || rows.Items[0].Channel != "push" || rows.Items[1].DeviceID == "" || strings.Contains(encoded(rows), "local-device-value") {
		t.Fatal("多设备投递统计错误")
	}
	in := p.AnnouncementInput{EventID: identity.ID(), Audience: "self", Kind: "news", Subject: "关联详情", Body: "查看", Channels: []string{"inbox"}}
	for _, target := range []string{"//example.invalid", "/jobs?id=1&next=evil", "/jobs?id=../secret", "/jobs?id=1#other"} {
		in.Target = target
		me.send("POST", "/v1/messages", in, 400, nil)
	}
	in.Target = "/jobs?id=job_12"
	me.send("POST", "/v1/messages", in, 200, nil)
}
