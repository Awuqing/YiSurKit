package platform

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestGeneratorRevision(t *testing.T) {
	cfg := newConfig(t)
	project, root := testWorkspace(t)
	cfg.Modules = []string{"generator_tools", "gateway"}
	cfg.Project = project
	opts := systemTestOptions(t, "YISURKIT_DELTA_TEST")
	if opts.Driver != "" {
		cfg.Database = ""
		cfg.DatabaseOptions = opts
		cfg.RequireEmptyDatabase = true
	}
	s := must(Open(ctx, cfg))
	defer s.Close()
	admin := oxsLogin(t, s, owner)
	user := oxsLogin(t, s, "19900000002")
	const base = "/v1/generator"
	const module = base + "/modules/products"
	const route = "/v1/generated/products"
	v := p.Spec{Name: "products", Title: "商品", Fields: []codegen.Field{{Name: "name", Label: "名称", Kind: "text", Required: true}}}
	var work p.GeneratorWorkspace
	admin.call("GET", base+"/workspace", nil, &work, 200)
	if !work.Tools {
		t.Fatal("增量功能未启用")
	}
	var sql codegen.SourceFile
	dialectReq := p.GeneratorDialectRequest{Driver: "oracle", Spec: v}
	user.call("POST", base+"/dialect", dialectReq, nil, 403)
	admin.call("POST", base+"/dialect", dialectReq, &sql, 200)
	if !strings.Contains(sql.Content, "CREATE TABLE gen_products") || sql.Path != "gen_products.oracle.sql" {
		t.Fatal("离线预览错误")
	}
	admin.call("POST", base+"/apply", p.ModuleRequest{Spec: v}, nil, 200)
	admin.call("POST", route, map[string]string{"name": "首件"}, nil, 200)
	user.call("GET", module, nil, nil, 403)
	user.call("POST", base+"/compare", v, nil, 403)
	user.call("GET", route, nil, nil, 403)
	var source p.GeneratorSource
	admin.call("GET", module, nil, &source, 200)
	if source.Compiled || source.Spec.Name != v.Name {
		t.Fatal("没有载入本机模块")
	}
	page := filepath.Join(root, "web/src/generated/products/index.tsx")
	data := string(must(os.ReadFile(page)))
	extra := strings.Replace(data, "// kit:keep end", "// User edits stay here\n// kit:keep end", 1)
	if e := os.WriteFile(page, []byte(extra), 0600); e != nil {
		t.Fatal(e)
	}
	next := v
	next.Title = "库存管理"
	next.Fields = append(slices.Clone(v.Fields), codegen.Field{Name: "quantity", Label: "数量", Kind: "integer", Searchable: true})
	var plan p.ModuleDiff
	admin.call("POST", base+"/compare", next, &plan, 200)
	changes := p.GeneratorRevision{Spec: plan.Spec, Fingerprint: plan.Fingerprint}
	for _, d := range plan.Files {
		if d.State == "change" || d.State == "add" {
			changes.Paths = append(changes.Paths, d.Path)
		}
		if strings.Contains(d.Before, "User edits stay here") || strings.Contains(d.After, "User edits stay here") {
			t.Fatal("手写区信息被返回")
		}
	}
	invalid := changes
	invalid.Fingerprint = "stale"
	admin.call("POST", base+"/revise", invalid, nil, 409)
	if opts.Driver == "" {
		must(s.db.Exec(`CREATE TRIGGER reject_revision BEFORE INSERT ON audit_logs WHEN NEW.action='GeneratorRevise' BEGIN SELECT RAISE(ABORT,'rollback'); END`))
		admin.call("POST", base+"/revise", changes, nil, 500)
		if string(must(os.ReadFile(page))) != extra {
			t.Fatal("审计失败后没有恢复手写文件")
		}
		var old p.Spec
		admin.call("GET", route+"/schema", nil, &old, 200)
		if len(old.Fields) != 1 {
			t.Fatal("失败后改变了运行中的模块")
		}
		must(s.db.Exec("DROP TRIGGER reject_revision"))
	}
	var receipt p.ModuleReceipt
	admin.call("POST", base+"/revise", changes, &receipt, 200)
	if receipt.Path != "/generated/products" || receipt.Rebuild {
		t.Fatal("路由更新失败")
	}
	if !strings.Contains(string(must(os.ReadFile(page))), "User edits stay here") {
		t.Fatal("手写区未保留")
	}
	admin.call("POST", base+"/revise", changes, nil, 409)
	admin.call("POST", base+"/compare", v, nil, 422)
	var current p.Spec
	admin.call("GET", route+"/schema", nil, &current, 200)
	if len(current.Fields) != 2 || current.Title != next.Title {
		t.Fatal("热更新后表单不一致")
	}
	var record map[string]any
	admin.call("GET", route+"/1", nil, &record, 200)
	if record["name"] != "首件" || record["quantity"] != nil {
		t.Fatalf("旧记录损坏 %+v", record)
	}
	admin.call("PUT", route+"/1?revision=1", map[string]any{"name": "首件", "quantity": 6}, &record, 200)
	if record["quantity"] != float64(6) {
		t.Fatal("新字段不可用")
	}
	user.call("GET", route, nil, nil, 403)
	var history p.GeneratorHistory
	admin.call("GET", module+"/history?limit=10&offset=0", nil, &history, 200)
	if history.Total != 2 || history.Items[0].Action != "revise" || history.Items[1].Action != "install" || history.Items[0].Revision != 2 {
		t.Fatal("生成历史与实际提交不一致")
	}
	pattern := p.GeneratorPattern{Key: "stock", Title: "库存", Category: "仓储", Spec: plan.Spec, Body: "{{team}} · {{title}} · {{route}}", Arguments: []p.GeneratorArgument{{Key: "team", Value: "验收", Constant: true}}}
	const path = base + "/patterns/stock"
	user.call("PUT", path, pattern, nil, 403)
	admin.call("PUT", path, pattern, &pattern, 200)
	old := pattern
	pattern.Title = "商品"
	admin.call("PUT", path, pattern, &pattern, 200)
	admin.call("PUT", path, old, nil, 409)
	request := p.GeneratorCompose{Revision: 1, Name: "accessories", Title: "附件", Arguments: []p.GeneratorArgument{{Key: "team", Value: "物流"}}}
	var draft p.Spec
	admin.call("POST", path+"/compose", request, &draft, 200)
	if len(draft.Constants) != 1 || draft.Constants[0].Value != "物流" || draft.Note != "物流 · 附件 · /v1/generated/accessories" || draft.Table != "" || draft.BaseFields != 0 {
		t.Fatalf("模板参数错误 %+v", draft)
	}
	pattern.Body = "{{.Args}}"
	admin.call("PUT", path, pattern, nil, 400)
	var versions p.GeneratorPatterns
	admin.call("GET", path, nil, &versions, 200)
	if len(versions.Items) != 2 || versions.Items[0].Revision != 2 {
		t.Fatal("版本不可读")
	}
	must(s.db.ExecContext(ctx, "CREATE TABLE source_orders(id INTEGER PRIMARY KEY,title VARCHAR(40))"))
	must(s.db.ExecContext(ctx, "CREATE TABLE source_lines(id INTEGER PRIMARY KEY,order_id INTEGER,title VARCHAR(40),FOREIGN KEY(order_id) REFERENCES source_orders(id))"))
	entries := must(codegen.Tables(ctx, s.db, []string{"source_orders", "source_lines"}))
	i := slices.IndexFunc(entries, func(v codegen.Table) bool { return v.Name == "source_lines" })
	if i < 0 || len(entries[i].ForeignKeys) != 1 || entries[i].ForeignKeys[0].Field != "order_id" || entries[i].ForeignKeys[0].Table != "source_orders" {
		t.Fatalf("关联元数据未识别 %+v", entries)
	}
	limited := must(codegen.Tables(ctx, s.db, []string{"source_lines"}))
	if len(limited) != 1 || len(limited[0].ForeignKeys) != 0 {
		t.Fatal("泄露未授权表引用")
	}
	exerciseGeneratedLinks(t, s, admin)
	var contract struct {
		Components struct {
			Schemas map[string]struct{ Properties map[string]any }
		}
	}
	admin.call("GET", "/v1/docs/openapi.json", nil, &contract, 200)
	if contract.Components.Schemas["generated.products.Input"].Properties["quantity"] == nil {
		t.Fatal("在线文档仍使用增量调整之前的字段")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	cfg.RequireEmptyDatabase = false
	restarted := must(Open(ctx, cfg))
	defer restarted.Close()
	admin.app = restarted
	admin.call("GET", route+"/1", nil, &record, 200)
	if record["quantity"] != float64(6) {
		t.Fatal("重启后新增字段丢失")
	}
}

func installGeneratedLinks(t *testing.T, admin *oxsPeer, editable bool) {
	t.Helper()
	const base = "/v1/generator"
	integer := func(name string) codegen.Field { return codegen.Field{Name: name, Kind: "integer", Label: name} }
	title := codegen.Field{Name: "title", Kind: "text", Label: "标题"}
	hidden := codegen.Field{Name: "internal_info", Kind: "text", Label: "内部", Hidden: true}
	install := func(name string, fields []codegen.Field, links ...codegen.Relation) {
		t.Helper()
		spec := p.Spec{Name: name, Title: name, Fields: fields, Relations: links}
		admin.call("POST", base+"/apply", p.ModuleRequest{Spec: spec}, nil, 200)
	}
	install("labels", []codegen.Field{title, hidden})
	install("group_lines", []codegen.Field{integer("group_id"), title})
	install("group_labels", []codegen.Field{integer("group_id"), integer("label_id")})
	code := integer("detail_id")
	code.Unique = true
	install("groups", []codegen.Field{code, integer("catalog_id"), title},
		codegen.Relation{Key: "profile", Label: "详情", Kind: "one", Field: "detail_id", Target: "labels", Editable: editable},
		codegen.Relation{Key: "catalog", Label: "目录", Kind: "parent", Field: "catalog_id", Target: "labels", Editable: editable},
		codegen.Relation{Key: "lines", Label: "明细", Kind: "many", Field: "group_id", Target: "group_lines", Editable: editable},
		codegen.Relation{Key: "tags", Label: "标签", Kind: "bridge", Field: "group_id", Peer: "label_id", Bridge: "group_labels", Target: "labels", Editable: editable})
}

func TestEditableRelations(t *testing.T) {
	cfg := newConfig(t)
	cfg.Project, _ = testWorkspace(t)
	cfg.Modules = []string{"generator_tools"}
	s := must(Open(ctx, cfg))
	defer s.Close()
	admin := oxsLogin(t, s, owner)
	installGeneratedLinks(t, admin, true)

	var permissions []string
	for _, name := range []string{"groups", "labels", "group_lines", "group_labels"} {
		permissions = append(permissions, codegen.Spec{Name: name}.Permissions()...)
	}
	grant := func() {
		must(s.db.ExecContext(ctx, `UPDATE kit_roles SET scope='self',permissions=?,revision=revision+1 WHERE "key"='user'`, encoded(permissions)))
	}
	grant()
	member := oxsLogin(t, s, "19900000007")
	const base = "/v1/generated/"
	member.call("POST", base+"labels", map[string]string{"title": "甲"}, nil, 200)
	member.call("POST", base+"labels", map[string]string{"title": "乙"}, nil, 200)
	member.call("POST", base+"groups", map[string]int{"detailId": 1, "catalogId": 1}, nil, 200)
	member.call("POST", base+"groups", map[string]string{"title": "可选关联留空"}, nil, 200)
	member.call("POST", base+"group_lines", map[string]int{"groupId": 1}, nil, 200)
	member.call("POST", base+"group_labels", map[string]int{"groupId": 1, "labelId": 1}, nil, 200)
	for _, name := range []string{"labels", "groups"} {
		admin.call("POST", base+name, map[string]string{"title": "其他人的记录"}, nil, 200)
		admin.call("GET", base+name+"/3", nil, nil, 200)
		member.call("GET", base+name+"/3", nil, nil, 404)
	}
	reject := func(name string, values map[string]int) {
		t.Helper()
		for _, method := range []string{"POST", "PUT"} {
			path := base + name
			if method == "PUT" {
				path += "/1?revision=1"
			}
			var problem p.Problem
			member.call(method, path, values, &problem, 422)
			if problem.Code != "reference_unavailable" {
				t.Fatalf("%s %s %v 错误码为 %q", method, name, values, problem.Code)
			}
		}
	}
	// 不可见和不存在的记录应返回相同错误。中间表两端分别检查。
	for _, id := range []int{3, 999} {
		reject("groups", map[string]int{"detailId": id})
		reject("groups", map[string]int{"catalogId": id})
		reject("group_lines", map[string]int{"groupId": id})
		reject("group_labels", map[string]int{"groupId": id, "labelId": 1})
		reject("group_labels", map[string]int{"groupId": 1, "labelId": id})
	}
	permissions = slices.DeleteFunc(permissions, func(key string) bool { return key == "generated.labels.read" })
	grant()
	member.call("GET", base+"labels/2", nil, nil, 403)
	reject("groups", map[string]int{"catalogId": 2})
	reject("group_labels", map[string]int{"groupId": 1, "labelId": 2})
	permissions = append(permissions, "generated.labels.read")
	grant()
	for _, tc := range []struct {
		name   string
		total  int
		values map[string]int
	}{
		{"groups", 2, map[string]int{"catalogId": 2, "detailId": 2}},
		{"group_lines", 1, map[string]int{"groupId": 2}},
		{"group_labels", 1, map[string]int{"groupId": 2, "labelId": 2}},
	} {
		var page struct{ Total int }
		member.call("GET", base+tc.name, nil, &page, 200)
		if page.Total != tc.total {
			t.Fatalf("%s 拒绝创建后记录数为 %d", tc.name, page.Total)
		}
		member.call("PUT", base+tc.name+"/1?revision=1", tc.values, nil, 200)
		var record map[string]any
		member.call("GET", base+tc.name+"/1", nil, &record, 200)
		for key, id := range tc.values {
			if record[key] != float64(id) || record["revision"] != float64(2) {
				t.Fatalf("%s 关联写入不符 %v", tc.name, record)
			}
		}
	}
}

func exerciseGeneratedLinks(t *testing.T, s *Server, admin *oxsPeer) {
	t.Helper()
	installGeneratedLinks(t, admin, false)
	add := func(name string, values map[string]any) {
		t.Helper()
		admin.call("POST", "/v1/generated/"+name, values, nil, 200)
	}
	add("groups", map[string]any{"detailId": 1, "catalogId": 2, "title": "主记录"})
	add("labels", map[string]any{"title": "甲", "internalInfo": "不可见"})
	add("labels", map[string]any{"title": "乙"})
	add("labels", map[string]any{"title": "丙"})
	add("group_lines", map[string]any{"groupId": 1, "title": "关联行"})
	add("group_lines", map[string]any{"groupId": 2, "title": "另一行"})
	for _, pair := range [][2]int{{1, 1}, {1, 2}, {2, 3}, {1, 2}} {
		add("group_labels", map[string]any{"groupId": pair[0], "labelId": pair[1]})
	}
	const detail = "/v1/generated/groups/1/related/"
	for _, tc := range []struct {
		key, want string
		count     int
	}{{"profile", "甲", 1}, {"catalog", "乙", 1}, {"lines", "关联行", 1}, {"tags", "乙", 2}} {
		var out codegen.RelatedRecords
		raw := string(admin.call("GET", detail+tc.key, nil, &out, 200))
		if len(out.Rows) != tc.count || !strings.Contains(raw, tc.want) || strings.Contains(raw, "不可见") || strings.Contains(raw, "另一行") || strings.Contains(raw, "丙") {
			t.Fatalf("关联 %s 数据范围不符 %s", tc.key, raw)
		}
	}
	admin.call("GET", detail+"missing", nil, nil, 404)
	grant := func(scope string, resources ...string) {
		permissions := []string{}
		for _, key := range resources {
			permissions = append(permissions, "generated."+key+".read")
		}
		must(s.db.ExecContext(ctx, `UPDATE kit_roles SET scope=?,permissions=?,revision=revision+1 WHERE "key"='user'`, scope, encoded(permissions)))
	}
	grant("all", "groups")
	member := oxsLogin(t, s, "19900000006")
	member.call("GET", detail+"profile", nil, nil, 403)
	grant("all", "groups", "labels")
	member.call("GET", detail+"profile", nil, nil, 200)
	member.call("GET", detail+"tags", nil, nil, 403)
	grant("self", "groups", "labels", "group_labels")
	member.call("GET", detail+"tags", nil, nil, 404)
	must(s.db.ExecContext(ctx, "UPDATE gen_groups SET owner_id=? WHERE id=1", member.session.User.ID))
	must(s.db.ExecContext(ctx, "UPDATE gen_group_labels SET owner_id=? WHERE id=1", member.session.User.ID))
	var safe codegen.RelatedRecords
	member.call("GET", detail+"tags", nil, &safe, 200)
	if len(safe.Rows) != 0 {
		t.Fatal("目标记录未按本人范围过滤")
	}
	must(s.db.ExecContext(ctx, "UPDATE gen_labels SET owner_id=? WHERE id IN(1,2)", member.session.User.ID))
	member.call("GET", detail+"tags", nil, &safe, 200)
	if len(safe.Rows) != 1 || safe.Rows[0].Values[1] != "甲" {
		t.Fatal("中间表记录未按本人范围过滤")
	}
}
