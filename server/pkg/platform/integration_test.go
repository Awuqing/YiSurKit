package platform

import (
	"context"

	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"

	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"

	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
)

const owner = "19900000001"

var ctx = context.Background()

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var problem *sdk.APIError
	if !errors.As(err, &problem) || problem.Code != code || problem.RequestID == "" {
		t.Fatalf("want %s, got %v", code, err)
	}
}

type fixture struct {
	app     *Server
	url     string
	admin   *sdk.Client
	session p.Session
	clock   *atomic.Int64
}

func newConfig(t *testing.T) Config {
	dir := t.TempDir()
	return Config{Database: filepath.Join(dir, "service.db"), AdminPhone: owner, Local: true, Files: must(blob.NewLocal(filepath.Join(dir, "files")))}
}
func start(t *testing.T, edit ...func(*Config)) *fixture {
	t.Helper()
	clock := new(atomic.Int64)
	clock.Store(time.Now().Unix())
	cfg := newConfig(t)
	cfg.Clock = func() time.Time { return time.Unix(clock.Load(), 0) }
	for _, update := range edit {
		update(&cfg)
	}
	app := must(Open(ctx, cfg))
	t.Cleanup(func() { app.Close() })
	srv := httptest.NewServer(app)
	t.Cleanup(srv.Close)
	f := &fixture{app: app, url: srv.URL, clock: clock}
	f.admin, f.session = f.login(owner)
	return f
}
func (f *fixture) login(phone string) (*sdk.Client, p.Session) {
	c := must(sdk.New(f.url))
	a := must(c.Challenge(ctx, p.ChallengeRequest{Phone: phone}))
	return c, must(c.Login(ctx, p.LoginRequest{Phone: phone, Code: a.LocalCode, ChallengeID: a.ChallengeID}))
}
func TestAccountsRolesMenusAndFiles(t *testing.T) {
	f := start(t)
	admin := f.admin
	must(admin.SaveUnit(ctx, "north", p.Unit{Key: "north", Parent: "root", Name: "北区", Enabled: true}))
	role := must(admin.ChangeRole(ctx, "branch", p.RoleChange{Name: "分部运营", Scope: "unit", Permissions: []string{"files", "users.read"}}))
	key := sdk.NewKey()
	input := p.NewUser{Name: "运营", Phone: "19900000002", Role: role.Key, Unit: "north"}
	employee := must(admin.CreateUser(ctx, input, key))
	if must(admin.CreateUser(ctx, input, key)).ID != employee.ID || employee.Phone == input.Phone {
		t.Fatal("重复提交或手机号未脱敏")
	}
	customer := must(admin.CreateUser(ctx, p.NewUser{Name: "客户", Phone: "19900000003", Role: "user", Unit: "north"}, sdk.NewKey()))
	operator, session := f.login(input.Phone)
	if slices.ContainsFunc(session.Menus, func(m p.Menu) bool { return m.Key == "roles" }) || !slices.ContainsFunc(session.Menus, func(m p.Menu) bool { return m.Key == "users" }) {
		t.Fatal("菜单与权限不一致")
	}
	_, err := operator.Roles(ctx, p.Page{})
	wantCode(t, err, "forbidden")
	if got := must(operator.Users(ctx, p.UsersQuery{Limit: 1})); got.Total != 2 || len(got.Items) != 1 {
		t.Fatal("数据范围或分页错误")
	}
	user, _ := f.login("19900000003")
	file := must(user.Upload(ctx, p.Upload{Name: "示例.txt", Data: []byte("test")}))
	files := must(operator.Files(ctx, p.FileQuery{Page: p.Page{Limit: 1}, OwnerID: customer.ID, Name: "示例"}))
	if files.Total != 1 || !file.CanDelete || files.Items[0].CanDelete {
		t.Fatal("范围、文件名筛选或删除标记错误")
	}
	if string(must(operator.Download(ctx, file.ID)).Data) != "test" {
		t.Fatal("文件读写不一致")
	}
	other, _ := f.login("19900000004")
	_, err = other.Download(ctx, file.ID)
	wantCode(t, err, "not_found")
	_, err = operator.DeleteFile(ctx, file.ID)
	wantCode(t, err, "forbidden")
	must(user.DeleteFile(ctx, file.ID))
	_, err = admin.Download(ctx, file.ID)
	wantCode(t, err, "not_found")
	must(f.app.cleanup(ctx))
	if _, err = f.app.cfg.Files.Get(ctx, file.ID); err == nil {
		t.Fatal("物理文件未清理")
	}
	must(admin.ChangeRole(ctx, role.Key, p.RoleChange{Revision: role.Revision, Name: role.Name, Scope: "self", Permissions: []string{"files"}}))
	_, err = operator.Session(ctx)
	wantCode(t, err, "unauthorized")
	must(admin.ChangeAccess(ctx, customer.ID, p.AccessChange{Revision: customer.Revision, Role: "user", Unit: "north", Disabled: true}))
	_, err = user.Session(ctx)
	wantCode(t, err, "unauthorized")
}

func TestPasswordOTPAndAudit(t *testing.T) {
	f := start(t)
	c := f.admin
	account := p.AccountCredentials{Account: "Studio.Owner", Password: sdk.NewKey()}
	user := must(c.SetAccount(ctx, account))
	if user.Account != "studio.owner" {
		t.Fatal("账号规范化失败")
	}
	session := must(sdk.New(f.url))
	got := must(session.AccountLogin(ctx, account))
	if got.AuthMethod != "account" || got.User.ID != f.session.User.ID {
		t.Fatal("账号登录主体错误")
	}
	_, err := session.SetAccount(ctx, account)
	wantCode(t, err, "sms_required")
	bad := account
	bad.Password = sdk.NewKey()
	_, err = session.AccountLogin(ctx, bad)
	wantCode(t, err, "unauthorized")
	must(c.SetAccount(ctx, bad))
	_, err = session.Session(ctx)
	wantCode(t, err, "unauthorized")
	f.clock.Add(60)
	check := must(sdk.New(f.url))
	challenge := must(check.Challenge(ctx, p.ChallengeRequest{Phone: owner}))
	input := p.LoginRequest{Phone: owner, ChallengeID: challenge.ChallengeID, Code: challenge.LocalCode}
	must(check.Login(ctx, input))
	_, err = check.Login(ctx, input)
	wantCode(t, err, "unauthorized")
	f.clock.Add(301)
	_, err = c.SetAccount(ctx, account)
	wantCode(t, err, "sms_required")
	auditlog := must(c.Logins(ctx, p.LoginQuery{UserID: f.session.User.ID}))
	if auditlog.Total < 2 || must(c.Logins(ctx, p.LoginQuery{RequestID: auditlog.Items[0].RequestID})).Total != 1 {
		t.Fatal("登录查询条件错误")
	}
	audits := must(c.Audit(ctx, p.AuditQuery{}))
	if len(audits.Items) < 4 || strings.Contains(encoded(audits), account.Password) || strings.Contains(encoded(audits), owner) {
		t.Fatal("审计缺失或包含敏感字段")
	}
	must(c.Challenge(ctx, p.ChallengeRequest{Phone: "19900000100"}))
	_, err = c.Challenge(ctx, p.ChallengeRequest{Phone: "19900000100"})
	wantCode(t, err, "rate_limited")
}

func TestConfigs(t *testing.T) {
	f := start(t)
	c := f.admin
	for k, value := range map[string]string{"dictionary": `{"active":"可用"}`, "parameter": "15", "setting": `{"language":"zh"}`} {
		input := p.ConfigChange{Value: json.RawMessage(value)}
		must(c.SaveConfig(ctx, k, "print", input))
		_, err := c.SaveConfig(ctx, k, "print", input)
		wantCode(t, err, "revision_conflict")
	}
	if must(c.Configs(ctx, p.ConfigQuery{Kind: "settings", Key: "rin"})).Total != 2 || must(c.Configs(ctx, p.ConfigQuery{Kind: "dictionary"})).Total != 1 || must(c.Configs(ctx, p.ConfigQuery{})).Total != 3 {
		t.Fatal("设置分类冲突")
	}
	must(c.SaveConfig(ctx, "parameter", "filters", p.ConfigChange{Value: json.RawMessage(`{"tags":["enabled"],"limit":20}`)}))
	must(c.DeleteConfig(ctx, "parameter", "filters", p.Revision{Revision: 1}))
	_, err := c.SaveConfig(ctx, "parameter", "invalid", p.ConfigChange{Value: json.RawMessage("null")})
	wantCode(t, err, "invalid_input")
	must(c.DeleteConfig(ctx, "setting", "print", p.Revision{Revision: 1}))
	if must(c.Configs(ctx, p.ConfigQuery{})).Total != 2 {
		t.Fatal("配置删除未生效")
	}
}
func TestDynamicTree(t *testing.T) {
	f := start(t)
	c := f.admin
	folder := must(c.SaveMenu(ctx, "tools", p.Menu{Key: "tools", Title: "工具", Enabled: true}))
	page := must(c.SaveMenu(ctx, "documents", p.Menu{Key: "documents", Parent: "tools", Path: "/pages/docs", Component: "files", Title: "资料", Enabled: true}))
	member, _ := f.login("19900000009")
	visible := func() bool {
		return slices.ContainsFunc(must(member.Session(ctx)).Menus, func(v p.Menu) bool { return v.Key == "documents" && v.Permission == "files" })
	}
	if !visible() {
		t.Fatal("普通用户缺少目录下可用页面")
	}
	folder.Parent = page.Key
	if _, e := c.SaveMenu(ctx, folder.Key, folder); e == nil {
		t.Fatal("错误地允许菜单成环")
	}
	folder.Parent = ""
	folder.Enabled = false
	folder = must(c.SaveMenu(ctx, folder.Key, folder))
	if visible() {
		t.Fatal("已停用父级仍有页面可见")
	}
	must(c.DeleteMenu(ctx, page.Key, p.Revision{Revision: page.Revision}))
	must(c.DeleteMenu(ctx, folder.Key, p.Revision{Revision: folder.Revision}))
}
func TestCSRFAndModeIsolation(t *testing.T) {
	f := start(t)
	f.clock.Add(60)
	challenge := must(f.admin.Challenge(ctx, p.ChallengeRequest{Phone: owner}))
	data := encoded(p.LoginRequest{Phone: owner, ChallengeID: challenge.ChallengeID, Code: challenge.LocalCode})
	res := must(http.Post(f.url+"/v1/auth/sessions", "application/json", strings.NewReader(data)))
	res.Body.Close()
	req := must(http.NewRequest("DELETE", f.url+"/v1/session", nil))
	req.AddCookie(res.Cookies()[0])
	bad := must(http.DefaultClient.Do(req))
	bad.Body.Close()
	if bad.StatusCode != 403 {
		t.Fatal("缺少 CSRF 校验")
	}
	other := f.app.cfg
	other.Local = false
	other.Secret = []byte(sdk.NewKey() + sdk.NewKey())
	other.Senders = map[string]notify.Sender{"sms": notify.SenderFunc(func(context.Context, notify.Message) error { return nil })}
	if app, err := Open(ctx, other); err == nil {
		app.Close()
		t.Fatal("正式模式误用了本地数据库")
	}
}

func TestTaskLeaseSerializesWorkers(t *testing.T) {
	var runs atomic.Int64
	started, release := make(chan struct{}), make(chan struct{})
	f := start(t, func(cfg *Config) {
		cfg.Tasks = map[string]TaskHandler{"archive": {IntervalSeconds: 30, Run: func(context.Context) (int, error) {
			if runs.Add(1) == 1 {
				close(started)
				<-release
			}
			return 2, nil
		}}}
	})
	secondCfg := f.app.cfg
	secondCfg.Definition = Definition{}
	secondCfg.Cache = nil
	second := must(Open(ctx, secondCfg))
	defer second.Close()
	must(f.admin.ConfigureTask(ctx, "cleanup", p.TaskChange{IntervalSeconds: 10, Enabled: false, Revision: 1}))
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); must(f.app.RunDue(ctx)) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("任务未执行")
	}
	claimed, err := second.RunDue(ctx)
	close(release)
	wg.Wait()
	if err != nil || claimed || runs.Load() != 1 {
		t.Fatal("重复领取", err)
	}
	if out := must(f.admin.Runs(ctx, p.Page{})); out.Total != 1 || out.Items[0].Processed != 2 || out.Items[0].State != "success" {
		t.Fatal("运行记录有误")
	}
}
