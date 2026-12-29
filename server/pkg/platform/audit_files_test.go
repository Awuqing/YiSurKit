package platform

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestAuditFiles(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"auditplus", "gateway", "messages"}
	now := time.Now()
	cfg.Clock = func() time.Time { return now }
	dir := t.TempDir()
	t.Setenv("YISURKIT_AUDIT_LOG_DIR", dir)
	if opts := systemTestOptions(t, "YISURKIT_LOGFILES_TEST"); opts.Driver != "" {
		cfg.Database = ""
		cfg.DatabaseOptions = opts
		cfg.RequireEmptyDatabase = true
	}
	app := must(Open(ctx, cfg))
	defer app.Close()
	admin := &federationBrowser{t: t, app: app}
	admin.sms(owner, "", 200)
	user := &federationBrowser{t: t, app: app}
	user.sms("13900000809", "", 200)
	const path = "/v1/auditplus"
	user.send("GET", path+"/files", nil, 403, nil)
	admin.send("PUT", path+"/plan", p.AuditPlan{Revision: 1, RetainDays: 1}, 200, nil)
	app.mux.HandleFunc("GET /v1/audit-test-fault", func(w http.ResponseWriter, r *http.Request) {
		app.newRequest(w, r, Operation{Name: "FaultTest", Method: "GET", Path: "/v1/audit-test-fault", Permission: "owner"})
		panic("secret-do-not-record")
	})
	admin.send("GET", "/v1/audit-test-fault?limit=7&offset=109&token=private-value", nil, 500, nil)
	var events p.AuditEvents
	admin.send("GET", path+"?result=failed", nil, 200, &events)
	if events.Total != 1 || len(events.Items[0].Stack) == 0 || events.Items[0].Paging != "limit=7&offset=109" {
		t.Fatal("调用栈或分页参数缺失")
	}
	for _, bad := range []string{"secret-do-not-record", "private-value", dir, ".go:"} {
		if strings.Contains(encoded(events), bad) {
			t.Fatal("错误事件泄漏了文本或路径")
		}
	}
	app.gateway.flush(ctx, 4096)
	tickAudit(ctx, app)
	tickAudit(ctx, app)
	var n int
	if err := app.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_inbox WHERE subject='访问权限拒绝提醒'").Scan(&n); err != nil || n != 1 {
		t.Fatal("权限拒绝没有聚合提醒", err)
	}
	var archive p.AuditArchive
	admin.send("POST", path+"/archives", nil, 200, &archive)
	name := logName(archive)
	var files p.AuditLogFiles
	admin.send("GET", path+"/files?name="+name, nil, 200, &files)
	if files.Total != 1 || files.Items[0].State != "ready" || !files.Mirroring {
		t.Fatal("未建立磁盘副本")
	}
	detail := path + "/files/" + archive.ID
	var log p.AuditDownload
	admin.send("GET", detail+"?level=error&word=faulttest", nil, 200, &log)
	if !strings.Contains(log.Content, "FaultTest") || strings.Count(log.Content, "\n") != 1 || auditDigest(log.Content) != log.Digest {
		t.Fatal("级别过滤或摘要异常")
	}
	admin.send("GET", detail+"?level=unexpected", nil, 400, nil)
	admin.send("GET", path+"/files?name=other.log", nil, 400, nil)
	cleanup := p.AuditLogCleanup{Digest: archive.Digest}
	admin.send("POST", detail+"/cleanup", cleanup, 409, nil)
	now = now.Add(25 * time.Hour)
	admin.sms(owner, "", 200)
	admin.send("POST", detail+"/cleanup", p.AuditLogCleanup{Digest: "bad"}, 409, nil)
	local := filepath.Join(dir, name)
	original := must(os.ReadFile(local))
	if err := os.WriteFile(local, []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	admin.send("GET", detail, nil, 409, nil)
	admin.send("POST", detail+"/cleanup", cleanup, 409, nil)
	if string(must(os.ReadFile(local))) != "foreign" {
		t.Fatal("改写的文件不能被清理")
	}
	if err := os.WriteFile(local, original, 0600); err != nil {
		t.Fatal(err)
	}
	admin.send("POST", detail+"/cleanup", cleanup, 200, nil)
	if _, err := os.Lstat(local); !os.IsNotExist(err) {
		t.Fatal("到期副本仍在")
	}
	admin.send("GET", detail, nil, 200, &log)
	if string(original) != log.Content || log.Digest != archive.Digest {
		t.Fatal("清理不能改变签名档案")
	}
	admin.send("GET", path+"/files?name="+name, nil, 200, &files)
	if files.Items[0].State != "purged" {
		t.Fatal("未记录清理操作")
	}
}
