package codegen

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func putSource(t *testing.T, file, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
}

func testProject(t *testing.T) *Project {
	t.Helper()
	root := t.TempDir()
	module := strings.TrimSuffix("github.com/Awuqing/YiSurKit/server/pkg/codegen", "/pkg/codegen")
	putSource(t, filepath.Join(root, "server/go.mod"), "module "+module+"\r\n\r\ngo 1.23.0\r\n")
	putSource(t, filepath.Join(root, "server/cmd/kit/serve.go"), "package main\n")
	putSource(t, filepath.Join(root, "web/src/Generated.tsx"), "export {}\n")
	p, err := OpenProject(root)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func assertAbsent(t *testing.T, file string) {
	t.Helper()
	if _, err := os.Lstat(file); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("不应留下 %s：%v", file, err)
	}
}

func TestProjectInstallAndRestart(t *testing.T) {
	p := testProject(t)
	putSource(t, p.file("server/generated/unrelated/spec.json"), "无注册文件的旧目录")
	first, second := example(), example()
	second.Name, second.Table, second.Parent = "stock_items", "products", "stock"
	second.Fields[0].Multiline, second.Fields[2].Hidden = true, true
	for _, spec := range []Spec{first, second} {
		if _, err := p.Install(spec); err != nil {
			t.Fatal(err)
		}
		want, err := Preview(spec)
		if err != nil {
			t.Fatal(err)
		}
		for _, source := range want.Files {
			if data, err := os.ReadFile(p.file(source.Path)); err != nil || string(data) != source.Content {
				t.Fatalf("写入内容与预览不一致 %s：%v", source.Path, err)
			}
		}
	}
	assertAbsent(t, p.file("server/generated/stock_items/migration.sql"))
	putSource(t, p.file("web/src/generated/sample_items/index.tsx"), "export default function Page() {}")
	reopened, err := OpenProject(p.root)
	if err != nil {
		t.Fatal(err)
	}
	if modules, err := reopened.Modules(); err != nil || !reflect.DeepEqual(modules, []Spec{first, second}) {
		t.Fatalf("重启读取不一致 %+v %v", modules, err)
	}
}

func TestProjectExclusiveCreateAndRollback(t *testing.T) {
	p := testProject(t)
	spec := example()
	type outcome struct {
		undo func() error
		err  error
	}
	done := make(chan outcome, 4)
	for range cap(done) {
		go func() {
			undo, err := p.Install(spec)
			done <- outcome{undo, err}
		}()
	}
	var rollback func() error
	for range cap(done) {
		result := <-done
		if result.err == nil && rollback == nil {
			rollback = result.undo
		} else if !errors.Is(result.err, fs.ErrExist) || result.undo != nil {
			t.Fatal("同名模块只允许安装一次", result.err)
		}
	}
	if rollback == nil || rollback() != nil {
		t.Fatal("未正确撤回新建模块")
	}
	for _, path := range []string{"server/generated", "web/src/generated", registration(spec.Name)} {
		assertAbsent(t, p.file(path))
	}
	undo, err := p.Install(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := rollback(); err != nil {
		t.Fatal(err)
	}
	if modules, err := p.Modules(); err != nil || len(modules) != 1 {
		t.Fatal("旧回滚操作不应影响再次安装", err)
	}
	other := example()
	other.Name = "another"
	if _, err := p.Install(other); err != nil {
		t.Fatal(err)
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	if modules, err := p.Modules(); err != nil || !reflect.DeepEqual(modules, []Spec{other}) {
		t.Fatal("撤回先安装的模块不应清理被其他模块复用的目录", err)
	}
}

func TestProjectPreservesChanges(t *testing.T) {
	p := testProject(t)
	file := p.file("web/src/generated/sample_items/index.tsx")
	putSource(t, file, "existing")
	if _, err := p.Install(example()); !errors.Is(err, fs.ErrExist) {
		t.Fatal("应拒绝覆盖已存在的前端目录", err)
	}
	assertAbsent(t, p.file("server/generated"))
	assertAbsent(t, p.file(registration(example().Name)))
	if data, err := os.ReadFile(file); err != nil || string(data) != "existing" {
		t.Fatal("修改了已有文件", err)
	}

	p = testProject(t)
	rollback, err := p.Install(example())
	if err != nil {
		t.Fatal(err)
	}
	edited := p.file("server/generated/sample_items/resource.go")
	replaced := p.file("web/src/generated/sample_items/index.tsx")
	data, err := os.ReadFile(replaced)
	if err != nil {
		t.Fatal(err)
	}
	putSource(t, edited, "edited")
	if err = os.Rename(replaced, replaced+".orig"); err != nil {
		t.Fatal(err)
	}
	putSource(t, replaced, string(data))
	if err = rollback(); !errors.Is(err, errChanged) {
		t.Fatal("应提醒检查用户修改", err)
	}
	for name, want := range map[string]string{edited: "edited", replaced: string(data), replaced + ".orig": string(data)} {
		if content, err := os.ReadFile(name); err != nil || string(content) != want {
			t.Fatal("误删用户修改", name, err)
		}
	}
	assertAbsent(t, p.file(registration(example().Name)))
	assertAbsent(t, p.file("server/generated/sample_items/spec.json"))
}

func TestProjectRejectsInvalidSource(t *testing.T) {
	for _, root := range []string{"", t.TempDir()} {
		if _, err := OpenProject(root); err == nil {
			t.Fatal("不得自动推断项目路径")
		}
	}
	p := testProject(t)
	bad := example()
	bad.Name = "../escape"
	if _, err := p.Install(bad); err == nil {
		t.Fatal("拒绝目录穿越")
	}
	putSource(t, p.file("server/go.mod"), "module example.invalid/other\n")
	if _, err := OpenProject(p.root); err == nil {
		t.Fatal("拒绝不同模块")
	}
	if _, err := p.Install(example()); err == nil {
		t.Fatal("项目变更后不能写入")
	}
	assertAbsent(t, p.file("server/generated"))
}

func TestProjectRejectsBrokenModules(t *testing.T) {
	for _, name := range []string{
		"server/generated/sample_items/spec.json", "web/src/generated/sample_items/client.ts", registration(example().Name),
	} {
		t.Run(name, func(t *testing.T) {
			p := testProject(t)
			if _, err := p.Install(example()); err != nil {
				t.Fatal(err)
			}
			switch filepath.Ext(name) {
			case ".json":
				spec := example()
				spec.Name = "different"
				putSource(t, p.file(name), asJSON(spec))
			case ".go":
				putSource(t, p.file(name), "package main\n")
			default:
				if err := os.Remove(p.file(name)); err != nil {
					t.Fatal(err)
				}
			}
			if modules, err := p.Modules(); err == nil || len(modules) != 0 {
				t.Fatal("不得加载不完整或注册错误的模块")
			}
		})
	}
}

func TestProjectRejectsMalformedSpec(t *testing.T) {
	p := testProject(t)
	spec := example()
	if _, err := p.Install(spec); err != nil {
		t.Fatal(err)
	}
	body := asJSON(spec)
	for _, data := range []string{
		body + "{}",
		"{\"name\":\"other\"," + body[1:],
		"{\"unknown\":true," + body[1:],
		strings.Replace(body, "display_name", "../outside", 1),
	} {
		putSource(t, p.file("server/generated/sample_items/spec.json"), data)
		if modules, err := p.Modules(); err == nil || len(modules) != 0 {
			t.Fatal("不得按无效配置加载模块")
		}
	}
}

func TestProjectRejectsSymlinks(t *testing.T) {
	p := testProject(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, p.file("web/src/generated")); err != nil {
		t.Skip("当前系统不支持创建符号链接", err)
	}
	if _, err := p.Install(example()); err == nil {
		t.Fatal("拒绝向项目外写入")
	}
	assertAbsent(t, filepath.Join(outside, "sample_items"))
	assertAbsent(t, p.file("server/generated"))

	p = testProject(t)
	rollback, err := p.Install(example())
	if err != nil {
		t.Fatal(err)
	}
	dir := p.file("server/generated/sample_items")
	if err := os.Rename(dir, dir+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir+".moved", dir); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Modules(); err == nil {
		t.Fatal("不得从符号链接读取模块")
	}
	if err := rollback(); !errors.Is(err, errChanged) {
		t.Fatal("应拒绝跟随符号链接撤回文件", err)
	}
	if _, err := os.Stat(filepath.Join(dir+".moved", "spec.json")); err != nil {
		t.Fatal("误删已移动目录中的文件", err)
	}
}
