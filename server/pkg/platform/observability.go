package platform

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/monitor"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerModule(moduleSpec{
		Key: "observability", Title: "运行监控与告警", Description: "查看服务指标、告警、故障和诊断结果",
		Permissions: []p.Permission{
			{Key: "observability.read", Name: "查看服务状态、告警与故障", Global: true},
			{Key: "observability.manage", Name: "配置告警规则、维护窗口和接收人", Global: true},
			{Key: "observability.respond", Name: "确认、关闭告警与处理故障", Global: true},
			{Key: "observability.diagnose", Name: "自检、查看追踪与导出诊断信息", Global: true},
		},
		Menus: []p.Menu{moduleMenu("observability", "kit_ops", "运行监控与告警", "Monitoring & alerts", "observability.read", 41)},
		Routes: []route{
			endpoint("MonitorOverview", "GET", "/observability/overview", "observability.read", "服务、资源、依赖与节点运行指标", handleMonitorOverview),
			endpoint("MetricHistory", "GET", "/observability/series", "observability.read", "查看本实例最近十五分钟指标趋势", handleMetricHistory),
			endpoint("MonitorCheck", "POST", "/observability/check", "observability.diagnose", "执行服务自检", handleMonitorCheck),
			endpoint("MonitorTraces", "GET", "/observability/traces", "observability.diagnose", "按 Trace ID 查看本实例最近链路", handleMonitorTraces),
			endpoint("MonitorDiagnostics", "POST", "/observability/diagnostics", "observability.diagnose", "导出不含业务数据的诊断信息", handleMonitorDiagnostics),
			endpoint("AlertSettings", "GET", "/observability/settings", "observability.manage", "告警规则与维护窗口", handleAlertSettings),
			endpoint("AlertRecipients", "GET", "/observability/recipients", "observability.read", "选择告警接收人或故障负责人", handleAlertRecipients),
			endpoint("SaveAlertRule", "PUT", "/observability/rules/{key}", "observability.manage", "保存告警规则", handleSaveAlertRule),
			endpoint("DeleteAlertRule", "DELETE", "/observability/rules/{key}", "observability.manage", "删除告警规则并保留历史", handleDeleteAlertRule),
			endpoint("SaveAlertMute", "PUT", "/observability/mutes/{key}", "observability.manage", "设置告警静默窗口", handleSaveAlertMute),
			endpoint("DeleteAlertMute", "DELETE", "/observability/mutes/{key}", "observability.manage", "移除告警静默窗口", handleDeleteAlertMute),
			endpoint("AlertEvents", "GET", "/observability/events", "observability.read", "查询告警事件", handleAlertEvents),
			endpoint("AlertHistory", "GET", "/observability/history/{id}", "observability.read", "查看告警和故障处理记录", handleAlertHistory),
			endpoint("RespondAlert", "POST", "/observability/events/{id}", "observability.respond", "确认或关闭告警", handleRespondAlert),
			endpoint("AlertIncidents", "GET", "/observability/incidents", "observability.read", "查看故障记录与复盘", handleAlertIncidents),
			endpoint("SearchIncidents", "GET", "/observability/incidents/search", "observability.read", "筛选状态、负责人和关联告警", searchIncidents),
			endpoint("SaveIncident", "POST", "/observability/incidents", "observability.respond", "登记、分派或更新故障", handleSaveIncident),
		}, Setup: setupObservability,
		Worker: func(ctx context.Context, s *Server) { s.observer().tick(ctx) },
		Stop:   func(s *Server) { s.observer().stop() },
	})
}

const observationSchema = `CREATE TABLE kit_obs_nodes(
 node_id VARCHAR(96) PRIMARY KEY, last_seen BIGINT NOT NULL, payload TEXT NOT NULL
);
CREATE TABLE kit_obs_rules(
 rule_key VARCHAR(64) PRIMARY KEY, actor_id VARCHAR(128) NOT NULL, payload TEXT NOT NULL
);
CREATE TABLE kit_obs_mutes(
 mute_key VARCHAR(64) PRIMARY KEY, rule_key VARCHAR(64) NOT NULL, until_at BIGINT NOT NULL, payload TEXT NOT NULL
);
CREATE TABLE kit_obs_states(
 rule_key VARCHAR(64) NOT NULL, node_id VARCHAR(96) NOT NULL, since_at BIGINT NOT NULL, observed_at BIGINT NOT NULL, event_id VARCHAR(64) NOT NULL,
 PRIMARY KEY(rule_key,node_id)
);
CREATE TABLE kit_obs_events(
 id VARCHAR(64) PRIMARY KEY, rule_key VARCHAR(64) NOT NULL, state VARCHAR(32) NOT NULL, fired_at BIGINT NOT NULL, payload TEXT NOT NULL
);
CREATE INDEX kit_obs_event_state ON kit_obs_events(state,fired_at);
CREATE INDEX kit_obs_event_rule ON kit_obs_events(rule_key,fired_at);
CREATE TABLE kit_obs_incidents(
 id VARCHAR(64) PRIMARY KEY, updated_at BIGINT NOT NULL, payload TEXT NOT NULL
);
CREATE INDEX kit_obs_incident_time ON kit_obs_incidents(updated_at);
CREATE TABLE kit_obs_history(
 id VARCHAR(64) PRIMARY KEY, target_id VARCHAR(64) NOT NULL, created_at BIGINT NOT NULL, payload TEXT NOT NULL
);
CREATE INDEX kit_obs_changes ON kit_obs_history(target_id,created_at);`

var observationID = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,96}$`)

func setupObservability(ctx context.Context, s *Server) error {
	trace, err := monitor.NewTracer(s.env("OTLP_TRACES_URL"), s.env("OTLP_TOKEN"), s.cfg.Local)
	if err != nil {
		return err
	}
	x := &observationRuntime{s: s, traces: trace, probes: map[string]func(context.Context) error{}}
	x.local, _ = s.cfg.Files.(*blob.Local)
	x.node.ID = s.env("OBS_NODE")
	if x.node.ID == "" {
		name, _ := os.Hostname()
		x.node.ID = fmt.Sprintf("node-%x", digest(name + "\x00" + s.cfg.DataDir)[:6])
	}
	x.node.Version = s.env("RELEASE_VERSION")
	if x.node.Version == "" {
		x.node.Version = "dev"
		if info, ok := debug.ReadBuildInfo(); ok && observationID.MatchString(info.Main.Version) {
			x.node.Version = info.Main.Version
		}
	}
	if !observationID.MatchString(x.node.ID) || !observationID.MatchString(x.node.Version) {
		return errors.New("运行监控节点名或版本标记无效")
	}
	trace.SetResource(x.node.ID, x.node.Version)
	x.node.StartedAt = s.started
	x.node.Config = fmt.Sprintf("%x", digest(encoded([]any{s.cfg.active, s.cfg.Local, s.cfg.FileDriver, storage.DialectFor(s.db), s.env("OBS_CONFIG_VERSION")}))[:8])
	if key := s.env("METRICS_TOKEN"); key != "" {
		if len(key) < 32 || len(key) > 512 || strings.ContainsAny(key, " \r\n\t") {
			return errors.New("指标访问令牌须为 32 至 512 个字节且无空白符")
		}
		x.access = digest(key)
		s.mountNative("Prometheus", x.prometheus)
	}
	if err = migrateModule(ctx, s, "observability", observationSchema); err != nil {
		return err
	}
	s.modules["observability"] = x
	return nil
}

// RegisterHealthCheck 注册业务代码持有的依赖探活函数。仅输出代号、状态和耗时，不接收用户输入地址。
func (s *Server) RegisterHealthCheck(key string, check func(context.Context) error) error {
	x := s.observer()
	if x == nil || !validKey(key) || check == nil {
		return errors.New("健康检查未启用或定义无效")
	}
	x.probesMu.Lock()
	defer x.probesMu.Unlock()
	if x.probes[key] != nil || len(x.probes) >= 16 {
		return errors.New("检查代号重复或已达上限")
	}
	x.probes[key] = check
	return nil
}

func (x *observationRuntime) tick(ctx context.Context) {
	x.mu.Lock()
	defer x.mu.Unlock()
	now := x.s.now()
	if x.stopped || x.done != nil || x.next > now && !x.traces.Pending() {
		return
	}
	work, cancel := context.WithTimeout(ctx, 8*time.Second)
	done := make(chan struct{})
	x.done, x.stopWorker = done, cancel
	sample := now >= x.next
	if sample {
		x.next = now + 10
	}
	go func() {
		defer func() {
			cancel()
			x.mu.Lock()
			close(done)
			x.done = nil
			x.stopWorker = nil
			x.mu.Unlock()
		}()
		if sample {
			snapshot := x.snapshot(work, false)
			if err := x.evaluate(work, snapshot); err != nil {
				x.mu.Lock()
				x.next = min(x.next, now+2)
				x.mu.Unlock()
			}
		}
		x.traces.Flush(work)
	}()
}
func (x *observationRuntime) stop() {
	x.mu.Lock()
	x.stopped = true
	done := x.done
	if x.stopWorker != nil {
		x.stopWorker()
	}
	x.mu.Unlock()
	if done != nil {
		<-done
	}
	if x.traces.Pending() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		x.traces.Flush(ctx)
	}
}

func (x *observationRuntime) prometheus(w http.ResponseWriter, r *http.Request) {
	x.s.newRequest(w, r, Operation{Name: "Prometheus"})
	a := r.Header.Values("Authorization")
	if len(a) != 1 || !strings.HasPrefix(a[0], "Bearer ") || !hmac.Equal(x.access, digest(strings.TrimPrefix(a[0], "Bearer "))) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	snap := x.snapshot(r.Context(), false)
	for _, metric := range snap.Metrics {
		if !metric.Available {
			continue
		}
		kind := "gauge"
		if strings.HasSuffix(metric.Key, "_total") {
			kind = "counter"
		}
		_, _ = fmt.Fprintf(w, "# TYPE yisurkit_%s %s\nyisurkit_%s %g\n", metric.Key, kind, metric.Key, metric.Value)
	}
}

func handleMonitorOverview(c *request, _ p.Empty) (p.MonitorOverview, error) {
	x := c.s.observer()
	v := p.MonitorOverview{Snapshot: x.snapshot(c.ctx(), false), Channels: []string{}, MetricsEnabled: x.access != nil, TraceExport: x.traces.Enabled()}
	if c.s.cfg.active["messages"] && c.allowed("messages.send") {
		v.Channels = c.s.availableChannels()
	}
	nodes, err := x.nodes(c.ctx())
	v.Nodes = nodes
	return v, err
}
func handleMonitorCheck(c *request, _ p.Empty) (p.MonitorSnapshot, error) {
	if err := c.limit("self-check/"+c.login.UserID, 6, 60); err != nil {
		return p.MonitorSnapshot{}, err
	}
	if _, err := mutate(c, nil, "health", func(*sql.Tx) (p.Empty, error) { return p.Empty{}, nil }); err != nil {
		return p.MonitorSnapshot{}, err
	}
	return c.s.observer().snapshot(c.ctx(), true), nil
}
func handleMonitorTraces(c *request, in p.TraceLookup) (p.TraceEntries, error) {
	if in.TraceID != "" && !traceIDPattern.MatchString(in.TraceID) {
		return p.TraceEntries{}, bad("traceId")
	}
	return p.TraceEntries{Items: c.s.observer().traces.Recent(in.TraceID)}, nil
}

var traceIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

func handleMonitorDiagnostics(c *request, _ p.Empty) (p.Diagnostics, error) {
	x := c.s.observer()
	snap := x.snapshot(c.ctx(), false)
	v := p.Diagnostics{At: snap.At, Version: x.node.Version, Platform: runtime.GOOS + "/" + runtime.GOARCH, GoVersion: runtime.Version(), Checks: snap.Checks, Metrics: snap.Metrics, Errors: []p.DiagnosticError{}}
	return mutate(c, nil, "diagnostics", func(tx *sql.Tx) (p.Diagnostics, error) {
		if c.s.gateway == nil {
			return v, nil
		}
		var err error
		v.Errors, err = storage.List(c.ctx(), tx, `SELECT operation,status_code,COUNT(*),MAX(created_at) FROM kit_access_log
		 WHERE status_code>=500 AND created_at>=? GROUP BY operation,status_code ORDER BY MAX(created_at) DESC LIMIT 50`, []any{c.now() - 86400}, func(row scanner) (item p.DiagnosticError, err error) {
			err = row.Scan(&item.Operation, &item.Status, &item.Count, &item.LastAt)
			return
		})
		return v, err
	})
}
