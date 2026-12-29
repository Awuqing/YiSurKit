package platform

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestNotificationRoutes(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"messages"}
	now := time.Now()
	cfg.Clock = func() time.Time { return now }
	var vendors []string
	sender := func(vendor string) notify.Sender {
		return notify.SenderFunc(func(_ context.Context, m notify.Message) error {
			if m.To != owner || m.SMS == nil || m.SMS.Vendor != vendor || m.SMS.Signature != "演练" || m.SMS.Template != "SMS_"+vendor || !slices.Equal(m.SMS.Parameters, []string{"15", "A"}) {
				t.Fatal("供应商、签名、模板或变量顺序不正确")
			}
			vendors = append(vendors, vendor)
			if vendor == "tencent" {
				return notify.ErrDelivery
			}
			return nil
		})
	}
	cfg.Senders = map[string]notify.Sender{"sms": sender("aliyun"), "sms_backup": sender("tencent")}
	if opts := systemTestOptions(t, "YISURKIT_ROUTES_TEST"); opts.Driver != "" {
		cfg.Database = ""
		cfg.RequireEmptyDatabase = true
		cfg.DatabaseOptions = opts
	}
	app := must(Open(ctx, cfg))
	defer app.Close()
	me := &federationBrowser{t: t, app: app}
	me.sms(owner, "", 200)
	other := &federationBrowser{t: t, app: app}
	other.sms("13881000379", "", 200)
	const path = "/v1/messages"
	other.send("GET", path+"/sms", nil, 403, nil)
	var channels p.NotifyChannels
	me.send("GET", path+"/channels", nil, 200, &channels)
	if len(channels.Items) != 3 || !channels.Items[2].Backup || strings.Contains(encoded(channels), owner) {
		t.Fatal("投递路由不正确")
	}
	settings := p.NoticeSettings{Language: "zh-CN", Timezone: "Asia/Shanghai", Phone: owner, Rules: []p.NoticeRule{{Kind: "*", Channels: []string{"sms"}}}}
	me.send("PUT", "/v1/inbox/settings", settings, 200, nil)
	tpl := p.NoticeTemplate{Key: "monthly", Kind: "notice", Subject: "提醒", Body: "{{code}} 本期为 {{number}}", Variables: []string{"number", "code"}, Published: true}
	me.send("POST", path+"/templates", tpl, 200, &tpl)
	var active p.SMSMapping
	for _, route := range []string{"sms", "sms_backup"} {
		vendor := "aliyun"
		if route != "sms" {
			vendor = "tencent"
		}
		m := p.SMSMapping{Route: route, Template: tpl.Key, Version: tpl.Version, Enabled: true, Vendor: vendor, Signature: "演练", ProviderID: "SMS_" + vendor}
		me.send("POST", path+"/sms", m, 200, &active)
		me.send("POST", path+"/sms", m, 409, nil)
	}
	tpl.Published = false
	me.send("POST", path+"/templates", tpl, 200, &tpl)
	var catalog p.NoticeTemplates
	me.send("GET", path+"/templates/published?word=month", nil, 200, &catalog)
	if catalog.Total != 1 || catalog.Items[0].HeadVersion != 2 || catalog.Items[0].Version != 1 {
		t.Fatal("草稿不应覆盖已发布版本")
	}
	var mappings p.SMSMappings
	me.send("GET", path+"/sms", nil, 200, &mappings)
	if mappings.Total != 2 {
		t.Fatal("主备映射未保存")
	}
	in := p.AnnouncementInput{EventID: identity.ID(), Audience: "self", Channels: []string{"sms"}, Kind: "notice", Template: "monthly", Version: 1, Values: []p.NoticeValue{{Name: "code", Value: "A"}, {Name: "number", Value: "15"}}, DelaySeconds: 40, PreferBackup: []string{"sms"}}
	var a p.Announcement
	both := in
	both.SendAt = now.Unix() + 500
	me.send("POST", path, both, 400, nil)
	me.send("POST", path, in, 200, &a)
	if a.NextAt != now.Unix()+40 {
		t.Fatal("延迟发送时间错误")
	}
	now = now.Add(25 * time.Second)
	me.send("POST", path, in, 200, &a)
	if a.NextAt != now.Unix()+15 {
		t.Fatal("幂等重试不应改变发送时间")
	}
	deliverMessages(t, app)
	if len(vendors) != 0 {
		t.Fatal("提前投递")
	}
	now = now.Add(17 * time.Second)
	deliverMessages(t, app)
	now = now.Add(31 * time.Second)
	deliverMessages(t, app)
	if !slices.Equal(vendors, []string{"tencent", "aliyun"}) {
		t.Fatal("未优先使用备用路由或未切回主路由")
	}
	in.EventID = identity.ID()
	me.send("POST", path, in, 200, &a)
	active.Enabled = false
	me.send("POST", path+"/sms", active, 200, nil)
	me.send("POST", path+"/sms", active, 409, nil)
	now = now.Add(42 * time.Second)
	deliverMessages(t, app)
	var state, reason string
	if err := app.db.QueryRowContext(ctx, "SELECT state,reason FROM kit_message_deliveries WHERE notice_id=?", a.ID).Scan(&state, &reason); err != nil || state != "failed" || reason != "template" || len(vendors) != 2 {
		t.Fatal("已停用的短信模板不能继续发送")
	}
}
