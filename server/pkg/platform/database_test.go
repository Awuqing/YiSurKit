package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 外部数据库必须是显式提供的独占空库。测试只创建数据，不清空或重建已有库。
func systemTestOptions(t *testing.T, prefix string) storage.Options {
	t.Helper()
	opts := storage.Options{Driver: storage.Dialect(os.Getenv(prefix + "_DRIVER")), DSN: os.Getenv(prefix + "_DSN")}
	if opts.Driver == "" && opts.DSN == "" {
		return opts
	}
	var query string
	switch opts.Driver {
	case storage.MySQL:
		query = "SELECT count(*) FROM information_schema.tables WHERE table_schema=DATABASE()"
	case storage.PostgreSQL, "postgresql":
		query = "SELECT count(*) FROM information_schema.tables WHERE table_schema=current_schema()"
	default:
		t.Fatal("外部系统测试需要同时指定 mysql 或 postgres 和测试库连接串")
	}
	db := must(storage.OpenApplication(ctx, opts))
	defer db.Close()
	var count int
	if err := db.QueryRowContext(ctx, query).Scan(&count); err != nil || count != 0 {
		t.Fatal("请使用独立的空测试库", err)
	}
	return opts
}

type callResult[T any] struct {
	value T
	err   error
}

func concurrentCalls[T any](call func() (T, error)) []callResult[T] {
	results := make([]callResult[T], 4)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[i].value, results[i].err = call()
		}()
	}
	close(start)
	wg.Wait()
	return results
}

func TestSystemDatabase(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_SYSTEM_TEST")
	var runs atomic.Int64
	f := start(t, func(cfg *Config) {
		if opts.Driver != "" {
			cfg.Database, cfg.DatabaseOptions = "", opts
			// 多个实例同时首次启动，只有第一个进程负责创建管理员与本地密钥。
			var key string
			for _, r := range concurrentCalls(func() (string, error) {
				srv, err := Open(ctx, *cfg)
				if err != nil {
					return "", err
				}
				defer srv.Close()
				return srv.auth.OwnerKey(), nil
			}) {
				if r.err != nil || r.value == "" || key != "" && key != r.value {
					t.Fatal("并发初始化未共享同一环境", r.err)
				}
				key = r.value
			}
		}
		cfg.Tasks = map[string]TaskHandler{"daily": {IntervalSeconds: 60, Run: func(context.Context) (int, error) {
			runs.Add(1)
			return 2, nil
		}}}
		cfg.InspectTables = []string{"sample_books"}
	})
	if !f.session.Owner || !must(f.admin.Monitor(ctx)).Database.Reachable {
		t.Fatal("管理员或连接状态异常")
	}
	t.Run("users", func(t *testing.T) { testSystemUsers(t, f) })
	t.Run("sessions", func(t *testing.T) { testSystemSessions(t, f) })
	t.Run("generator", func(t *testing.T) {
		must(f.app.db.ExecContext(ctx, "CREATE TABLE sample_books(id VARCHAR(128) PRIMARY KEY,caption VARCHAR(80) NOT NULL UNIQUE,copies BIGINT NOT NULL)"))
		templates := must(f.admin.Templates(ctx))
		if len(templates.Items) != 1 || len(templates.Items[0].Fields) != 2 || !templates.Items[0].Fields[0].Unique || templates.Items[0].Fields[0].MaxLength != 80 {
			t.Fatal("来源表字段或唯一索引读取错误")
		}
		model := templates.Items[0]
		if len(must(f.admin.Preview(ctx, model)).Files) == 0 || len(must(f.admin.Archive(ctx, model)).Data) == 0 {
			t.Fatal("未生成可下载的代码包")
		}
	})
	t.Run("settings", func(t *testing.T) {
		item := p.ConfigChange{Value: json.RawMessage(`{"name":"工作区😀"}`)}
		must(f.admin.SaveConfig(ctx, "setting", "editor", item))
		_, err := f.admin.SaveConfig(ctx, "setting", "editor", item)
		wantCode(t, err, "revision_conflict")
		if got := must(f.admin.Configs(ctx, p.ConfigQuery{Key: "dit"})); got.Total != 1 || string(got.Items[0].Value) != string(item.Value) {
			t.Fatal("参数搜索或 Unicode 内容异常")
		}
		must(f.admin.DeleteConfig(ctx, "setting", "editor", p.Revision{Revision: 1}))
	})
	t.Run("restart", func(t *testing.T) {
		menu := must(f.admin.SaveMenu(ctx, "extra", p.Menu{Title: "附加目录", Key: "extra", Enabled: true}))
		child := must(f.admin.SaveMenu(ctx, "reports", p.Menu{Title: "报表", Key: "reports", Parent: menu.Key, Component: "files", Path: "/pages/reports", Enabled: true}))
		_, err := f.admin.DeleteMenu(ctx, menu.Key, p.Revision{Revision: 1})
		wantCode(t, err, "revision_conflict")
		must(f.admin.DeleteMenu(ctx, child.Key, p.Revision{Revision: 1}))
		must(f.admin.DeleteMenu(ctx, menu.Key, p.Revision{Revision: 1}))
		must(f.admin.ConfigureTask(ctx, "cleanup", p.TaskChange{Revision: 1, Enabled: false, IntervalSeconds: 60}))
		original := f.app.cfg
		original.Cache = nil
		original.Definition = Definition{}
		other := original
		other.RequireEmptyDatabase = true
		if server, err := Open(ctx, other); err == nil {
			server.Close()
			t.Fatal("首次安装模式不应接管已有站点")
		}
		other = original
		other.AdminPhone = "19900000888"
		if server, err := Open(ctx, other); err == nil {
			server.Close()
			t.Fatal("不匹配的管理员接管了系统")
		}
		if err := InstallDatabase(ctx, f.app.db, "local", Definition{}); err == nil {
			t.Fatal("独立库被误用为宿主库")
		}
		second := must(Open(ctx, original))
		defer second.Close()
		if f.app.auth.OwnerKey() != second.auth.OwnerKey() || must(f.admin.Tasks(ctx, p.Page{})).Total != 2 {
			t.Fatal("重启时覆盖了管理员或重复创建了任务")
		}
		claims := 0
		for _, r := range concurrentCalls(func() (bool, error) { return second.RunDue(ctx) }) {
			if r.err != nil {
				t.Fatal(r.err)
			}
			if r.value {
				claims++
			}
		}
		if history := must(f.admin.Runs(ctx, p.Page{})); claims != 1 || runs.Load() != 1 || history.Total != 1 || history.Items[0].State != "success" {
			t.Fatal("并发领取任务或历史记录异常")
		}
	})
}

func testSystemUsers(t *testing.T, f *fixture) {
	c := f.admin
	branch := must(c.SaveUnit(ctx, "team", p.Unit{Key: "team", Parent: "root", Name: "研发部", Enabled: true}))
	leaf := must(c.SaveUnit(ctx, "leaf", p.Unit{Key: "leaf", Parent: branch.Key, Name: "项目组", Enabled: true}))
	role := must(c.ChangeRole(ctx, "leader", p.RoleChange{Name: "组长", Scope: "tree", Permissions: []string{"files", "users.read"}}))
	key := sdk.NewKey()
	in := p.NewUser{Name: "成员%_😀", Phone: "19900000012", Role: role.Key, Unit: branch.Key}
	var user p.User
	for _, r := range concurrentCalls(func() (p.User, error) { return c.CreateUser(ctx, in, key) }) {
		if r.err != nil || r.value.ID == "" || user.ID != "" && r.value.ID != user.ID {
			t.Fatal("并发提交未复用同一回执", r.err)
		}
		user = r.value
	}
	_, err := c.CreateUser(ctx, in, sdk.NewKey())
	wantCode(t, err, "account_exists")
	in.Name = "另一成员"
	_, err = c.CreateUser(ctx, in, key)
	wantCode(t, err, "revision_conflict")
	member := must(c.CreateUser(ctx, p.NewUser{Name: "研发人员", Phone: "19900000013", Role: "user", Unit: leaf.Key}, sdk.NewKey()))
	viewer, _ := f.login(in.Phone)
	if got := must(viewer.Users(ctx, p.UsersQuery{Limit: 1})); got.Total != 2 || len(got.Items) != 1 {
		t.Fatal("部门树过滤或分页错误")
	}
	if got := must(viewer.Users(ctx, p.UsersQuery{Keyword: "%_😀"})); got.Total != 1 || got.Items[0].ID != user.ID {
		t.Fatal("字面搜索或数据范围错误")
	}
	if must(viewer.Users(ctx, p.UsersQuery{UserID: f.session.User.ID})).Total != 0 {
		t.Fatal("查询上级超出数据范围")
	}
	account := p.AccountCredentials{Account: "Lead.one", Password: sdk.NewKey()}
	user = must(viewer.SetAccount(ctx, account))
	if login := must(must(sdk.New(f.url)).AccountLogin(ctx, account)); login.User.ID != user.ID {
		t.Fatal("账号登录主体异常")
	}
	worker, _ := f.login("19900000013")
	_, err = worker.SetAccount(ctx, account)
	wantCode(t, err, "account_exists")
	file := must(worker.Upload(ctx, p.Upload{Name: "日报%😀.txt", Data: []byte("内容")}))
	if list := must(viewer.Files(ctx, p.FileQuery{OwnerID: member.ID, Name: "报%"})); list.Total != 1 || string(must(viewer.Download(ctx, file.ID)).Data) != "内容" {
		t.Fatal("文件范围查询或下载异常")
	}
	must(worker.DeleteFile(ctx, file.ID))
	must(c.ChangeAccess(ctx, user.ID, p.AccessChange{Role: "user", Unit: leaf.Key, Disabled: true, Revision: user.Revision}))
	_, err = viewer.Session(ctx)
	wantCode(t, err, "unauthorized")
	must(c.DeleteRole(ctx, role.Key, p.Revision{Revision: role.Revision}))
	if must(c.Audit(ctx, p.AuditQuery{Actor: f.session.User.Name})).Total == 0 || must(c.Logins(ctx, p.LoginQuery{UserID: user.ID})).Total != 2 {
		t.Fatal("审计或登录历史不完整")
	}
}

func testSystemSessions(t *testing.T, f *fixture) {
	store := f.app.auth
	phone := "19900000014"
	var challenge identity.Challenge
	for _, r := range concurrentCalls(func() (identity.Challenge, error) { return store.Challenge(ctx, phone, "test", nil) }) {
		if errors.Is(r.err, identity.ErrLimited) {
			continue
		}
		if r.err != nil || challenge.ID != "" {
			t.Fatal("并发验证码限流异常", r.err)
		}
		challenge = r.value
	}
	var login identity.Session
	req := identity.Request{ID: identity.ID(), Client: "test"}
	for _, r := range concurrentCalls(func() (identity.Session, error) {
		return store.Login(ctx, req, challenge.ID, phone, challenge.LocalCode, nil)
	}) {
		if errors.Is(r.err, identity.ErrCode) {
			continue
		}
		if r.err != nil || login.ID != "" {
			t.Fatal("验证码被重复消费", r.err)
		}
		login = r.value
	}
	if login.ID == "" {
		t.Fatal("未签发有效会话")
	}
	var recent identity.Session
	if err := storage.Write(ctx, store.DB, func(tx *sql.Tx) error {
		for range 10 {
			var err error
			if recent, err = store.Issue(ctx, tx, req, login.UserID, "test"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if active := must(store.Active(ctx, login.UserID)); len(active) != 10 || active[0].ID != recent.ID {
		t.Fatal("同秒签发的会话未按创建顺序保留")
	}
	if _, err := store.Lookup(ctx, store.DB, login.Token); !errors.Is(err, identity.ErrExpired) {
		t.Fatal("旧会话没有撤销")
	}
}

func TestHostedSystemDatabase(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_HOST_TEST")
	cfg := newConfig(t)
	shared, _, _ := strings.Cut(schema, "CREATE TABLE kit_environment(")
	switch opts.Driver {
	case "":
		opts = storage.Options{Driver: storage.SQLite, DSN: cfg.Database}
	case storage.MySQL:
		shared = mysqlIdentity
	default:
		shared = postgresIdentity
	}
	cfg.Database, cfg.DatabaseOptions = "", opts
	db := must(storage.OpenApplication(ctx, opts))
	defer db.Close()
	if err := storage.Migrate(ctx, db, "host", storage.Migration{Version: 1, SQL: shared}); err != nil {
		t.Fatal(err)
	}
	auth := &identity.Store{DB: db, AdminPhone: owner, Secret: []byte(identity.Random(32)), Local: true}
	uid := identity.ID()
	must(db.ExecContext(ctx, "INSERT INTO users(id,phone_key,masked_phone,display_name,created_at) VALUES(?,?,?,'宿主账号',1)", uid, auth.OwnerKey(), identity.Mask(owner)))
	if srv, err := Open(ctx, cfg); err == nil {
		srv.Close()
		t.Fatal("允许接管已有身份表的宿主库")
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM kit_migrations").Scan(&count); err != nil || count != 1 {
		t.Fatal("不应在其他项目中创建系统迁移", err)
	}
	install := func(mode string) error {
		return storage.WithSchemaLock(ctx, db, func() error { return InstallDatabase(ctx, db, mode, cfg.Definition) })
	}
	for range 2 {
		if err := install("local"); err != nil {
			t.Fatal(err)
		}
	}
	if err := install("production"); err == nil {
		t.Fatal("允许宿主混用运行模式")
	}
	srv := must(Attach(ctx, db, cfg, Host{Identity: auth, CookieName: "host_session"}))
	defer srv.Close()
	var login identity.Session
	if err := storage.Write(ctx, db, func(tx *sql.Tx) error {
		var err error
		login, err = auth.Issue(ctx, tx, identity.Request{ID: identity.ID()}, uid, "sms")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	actor := must(srv.policy.Load(ctx, db, must(auth.Lookup(ctx, db, login.Token))))
	if !actor.Owner || actor.User.Name != "宿主账号" || !actor.Allowed("owner") || must(ListUsers(ctx, db, actor, auth.OwnerKey(), p.UsersQuery{})).Total != 1 {
		t.Fatal("没有复用宿主会话与现有账号")
	}
	if standalone, err := Open(ctx, cfg); err == nil {
		standalone.Close()
		t.Fatal("嵌入模式被误当作独立系统")
	}
}
