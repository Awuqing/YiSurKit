package codegen

import (
	"os"
	"testing"
)

func TestStartupProfilePublication(t *testing.T) {
	p := testProject(t)
	file := p.file(startupPath)
	original := "articles, gateway\r\n"
	putSource(t, file, original)
	v, key, e := p.StartupProfile()
	if e != nil || v != "articles, gateway" || key == "" {
		t.Fatal(v, e)
	}
	for _, value := range []string{"", "articles,", "articles\ncore", "A", "../gateway", "core=1", "articles / gateway"} {
		if _, _, e := p.SetStartupProfile(value, key); e == nil {
			t.Fatalf("接受了非标识 %q", value)
		}
	}
	_, finish, e := p.SetStartupProfile("core", key)
	if e != nil {
		t.Fatal(e)
	}
	if e = finish(false); e != nil {
		t.Fatal(e)
	}
	if raw, e := os.ReadFile(file); e != nil || string(raw) != original {
		t.Fatal("未按原字节恢复", e)
	}
	next, finish, e := p.SetStartupProfile("core", key)
	if e != nil || key == next {
		t.Fatal("更新失败", e)
	}
	if e = finish(true); e != nil {
		t.Fatal(e)
	}
	if _, _, e = p.SetStartupProfile("all", key); e == nil {
		t.Fatal("旧页面覆盖了新配置")
	}
	if v, key, e = p.StartupProfile(); e != nil || v != "core" || key != next {
		t.Fatal("读取已发布内容失败", e)
	}
	if e = os.WriteFile(file, []byte("all\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, e = p.SetStartupProfile("articles", next); e == nil {
		t.Fatal("覆盖了编辑器改动")
	}
}

func TestStartupProfileFixedFile(t *testing.T) {
	p := testProject(t)
	file := p.file(startupPath)
	real := file + ".other"
	putSource(t, real, "core\n")
	if e := os.Symlink(real, file); e != nil {
		t.Skip("当前系统不支持符号链接")
	}
	if _, _, e := p.StartupProfile(); e == nil {
		t.Fatal("读取了软链接")
	}
	if _, _, e := p.SetStartupProfile("all", startupFingerprint("core\n")); e == nil {
		t.Fatal("替换了软链接")
	}
	if raw, e := os.ReadFile(real); e != nil || string(raw) != "core\n" {
		t.Fatal("改动了外部文件", e)
	}
}
