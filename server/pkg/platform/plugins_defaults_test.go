package platform

import (
	"encoding/json"
	"strings"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestPluginDefaults(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_SEED_TEST")
	cfg := newConfig(t)
	if opts.Driver != "" {
		cfg.Database = ""
		cfg.DatabaseOptions = opts
		cfg.RequireEmptyDatabase = true
	}
	pl := Plugin{Key: "shop", Title: "商城", Version: "1.0.0", Defaults: []p.Config{
		{Kind: "parameter", Key: "shop_limit", Value: json.RawMessage(`10`)},
		{Kind: "dictionary", Key: "shop_status", Value: json.RawMessage(`{"pending":"待发货"}`)},
	}, Templates: []p.NoticeTemplate{{Key: "shop_remind", Kind: "system", Subject: "订单变更", Body: "{{user}}，订单已发货", Published: true}}}
	cfg.Plugins = []Plugin{pl}
	keys, _, err := ModulePlan("shop,controls", cfg.Plugins)
	if err != nil || strings.Join(keys, ",") != "controls,messages,shop" {
		t.Fatal(keys, err)
	}
	cfg.Modules = keys
	t.Run("customize", func(t *testing.T) {
		f := start(t, func(v *Config) { *v = cfg })
		if must(f.admin.NoticeTemplates(ctx, p.Page{})).Total != 1 {
			t.Fatal("通知模板未初始化")
		}
		if must(f.admin.Configs(ctx, p.ConfigQuery{Key: "shop_"})).Total != 2 {
			t.Fatal("未装配参数和字典")
		}
		must(f.admin.SaveConfig(ctx, "parameter", "shop_limit", p.ConfigChange{Value: json.RawMessage(`42`), Revision: 1}))
		must(f.admin.DeleteConfig(ctx, "dictionary", "shop_status", p.Revision{Revision: 1}))
	})
	cfg.RequireEmptyDatabase = false
	s := must(Open(ctx, cfg))
	defer s.Close()
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM kit_config WHERE ("key"=? AND value<>?) OR "key"=?`, "shop_limit", "42", "shop_status").Scan(&count); err != nil || count != 0 {
		t.Fatal("覆盖了用户调整", count, err)
	}
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_message_templates WHERE template_key=?", "shop_remind").Scan(&count); err != nil || count != 1 {
		t.Fatal("重复生成了通知模板", count, err)
	}
	pl.Defaults[0].Key = "foreign"
	if _, _, err = ModulePlan("all", []Plugin{pl}); err == nil {
		t.Fatal("允许跨模块声明参数")
	}
}
