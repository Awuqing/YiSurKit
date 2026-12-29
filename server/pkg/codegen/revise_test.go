package codegen

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func selectedChanges(v ModuleDiff) (out []string) {
	for _, item := range v.Files {
		if item.State == "add" || item.State == "change" {
			out = append(out, item.Path)
		}
	}
	return
}

func TestModuleRevisionPreviousVersion(t *testing.T) {
	p := testProject(t)
	first := example()
	if _, err := p.Install(first); err != nil {
		t.Fatal(err)
	}
	files, err := projectFiles(first)
	if err != nil {
		t.Fatal(err)
	}
	old, err := previousContract(first)
	if err != nil || strings.Contains(old, "baseFields") || strings.Contains(old, `"Relation"`) || !strings.Contains(old, `"fields"`) {
		t.Fatal("旧接口文档不完整", err)
	}
	var api string
	for _, file := range files {
		switch {
		case strings.HasSuffix(file.Path, "/openapi.json"):
			api = file.Path
			putSource(t, p.file(api), old)
		case optionalSource(file.Path):
			if err = os.Remove(p.file(file.Path)); err != nil {
				t.Fatal(err)
			}
		case strings.HasSuffix(file.Content, keepBlock):
			putSource(t, p.file(file.Path), strings.TrimSuffix(file.Content, keepBlock))
		}
	}
	if modules, e := p.Modules(); e != nil || len(modules) != 1 {
		t.Fatal("未发现旧模块", e)
	}
	next := first
	next.Title = "新标题"
	diff, err := p.Compare(next)
	if err != nil || slices.ContainsFunc(diff.Files, func(d FileDelta) bool { return d.State == "conflict" || d.State == "manual" }) {
		t.Fatal("不应阻止未修改的旧模板升级", err)
	}
	if !slices.ContainsFunc(diff.Files, func(d FileDelta) bool { return d.State == "change" && d.Path == api && d.Before == old }) {
		t.Fatal("未显示原接口版本")
	}
	putSource(t, p.file(api), old+"\n")
	manual, err := p.Compare(next)
	if err != nil || !slices.ContainsFunc(manual.Files, func(d FileDelta) bool { return d.Path == api && d.State == "conflict" && d.Required }) {
		t.Fatal("不能覆盖旧模块手工改动", err)
	}
	putSource(t, p.file(api), old)
	_, done, err := p.Revise(next, diff.Fingerprint, selectedChanges(diff))
	if err != nil {
		t.Fatal(err)
	}
	if err = done(true); err != nil {
		t.Fatal(err)
	}
	check, err := p.Compare(next)
	if err != nil || slices.ContainsFunc(check.Files, func(d FileDelta) bool { return d.State != "unchanged" }) {
		t.Fatal("升级未完成", err)
	}
}

func TestModuleRevision(t *testing.T) {
	p := testProject(t)
	first := example()
	if _, e := p.Install(first); e != nil {
		t.Fatal(e)
	}
	name := "server/generated/" + first.Name + "/resource.go"
	file := p.file(name)
	old, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	original := strings.Replace(string(old), keepEnd, "const privateApplicationSetting = \"kept locally\"\n"+keepEnd, 1)
	putSource(t, file, original)
	next := first
	next.Fields = append(slices.Clone(first.Fields), Field{Name: "memo", Kind: "text", Label: "附注", MaxLength: 68})
	diff, e := p.Compare(next)
	if e != nil {
		t.Fatal(e)
	}
	if diff.Spec.BaseFields != len(first.Fields) || len(selectedChanges(diff)) == 0 {
		t.Fatal("增量丢失")
	}
	raw, _ := json.Marshal(diff)
	if strings.Contains(string(raw), "privateApplicationSetting") {
		t.Fatal("预览泄露手写内容")
	}
	if _, _, e := p.Revise(next, diff.Fingerprint, []string{name}); e == nil {
		t.Fatal("应禁止只更新模型的单个依赖文件")
	}
	if _, _, e := p.Revise(next, diff.Fingerprint, []string{"server/go.mod"}); e == nil {
		t.Fatal("不应接受清单以外路径")
	}
	putSource(t, file, original+"// untracked revision\n")
	if _, _, e := p.Revise(next, diff.Fingerprint, selectedChanges(diff)); e == nil {
		t.Fatal("旧比较指纹应失效")
	}
	conflict, e := p.Compare(next)
	if e != nil || !slices.ContainsFunc(conflict.Files, func(v FileDelta) bool { return v.Path == name && v.State == "conflict" && v.Required }) {
		t.Fatal("未发现手写区外冲突", e)
	}
	if _, _, e := p.Revise(next, conflict.Fingerprint, selectedChanges(conflict)); e == nil {
		t.Fatal("不能忽略必选文件的冲突")
	}
	putSource(t, file, original)
	change, finish, e := p.Revise(next, diff.Fingerprint, selectedChanges(diff))
	if e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(file)
	if e != nil || !strings.Contains(string(data), "privateApplicationSetting") || !strings.Contains(string(data), "FMemo") {
		t.Fatal("增量未保留手写区", e)
	}
	if e = finish(false); e != nil {
		t.Fatal(e)
	}
	data, e = os.ReadFile(file)
	if e != nil || string(data) != original {
		t.Fatal("回滚未恢复旧内容", e)
	}
	if m, e := p.Model(first.Name); e != nil || !reflect.DeepEqual(m, first) {
		t.Fatal("回滚模型异常", e)
	}
	_, finish, e = p.Revise(next, diff.Fingerprint, selectedChanges(diff))
	if e != nil {
		t.Fatal(e)
	}
	if e = finish(true); e != nil {
		t.Fatal(e)
	}
	if m, e := p.Model(first.Name); e != nil || !reflect.DeepEqual(m, change.Spec) {
		t.Fatal("模型未发布", e)
	}
	if files, _ := filepath.Glob(filepath.Join(filepath.Dir(file), ".kit-*")); len(files) != 0 {
		t.Fatal("成功时遗留备份")
	}
	if _, _, e := p.Revise(next, diff.Fingerprint, selectedChanges(diff)); e == nil {
		t.Fatal("不应重复提交旧指纹")
	}
	for _, unsafe := range []Spec{{Name: first.Name, Title: "变更", Fields: first.Fields[:1]}, {Name: first.Name, Title: "变更", Fields: append(slices.Clone(first.Fields), Field{Name: "bad", Kind: "text", Label: "字段", Required: true})}} {
		if _, e := Align(first, unsafe); e == nil {
			t.Fatal("不安全结构变更未被拒绝")
		}
	}
}
func TestModuleRevisionMigration(t *testing.T) {
	ctx := context.Background()
	db, e := storage.Open(ctx, filepath.Join(t.TempDir(), "module.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	initial := Spec{Name: "products", Title: "商品", Fields: []Field{{Name: "title", Kind: "text", Label: "名称"}}}
	next, e := Align(initial, Spec{Name: "products", Title: "商品", Fields: []Field{initial.Fields[0], {Name: "stock", Kind: "integer", Label: "库存"}, {Name: "memo", Kind: "text", Label: "备注", MaxLength: 32}}})
	if e != nil {
		t.Fatal(e)
	}
	if e = Prepare(ctx, db, initial, Migrations{}); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO gen_products(owner_id,unit_key,f_title) VALUES('one','team','existing')"); e != nil {
		t.Fatal(e)
	}
	for _, v := range []Spec{next, initial, next} {
		if e = Prepare(ctx, db, v, Migrations{}); e != nil {
			t.Fatal(e)
		}
	}
	var count int
	if e = db.QueryRow("SELECT COUNT(*) FROM gen_products WHERE f_title='existing' AND f_stock IS NULL AND f_memo IS NULL").Scan(&count); e != nil || count != 1 {
		t.Fatal("初始记录丢失", e)
	}
}
