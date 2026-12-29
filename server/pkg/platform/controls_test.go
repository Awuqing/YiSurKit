package platform

import (
	"encoding/json"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"slices"
	"strings"
	"testing"
)

func TestSiteControls(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_SITE_TEST")
	f := start(t, func(cfg *Config) {
		if opts.Driver != "" {
			cfg.Database = ""
			cfg.DatabaseOptions = opts
			cfg.RequireEmptyDatabase = true
		}
	})
	a := f.admin
	guest, user := f.login("19900000073")
	other, _ := f.login("19900000074")
	site := must(a.SiteControls(ctx))
	site.Brand.Name = "示例站点"
	site.Flags = []p.Rollout{{Key: "early", Enabled: true, Percent: 100, Users: []string{user.User.ID}, Operation: "Files"}}
	site.Rules = []p.NavigationRule{{Key: "articles", Params: "state=active", Retain: true}}
	site.Words = []p.Translation{{Key: "articles", Chinese: "文章", English: "News"}}
	site = must(a.SaveSiteControls(ctx, site))
	if must(guest.PublicSite(ctx)).Brand.Name != site.Brand.Name {
		t.Fatal("品牌未生效")
	}
	if !slices.Contains(must(guest.SiteFeatures(ctx)).Enabled, "early") {
		t.Fatal("定向功能未启用")
	}
	must(guest.Files(ctx, p.FileQuery{}))
	_, err := other.Files(ctx, p.FileQuery{})
	wantCode(t, err, "feature_unavailable")
	pref := must(guest.SiteFeatures(ctx)).Preferences
	pref.PageSize = 50
	pref.Timezone = "Asia/Shanghai"
	pref.Mode = "dark"
	must(guest.SavePreferences(ctx, pref))
	if must(guest.SiteFeatures(ctx)).Preferences.PageSize != 50 || must(other.SiteFeatures(ctx)).Preferences.PageSize != 20 {
		t.Fatal("个人偏好范围错误")
	}
	site.Maintenance = p.Downtime{Start: f.clock.Load() + 3, End: f.clock.Load() + 15, Enabled: true, Message: "例行维护", Users: []string{user.User.ID}}
	site = must(a.SaveSiteControls(ctx, site))
	if must(other.PublicSite(ctx)).Maintenance != "" {
		t.Fatal("维护提前开始")
	}
	f.clock.Add(4)
	if must(other.PublicSite(ctx)).Maintenance != "例行维护" || len(must(other.Session(ctx)).Menus) > 0 {
		t.Fatal("维护公告或菜单不正确")
	}
	_, err = other.Tickets(ctx, p.TicketQuery{})
	wantCode(t, err, "maintenance")
	must(guest.Tickets(ctx, p.TicketQuery{}))
	must(a.SiteControls(ctx))
	f.clock.Add(12)
	must(other.Tickets(ctx, p.TicketQuery{}))
	invalid := site
	invalid.Rules = []p.NavigationRule{{Key: "controls", Hidden: true}}
	if _, err = a.SaveSiteControls(ctx, invalid); err == nil {
		t.Fatal("允许隐藏站点设置")
	}
	invalid = site
	invalid.Flags = []p.Rollout{{Key: "locked", Operation: "Session"}}
	if _, err = a.SaveSiteControls(ctx, invalid); err == nil {
		t.Fatal("允许关闭登录校验")
	}
	initial := p.ConfigChange{Value: json.RawMessage(`"first"`)}
	first := must(a.SaveConfig(ctx, "parameter", "welcome", initial))
	second := must(a.SaveConfig(ctx, "parameter", "welcome", p.ConfigChange{Value: json.RawMessage(`"second"`), Revision: first.Revision}))
	changes := must(a.ConfigHistory(ctx, p.ConfigFilter{Kind: "parameter"}))
	if changes.Total != 2 {
		t.Fatal("配置历史未记录")
	}
	diff := must(a.ConfigDiff(ctx, changes.Items[0].ID))
	if !strings.Contains(string(diff.Before), "first") || !strings.Contains(string(diff.After), "second") {
		t.Fatal("配置差异不正确")
	}
	var cipher string
	if err = f.app.db.QueryRow("SELECT previous_data FROM kit_config_log WHERE id=?", diff.Record.ID).Scan(&cipher); err != nil || strings.Contains(cipher, "first") {
		t.Fatal("历史未保护", err)
	}
	_, err = a.RestoreConfig(ctx, diff.Record.ID, p.ConfigRestore{Revision: first.Revision, Side: "before"})
	wantCode(t, err, "revision_conflict")
	must(a.RestoreConfig(ctx, diff.Record.ID, p.ConfigRestore{Revision: second.Revision, Side: "before"}))
	restored := must(a.Configs(ctx, p.ConfigQuery{Kind: "parameter", Key: "welcome"})).Items[0]
	if restored.Revision != 3 || string(restored.Value) != `"first"` {
		t.Fatal("回滚没有追加版本")
	}
	must(a.DeleteConfig(ctx, "parameter", "welcome", p.Revision{Revision: 3}))
	must(a.RestoreConfig(ctx, diff.Record.ID, p.ConfigRestore{Side: "after"}))
	if must(a.Configs(ctx, p.ConfigQuery{Kind: "parameter", Key: "welcome"})).Items[0].Revision <= 3 {
		t.Fatal("重建时重复使用了旧版本号")
	}
	tree := must(a.SaveDictionaryTree(ctx, "places", p.DictionaryTree{Nodes: []p.DictNode{{Key: "north", Label: "北区", Enabled: true}, {Key: "a", Parent: "north", Label: "一组", Enabled: true}, {Key: "b", Label: "二组"}, {Key: "sub", Label: "二组成员", Enabled: true, Parent: "b"}}}))
	view := must(a.Configs(ctx, p.ConfigQuery{Kind: "dictionary", Key: "places"})).Items[0]
	if strings.Contains(string(view.Value), "二组") || !strings.Contains(string(view.Value), "一组") {
		t.Fatal("原有字典包含了停用选项")
	}
	must(a.SaveConfig(ctx, "dictionary", "places", p.ConfigChange{Revision: tree.Revision, Value: json.RawMessage(`{"north":"北方","a":"新组"}`)}))
	tree = must(a.DictionaryTree(ctx, "places"))
	if len(tree.Nodes) != 4 {
		t.Fatal("平面字典编辑丢失已停用选项")
	}
	for i, v := range tree.Nodes {
		if v.Key == "north" {
			tree.Nodes[i].Parent = "a"
		}
	}
	if _, err = a.SaveDictionaryTree(ctx, "places", tree); err == nil {
		t.Fatal("接受循环引用")
	}
}
