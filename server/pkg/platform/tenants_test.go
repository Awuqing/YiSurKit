package platform

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func tenantLogin(f *fixture, key string) (*sdk.Client, p.Session) {
	client := must(sdk.New(f.url + "/t/" + key))
	sms := must(client.Challenge(ctx, p.ChallengeRequest{Phone: owner}))
	return client, must(client.Login(ctx, p.LoginRequest{Phone: owner, Code: sms.LocalCode, ChallengeID: sms.ChallengeID}))
}

func TestTenantLifecycle(t *testing.T) {
	driver := "sqlite"
	opts := systemTestOptions(t, "YISURKIT_TENANT_TEST")
	if opts.Driver != "" {
		driver = string(opts.Driver)
		a := systemTestOptions(t, "YISURKIT_TENANT_SOURCE_TEST")
		b := systemTestOptions(t, "YISURKIT_TENANT_TARGET_TEST")
		if a.Driver != opts.Driver || b.Driver != opts.Driver || a.DSN == b.DSN || a.DSN == opts.DSN || b.DSN == opts.DSN {
			t.Fatal("需要同类型的三个独立空库")
		}
		t.Setenv("YISURKIT_TENANT_EAST_SQL_DSN", a.DSN)
		t.Setenv("YISURKIT_TENANT_EAST_SQL_DSN_RESTORE_COPY", b.DSN)
	}
	f := start(t, func(cfg *Config) {
		cfg.Mode = Platform
		cfg.DataDir = filepath.Dir(cfg.Database)
		if driver != "sqlite" {
			cfg.Database = ""
			cfg.DatabaseOptions = opts
			cfg.RequireEmptyDatabase = true
		}
	})
	plans := must(f.admin.TenantPlans(ctx))
	if slices.ContainsFunc(plans.Modules, func(m p.ModuleInfo) bool { return m.Key == "tenants" }) {
		t.Fatal("租户可分配平台权限")
	}
	plan := must(f.admin.SaveTenantPlan(ctx, "standard", p.TenantPlan{Key: "standard", Name: "标准", Enabled: true, Limits: p.TenantLimits{Users: 2, Storage: 8}}))
	input := p.TenantChange{Key: "east", Name: "东区", Driver: driver, AdminPhone: owner, State: "active", Plan: plan.Key}
	east := must(f.admin.SaveTenant(ctx, "east", input))
	if east.Admin == owner || east.Limits.Storage != 8 {
		t.Fatal("管理员脱敏或套餐未生效")
	}
	input.AdminPhone = ""
	west := must(f.admin.SaveTenant(ctx, "west", p.TenantChange{Key: "west", Name: "西区", AdminPhone: owner, Limits: p.TenantLimits{DailyRequests: 1}, Modules: []string{}}))
	a, sa := tenantLogin(f, east.Key)
	b, sb := tenantLogin(f, west.Key)
	if sa.User.ID == sb.User.ID || sa.User.ID == f.session.User.ID || !sa.Owner || !sb.Owner {
		t.Fatal("租户复用了其他数据库的账号")
	}
	for _, s := range []p.Session{sa, sb} {
		if slices.ContainsFunc(s.Menus, func(m p.Menu) bool { return m.Key == "tenants" }) {
			t.Fatal("租户可以管理平台")
		}
	}
	_, err := a.Tenants(ctx, p.Page{})
	wantCode(t, err, "not_found")
	must(a.CreateUser(ctx, p.NewUser{Phone: "19900000002", Role: "user", Name: "东区"}, sdk.NewKey()))
	_, err = a.CreateUser(ctx, p.NewUser{Phone: "19900000003", Role: "user", Name: "多余"}, sdk.NewKey())
	wantCode(t, err, "user_quota")
	if must(b.Users(ctx, p.UsersQuery{})).Total != 1 || must(f.admin.Users(ctx, p.UsersQuery{})).Total != 1 {
		t.Fatal("账号串库")
	}
	_, err = b.Users(ctx, p.UsersQuery{})
	wantCode(t, err, "tenant_quota")
	file := must(a.Upload(ctx, p.Upload{Name: "hello.txt", Data: []byte("east")}))
	_, err = a.Upload(ctx, p.Upload{Name: "large.txt", Data: []byte("excess")})
	wantCode(t, err, "storage_quota")
	use := must(f.admin.TenantUsage(ctx, "east"))
	if use.Storage != 4 || use.Users != 2 || use.Logins != 1 || use.Requests < 2 {
		t.Fatalf("用量不一致 %+v", use)
	}
	if must(f.admin.Files(ctx, p.FileQuery{})).Total != 0 {
		t.Fatal("平台获得了租户文件")
	}
	must(a.SaveUnit(ctx, "branch", p.Unit{Key: "branch", Parent: "root", Name: "备份时", Enabled: true}))
	copy := must(f.admin.BackupTenant(ctx, east.Key, p.Revision{Revision: east.Revision}))
	if copy.Bytes == 0 || len(copy.Digest) != 64 || len(must(f.admin.TenantSnapshots(ctx, "east")).Items) != 1 {
		t.Fatal("备份未保存")
	}
	must(a.SaveUnit(ctx, "after", p.Unit{Key: "after", Parent: "branch", Name: "备份后", Enabled: true}))
	input.Revision = east.Revision
	input.State = "frozen"
	frozen := must(f.admin.SaveTenant(ctx, east.Key, input))
	_, err = a.Session(ctx)
	wantCode(t, err, "tenant_suspended")
	m := f.app.tenants
	before := must(m.record(ctx, east.Key))
	restore := p.RestoreSnapshot{Confirm: east.Key, Target: "copy", Revision: frozen.Revision}
	corrupt := must(os.OpenFile(m.snapshotPath(before, copy.ID), os.O_RDWR, 0))
	var first [1]byte
	must(corrupt.ReadAt(first[:], 0))
	must(corrupt.WriteAt([]byte{'!'}, 0))
	_, err = f.admin.RestoreTenant(ctx, east.Key, copy.ID, restore)
	wantCode(t, err, "snapshot_invalid")
	if must(m.record(ctx, east.Key)).store != before.store {
		t.Fatal("损坏备份覆盖现有实例")
	}
	must(corrupt.WriteAt(first[:], 0))
	if err := corrupt.Close(); err != nil {
		t.Fatal(err)
	}
	restored, err := f.admin.RestoreTenant(ctx, east.Key, copy.ID, restore)
	if err != nil {
		t.Fatalf("恢复 %s 失败 %v", driver, err)
	}
	after := must(m.record(ctx, east.Key))
	if before.store == after.store || after.State != "frozen" {
		t.Fatal("应切换到新实例并保留冻结状态")
	}
	if _, err = os.Stat(m.dir(before)); err != nil {
		t.Fatal("原实例被删除")
	}
	input.Revision = restored.Revision
	input.State = "active"
	f.clock.Add(61)
	input.ExpiresAt = f.clock.Load() + 30
	must(f.admin.SaveTenant(ctx, east.Key, input))
	_, err = a.Session(ctx)
	wantCode(t, err, "unauthorized")
	c, sc := tenantLogin(f, east.Key)
	if sc.User.ID != sa.User.ID || string(must(c.Download(ctx, file.ID)).Data) != "east" {
		t.Fatal("账号或附件恢复失败")
	}
	units := must(c.Units(ctx)).Items
	if len(units) != 2 || slices.ContainsFunc(units, func(u p.Unit) bool { return u.Key == "after" }) {
		t.Fatal("数据恢复到错误版本")
	}
	f.clock.Add(31)
	_, err = c.Session(ctx)
	wantCode(t, err, "tenant_suspended")
	if must(b.Session(ctx)).User.ID != sb.User.ID {
		t.Fatal("其他租户受到影响")
	}
	if driver != "sqlite" {
		old := must(storage.OpenApplication(ctx, m.options(before)))
		defer old.Close()
		var count int
		if err := old.QueryRow("SELECT COUNT(*) FROM kit_units").Scan(&count); err != nil || count != 3 {
			t.Fatal("原远程库被改写")
		}
	}
	t.Logf("%s 完成开通、隔离、配额、快照、回档、旧会话撤销和到期校验", driver)
}

func TestTenantModuleDowngrade(t *testing.T) {
	f := start(t, func(cfg *Config) { cfg.Mode = Platform; cfg.DataDir = filepath.Dir(cfg.Database) })
	in := p.TenantChange{Key: "demo", Name: "独立组织", AdminPhone: owner, State: "active"}
	v := must(f.admin.SaveTenant(ctx, in.Key, in))
	_, session := tenantLogin(f, v.Key)
	if !slices.ContainsFunc(session.Menus, func(m p.Menu) bool { return m.Key == "federation" }) {
		t.Fatal("缺少统一认证入口")
	}
	in.Modules = []string{}
	in.Revision = v.Revision
	in.AdminPhone = ""
	must(f.admin.SaveTenant(ctx, v.Key, in))
	f.clock.Add(61)
	c, session := tenantLogin(f, v.Key)
	for _, m := range session.Menus {
		if m.Key == "federation" || m.Key == "oxs" {
			t.Fatalf("降级后仍显示 %s", m.Key)
		}
	}
	_, err := c.OAuthChannels(ctx)
	wantCode(t, err, "not_found")
}
func TestSingleModeAndOwnership(t *testing.T) {
	cfg := newConfig(t)
	cfg.DataDir = filepath.Dir(cfg.Database)
	single := must(Open(ctx, cfg))
	if single.tenants != nil || single.cfg.Mode != Single || single.cfg.active["tenants"] {
		t.Fatal("默认启用了平台服务")
	}
	var n int
	if err := single.db.QueryRow("SELECT COUNT(*) FROM sqlite_schema WHERE name LIKE 'kit_tenant%'").Scan(&n); err != nil || n != 0 {
		t.Fatal("单系统创建了平台表")
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "tenants")); !os.IsNotExist(err) {
		t.Fatal("单系统创建了租户目录")
	}
	mustClose := func(s *Server) {
		t.Helper()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	mustClose(single)
	cfg.Mode = Platform
	platform := must(Open(ctx, cfg))
	if platform.tenants == nil || !platform.cfg.active["tenants"] {
		t.Fatal("显式平台未开启租户服务")
	}
	mustClose(platform)
	cfg.Mode = Single
	if s, e := Open(ctx, cfg); e == nil {
		mustClose(s)
		t.Fatal("允许漏配模式打开平台库")
	}
	cfg.Mode = "tenant"
	if _, e := Open(ctx, cfg); e == nil {
		t.Fatal("允许外部直接启动租户")
	}
}
