package codegen

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
)

func TestPluginProject(t *testing.T) {
	p := testProject(t)
	putSource(t, p.file("server/internal/assembly/assembly.go"), "package assembly\n")
	name := "work_notes"
	for _, key := range []string{"kit", "x/..", "all", "core", "work-copy", "../notes"} {
		if _, err := p.InstallPlugin(key, "模块"); err == nil {
			t.Errorf("接受非法名称 %s", key)
		}
	}
	preview, err := PluginPreview(name, "工作便笺")
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Files) != 3 || !strings.Contains(preview.Files[0].Content, "ReadWorkNotesNote") {
		t.Fatal("模板内容异常")
	}
	for _, file := range preview.Files {
		assertAbsent(t, p.file(file.Path))
	}
	out, err := p.InstallPlugin(name, "工作便笺")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.InstallPlugin(name, "其他"); !errors.Is(err, fs.ErrExist) {
		t.Fatal("覆盖已有插件", err)
	}
	for _, f := range out.Files {
		data, err := os.ReadFile(p.file(f.Path))
		if err != nil || string(data) != f.Content {
			t.Fatal("插件内容有变动", f.Path, err)
		}
	}
	putSource(t, p.file("web/src/plugins/reserved/index.tsx"), "// 保留")
	if _, err = p.InstallPlugin("reserved", "同名用户目录"); !errors.Is(err, fs.ErrExist) {
		t.Fatal("未拒绝已有目录", err)
	}
	assertAbsent(t, p.file("server/internal/plugins/reserved"))
	assertAbsent(t, p.file("server/internal/assembly/plugin_reserved.go"))
}

func TestPluginLink(t *testing.T) {
	project := testProject(t)
	putSource(t, project.file("server/internal/assembly/assembly.go"), "package assembly\n")
	putSource(t, project.file(startupPath), "core\n")
	v, err := project.InstallPlugin("work_notes", "工作便笺")
	if err != nil {
		t.Fatal(err)
	}
	path := v.Files[2].Path
	original := v.Files[2].Content
	if err = project.LinkPlugin("work_notes", false); err != nil {
		t.Fatal(err)
	}
	if next, err := project.read(path); err != nil || strings.Contains(string(next), "feature.New") {
		t.Fatal("未解除注册", err)
	}
	if err = project.LinkPlugin("work_notes", true); err != nil {
		t.Fatal(err)
	}
	if back, err := project.read(path); err != nil || string(back) != original {
		t.Fatal("注册内容有变", err)
	}
	if err = os.WriteFile(project.file(startupPath), []byte("gateway,work_notes\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if project.LinkPlugin("work_notes", false) == nil {
		t.Fatal("允许卸载仍被启动清单引用的注册")
	}
	if err = os.WriteFile(project.file(startupPath), []byte("core\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(project.file(path), []byte(original+"// 自定义\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(project.LinkPlugin("work_notes", false), errChanged) {
		t.Fatal("覆盖自定义注册内容")
	}
	if project.LinkPlugin("../x", false) == nil {
		t.Fatal("接受非法路径")
	}
}
