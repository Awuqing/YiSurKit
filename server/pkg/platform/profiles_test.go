package platform

import (
	"slices"
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestProfileDependencies(t *testing.T) {
	plugins := []Plugin{
		{Key: "library", Title: "图书", Version: "1.3", Compatible: map[string]string{"catalog": "0.5.1"}},
		{Key: "catalog", Title: "分类", Version: "0.5.4", Requires: []string{"gateway"}},
	}
	keys, items, err := ModulePlan("library, catalog, library", plugins)
	if err != nil || !slices.Equal(keys, []string{"catalog", "gateway", "library"}) {
		t.Fatal(keys, err)
	}
	for _, v := range items {
		if v.Enabled != slices.Contains(keys, v.Key) {
			t.Errorf("错误装配 %s", v.Key)
		}
	}
	if enabled, _, e := ModulePlan("core", plugins); e != nil || enabled == nil || len(enabled) != 0 {
		t.Fatal(enabled, e)
	}
	if enabled, _, e := ModulePlan("all", plugins); e != nil || enabled != nil {
		t.Fatal(enabled, e)
	}
	for _, v := range []string{"gateway,", "all,articles", "invalid", "../library"} {
		if _, _, e := ModulePlan(v, plugins); e == nil {
			t.Error(v)
		}
	}
	for _, v := range []string{"0.4", "1.0", "0.6.0", "0.5.0", "0.5.1-alpha", "latest"} {
		plugins[1].Version = v
		if _, _, e := ModulePlan("library", plugins); e == nil {
			t.Error("接受不兼容版本", v)
		}
	}
	plugins[1].Version = "0.5.1"
	plugins[1].Requires = []string{"library"}
	if _, _, e := ModulePlan("library", plugins); e == nil {
		t.Fatal("循环依赖")
	}
	if !compatibleVersion("1.8.2", "v1.5.0") || compatibleVersion("2", "1.5") {
		t.Fatal("主版本校验错误")
	}
}

func TestProfileRestart(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_PROFILE_TEST")
	cfg := newConfig(t)
	if opts.Driver != "" {
		cfg.Database = ""
		cfg.DatabaseOptions = opts
		cfg.RequireEmptyDatabase = true
	}
	var id string
	for i, profile := range []string{"articles,gateway", "core", "gateway", "articles"} {
		t.Run(profile, func(t *testing.T) {
			var err error
			cfg.Modules, _, err = ModulePlan(profile, nil)
			if err != nil {
				t.Fatal(err)
			}
			f := start(t, func(v *Config) {
				at := time.Now().Add(time.Duration(i) * time.Hour)
				v.Clock = func() time.Time { return at }
				v.Modules = cfg.Modules
				v.Files = cfg.Files
				v.Database = cfg.Database
				v.DatabaseOptions = cfg.DatabaseOptions
				v.RequireEmptyDatabase = cfg.RequireEmptyDatabase
			})
			cfg.RequireEmptyDatabase = false
			active := slices.Contains(cfg.Modules, "articles")
			visible := slices.ContainsFunc(f.session.Menus, func(m p.Menu) bool { return m.Component == "articles" })
			exists := slices.ContainsFunc(f.app.operations(), func(v Operation) bool { return v.Name == "Articles" })
			if visible != active || exists != active {
				t.Fatal("菜单或路由与模块不一致")
			}
			if active {
				if id == "" {
					id = must(f.admin.SaveArticle(ctx, p.ArticleChange{Title: "公告", Category: "新闻", Body: "开通后保留", Action: "submit"})).ID
				}
				if v := must(f.admin.Article(ctx, id, p.ArticleRead{Editorial: true})); v.Body != "开通后保留" {
					t.Fatal("数据丢失")
				}
			}
		})
	}
}
