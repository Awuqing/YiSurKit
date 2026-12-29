package codegen

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 仅在测试中编译下列固定样例。生产的 Preview 和 Archive 不调用外部程序。
func TestGeneratedResources(t *testing.T) {
	if testing.Short() {
		t.Skip("短测试跳过生成包的独立编译")
	}
	wide := Spec{Name: "wide", Title: "宽表"}
	for i := 0; i < maxFields; i++ {
		wide.Fields = append(wide.Fields, Field{Name: fmt.Sprintf("slot%d", i), Label: "条目", Kind: "text", MaxLength: 1, Searchable: true})
	}
	bound := example()
	bound.Name = "inventory"
	bound.Table = "warehouse"
	bound.Parent = "kit_resources"
	bound.Fields[0].Multiline = true
	bound.Fields[0].MaxLength = 0
	bound.Fields[1].Hidden = true
	packages := make(map[string][]byte)
	linked := example()
	linked.Name = "linked"
	linked.Constants = []TemplateConstant{{Key: "region", Value: "北区"}}
	linked.Relations = []Relation{{Key: "lines", Kind: "many", Label: "明细", Target: "inventory", Field: "product_id"}}
	linked.BaseFields = len(linked.Fields)
	linked.Fields = append(linked.Fields, Field{Name: "remark", Label: "附注", Kind: "text"})
	for _, s := range []Spec{example(), bound, linked, {Name: "flags", Title: "状态", Fields: []Field{{Name: "enabled", Kind: "boolean", Label: "启用"}}}, wide} {
		archive, err := Archive(s)
		if err != nil {
			t.Fatal(err)
		}
		packages[s.Name] = archive
	}
	VerifyPackages(t, packages, nil, "")
}

// VerifyPackages 供同包与外部包测试复用，避免 codegen 在生产代码里引入 platform。
func VerifyPackages(t *testing.T, packages map[string][]byte, opts *storage.Options, databaseTest string) {
	t.Helper()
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
	// 连同宿主一起编译，防止只验证 CRUD 而漏掉扩展注册或 go:embed 的文件。
	err := filepath.WalkDir("..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.Type().IsRegular() || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		switch filepath.Ext(path) {
		case ".go", ".sql", ".tmpl":
			rel, err := filepath.Rel("..", path)
			if err != nil {
				return err
			}
			copyFile(path, filepath.Join(dir, "pkg", rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for module, archive := range packages {
		if !validModule(module) {
			t.Fatal("验收模块名不合法")
		}
		reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(dir, "generated", module)
		if err = os.MkdirAll(target, 0700); err != nil {
			t.Fatal(err)
		}
		names := []string{"spec.json", "resource.go", "resource_test.go", "extension.go", "extension_test.go", "permissions_test.go"}
		if _, err := fs.Stat(reader, "server/generated/"+module+"/migration.sql"); err == nil {
			names = append(names, "migration.sql", "migration.mysql.sql", "migration.postgres.sql")
		}
		for _, name := range names {
			f, err := reader.Open("server/generated/" + module + "/" + name)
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
		if opts != nil {
			if err = os.WriteFile(filepath.Join(target, "database_test.go"), []byte(databaseTest), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	cmd := exec.Command("go", "test", "-count=1", "-mod=readonly", "./generated/...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOTOOLCHAIN=local")
	if opts != nil {
		cmd.Env = append(cmd.Env, "YISURKIT_CODEGEN_TEST_DRIVER="+string(opts.Driver), "YISURKIT_CODEGEN_TEST_DSN="+opts.DSN)
	}
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("生成模块验收失败 %v\n%s", err, data)
	}
}
