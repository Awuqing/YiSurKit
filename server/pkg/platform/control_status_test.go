package platform

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestEnvironmentAndRefresh(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_REFRESH_TEST")
	var cfg Config
	f := start(t, func(c *Config) {
		c.Modules = []string{"controls"}
		c.Environment = "test"
		if opts.Driver != "" {
			c.Database = ""
			c.DatabaseOptions = opts
			c.RequireEmptyDatabase = true
		}
		cfg = *c
	})
	cfg.RequireEmptyDatabase = false
	cfg.Environment = "development"
	if second, e := Open(ctx, cfg); !errors.Is(e, wrongEnvironment) {
		if second != nil {
			second.Close()
		}
		t.Fatal("其他环境打开了测试库", e)
	}
	cfg.Environment = "test"
	peer := must(Open(ctx, cfg))
	defer peer.Close()
	initial := must(f.admin.ConfigStatus(ctx))
	if len(initial.Nodes) != 2 || initial.Environment != "test" {
		t.Fatal(initial)
	}
	site := must(f.admin.SiteControls(ctx))
	site.Brand.Name = "配置联调"
	must(f.admin.SaveSiteControls(ctx, site))
	v := must(f.admin.SaveConfig(ctx, "parameter", "report_filter", p.ConfigChange{Value: json.RawMessage(`{"regions":["east","west"],"enabled":true}`)}))
	read := must(peer.services().ReadConfig(ctx, "parameter", "report_filter"))
	if read.Revision != v.Revision || string(read.Value) != string(v.Value) {
		t.Fatal(read)
	}
	after := must(f.admin.ConfigStatus(ctx))
	if after.Revision != initial.Revision+2 || !slices.ContainsFunc(after.Nodes, func(n p.ConfigNode) bool { return !n.Current && n.Revision == initial.Revision }) {
		t.Fatal(after)
	}
	f.clock.Add(16)
	refreshControls(ctx, peer)
	if got := must(peer.readControls(ctx, peer.db, false)); got.Brand.Name != site.Brand.Name {
		t.Fatal("未生效")
	}
	current := must(f.admin.ConfigStatus(ctx))
	for _, v := range current.Nodes {
		if !v.Online || v.Revision != current.Revision {
			t.Fatal(current)
		}
	}
	f.clock.Add(50)
	if !slices.ContainsFunc(must(f.admin.ConfigStatus(ctx)).Nodes, func(n p.ConfigNode) bool { return !n.Current && !n.Online }) {
		t.Fatal("实例失联未显示")
	}
	guest, _ := f.login("19900111342")
	_, e := guest.ConfigStatus(ctx)
	wantCode(t, e, "forbidden")
}
func TestPersonalSettings(t *testing.T) {
	f := start(t)
	a := f.admin
	pref := must(a.SiteFeatures(ctx)).Preferences
	pref.Tabs = true
	pref.Layout = "wide"
	pref.HiddenColumns = []string{"users.created", "directory.access"}
	pref.NumberFormat = "fr-FR"
	pref.Homepage = "roles"
	pref = must(a.SavePreferences(ctx, pref))
	v := must(a.SiteFeatures(ctx)).Preferences
	if !v.Tabs || v.Layout != "wide" || !slices.Equal(v.HiddenColumns, pref.HiddenColumns) || v.Homepage != "roles" || v.NumberFormat != "fr-FR" {
		t.Fatal(v)
	}
	bad := pref
	bad.Homepage = "unknown"
	_, e := a.SavePreferences(ctx, bad)
	wantCode(t, e, "invalid_input")
	bad = pref
	bad.HiddenColumns = []string{"users.action"}
	_, e = a.SavePreferences(ctx, bad)
	wantCode(t, e, "invalid_input")
	guest, _ := f.login("19900102030")
	other := must(guest.SiteFeatures(ctx)).Preferences
	other.Homepage = pref.Homepage
	_, e = guest.SavePreferences(ctx, other)
	wantCode(t, e, "invalid_input")
}
