package platform

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func testWorkspace(t *testing.T) (*codegen.Project, string) {
	t.Helper()
	root := t.TempDir()
	for _, path := range []string{"server/go.mod", "server/cmd/kit/serve.go", "web/src/Generated.tsx"} {
		dest := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, must(os.ReadFile(filepath.Join("../../..", path))), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return must(codegen.OpenProject(root)), root
}

func TestGeneratorBoundaries(t *testing.T) {
	f := start(t)
	if must(f.admin.GeneratorWorkspace(ctx, p.WorkspaceQuery{})).Enabled {
		t.Fatal("未配置项目也允许接入")
	}
	_, err := f.admin.ApplyModule(ctx, p.ModuleRequest{})
	wantCode(t, err, "forbidden")
	_, err = f.admin.Preview(ctx, p.Spec{Table: "books"})
	wantCode(t, err, "forbidden")
	for _, op := range Operations() {
		if (op.Name == "ApplyModule" || op.Name == "GeneratorWorkspace") && Embedded(op) {
			t.Fatal("宿主不应装载本地项目接口")
		}
	}
	project, _ := testWorkspace(t)
	cfg := newConfig(t)
	cfg.Project, cfg.Local = project, false
	if _, e := Open(ctx, cfg); e == nil || !strings.Contains(e.Error(), "本机开发") {
		t.Fatal("正式模式不应绑定源码")
	}
}

// 使用真实 HTTP 会话。重启时沿用同一 Cookie，覆盖已登录账号的权限变化。
type moduleSession struct {
	client        *http.Client
	token, origin string
}

func (client *moduleSession) call(t *testing.T, method, path, body string, status int, out any) {
	t.Helper()
	req := must(http.NewRequest(method, client.origin+path, strings.NewReader(body)))
	req.Header.Set("Content-Type", "application/json")
	if client.token != "" {
		req.Header.Set("X-CSRF-Token", client.token)
	}
	res := must(client.client.Do(req))
	defer res.Body.Close()
	if res.StatusCode != status {
		var v p.Problem
		_ = json.NewDecoder(res.Body).Decode(&v)
		t.Fatalf("%s %s got %d %s, want %d", method, path, res.StatusCode, v.Code, status)
	}
	if out != nil {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
}
func moduleLogin(t *testing.T, origin, phone string) *moduleSession {
	t.Helper()
	c := &moduleSession{origin: origin, client: &http.Client{Jar: must(cookiejar.New(nil))}}
	var sms p.Challenge
	c.call(t, "POST", "/v1/auth/sms", encoded(p.ChallengeRequest{Phone: phone}), 200, &sms)
	var session p.Session
	c.call(t, "POST", "/v1/auth/sessions", encoded(p.LoginRequest{Phone: phone, Code: sms.LocalCode, ChallengeID: sms.ChallengeID}), 200, &session)
	c.token = session.CSRFToken
	return c
}

func TestApplyModuleDatabase(t *testing.T) {
	options := systemTestOptions(t, "YISURKIT_APPLY_TEST")
	project, root := testWorkspace(t)
	var config Config
	f := start(t, func(cfg *Config) {
		if options.Driver != "" {
			cfg.Database = ""
			cfg.DatabaseOptions = options
		}
		cfg.Project = project
		config = *cfg
	})
	db := f.app.db
	d := storage.DialectFor(db)
	id := map[storage.Dialect]string{storage.SQLite: "INTEGER PRIMARY KEY AUTOINCREMENT", storage.MySQL: "BIGINT PRIMARY KEY AUTO_INCREMENT", storage.PostgreSQL: "BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY"}[d]
	col := must(d.Identifier("order"))
	must(db.Exec("CREATE TABLE books(id " + id + ",title VARCHAR(60) NOT NULL UNIQUE,copies BIGINT NOT NULL,active BOOLEAN,due_date DATE," + col + " VARCHAR(24))"))
	must(db.Exec("INSERT INTO books(title,copies,active,due_date) VALUES('原始记录',3,TRUE,'2026-09-08')"))
	must(db.Exec("CREATE TABLE assets(id VARCHAR(18) PRIMARY KEY,name VARCHAR(40))"))
	admin := f.admin
	must(admin.SaveMenu(ctx, "work", p.Menu{Key: "work", Title: "业务", Enabled: true}))
	role := must(admin.ChangeRole(ctx, "manager", p.RoleChange{Name: "库管", Scope: "all"}))
	local := must(admin.ChangeRole(ctx, "team", p.RoleChange{Name: "小组", Scope: "self"}))
	must(admin.CreateUser(ctx, p.NewUser{Name: "小陈", Phone: "19900000004", Role: role.Key, Unit: "root"}, sdk.NewKey()))
	ordinary, _ := f.login("19900000003")
	_, err := ordinary.GeneratorWorkspace(ctx, p.WorkspaceQuery{})
	wantCode(t, err, "forbidden")
	workspace := must(admin.GeneratorWorkspace(ctx, p.WorkspaceQuery{}))
	if !workspace.Enabled || len(workspace.Tables) != 2 || workspace.Tables[0].Name != "assets" || workspace.Tables[0].BindIssue == "" || workspace.Tables[1].BindIssue != "" || len(workspace.Roles) != 2 {
		t.Fatalf("项目选项不符合预期 %+v", workspace.Tables)
	}
	filtered := must(admin.GeneratorWorkspace(ctx, p.WorkspaceQuery{Search: "oo"}))
	if len(filtered.Tables) != 1 || filtered.Tables[0].Name != "books" {
		t.Fatal("按表名过滤失败")
	}
	spec := workspace.Tables[1].Spec
	spec.Title, spec.Table, spec.Parent = "图书", "books", "work"
	spec.Fields[0].Label = "书名"
	spec.Fields[2].Hidden = true
	spec.Fields[4].Multiline = true
	spec.Fields[0], spec.Fields[1] = spec.Fields[1], spec.Fields[0]
	in := p.ModuleRequest{Spec: spec, Grants: []p.ModuleGrant{{Role: role.Key, Revision: role.Revision, Actions: []string{"create", "update", "delete"}}}}
	_, err = ordinary.ApplyModule(ctx, in)
	wantCode(t, err, "forbidden")
	reject := func(req p.ModuleRequest, code string) {
		t.Helper()
		_, e := admin.ApplyModule(ctx, req)
		wantCode(t, e, code)
		if _, e := os.Stat(filepath.Join(root, "server/generated", req.Spec.Name)); !os.IsNotExist(e) {
			t.Fatal("校验失败仍然落盘")
		}
	}
	bad := in
	bad.Spec.Parent = "generator"
	reject(bad, "folder_changed")
	bad = in
	bad.Grants = []p.ModuleGrant{{Role: local.Key, Revision: local.Revision, Actions: []string{"read"}}}
	reject(bad, "role_scope")
	bad.Grants = []p.ModuleGrant{{Role: role.Key, Revision: role.Revision, Actions: []string{"owner"}}}
	reject(bad, "invalid_input")
	bad.Grants = []p.ModuleGrant{{Role: role.Key, Revision: role.Revision + 1, Actions: []string{"read"}}}
	reject(bad, "role_changed")
	bad = in
	bad.Spec.Fields = slices.Clone(spec.Fields)
	bad.Spec.Fields[0].Name = "nobody"
	reject(bad, "invalid_binding")
	preview := must(admin.Preview(ctx, spec))
	wins := 0
	for _, r := range concurrentCalls(func() (p.ModuleReceipt, error) { return admin.ApplyModule(ctx, in) }) {
		if r.err != nil {
			wantCode(t, r.err, "module_exists")
			continue
		}
		wins++
		if r.value.Path != "/generated/books" || r.value.Route != preview.Route || !slices.Equal(preview.Permissions, r.value.Permissions) {
			t.Fatal("预览与接入的路由和权限不一致")
		}
	}
	if wins != 1 {
		t.Fatal("重复接入", wins)
	}
	for _, v := range preview.Files {
		if strings.HasSuffix(v.Path, ".sql") || string(must(os.ReadFile(filepath.Join(root, v.Path)))) != v.Content {
			t.Fatal("原表应保留且项目源码应与预览一致", v.Path)
		}
	}
	if !slices.ContainsFunc(must(admin.Permissions(ctx)).Items, func(v p.Permission) bool { return v.Key == "generated.books.read" && v.Global }) {
		t.Fatal("缺少全局读取权限")
	}
	if !slices.ContainsFunc(must(admin.Session(ctx)).Menus, func(m p.Menu) bool {
		return m.Parent == "work" && m.Component == "generated.books" && m.Path == "/generated/books"
	}) {
		t.Fatal("目录下缺少页面")
	}
	user := moduleLogin(t, f.url, "19900000004")
	route := preview.Route
	user.call(t, "GET", route+"/schema", "", 200, nil)
	var row struct {
		ID, Revision, Copies int64
		Title, DueDate       string
		Active               bool
		Order                string
	}
	user.call(t, "GET", route+"/1", "", 200, &row)
	if row.Title != "原始记录" || !row.Active || row.DueDate != "2026-09-08" || row.Copies != 3 {
		t.Fatalf("原始内容无法读取 %+v", row)
	}
	must(db.Exec("UPDATE books SET copies=7 WHERE id=1"))
	body := `{"title":"修改后","copies":9,"active":false,"dueDate":"2026-12-31","order":"书单"}`
	target := func() string { return fmt.Sprintf("%s/%d?revision=%d", route, row.ID, row.Revision) }
	user.call(t, "PUT", target(), body, 409, nil)
	user.call(t, "GET", route+"/1", "", 200, &row)
	user.call(t, "PUT", target(), body, 200, &row)
	if row.Copies != 9 || row.Active || row.DueDate != "2026-12-31" || row.Order != "书单" {
		t.Fatal("原表编辑失败")
	}
	user.call(t, "DELETE", target(), "", 200, nil)
	user.call(t, "POST", route, body, 200, &row)
	if row.ID < 2 {
		t.Fatal("未使用原表自增 ID")
	}
	user.call(t, "POST", route, body, 409, nil)
	user.call(t, "POST", route, `{"title":"x","copies":9007199254740992}`, 400, nil)
	user.call(t, "POST", route, `{"title":"x","copies":1,"copies":2}`, 400, nil)
	var text string
	if e := db.QueryRow("SELECT title FROM books").Scan(&text); e != nil || text != "修改后" {
		t.Fatal("没有写回原表", e)
	}
	other := moduleLogin(t, f.url, "19900000006")
	other.call(t, "GET", route+"/schema", "", 403, nil)
	other.call(t, "GET", route, "", 403, nil)
	member := p.ModuleRequest{Spec: p.Spec{Name: "office", Title: "办公用品", Parent: "kit_resources", Fields: []codegen.Field{{Name: "title", Label: "名称", Kind: "text", Required: true}}}, Grants: []p.ModuleGrant{{Role: local.Key, Revision: local.Revision, Actions: []string{"create"}}}}
	receipt := must(admin.ApplyModule(ctx, member))
	must(admin.CreateUser(ctx, p.NewUser{Name: "小林", Phone: "19900000005", Role: local.Key, Unit: "root"}, sdk.NewKey()))
	team := moduleLogin(t, f.url, "19900000005")
	team.call(t, "POST", receipt.Route, `{"title":"便签"}`, 200, nil)
	team.call(t, "GET", receipt.Route+"/1", "", 200, nil)
	team.call(t, "DELETE", receipt.Route+"/1?revision=1", "", 403, nil)
	if len(must(admin.GeneratorWorkspace(ctx, p.WorkspaceQuery{})).Modules) != 2 {
		t.Fatal("缺少已接入的模块")
	}
	var count int
	if e := db.QueryRow("SELECT count(*) FROM audit_logs WHERE action='ApplyModule'").Scan(&count); e != nil || count != 2 {
		t.Fatal("生成审计不准确", e)
	}
	// 重启未重新编译的服务，文件、菜单、权限与业务记录应当仍然有效。
	app := must(Open(ctx, config))
	defer app.Close()
	restarted := httptest.NewServer(app)
	defer restarted.Close()
	user.origin = restarted.URL
	var list struct{ Total int }
	user.call(t, "GET", route+"?q=2026-12-31", "", 200, &list)
	if list.Total != 0 {
		t.Fatal("未勾选的日期不应参与检索")
	}
	user.call(t, "GET", route+"?q=书单", "", 200, &list)
	if list.Total != 1 {
		t.Fatal("原表检索失败")
	}
	var session p.Session
	user.call(t, "GET", "/v1/session", "", 200, &session)
	if !slices.ContainsFunc(session.Menus, func(m p.Menu) bool { return m.Path == "/generated/books" && m.Parent == "work" }) {
		t.Fatal("重启后自定义菜单未保留")
	}
	team.origin = restarted.URL
	team.call(t, "GET", receipt.Route+"/1", "", 200, nil)
}

func TestApplyModuleRecovery(t *testing.T) {
	project, root := testWorkspace(t)
	var cfg Config
	f := start(t, func(c *Config) { c.Project = project; cfg = *c })
	db := f.app.db
	role := must(f.admin.ChangeRole(ctx, "reader", p.RoleChange{Name: "查阅", Scope: "self"}))
	req := p.ModuleRequest{
		Spec:   p.Spec{Name: "books", Title: "第一次", Fields: []codegen.Field{{Name: "title", Kind: "text", Label: "书名"}}},
		Grants: []p.ModuleGrant{{Role: role.Key, Revision: role.Revision, Actions: []string{"read"}}},
	}
	// 最后一步写审计失败时，连同菜单、角色授权和此次新增的文件一起撤回。
	must(db.Exec(`CREATE TRIGGER fail_apply BEFORE INSERT ON audit_logs
		WHEN NEW.action='ApplyModule' AND (SELECT title FROM kit_menus WHERE "key"='ext_books')='第一次'
		BEGIN SELECT RAISE(ABORT,'simulate failure'); END`))
	verifyUnpublished := func() {
		t.Helper()
		var n int
		if e := db.QueryRow(`SELECT (SELECT count(*) FROM kit_menus WHERE "key"='ext_books')+
			(SELECT count(*) FROM kit_roles WHERE permissions LIKE '%generated.books.%')+
			(SELECT count(*) FROM audit_logs WHERE action='ApplyModule')`).Scan(&n); e != nil || n != 0 {
			t.Fatal("中断的接入不应发布菜单、授权或成功记录", n, e)
		}
		if len(must(f.admin.GeneratorWorkspace(ctx, p.WorkspaceQuery{})).Modules) != 0 || len(must(project.Modules())) != 0 {
			t.Fatal("接入失败后仍有已挂载的模块")
		}
		for _, file := range must(codegen.Preview(req.Spec)).Files {
			if _, err := os.Stat(filepath.Join(root, file.Path)); !os.IsNotExist(err) {
				t.Fatal("接入失败后留下源码", file.Path, err)
			}
		}
	}
	if _, err := f.admin.ApplyModule(ctx, req); err == nil {
		t.Fatal("没有传播审计失败")
	}
	verifyUnpublished()
	// 迁移可能已经提交，不能擅自删除数据。改变结构的重试必须失败。
	must(db.Exec("INSERT INTO gen_books(owner_id,unit_key,created_at,updated_at,f_title) VALUES('reader','root',1,1,'保留数据')"))
	req.Spec.Title = "图书"
	req.Spec.Fields[0].Kind = "integer"
	_, err := f.admin.ApplyModule(ctx, req)
	wantCode(t, err, "module_schema")
	verifyUnpublished()
	// 重新启动时也需先验证扩展表，再同步菜单和角色。
	cfg.Extensions = []Extension{liveExtension(req.Spec)}
	if app, err := Open(ctx, cfg); err == nil {
		app.Close()
		t.Fatal("启动时未阻止错误的迁移")
	}
	verifyUnpublished()
	req.Spec.Fields[0].Kind = "text"
	receipt := must(f.admin.ApplyModule(ctx, req))
	if receipt.Path != "/generated/books" || len(must(project.Modules())) != 1 {
		t.Fatal("同一迁移无法恢复")
	}
	var title string
	if e := db.QueryRow("SELECT f_title FROM gen_books").Scan(&title); e != nil || title != "保留数据" {
		t.Fatal("重试丢失了已有记录", e)
	}
}
