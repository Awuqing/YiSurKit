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
