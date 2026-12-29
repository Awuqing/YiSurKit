package project

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStandalone(t *testing.T) {
	for _, preset := range []string{"minimal", "service", "system"} {
		t.Run(preset, func(t *testing.T) {
			dst := filepath.Join(t.TempDir(), "sample")
			profile := ""
			if preset == "system" {
				profile = "all"
			}
			if err := ExportProfile("../../..", dst, preset, "example.org/sample", profile); err != nil {
				t.Fatal(err)
			}
			check := func(file string, exists bool) {
				t.Helper()
				_, err := os.Stat(filepath.Join(dst, file))
				if exists && err != nil || !exists && !os.IsNotExist(err) {
					t.Errorf("意外的导出结果 %s %v", file, err)
				}
			}
			for _, name := range []string{"LICENSE", "NOTICE", ".gitattributes"} {
				want, err := os.ReadFile(filepath.Join("../../..", name))
				if err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(filepath.Join(dst, name))
				if err != nil || len(want) == 0 || !bytes.Equal(got, want) {
					t.Errorf("%s 未原样导出，读取错误 %v", name, err)
				}
			}
			check("server/pkg/app/app.go", true)
			check("server/cmd/api/main.go", preset != "system")
			check("server/cmd/kit/main.go", preset == "system")
			check("server/pkg/cluster/client.go", preset != "minimal")
			check("server/pkg/telemetry/collector.go", preset != "minimal")
			check("examples/telemetry/main.go", preset != "minimal")
			check("server/pkg/outbox/queue.go", preset == "system")
			check("server/pkg/redisqueue/queue.go", preset == "system")
			check("server/pkg/queue/queue.go", preset != "minimal")
			check("server/pkg/cache/backend.go", preset == "system")
			check("server/pkg/platform/schema.sql", preset == "system")
			check("server/pkg/storage/application.go", preset == "system")
			for _, driver := range []string{"mysql", "postgres"} {
				check("server/pkg/platform/identity."+driver+".sql", preset == "system")
				check("server/pkg/platform/schema."+driver+".sql", preset == "system")
				check("server/pkg/codegen/templates/migration."+driver+".sql.tmpl", preset == "system")
			}
			for _, file := range []string{
				"server/pkg/access/recipients.go", "server/pkg/content/article.go",
				"server/pkg/exchange/workbook.go", "server/pkg/maintenance/archive.go",
				"server/pkg/platform/generator.go", "server/pkg/codegen/project.go",
				"server/pkg/codegen/templates/module.go.tmpl", "web/src/generator/Access.tsx",
				"web/src/modules/Live.tsx", "web/src/modules/Resource.tsx", "web/src/modules/client.ts",
				"web/e2e/generator.spec.ts", "web/e2e/seed.go",
				"web/e2e/plugin.spec.ts", "extensions/drivers/go.mod", "examples/gin-gorm/go.mod", "server/pkg/platform/plugins.go",
			} {
				check(file, preset == "system")
			}
			check("web/embed.cjs", preset == "system")
			check("web/src/system/Navigation.tsx", preset == "system")
			check("web/package.json", preset == "system")
			for _, file := range []string{"web/node_modules", "server/bin", "server/data", ".git", ".env", "web/dist"} {
				check(file, false)
			}
			data, err := os.ReadFile(filepath.Join(dst, "server/go.mod"))
			if err != nil || !strings.HasPrefix(string(data), "module example.org/sample\n") || preset != "system" && strings.Contains(string(data), "require") {
				t.Fatal("模块不匹配")
			}
			if err = Export("../../..", dst, preset, "example.org/sample"); err == nil {
				t.Fatal("不应覆盖已有目录")
			}
		})
	}
}
func TestSourceBoundary(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink("../../..", filepath.Join(dir, "outside")); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"../outside", ".", "outside"} {
		if _, e := read(dir, v); e == nil {
			t.Errorf("允许非普通文件 %q", v)
		}
	}
	for _, v := range []string{"../sample", "example.org/demo\nrequire", "/tmp", "foo//bar"} {
		if e := Export("../../..", filepath.Join(dir, "sample"), "system", v); e == nil {
			t.Error("非法模块名", v)
		}
	}
}
func TestExportProfile(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "sample")
	if err := ExportProfile("../../..", dst, "minimal", "example.org/sample", "core"); err == nil {
		t.Fatal("无管理后台的项目不能指定模块")
	}
	if err := ExportProfile("../../..", dst, "system", "example.org/sample", "private_plugin"); err == nil {
		t.Fatal("导出清单不会带走项目私有插件，不能保留无法加载的模块标识")
	}
	if err := ExportProfile("../../..", dst, "system", "example.org/sample", "gateway,articles,articles"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dst, "server/internal/assembly/modules.txt"))
	if err != nil || string(data) != "articles,gateway\n" {
		t.Fatal("未保留默认模块", err)
	}
	for _, file := range []string{"server/pkg/platform/articles.go", "web/src/features/articles/index.tsx", "server/cmd/kitbackup/main.go", ".air.toml"} {
		if _, err := os.Stat(filepath.Join(dst, file)); err != nil {
			t.Fatal(err)
		}
	}
}
