// Package project 从明确的源文件清单导出可单独编译的应用。
package project

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/platform"
)

//go:embed sources.txt
var files string

var modulePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*(/[a-zA-Z0-9][a-zA-Z0-9_.-]*)*$`)

func read(root, path string) ([]byte, error) {
	if !fs.ValidPath(path) || strings.Contains(path, `\`) {
		return nil, errors.New("源码清单含无效路径")
	}
	file := filepath.Join(root, filepath.FromSlash(path))
	real, err := filepath.EvalSymlinks(file)
	if err != nil || real != file {
		return nil, fmt.Errorf("缺失或非普通源码 %s", path)
	}
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("源码不是普通文件 %s", path)
	}
	return os.ReadFile(file)
}
func Export(source, out, preset, module string) error {
	return ExportProfile(source, out, preset, module, "")
}
func ExportProfile(source, out, preset, module, profile string) error {
	if profile != "" && preset != "system" {
		return errors.New("仅 system 项目可以指定模块，请检查模块列表")
	}
	if preset != "minimal" && preset != "service" && preset != "system" {
		return errors.New("请选择 minimal、service 或 system")
	}
	if !modulePattern.MatchString(module) || strings.HasSuffix(module, ".") || strings.Contains(module, "..") || strings.Contains(module, "./") || module == "std" || module == "cmd" || len(module) > 192 {
		return errors.New("模块名无效")
	}
	if source == "" || out == "" {
		return errors.New("请指定项目源码和目标目录")
	}
	src, err := filepath.Abs(source)
	if err != nil {
		return err
	}
	src, err = filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	dst, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dst))
	if err != nil {
		return err
	}
	dst = filepath.Join(parent, filepath.Base(dst))
	if _, err = os.Lstat(dst); !os.IsNotExist(err) {
		return errors.New("请选择尚不存在的新目录")
	}
	if rel, err := filepath.Rel(src, dst); err != nil || filepath.IsLocal(rel) {
		return errors.New("请将新项目放在源码目录外")
	}
	mod, err := read(src, "server/go.mod")
	if err != nil {
		return err
	}
	first, _, _ := strings.Cut(string(mod), "\n")
	origin, ok := strings.CutPrefix(first, "module ")
	if !ok || !modulePattern.MatchString(origin) {
		return errors.New("无法识别原模块名")
	}
	stage, err := os.MkdirTemp(parent, ".kit-export-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	write := func(name string, data []byte) error {
		target := filepath.Join(stage, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0644)
	}
	for _, item := range strings.Fields(files) {
		name := item
		if preset != "system" {
			switch {
			case item == "examples/"+preset+"/main.go":
				name = "server/cmd/api/main.go"
			case item == ".gitignore", item == ".gitattributes", item == "LICENSE", item == "NOTICE":
			case strings.HasPrefix(item, "server/pkg/app/"), strings.HasPrefix(item, "server/pkg/httpkit/"), item == "server/pkg/cluster/headers.go":
			case preset == "service" && (strings.HasPrefix(item, "server/pkg/cluster/") || strings.HasPrefix(item, "server/pkg/telemetry/") || strings.HasPrefix(item, "server/pkg/queue/") ||
				item == "examples/cluster/main.go" || item == "examples/telemetry/main.go" || item == "docs/services.md" || item == "docs/observability.md"):
			default:
				continue
			}
		}
		data, e := read(src, item)
		if e != nil {
			return e
		}
		switch {
		case name == "server/internal/assembly/modules.txt":
			// 项目私有插件不在模板源码清单内。解析源项目默认值和显式指定的配置时都只允许内置模块。
			if profile == "" {
				profile = strings.TrimSpace(string(data))
			}
			keys, _, err := platform.ModulePlan(profile, nil)
			if err != nil {
				return fmt.Errorf("导出模板只包含内置模块，请用 -modules core 或内置模块列表: %w", err)
			}
			data = []byte(platform.ModuleProfile(keys) + "\n")
		case name == "examples/gin-gorm/go.mod", name == "extensions/drivers/go.mod":
			data = bytes.ReplaceAll(data, []byte(origin+" "), []byte(module+" "))
		case name == "server/go.mod":
			data = bytes.Replace(data, []byte(first+"\n"), []byte("module "+module+"\n"), 1)
		case strings.HasSuffix(name, ".go") || strings.HasSuffix(name, ".tmpl") || strings.HasSuffix(name, ".md"):
			for _, prefix := range []string{"/pkg/", "/internal/", "/generated/"} {
				data = bytes.ReplaceAll(data, []byte(origin+prefix), []byte(module+prefix))
			}
		}
		if err = write(name, data); err != nil {
			return err
		}
	}
	if preset != "system" {
		if err = write("server/go.mod", []byte("module "+module+"\n\ngo 1.23.0\n")); err != nil {
			return err
		}
		guide := "# " + module + "\n\n进入 `server`，执行 `go test ./...` 和 `go run ./cmd/api`。存活和就绪检查分别访问 `/livez` 和 `/readyz`。\n"
		if preset == "minimal" {
			guide += "\n访问 `http://127.0.0.1:8080/v1/hello/world`。\n"
		} else {
			guide += "\n访问 `http://127.0.0.1:8080/v1/status`。可分别启动 `go run ./cmd/api -addr 127.0.0.1:8081 -name a` 和 `go run ./cmd/api -addr 127.0.0.1:8082 -name b`，再用 `go run ./cmd/api -upstream http://127.0.0.1:8081,http://127.0.0.1:8082` 进行轮询。详见 [服务调用](docs/services.md) 和 [可观测性](docs/observability.md)。\n"
		}
		if err = write("README.md", []byte(guide)); err != nil {
			return err
		}
	}
	if _, err = os.Lstat(dst); !os.IsNotExist(err) {
		return errors.New("输出目录已被占用")
	}
	return os.Rename(stage, dst)
}
