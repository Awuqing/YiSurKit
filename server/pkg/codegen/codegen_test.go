package codegen

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func example() Spec {
	return Spec{Name: "sample_items", Title: "样例", Fields: []Field{
		{Name: "display_name", Label: "显示名称", Kind: "text", Required: true, Unique: true, MaxLength: 30, Searchable: true},
		{Name: "quantity", Label: "数量", Kind: "integer", Required: true},
		{Name: "ratio", Label: "比值", Kind: "decimal"},
		{Name: "active", Label: "启用", Kind: "boolean", Required: true},
		{Name: "due_date", Label: "日期", Kind: "date", Searchable: true},
	}}
}

func TestPreviewAndArchive(t *testing.T) {
	s := example()
	s.Title = "示例 \" [[.Name]] <div> & `"
	s.Fields[0].Label = "a\"b '<script>[[.Name]]"
	preview, err := Preview(s)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Route != "/v1/generated/sample_items" || len(preview.Permissions) != 4 || preview.Permissions[0] != "generated.sample_items.read" || preview.Filename != "sample_items.zip" {
		t.Fatal("路由或权限不一致")
	}
	data, err := Archive(s)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Archive(s)
	if err != nil || !bytes.Equal(data, second) {
		t.Fatal("相同输入应生成相同内容")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if len(z.File) != len(preview.Files) {
		t.Fatal("文件数不一致")
	}
	seen := map[string]bool{}
	for i, entry := range z.File {
		file := preview.Files[i]
		if entry.Name != file.Path || !filepath.IsLocal(entry.Name) || strings.Contains(entry.Name, "..") || strings.Contains(entry.Name, "\\") || seen[entry.Name] {
			t.Fatal(entry.Name)
		}
		seen[entry.Name] = true
		r, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(r)
		r.Close()
		if err != nil || string(content) != file.Content {
			t.Fatal("预览与归档不一致")
		}
		if strings.HasSuffix(file.Path, ".go") {
			if _, err := parser.ParseFile(token.NewFileSet(), file.Path, content, parser.AllErrors); err != nil {
				t.Fatal(err)
			}
		}
		if strings.HasSuffix(file.Path, ".json") && !json.Valid(content) {
			t.Fatal("JSON 格式异常")
		}
		if strings.HasSuffix(file.Path, ".sql") && (strings.Contains(file.Content, s.Title) || strings.Contains(file.Content, s.Fields[0].Label)) {
			t.Fatal("SQL 不使用显示文本")
		}
		if strings.HasPrefix(file.Path, "web/") && strings.Contains(file.Content, "<script>") {
			t.Fatal("标签需要转义")
		}
	}
	for _, name := range []string{"resource.go", "resource_test.go", "extension.go", "menu.json", "migration.sql", "migration.mysql.sql", "migration.postgres.sql", "spec.json", "openapi.json"} {
		if !seen["server/generated/sample_items/"+name] {
			t.Fatalf("缺少 %s", name)
		}
	}
	for _, name := range []string{"client.ts", "index.tsx"} {
		if !seen["web/src/generated/sample_items/"+name] {
			t.Fatalf("缺少 %s", name)
		}
	}
}

func TestRejectUnsafeSpecs(t *testing.T) {
	for _, name := range []string{"../root", "/tmp", "bad\\file", "a..b", "sqlite_sequence", "con", "kit_users", "a;drop", "test\nfoo", "new-field", "a__b", "a_", "Aa", "x_1", strings.Repeat("x", 41)} {
		s := example()
		s.Name = name
		if Filename(s) != "generated.zip" {
			t.Errorf("不安全的文件名 %q", name)
		}
		if v, err := Archive(s); err == nil || v != nil {
			t.Errorf("模块标识 %q 未被拒绝", name)
		}
	}
	for _, tc := range []struct {
		code   string
		change func(*Spec)
	}{
		{"invalid_field_count", func(s *Spec) { s.Fields = nil }},
		{"invalid_field_count", func(s *Spec) { s.Fields = make([]Field, 33) }},
		{"invalid_title", func(s *Spec) { s.Title = "bad\nname" }},
		{"invalid_label", func(s *Spec) { s.Fields[0].Label = "a\u202eb" }},
		{"invalid_field_name", func(s *Spec) { s.Fields[0].Name = "revision" }},
		{"invalid_field_name", func(s *Spec) { s.Fields[0].Name = "i_d" }},
		{"invalid_field_name", func(s *Spec) { s.Fields[0].Name = "x;SELECT" }},
		{"invalid_field_name", func(s *Spec) { s.Fields[0].Name = "constructor" }},
		{"duplicate_field", func(s *Spec) { s.Fields[0].Name = s.Fields[1].Name }},
		{"duplicate_field", func(s *Spec) { s.Fields[1].Name = "displayname" }},
		{"invalid_kind", func(s *Spec) { s.Fields[0].Kind = "TEXT UNIQUE" }},
		{"invalid_length", func(s *Spec) { s.Fields[0].MaxLength = 4097 }},
		{"invalid_length", func(s *Spec) { s.Fields[1].MaxLength = 3 }},
	} {
		s := example()
		tc.change(&s)
		var v *ValidationError
		result, err := Preview(s)
		if !errors.As(err, &v) || v.Code != tc.code || v.Field == "" || len(result.Files) != 0 {
			t.Errorf("want %s, got %v", tc.code, err)
		}
	}
}

func TestParseInspectTables(t *testing.T) {
	if names, err := ParseInspectTables(" "); err != nil || len(names) != 0 {
		t.Fatal("空配置应关闭表结构导入")
	}
	names, err := ParseInspectTables(" sample_items , books, sample_items ")
	if err != nil || !slices.Equal(names, []string{"books", "sample_items"}) {
		t.Fatal("表名清单错误", names, err)
	}
	for _, v := range []string{"books,", "*", "db.books", "users", "kit_roles", "gen_books", "books,audit_logs", strings.Repeat("books,", 32) + "books"} {
		if names, err := ParseInspectTables(v); err == nil || len(names) != 0 {
			t.Fatalf("应拒绝整组表名 %q", v)
		}
	}
}

func TestAllowedMetadata(t *testing.T) {
	ctx := context.Background()
	if got, err := Inspect(ctx, nil, nil); err != nil || got == nil || len(got) > 0 {
		t.Fatal("默认关闭元数据读取")
	}
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "source.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, `CREATE TABLE sample_items (id INTEGER PRIMARY KEY, display_name VARCHAR(32) NOT NULL UNIQUE, count INTEGER, due_date DATE, active BOOLEAN, ratio REAL, UNIQUE(count,ratio));
	INSERT INTO sample_items(display_name) VALUES('not_in_preview');
	CREATE UNIQUE INDEX partial_unique ON sample_items(due_date) WHERE active;
	CREATE TABLE extra_data(id INTEGER PRIMARY KEY, name TEXT);
	CREATE TABLE unsupported(payload BLOB);
	CREATE VIEW sample_view AS SELECT * FROM sample_items;`)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"sample_items", "sample_items"}
	specs, err := Inspect(ctx, db, names)
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 1 || specs[0].Name != "sample_items" || len(specs[0].Fields) != 5 {
		t.Fatalf("表选择错误 %v", specs)
	}
	fields := specs[0].Fields
	if !fields[0].Required || fields[0].MaxLength != 32 || !fields[0].Unique || fields[1].Unique || fields[4].Unique {
		t.Fatalf("索引或长度推断错误 %v", fields)
	}
	if fields[2].Kind != "date" || fields[2].Unique || fields[3].Kind != "boolean" || fields[4].Kind != "decimal" {
		t.Fatal("类型推断错误")
	}
	out, err := Preview(specs[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range out.Files {
		if strings.Contains(f.Content, "not_in_preview") || strings.Contains(f.Content, "extra_data") {
			t.Fatal("元信息不得包括数据和未允许的表")
		}
	}
	for _, name := range []string{"sqlite_schema", "kit_users", "sample_view", "sample_items WHERE 1", "unsupported", "missing"} {
		if spec, err := Inspect(ctx, db, []string{name}); err == nil || len(spec) > 0 {
			t.Errorf("错误的元数据来源 %s", name)
		}
	}
	if !slices.Equal(names, []string{"sample_items", "sample_items"}) {
		t.Fatal("不应修改调用方的允许清单")
	}
}

func TestModuleContract(t *testing.T) {
	s := example()
	view := describe(s)
	doc, err := contract(view)
	if err != nil {
		t.Fatal(err)
	}
	paths := doc.Paths
	for _, op := range []struct {
		path, method string
		permission   int
	}{
		{view.Route, "get", 0}, {view.Route + "/schema", "get", 0}, {view.Route + "/{id}", "get", 0}, {view.Route, "post", 1},
		{view.Route + "/{id}", "put", 2}, {view.Route + "/{id}", "delete", 3},
	} {
		entry := paths[op.path].(object)[op.method].(object)
		auth := entry["security"].([]object)[0]
		_, hasCSRF := auth["csrf"]
		if _, session := auth["session"]; !session || hasCSRF != (op.permission > 0) {
			t.Errorf("会话要求不匹配 %v", op)
		}
		if entry["x-permission"] != view.Permissions[op.permission] || entry["x-csrf-required"] != (op.permission > 0) {
			t.Errorf("权限不匹配 %v", op)
		}
	}
	schemas := doc.Schemas
	input := schemas["Input"].(object)
	if !slices.Equal(input["required"].([]string), []string{"displayName", "quantity", "active"}) {
		t.Error("必填字段不一致")
	}
	props := input["properties"].(object)
	if props["displayName"].(object)["maxLength"] != 30 || props["dueDate"].(object)["format"] != "date" {
		t.Error("字段约束不一致")
	}
}
