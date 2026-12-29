package platform

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func sampleAccess() *ModuleAccess {
	return &ModuleAccess{Product: "inventory", Edition: "team", Plan: "trial", Bundles: []ModuleBundle{
		{Product: "inventory", Edition: "team", Plan: "trial", Modules: []string{"gateway", "organization", "tickets"}, ByRole: []string{"tickets"}},
		{Product: "inventory", Edition: "team", Plan: "year", Modules: []string{"articles"}},
	}}
}
func TestModuleAccess(t *testing.T) {
	a := sampleAccess()
	keys, items, err := ModulePlanFor("all", nil, a)
	if err != nil || !slices.Equal(keys, []string{"gateway", "organization", "tickets"}) || !slices.ContainsFunc(items, func(i p.ModuleInfo) bool { return i.Key == "articles" && i.Restricted && !i.Enabled }) {
		t.Fatal(keys, err)
	}
	if _, _, err = ModulePlanFor("articles", nil, a); err == nil {
		t.Fatal("显式启动越权模块")
	}
	if _, _, err = ModulePlanFor("all", []Plugin{{Key: "editor", Title: "编辑", Version: "bad"}}, nil); err == nil {
		t.Fatal("错误版本")
	}
	for _, mutate := range []func(*ModuleAccess){
		func(a *ModuleAccess) { a.Edition = "another" },
		func(a *ModuleAccess) { a.Product = "another" },
		func(a *ModuleAccess) { a.Bundles = append(a.Bundles, a.Bundles[0]) },
		func(a *ModuleAccess) { a.Bundles[0].ByRole = []string{"organization"} },
		func(a *ModuleAccess) { a.Bundles[0].Modules = []string{"tickets", "auditplus"} },
	} {
		access := sampleAccess()
		mutate(access)
		if _, _, err = ModulePlanFor("all", nil, access); err == nil {
			t.Fatal("未拒绝错误的授权设置")
		}
	}
	a.Plan = "year"
	if keys, _, err = ModulePlanFor("all", nil, a); err != nil || !slices.Equal(keys, []string{"articles"}) {
		t.Fatal(keys, err)
	}
	a.Plan = "trial"
	f := start(t, func(cfg *Config) { cfg.ModuleAccess = a })
	catalog := must(f.admin.Endpoints(ctx))
	if catalog.Offer == nil || catalog.Offer.Edition != "team" || slices.ContainsFunc(catalog.Items, func(i p.EndpointInfo) bool { return i.Name == "Articles" }) {
		t.Fatal("未按套餐装配")
	}
	ticket := must(f.admin.OpenTicket(ctx, p.OpenTicket{Subject: "资料", Category: "咨询", Body: "需要帮助", Priority: 1}))
	user, ses := f.login("19900000031")
	visible := func(s p.Session) bool {
		return slices.ContainsFunc(s.Menus, func(m p.Menu) bool { return m.Component == "tickets" })
	}
	if visible(ses) {
		t.Fatal("未授权的入口")
	}
	_, err = user.Tickets(ctx, p.TicketQuery{})
	wantCode(t, err, "forbidden")
	must(f.admin.ChangeRole(ctx, "desk", p.RoleChange{Name: "工单用户", Scope: "self", Permissions: []string{"kit.module.tickets"}}))
	must(f.admin.GrantRole(ctx, p.RoleGrant{Role: "desk", Subject: "user", SubjectID: ses.User.ID, Reason: "短期处理", Ends: f.clock.Load() + 60}))
	if !visible(must(user.Session(ctx))) || must(user.Tickets(ctx, p.TicketQuery{})).Total != 0 {
		t.Fatal("入口权限不应提供其他人的工单")
	}
	_, err = user.TicketDetail(ctx, ticket.ID)
	if err == nil {
		t.Fatal("本人的权限不应能查阅他人工单")
	}
	f.clock.Add(61)
	if visible(must(user.Session(ctx))) {
		t.Fatal("临时授权到期仍可见")
	}
	_, err = user.Tickets(ctx, p.TicketQuery{})
	wantCode(t, err, "forbidden")
}

func TestModuleLifecycle(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_MODULES_TEST")
	cfg := newConfig(t)
	if opts.Driver != "" {
		cfg.Database = ""
		cfg.DatabaseOptions = opts
		cfg.RequireEmptyDatabase = true
	}
	plugin := Plugin{Key: "notes", Title: "便笺", Description: "个人工作记录", Version: "1.0.0", Schema: func(storage.Dialect) []storage.Migration {
		return []storage.Migration{{Version: 1, SQL: "CREATE TABLE note_sample(id INTEGER PRIMARY KEY); INSERT INTO note_sample(id) VALUES(1);"}}
	}}
	cfg.Modules = []string{"gateway", "notes"}
	for i, action := range []string{"install", "install", "disable", "enable", "upgrade", "uninstall", "install"} {
		t.Run(action, func(t *testing.T) {
			if i == 4 {
				plugin.Version = "1.1.0"
			}
			cfg.Plugins = []Plugin{plugin}
			cfg.Modules = []string{"gateway", "notes"}
			if i == 2 || i == 5 {
				cfg.Modules = []string{"gateway"}
			}
			if i == 5 {
				cfg.Plugins = nil
			}
			cfg.Clock = func() time.Time { return time.Unix(1800000000+int64(i*3600), 0) }
			f := start(t, func(v *Config) { *v = cfg })
			cfg.RequireEmptyDatabase = false
			log := must(f.admin.ModuleHistory(ctx, p.ModuleHistoryQuery{Module: "notes"}))
			if len(log.Items) == 0 || log.Items[0].Action != action || log.Total != max(1, i) {
				t.Fatalf("登记错误 %#v", log)
			}
			if i == 4 && log.Items[0].Previous != "1.0.0" {
				t.Fatal("缺少升级前版本")
			}
			var n int
			if err := f.app.db.QueryRow("SELECT id FROM note_sample").Scan(&n); err != nil || n != 1 {
				t.Fatal("业务数据丢失", err)
			}
		})
	}
	plugin.Version = "1.0.0"
	called := false
	plugin.Start = func(context.Context, Services) error { called = true; return nil }
	cfg.Plugins = []Plugin{plugin}
	if server, err := Open(ctx, cfg); err == nil || called {
		if server != nil {
			server.Close()
		}
		t.Fatal("允许以旧版本装配")
	}
	plugin.Version = "2.0.0"
	plugin.Start = func(context.Context, Services) error { return errors.New("test startup failure") }
	cfg.Plugins = []Plugin{plugin}
	if server, err := Open(ctx, cfg); err == nil {
		server.Close()
		t.Fatal("启动错误仍然开放应用")
	}
	cfg.Clock = func() time.Time { return time.Unix(1800000000+8*3600, 0) }
	cfg.Plugins[0].Start = nil
	cfg.Plugins[0].Version = "1.1.0"
	f := start(t, func(v *Config) { *v = cfg })
	if must(f.admin.ModuleHistory(ctx, p.ModuleHistoryQuery{Module: "notes"})).Total != 6 {
		t.Fatal("失败的启动登记为成功")
	}
}
func TestScaffoldPlugin(t *testing.T) {
	project, root := testWorkspace(t)
	assembly := filepath.Join(root, "server/internal/assembly")
	if e := os.MkdirAll(assembly, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(assembly, "assembly.go"), []byte("package assembly\n"), 0600); e != nil {
		t.Fatal(e)
	}
	f := start(t, func(c *Config) { c.Project = project; c.Modules = []string{} })
	in := p.ScaffoldRequest{Key: "notes", Title: "个人便笺", Preview: true}
	ordinary, _ := f.login("19900000032")
	_, e := ordinary.ScaffoldPlugin(ctx, in)
	wantCode(t, e, "forbidden")
	out := must(f.admin.ScaffoldPlugin(ctx, in))
	if len(out.Files) != 3 {
		t.Fatal("文件清单不全")
	}
	if _, e := os.Stat(filepath.Join(root, out.Files[0])); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("预览写入了文件")
	}
	in.Preview = false
	f.app.publisher = func(*request, *sql.Tx, string, string) error { return errors.New("test audit failure") }
	if _, err := f.admin.ScaffoldPlugin(ctx, in); err == nil {
		t.Fatal("未处理审计错误")
	}
	f.app.publisher = nil
	must(f.admin.ScaffoldPlugin(ctx, in))
	_, e = f.admin.ScaffoldPlugin(ctx, in)
	wantCode(t, e, "plugin_exists")
	in.Key = "../notes"
	_, e = f.admin.ScaffoldPlugin(ctx, in)
	wantCode(t, e, "invalid_plugin")
}
