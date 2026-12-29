package platform

import (
	"strings"
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func checkSweep(t *testing.T, app *Server, admin *federationBrowser) {
	t.Helper()
	const path = "/v1/maintenance/cleanup"
	for _, run := range []struct {
		id, state string
		at        int64
	}{
		{"old", "success", app.now() - 35*86400}, {"active", "running", app.now() - 35*86400}, {"recent", "success", app.now() - 10*86400},
	} {
		must(app.db.ExecContext(ctx, "INSERT INTO kit_runs(id,task,state,started,ended,processed) VALUES(?,'cleanup',?,?,?,1)", run.id, run.state, run.at-10, run.at))
	}
	var before p.MaintenanceCleanup
	admin.send("GET", path, nil, 200, &before)
	if before.Runs != 1 {
		t.Fatal("不应清理运行中或近期任务")
	}
	wrong := before
	wrong.Before++
	admin.send("POST", path, wrong, 409, nil)
	var result p.MaintenanceSweep
	admin.send("POST", path, before, 200, &result)
	if result.Runs != 1 || result.Pruned != before.Challenges+before.Sessions+before.Tickets {
		t.Fatal("清理结果不符")
	}
	admin.send("POST", path, before, 409, nil)
	var hist p.MaintenanceSweeps
	admin.send("GET", path+"/history", nil, 200, &hist)
	if hist.Total < 1 || hist.Items[0].ID != result.ID {
		t.Fatal("历史清理批次缺失")
	}
	count := func(want int) {
		t.Helper()
		var n int
		if err := app.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_runs WHERE id IN ('old','active','recent')").Scan(&n); err != nil || n != want {
			t.Fatal("任务历史异常", err)
		}
	}
	count(2)
	restore := path + "/" + result.ID + "/restore"
	admin.send("POST", restore, nil, 200, nil)
	count(3)
	admin.send("POST", restore, nil, 409, nil)
}
func TestMaintenanceLifecycle(t *testing.T) {
	cfg := maintenanceConfig(t)
	cfg.Modules = []string{"federation", "maintenance"}
	now := time.Now()
	cfg.Clock = func() time.Time { return now }
	t.Setenv("YISURKIT_RELEASE_VERSION", "v1.1")
	app := must(Open(ctx, cfg))
	defer app.Close()
	admin := &federationBrowser{t: t, app: app}
	admin.sms(owner, "", 200)
	must(app.db.ExecContext(ctx, "INSERT INTO kit_fed_pending(proof,purpose,payload,expires_at) VALUES('unused-ticket','test','private',?)", now.Unix()-86400))
	now = now.Add(40 * 24 * time.Hour)
	admin.sms(owner, "", 200)
	var before p.MaintenanceCleanup
	admin.send("GET", "/v1/maintenance/cleanup", nil, 200, &before)
	if before.Tickets != 1 || before.Challenges == 0 || strings.Contains(encoded(before), "private") {
		t.Fatal("预览应隔离旧的临时授权记录")
	}
	checkSweep(t, app, admin)
	admin.send("GET", "/v1/maintenance/cleanup", nil, 200, &before)
	if before.Tickets+before.Sessions+before.Challenges != 0 {
		t.Fatal("清理后仍有过期授权记录")
	}
	t.Setenv("YISURKIT_RELEASE_VERSION", "v1.2")
	for range 2 {
		if err := app.observeRelease(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var history p.ReleaseEvents
	admin.send("GET", "/v1/maintenance/releases", nil, 200, &history)
	if history.Total != 2 || history.Items[0].Previous != "v1.1" || history.Items[0].Version != "v1.2" || history.Items[0].Kind != "observed" {
		t.Fatal("相同版本被重复登记或版本变更未记录")
	}
}
