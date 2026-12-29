package platform

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/cache"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestObservationRedis(t *testing.T) {
	address := os.Getenv("YISURKIT_OBS_TEST_REDIS")
	if address == "" {
		t.Skip("未配置隔离的 Redis 测试实例")
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		t.Fatal("仅允许专用回环 Redis 实例")
	}
	client := must(cache.Open(ctx, cache.Options{Addr: address, Prefix: "monitor_" + random(12)}))
	f := start(t, func(cfg *Config) { cfg.Modules = []string{"observability"}; cfg.Cache = client })
	if _, hit, err := client.Get(ctx, "metric"); err != nil || hit {
		t.Fatal("未记录未命中", err)
	}
	if err := client.Set(ctx, "metric", []byte("ok"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, hit, err := client.Get(ctx, "metric"); err != nil || !hit {
		t.Fatal("未命中测试值", err)
	}
	m := must(f.admin.MonitorCheck(ctx))
	values := map[string]float64{}
	for _, v := range m.Metrics {
		if v.Available {
			values[v.Key] = v.Value
		}
	}
	if values["cache_memory_bytes"] <= 0 || values["cache_connections"] < 1 || values["cache_hit_percent"] != 50 || values["cache_online"] != 1 {
		t.Fatal("实际 Redis 缓存计量不完整")
	}
}

func TestObservationPlatform(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_OBS_TEST")
	token := random(32)
	t.Setenv("YISURKIT_OBS_NODE", "test-node")
	t.Setenv("YISURKIT_METRICS_TOKEN", token)
	t.Setenv("YISURKIT_OTLP_TRACES_URL", "")
	t.Setenv("YISURKIT_OTLP_TOKEN", "")
	f := start(t, func(cfg *Config) {
		if opts.Driver != "" {
			cfg.Database, cfg.DatabaseOptions = "", opts
		}
		cfg.Modules = []string{"gateway", "observability", "messages", "jobs"}
	})
	admin := f.admin
	user, _ := f.login("19900000004")
	_, err := user.MonitorOverview(ctx)
	wantCode(t, err, "forbidden")
	_, err = user.AlertSettings(ctx)
	wantCode(t, err, "forbidden")
	if err = f.app.RegisterHealthCheck("dependency", func(context.Context) error { return errors.New("private-data") }); err != nil {
		t.Fatal(err)
	}
	if err = f.app.RegisterHealthCheck("broken", func(context.Context) error { panic("private-dependency") }); err != nil {
		t.Fatal(err)
	}
	m := must(admin.MonitorCheck(ctx))
	for _, k := range []string{"application", "database", "cache.local", "configuration", "storage", "dependency.broken", "dependency.dependency"} {
		expected := "healthy"
		if strings.HasPrefix(k, "dependency.") {
			expected = "unhealthy"
		}
		if !slices.ContainsFunc(m.Checks, func(v p.MonitorHealth) bool { return v.Key == k && v.State == expected }) {
			t.Fatal("健康检查缺漏", k, m.Checks)
		}
	}
	for _, k := range []string{"cpu_cores", "jobs_waiting", "db_queries_total", "cache_online", "unhealthy", "requests"} {
		if !slices.ContainsFunc(m.Metrics, func(v p.MonitorMetric) bool { return v.Key == k && v.Available }) {
			t.Fatal("缺少指标", k)
		}
	}
	if stats, ok := storage.QueryStats(f.app.db); !ok || stats.Total == 0 {
		t.Fatal("应用驱动没有采集执行时长")
	}
	trace := strings.Repeat("4", 32)
	req := must(http.NewRequest("GET", f.url+"/v1/health", nil))
	req.Header.Set("Traceparent", "00-"+trace+"-"+strings.Repeat("8", 16)+"-01")
	resp := must(http.DefaultClient.Do(req))
	resp.Body.Close()
	if resp.Header.Get("X-Trace-ID") != trace {
		t.Fatal("未沿用 W3C Trace ID")
	}
	entries := must(admin.MonitorTraces(ctx, p.TraceLookup{TraceID: trace}))
	if len(entries.Items) != 1 || entries.Items[0].Operation != "Health" {
		t.Fatal("缺少 Trace", entries, resp.StatusCode)
	}
	f.app.gateway.flush(ctx, 4096)
	var traceCount int
	if f.app.db.QueryRow("SELECT COUNT(*) FROM kit_access_log WHERE trace_id=?", trace).Scan(&traceCount) != nil || traceCount == 0 {
		t.Fatal("访问日志与监控链路不一致")
	}
	for _, allowed := range []bool{false, true} {
		req := must(http.NewRequest("GET", f.url+"/v1/observability/metrics", nil))
		if allowed {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp := must(http.DefaultClient.Do(req))
		text := string(must(io.ReadAll(resp.Body)))
		resp.Body.Close()
		if !allowed && resp.StatusCode != 401 || allowed && (resp.StatusCode != 200 || !strings.Contains(text, "# TYPE yisurkit_db_queries_total counter") || strings.Contains(text, token) || strings.Contains(text, owner)) {
			t.Fatal("指标鉴权或格式错误", resp.StatusCode)
		}
	}
	diagnosis := encoded(must(admin.MonitorDiagnostics(ctx)))
	for _, secret := range []string{token, "private-data", "private-dependency", f.session.User.ID, owner, "test-node", trace} {
		if strings.Contains(diagnosis, secret) {
			t.Fatal("诊断信息未脱敏")
		}
	}
	if list := must(admin.AlertRecipients(ctx, p.RecipientSearch{})); list.Total < 1 {
		t.Fatal("缺少可选接收人")
	}
	rule := p.AlertRule{Name: "异常依赖", Enabled: true, Metric: "unhealthy", Threshold: 1, Compare: "gte", Seconds: 10, Level: "critical", Channels: []string{"inbox"}, Recipients: []string{f.session.User.ID}}
	rule = must(admin.SaveAlertRule(ctx, "dependencies", rule))
	if rule.Revision != 1 || len(must(admin.AlertSettings(ctx)).Rules) != 1 {
		t.Fatal("配置缺失")
	}
	old := rule
	old.Revision = 0
	_, err = admin.SaveAlertRule(ctx, rule.Key, old)
	wantCode(t, err, "revision_conflict")
	mute := must(admin.SaveAlertMute(ctx, "maintenance", p.AlertMute{Rule: rule.Key, From: f.clock.Load(), Until: f.clock.Load() + 20, Reason: "发布"}))
	x := f.app.observer()
	push := func(delta int64, n float64, available bool) {
		now := f.clock.Add(delta)
		node := x.node
		node.LastSeen = now
		snap := p.MonitorSnapshot{At: now, Node: node, Metrics: []p.MonitorMetric{{Key: rule.Metric, Value: n, Available: available}}}
		if err := x.evaluate(ctx, snap); err != nil {
			t.Fatal(err)
		}
	}
	notices := func() int { return must(admin.Inbox(ctx, p.InboxQuery{Kind: "alert"})).Total }
	events := func() p.AlertEvents { return must(admin.AlertEvents(ctx, p.AlertSearch{Rule: rule.Key})) }
	push(0, 2, true)
	if events().Total != 0 {
		t.Fatal("忽略持续时间")
	}
	push(10, 2, true)
	opened := events()
	if opened.Total != 1 || opened.Items[0].Delivery != "muted" || notices() != 0 {
		t.Fatal("维护窗口未静默", opened)
	}
	push(10, 2, true)
	push(10, 2, true)
	opened = events()
	if opened.Total != 1 || opened.Items[0].Delivery != "queued" || notices() != 1 {
		t.Fatal("到期降噪或幂等失败", opened)
	}
	item := opened.Items[0]
	ack := must(admin.RespondAlert(ctx, item.ID, p.AlertAction{Action: "acknowledge", Revision: item.Revision}))
	_, err = admin.RespondAlert(ctx, item.ID, p.AlertAction{Action: "close", Revision: item.Revision, Note: "过期"})
	wantCode(t, err, "revision_conflict")
	push(10, 0, false)
	if events().Items[0].State != "acknowledged" {
		t.Fatal("指标缺失不应自动恢复")
	}
	push(10, 0, true)
	recovered := events().Items[0]
	if ack.State != "acknowledged" || recovered.State != "recovered" || recovered.RecoveryDelivery != "queued" || notices() != 2 {
		t.Fatal("恢复通知缺失")
	}
	closed := must(admin.RespondAlert(ctx, item.ID, p.AlertAction{Action: "close", Revision: recovered.Revision, Note: "已排查"}))
	if closed.State != "closed" || len(must(admin.AlertHistory(ctx, item.ID)).Items) != 5 {
		t.Fatal("状态流转历史不完整")
	}
	incident := must(admin.SaveIncident(ctx, p.AlertIncident{OwnerID: f.session.User.ID, Title: "处理依赖故障", EventID: item.ID, State: "investigating", Progress: "已切换"}))
	incident.State, incident.Resolution, incident.Review = "reviewed", "已回滚", "补充回归检查"
	must(admin.SaveIncident(ctx, incident))
	if list := must(admin.AlertIncidents(ctx, p.Page{})); list.Total != 1 || list.Items[0].State != "reviewed" {
		t.Fatal("缺少故障复盘记录")
	}
	f.clock.Add(61)
	api := moduleLogin(t, f.url, owner)
	var filtered p.AlertIncidents
	api.call(t, "GET", "/v1/observability/incidents/search?state=reviewed&id="+incident.ID+"&eventId="+item.ID+"&ownerId="+f.session.User.ID, "", 200, &filtered)
	if filtered.Total != 1 || must(admin.AlertEvents(ctx, p.AlertSearch{ID: item.ID, Level: "critical", Node: item.Node})).Total != 1 {
		t.Fatal("故障或告警关联查询错误")
	}
	var trend p.MetricHistory
	api.call(t, "GET", "/v1/observability/series?metric=cpu_cores", "", 200, &trend)
	if len(trend.Items) == 0 || trend.Node != x.node.ID || trend.Metric != "cpu_cores" {
		t.Fatal("缺少指标趋势")
	}
	api.call(t, "GET", "/v1/observability/series?metric=private-dependency", "", 400, nil)
	if overview := must(admin.MonitorOverview(ctx)); len(overview.Nodes) != 1 || !overview.Nodes[0].Current || !overview.MetricsEnabled {
		t.Fatal("节点状态异常")
	}
	must(admin.DeleteAlertMute(ctx, mute.Key, p.Revision{Revision: mute.Revision}))
	must(admin.DeleteAlertRule(ctx, rule.Key, p.Revision{Revision: rule.Revision}))
	if len(must(admin.AlertSettings(ctx)).Rules) != 0 || events().Total != 1 {
		t.Fatal("删除规则时历史事件丢失")
	}
	rule = must(admin.SaveAlertRule(ctx, "backlog", p.AlertRule{Name: "积压", Metric: "jobs_waiting", Compare: "gt", Level: "warning", Enabled: true}))
	var wg sync.WaitGroup
	for _, node := range []string{"a", "b", "c"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			now := f.clock.Load()
			sample := p.MonitorSnapshot{At: now, Node: p.MonitorNode{ID: node, LastSeen: now}, Metrics: []p.MonitorMetric{{Key: "jobs_waiting", Value: 3, Available: true}}}
			if err := x.evaluate(ctx, sample); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if events().Total != 1 {
		t.Fatal("共享队列告警未按集群去重")
	}
}
