package platform

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestStartupSettings(t *testing.T) {
	project, root := testWorkspace(t)
	path := filepath.Join(root, "server/internal/assembly/modules.txt")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("all\n")
	f := start(t, func(cfg *Config) {
		cfg.Modules = []string{}
		cfg.Project = project
		cfg.Plugins = []Plugin{{Key: "library", Title: "图书", Version: "1", Requires: []string{"auditplus"}}}
	})
	ordinary, _ := f.login("19900000003")
	_, err := ordinary.StartupModules(ctx)
	wantCode(t, err, "forbidden")
	opts := must(f.admin.StartupModules(ctx))
	if opts.Active != "core" || !opts.Project || opts.Defaults == nil || opts.Defaults.Profile != "all" || !slices.ContainsFunc(opts.Items, func(v p.ModuleInfo) bool { return v.Key == "library" && !v.Enabled }) {
		t.Fatal("项目和运行设置未分开")
	}
	in := *opts.Defaults
	in.Profile = "library"
	_, err = ordinary.SetStartupModules(ctx, in)
	wantCode(t, err, "forbidden")
	for _, value := range []string{"bad_plugin", "   ", "articles,core"} {
		bad := in
		bad.Profile = value
		_, err = f.admin.SetStartupModules(ctx, bad)
		wantCode(t, err, "invalid_modules")
	}
	saved := must(f.admin.SetStartupModules(ctx, in))
	if saved.Profile != "auditplus,gateway,library" || saved.Fingerprint == in.Fingerprint {
		t.Fatal("未补齐依赖", saved.Profile)
	}
	after := must(f.admin.StartupModules(ctx))
	if *after.Defaults != saved || after.Active != "core" || f.app.cfg.active["gateway"] {
		t.Fatal("意外改变了当前进程")
	}
	_, err = f.admin.SetStartupModules(ctx, in)
	wantCode(t, err, "startup_changed")
	write("articles\n")
	_, err = f.admin.SetStartupModules(ctx, saved)
	wantCode(t, err, "startup_changed")
	if data := must(os.ReadFile(path)); string(data) != "articles\n" {
		t.Fatal("未保留手工改动")
	}
	write("not_a_compiled_plugin\n")
	if must(f.admin.StartupModules(ctx)).Defaults != nil {
		t.Fatal("不应返回未解析的项目文件")
	}
}

func TestStartupSettingsBoundaries(t *testing.T) {
	f := start(t, func(cfg *Config) { cfg.Modules = []string{} })
	if got := must(f.admin.StartupModules(ctx)); got.Project || got.Defaults != nil || len(got.Items) == 0 {
		t.Fatal("预览不应要求项目")
	}
	for _, op := range Operations() {
		if op.Name != "StartupModules" && op.Name != "SetStartupModules" {
			continue
		}
		if Embedded(op) || (&Server{cfg: Config{Mode: Single}}).mounted(op) || f.app.mounted(op) != (op.Name == "StartupModules") {
			t.Fatalf("开发入口挂载错误 %s", op.Name)
		}
	}
}

func TestStartupSettingsRollback(t *testing.T) {
	project, root := testWorkspace(t)
	file := filepath.Join(root, "server/internal/assembly/modules.txt")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("core\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f := start(t, func(cfg *Config) { cfg.Project = project; cfg.Modules = []string{} })
	in := *must(f.admin.StartupModules(ctx)).Defaults
	in.Profile = "articles"
	f.app.publisher = func(*request, *sql.Tx, string, string) error { return errors.New("test audit failure") }
	if _, err := f.admin.SetStartupModules(ctx, in); err == nil {
		t.Fatal("审计失败仍然保存")
	}
	if data := must(os.ReadFile(file)); string(data) != "core\n" {
		t.Fatal("事务失败未撤回")
	}
}

func TestStartupSettingsConcurrent(t *testing.T) {
	project, root := testWorkspace(t)
	file := filepath.Join(root, "server/internal/assembly/modules.txt")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("core\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f := start(t, func(cfg *Config) { cfg.Project = project; cfg.Modules = []string{} })
	// 同一开发者从两个浏览器标签读取同一版配置。
	first := *must(f.admin.StartupModules(ctx)).Defaults
	other := *must(f.admin.StartupModules(ctx)).Defaults
	first.Profile = "articles"
	other.Profile = "organization"
	type result struct {
		saved p.ModuleDefaults
		err   error
	}
	results := make(chan result, 2)
	for _, in := range []p.ModuleDefaults{first, other} {
		go func() {
			saved, err := f.admin.SetStartupModules(ctx, in)
			results <- result{saved, err}
		}()
	}
	winner, conflict := <-results, <-results
	if winner.err != nil {
		winner, conflict = conflict, winner
	}
	if winner.err != nil || conflict.err == nil {
		t.Fatal("同时保存应只有一次成功", winner.err, conflict.err)
	}
	wantCode(t, conflict.err, "startup_changed")
	after := must(f.admin.StartupModules(ctx))
	if after.Defaults == nil || *after.Defaults != winner.saved || string(must(os.ReadFile(file))) != winner.saved.Profile+"\n" {
		t.Fatal("保存结果与项目不一致")
	}
}
