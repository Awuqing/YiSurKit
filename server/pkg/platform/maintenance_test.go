package platform

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/oxs"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func maintenanceConfig(t *testing.T) Config {
	t.Helper()
	cfg := newConfig(t)
	cfg.DataDir = t.TempDir()
	t.Setenv("YISURKIT_BACKUP_DIR", filepath.Join(cfg.DataDir, "vault"))
	t.Setenv("YISURKIT_BACKUP_KEY", random(32))
	t.Setenv("YISURKIT_BACKUP_DRILL_DIR", filepath.Join(cfg.DataDir, "drills"))
	t.Setenv("YISURKIT_BACKUP_DRILL_DSN", "")
	return cfg
}
func TestMaintenanceDatabase(t *testing.T) {
	cfg := maintenanceConfig(t)
	driver, source, target := os.Getenv("YISURKIT_MAINTENANCE_TEST_DRIVER"), os.Getenv("YISURKIT_MAINTENANCE_TEST_DSN"), os.Getenv("YISURKIT_MAINTENANCE_TEST_TARGET")
	if driver != "" || source != "" || target != "" {
		if driver != "mysql" && driver != "postgres" || source == "" || target == "" || target == source {
			t.Fatal("请指定同方言的两个专用隔离空库")
		}
		cfg.Database = ""
		cfg.RequireEmptyDatabase = true
		cfg.DatabaseOptions = storage.Options{Driver: storage.Dialect(driver), DSN: source}
		t.Setenv("YISURKIT_BACKUP_DRILL_DSN", target)
	}
	app := must(Open(ctx, cfg))
	defer app.Close()
	admin := &federationBrowser{t: t, app: app}
	admin.sms(owner, "", 200)
	user := &federationBrowser{t: t, app: app}
	user.sms("13912345679", "", 200)
	const path = "/v1/maintenance/backups"
	user.send("GET", "/v1/maintenance", nil, 403, nil)
	user.send("POST", path, nil, 403, nil)
	var info p.MaintenanceInfo
	admin.send("GET", "/v1/maintenance", nil, 200, &info)
	if !info.Ready || !info.DrillReady || len(info.History) == 0 || info.Plan.Enabled || strings.Contains(encoded(info), cfg.DataDir) {
		t.Fatal("维护状态异常")
	}
	plan := info.Plan
	plan.Enabled, plan.Hours, plan.RetainDays = true, 2, 5
	admin.send("PUT", "/v1/maintenance/plan", plan, 200, &info.Plan)
	admin.send("PUT", "/v1/maintenance/plan", plan, 409, nil)
	data := bytes.Repeat([]byte("单系统私有文件\n"), 16000)
	var file p.File
	admin.send("POST", "/v1/files", p.Upload{Name: "private.txt", Data: data}, 200, &file)
	run := func(v p.BackupRun, expected string) p.BackupRun {
		t.Helper()
		if err := app.runMaintenance(ctx); err != nil {
			t.Fatal(err)
		}
		actual := must(scanBackup(app.db.QueryRowContext(ctx, backupSQL+" WHERE id=?", v.ID)))
		if actual.State != expected {
			t.Fatalf("任务 %s 应为 %s，实际为 %s (%s)", v.Kind, expected, actual.State, actual.Reason)
		}
		return actual
	}
	var snapshot, job p.BackupRun
	admin.send("POST", path, nil, 200, &snapshot)
	admin.send("POST", path, nil, 409, nil)
	snapshot = run(snapshot, "succeeded")
	if snapshot.Bytes < 1 || len(snapshot.Digest) != 64 || snapshot.Files != 1 || snapshot.FileBytes != int64(len(data)) || snapshot.Tables < 20 || snapshot.Records < 10 {
		t.Fatal("快照统计不符合实际记录")
	}
	archive := filepath.Join(cfg.DataDir, "vault", snapshot.ID+".kit")
	raw := must(os.ReadFile(archive))
	if bytes.Contains(raw, []byte("private.txt")) || bytes.Contains(raw, []byte("单系统私有文件")) || bytes.Contains(raw, []byte(file.ID)) {
		t.Fatal("归档不应含有明文")
	}
	action := path + "/" + snapshot.ID
	targetVersion := p.ReleaseTarget{Version: "next-release"}
	admin.send("POST", action+"/preflight", p.ReleaseTarget{Version: info.Version}, 400, nil)
	user.send("POST", action+"/preflight", targetVersion, 403, nil)
	admin.send("POST", action+"/preflight", targetVersion, 200, &job)
	if run(job, "failed").Reason != "drill_required" {
		t.Fatal("未演练备份不能通过升级预检")
	}
	admin.send("POST", action+"/verify", nil, 200, &job)
	run(job, "succeeded")
	admin.send("POST", action+"/drill", p.BackupDrill{Confirm: "other"}, 400, nil)
	request := p.BackupDrill{Confirm: snapshot.ID}
	user.send("POST", action+"/drill", request, 403, nil)
	check := app.maintenance()
	if emptyDrillDB(ctx, app.db) == nil {
		t.Fatal("不能演练到源库")
	}
	// 备份以后产生的数据不能进入演练副本。
	admin.send("POST", "/v1/files", p.Upload{Name: "after.txt", Data: []byte("后续业务")}, 200, nil)
	admin.send("POST", action+"/drill", request, 200, &job)
	job = run(job, "succeeded")
	opts := check.target
	dir := filepath.Join(cfg.DataDir, "drills", job.ID)
	if driver == "" {
		opts.DSN = filepath.Join(dir, "service.db")
	}
	dest := must(storage.OpenApplication(ctx, opts))
	defer dest.Close()
	for _, test := range []struct {
		sql   string
		count int
	}{
		{`SELECT COUNT(*) FROM kit_environment WHERE mode='drill'`, 1},
		{"SELECT COUNT(*) FROM kit_files", 1},
		{"SELECT COUNT(*) FROM users", 2},
		{"SELECT COUNT(*) FROM kit_backup_plan WHERE enabled=0", 1},
	} {
		var n int
		if err := dest.QueryRowContext(ctx, test.sql).Scan(&n); err != nil || n != test.count {
			t.Fatal("演练数据不匹配", test.sql)
		}
	}
	files := must(blob.NewLocal(filepath.Join(dir, "files")))
	if !bytes.Equal(data, must(files.Get(ctx, file.ID))) {
		t.Fatal("恢复后的文件内容不同")
	}
	admin.send("POST", action+"/preflight", targetVersion, 200, &job)
	checked := run(job, "succeeded")
	var releases p.ReleaseEvents
	admin.send("GET", "/v1/maintenance/releases", nil, 200, &releases)
	if releases.Total < 3 || releases.Items[0].ID != checked.ID || releases.Items[0].State != "succeeded" || releases.Items[0].Snapshot != snapshot.ID {
		t.Fatal("未记录升级预检")
	}
	rollback := "/v1/maintenance/releases/" + checked.ID + "/rollback"
	admin.send("POST", rollback, p.BackupDrill{Confirm: "wrong"}, 400, nil)
	if driver == "" {
		admin.send("POST", rollback, request, 200, &job)
		recovery := run(job, "succeeded")
		if recovery.Kind != "rollback" || recovery.Snapshot != snapshot.ID {
			t.Fatal("回退未使用原快照")
		}
	}
	checkSweep(t, app, admin)
	if emptyDrillDB(ctx, dest) == nil {
		t.Fatal("不能覆盖有效演练数据库")
	}
	if driver != "" {
		admin.send("POST", action+"/drill", request, 200, &job)
		if run(job, "failed").Reason != "target" {
			t.Fatal("重复演练未拒绝非空目标库")
		}
		if isolated := os.Getenv("YISURKIT_MAINTENANCE_TEST_OFFLINE"); isolated != "" {
			if isolated == source || isolated == target {
				t.Fatal("离线演练必须另外指定独占空库")
			}
			t.Setenv("YISURKIT_BACKUP_DRILL_DSN", isolated)
			drilled := must(OfflineBackup(ctx, Config{}, snapshot.ID, snapshot.Digest, true))
			if drilled.State != "succeeded" || drilled.Files != 1 {
				t.Fatal("离线恢复结果不正确")
			}
		}
	}
	var live int
	if err := app.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_files").Scan(&live); err != nil || live != 2 {
		t.Fatal("演练影响了原库")
	}
	if _, err := app.db.ExecContext(ctx, "UPDATE kit_backup_plan SET next_at=0"); err != nil {
		t.Fatal(err)
	}
	if err := app.runMaintenance(ctx); err != nil {
		t.Fatal(err)
	}
	scheduled := must(scanBackup(app.db.QueryRowContext(ctx, backupSQL+" WHERE scheduled=1")))
	if scheduled.State != "succeeded" || scheduled.Files != 2 || scheduled.ExpiresAt != scheduled.CreatedAt+5*86400 {
		t.Fatal("计划备份或保留期异常")
	}
	raw[len(raw)/2] ^= 1
	if err := os.WriteFile(archive, raw, 0600); err != nil {
		t.Fatal(err)
	}
	admin.send("POST", action+"/verify", nil, 200, &job)
	if run(job, "failed").Reason != "integrity" {
		t.Fatal("损坏归档不应通过校验")
	}
	admin.send("POST", action+"/drill", request, 200, &job)
	if run(job, "failed").Reason != "integrity" {
		t.Fatal("恢复前必须完整校验")
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "drills", job.ID)); !os.IsNotExist(err) {
		t.Fatal("损坏归档不应触碰目标")
	}
	var histories p.BackupRuns
	admin.send("GET", path, nil, 200, &histories)
	for _, secret := range []string{cfg.DataDir, os.Getenv("YISURKIT_BACKUP_KEY"), "private.txt", file.ID, source, target} {
		if secret != "" && strings.Contains(encoded(histories), secret) {
			t.Fatal("历史中含有敏感信息")
		}
	}
	var alerts int
	if err := app.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_inbox WHERE target='/maintenance' AND kind='alert'").Scan(&alerts); err != nil || alerts < 2 {
		t.Fatal("失败没有产生站内告警")
	}
}
func TestMaintenanceOffline(t *testing.T) {
	cfg := maintenanceConfig(t)
	cfg.Modules = []string{"maintenance", "oxs"}
	app := must(Open(ctx, cfg))
	defer app.Close()
	admin := oxsLogin(t, app, owner)
	data := bytes.Repeat([]byte("正文"), 110000)
	f := admin.upload("long.txt", data, nil, false)
	var snapshot p.BackupRun
	admin.call("POST", "/v1/maintenance/backups", nil, &snapshot, 200)
	if err := app.runMaintenance(ctx); err != nil {
		t.Fatal(err)
	}
	snapshot = must(scanBackup(app.db.QueryRowContext(ctx, backupSQL+" WHERE id=?", snapshot.ID)))
	if snapshot.State != "succeeded" {
		t.Fatal("分片快照未完成")
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	unknown := Config{Database: filepath.Join(cfg.DataDir, "unknown.db")}
	if _, err := OfflineBackup(ctx, unknown, snapshot.ID, strings.Repeat("0", 64), true); err == nil {
		t.Fatal("没有核对独立保存的摘要")
	}
	report := must(OfflineBackup(ctx, unknown, snapshot.ID, snapshot.Digest, false))
	if report.Files != 1 || report.FileBytes != int64(len(data)) {
		t.Fatal("离线校验记录不匹配")
	}
	report = must(OfflineBackup(ctx, unknown, snapshot.ID, snapshot.Digest, true))
	if _, err := os.Stat(unknown.Database); !os.IsNotExist(err) {
		t.Fatal("离线演练不应打开源库")
	}
	dir := filepath.Join(cfg.DataDir, "drills", report.ID)
	db := must(storage.Open(ctx, filepath.Join(dir, "service.db")))
	defer db.Close()
	target := must(location(ctx, db, f.ID))
	files := must(blob.NewLocal(filepath.Join(dir, "files")))
	resolver := oxs.Resolver{Base: files}
	if len(target.Keys) != 2 || !bytes.Equal(data, must(resolver.ReadSmall(ctx, target))) {
		t.Fatal("分片演练内容不完整")
	}
	if bin := os.Getenv("YISURKIT_MAINTENANCE_TEST_BIN"); bin != "" {
		for _, cmd := range []string{"verify", "drill"} {
			out, err := exec.Command(bin, cmd, snapshot.ID, snapshot.Digest).CombinedOutput()
			if err != nil || !bytes.Contains(out, []byte("校验通过")) || bytes.Contains(out, []byte(cfg.DataDir)) {
				t.Fatal("离线命令失败", cmd)
			}
		}
	}
}

func TestMaintenanceBrowser(t *testing.T) {
	web := os.Getenv("YISURKIT_MAINTENANCE_TEST_WEB")
	if web == "" || testing.Short() {
		t.Skip("未指定本机构建的 Web 目录")
	}
	cfg := maintenanceConfig(t)
	cfg.Modules = []string{"maintenance", "messages"}
	var h http.Handler
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	defer srv.Close()
	cfg.Origin = "http://" + srv.Listener.Addr().String()
	app := must(Open(ctx, cfg))
	defer app.Close()
	must(app.db.ExecContext(ctx, "INSERT INTO kit_runs(id,task,state,started,ended,processed) VALUES('old-cleanup','cleanup','success',?,?,1)", app.now()-40*86400, app.now()-39*86400))
	h = must(app.WithWeb(filepath.Join(web, "dist")))
	srv.Start()
	work, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- app.RunWorker(work) }()
	command := exec.CommandContext(work, "node", "src/features/maintenance/acceptance.mjs", srv.URL)
	command.Dir = web
	command.Env = append(os.Environ(), "DEBUG=")
	output, err := command.CombinedOutput()
	cancel()
	if workerErr := <-done; workerErr != nil {
		t.Fatal(workerErr)
	}
	if err != nil {
		t.Fatalf("维护验收失败 %v\n%s", err, output)
	}
}
