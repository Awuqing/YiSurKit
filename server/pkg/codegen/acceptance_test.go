package codegen

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 仅在测试中编译下列固定样例。生产的 Preview 和 Archive 不调用外部程序。
func TestGeneratedResources(t *testing.T) {
	if testing.Short() {
		t.Skip("短测试跳过生成包的独立编译")
	}
	dir := t.TempDir()
	copyFile := func(src, dst string) {
		t.Helper()
		data, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(dst, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		copyFile(filepath.Join("../..", name), filepath.Join(dir, name))
	}
	files, err := os.ReadDir("../storage")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range files {
		name := entry.Name()
		if entry.Type().IsRegular() && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			copyFile(filepath.Join("../storage", name), filepath.Join(dir, "pkg/storage", name))
		}
	}
	wide := Spec{Name: "wide", Title: "宽表"}
	for i := 0; i < maxFields; i++ {
		wide.Fields = append(wide.Fields, Field{Name: fmt.Sprintf("slot%d", i), Label: "条目", Kind: "text", MaxLength: 1, Searchable: true})
	}
	for _, s := range []Spec{example(), {Name: "flags", Title: "状态", Fields: []Field{{Name: "enabled", Kind: "boolean", Label: "启用"}}}, wide} {
		archive, err := Archive(s)
		if err != nil {
			t.Fatal(err)
		}
		reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(dir, "generated", s.Name)
		if err = os.MkdirAll(target, 0700); err != nil {
			t.Fatal(err)
		}
		// 测试基础 CRUD 仅需要标准库和 storage。扩展桥接由宿主单独验证。
		for _, name := range []string{"resource.go", "resource_test.go", "migration.sql"} {
			f, err := reader.Open("server/generated/" + s.Name + "/" + name)
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(f)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(target, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	cmd := exec.Command("go", "test", "-count=1", "-mod=readonly", "./generated/...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOTOOLCHAIN=local")
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("生成模块验收失败 %v\n%s", err, data)
	}
}
