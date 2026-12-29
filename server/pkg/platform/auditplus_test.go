package platform

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestAuditPlusDatabase(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"auditplus", "gateway", "organization"}
	now := time.Now()
	cfg.Clock = func() time.Time { return now }
	t.Setenv("YISURKIT_AUDIT_KEY", random(32))
	if opts := systemTestOptions(t, "YISURKIT_AUDITPLUS_TEST"); opts.Driver != "" {
		cfg.Database = ""
		cfg.DatabaseOptions = opts
		cfg.RequireEmptyDatabase = true
	}
	app := must(Open(ctx, cfg))
	defer app.Close()
	admin := &federationBrowser{t: t, app: app}
	actor := admin.sms(owner, "", 200)
	user := &federationBrowser{t: t, app: app}
	subject := user.sms("13910003782", "", 200).User
	const path = "/v1/auditplus"
	user.send("GET", path, nil, 403, nil)
	user.send("POST", path+"/export", p.AuditFilter{}, 403, nil)
	const sensitive = "不可进入审计的备注"
	var unit p.Unit
	admin.send("PUT", "/v1/units/ops", p.Unit{Key: "ops", Name: sensitive, Parent: "root", Enabled: true}, 200, &unit)
	edit := p.RoleChange{Name: sensitive, Scope: "self", Permissions: []string{"users.read"}}
	var role p.Role
	admin.send("PUT", "/v1/roles/ops", edit, 200, &role)
	edit.Scope, edit.Revision = "unit", role.Revision
	admin.send("PUT", "/v1/roles/ops", edit, 200, &role)
	admin.send("PUT", "/v1/roles/ops", edit, 409, nil)
	admin.send("PUT", "/v1/users/"+subject.ID+"/access", p.AccessChange{Role: role.Key, Unit: unit.Key, Revision: subject.Revision}, 200, nil)
	admin.send("PUT", "/v1/teams/post", p.OrgTeam{Key: "post", Name: sensitive, Kind: "post", Unit: unit.Key, Members: []string{subject.ID}, Enabled: true}, 200, nil)
	var grant p.RoleGrant
	admin.send("POST", "/v1/access/grants", p.RoleGrant{Subject: "team", SubjectID: "post", Role: "ops", Reason: sensitive}, 200, &grant)
	admin.send("DELETE", "/v1/access/grants/"+grant.ID, nil, 200, nil)
	now = now.Add(61 * time.Second)
	user.sms("13910003782", "", 200)
	user.send("GET", "/v1/users?keyword=do-not-copy-this", nil, 200, nil)
	var events p.AuditEvents
	admin.send("GET", path+"?kind=change&action=ChangeRole", nil, 200, &events)
	if events.Total != 2 || !slices.ContainsFunc(events.Items[0].Changes, func(d p.AuditDifference) bool { return d.Field == "scope" && d.Before == "self" && d.After == "unit" }) {
		t.Fatal("未保存权限作用域前后差异，或失败写入进入成功记录")
	}
	admin.send("GET", path+"?action=Users&kind=access", nil, 200, &events)
	if events.Total != 1 || events.Items[0].Permission != "users.read" || events.Items[0].Scope != "unit" || events.Items[0].Units != "ops" || events.Items[0].Actor == subject.ID || events.Items[0].Route != "/v1/users" {
		t.Fatal("数据范围审计不完整")
	}
	admin.send("GET", path+"?kind=access&result=denied", nil, 200, &events)
	if events.Total < 2 {
		t.Fatal("拒绝访问未记录")
	}
	var status p.AuditStatus
	admin.send("GET", path+"/status", nil, 200, &status)
	if status.Latest.Sequence < 10 || !status.SeparateKey || status.Dropped != 0 {
		t.Fatal("审计链未更新或有丢弃")
	}
	check := func(cp p.AuditCheckpoint, reason string) {
		t.Helper()
		var report p.AuditVerification
		admin.send("POST", path+"/verify", cp, 200, &report)
		if report.Reason != reason || report.Valid != (reason == "") {
			t.Fatalf("完整性校验不符，期望 %q 实际 %q，已验证 %d 条", reason, report.Reason, report.Checked)
		}
	}
	check(status.Latest, "")
	check(p.AuditCheckpoint{Sequence: status.Latest.Sequence, Proof: "wrong"}, "checkpoint")
	var a p.AuditArchive
	admin.send("POST", path+"/archives", nil, 200, &a)
	if a.First != 1 || a.Last < status.Latest.Sequence {
		t.Fatal("归档范围错误")
	}
	check(status.Latest, "")
	var archived, exported p.AuditDownload
	admin.send("POST", path+"/archives/"+a.ID+"/download", nil, 200, &archived)
	if a.Digest != auditDigest(archived.Content) || !strings.Contains(archived.Content, "GrantRole") {
		t.Fatal("归档摘要或事件不匹配")
	}
	admin.send("POST", path+"/export", p.AuditFilter{From: now.Unix() - 3600, Until: now.Unix() + 1}, 200, &exported)
	if exported.Digest != auditDigest(exported.Content) || !strings.Contains(exported.Content, "SaveOrgTeam") {
		t.Fatal("日期导出失败")
	}
	for _, private := range []string{actor.User.ID, subject.ID, actor.CSRFToken, owner, "13910003782", sensitive, "127.0.0.1", "do-not-copy-this", os.Getenv("YISURKIT_AUDIT_KEY")} {
		if private != "" && (strings.Contains(archived.Content, private) || strings.Contains(exported.Content, private)) {
			t.Fatal("导出泄漏了未授权内容")
		}
	}
	plan := p.AuditPlan{Enabled: true, Revision: status.Plan.Revision, RetainDays: 31}
	admin.send("PUT", path+"/plan", plan, 200, nil)
	admin.send("PUT", path+"/plan", plan, 409, nil)
	if _, err := app.db.ExecContext(ctx, "UPDATE kit_access_log SET resolution='handled' WHERE status_code=403"); err != nil {
		t.Fatal(err)
	}
	check(status.Latest, "")
	now = now.Add(25 * time.Hour)
	tickAudit(ctx, app)
	var count int
	if err := app.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_audit_archives").Scan(&count); err != nil || count != 2 {
		t.Fatal("未触发计划归档")
	}
	if storage.DialectFor(app.db) != storage.SQLite {
		return
	}
	admin.sms(owner, "", 200)
	check(status.Latest, "")
	// 以下只改写本用例生成的 SQLite 临时副本，逐项恢复并再次校验。
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := app.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE audit_logs SET action='TestChanged' WHERE action='ChangeRole'")
	check(status.Latest, "source")
	exec("UPDATE audit_logs SET action='ChangeRole' WHERE action='TestChanged'")
	exec("UPDATE kit_access_log SET pattern='/changed' WHERE operation='Users'")
	check(status.Latest, "source")
	exec("UPDATE kit_access_log SET pattern='/v1/users' WHERE operation='Users'")
	exec("UPDATE kit_audit_events SET seq=999999 WHERE seq=1")
	check(status.Latest, "chain")
	exec("UPDATE kit_audit_events SET seq=1 WHERE seq=999999")
	exec("UPDATE kit_audit_archives SET content='modified' WHERE id=?", a.ID)
	check(status.Latest, "archive")
	admin.send("POST", path+"/archives/"+a.ID+"/download", nil, 409, nil)
	exec("UPDATE kit_audit_archives SET content=? WHERE id=?", archived.Content, a.ID)
	check(status.Latest, "")
}
func TestAuditPlusBrowser(t *testing.T) {
	testFeatureBrowser(t, "YISURKIT_AUDITPLUS_TEST_WEB", "auditplus", "gateway", "auditplus")
}
