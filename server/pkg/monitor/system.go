package monitor

import (
	"context"
	"math"
	"os"
	"runtime"
	"slices"
	"sync"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	network "github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
)

var signals = [...]struct{ key, group, label, unit string }{
	{"cpu_percent", "host", "CPU 使用率", "%"},
	{"cpu_cores", "host", "逻辑处理器", "count"},
	{"memory_percent", "host", "内存使用率", "%"},
	{"memory_bytes", "host", "内存总量", "bytes"},
	{"memory_available_bytes", "host", "可用内存", "bytes"},
	{"disk_percent", "host", "数据盘使用率", "%"},
	{"disk_free_bytes", "host", "数据盘可用空间", "bytes"},
	{"load_1", "host", "1 分钟负载", "count"},
	{"load_5", "host", "5 分钟负载", "count"},
	{"load_15", "host", "15 分钟负载", "count"},
	{"network_receive", "host", "网络接收", "bytes/s"},
	{"network_transmit", "host", "网络发送", "bytes/s"},
	{"host_uptime", "host", "系统运行时间", "s"},
	{"process_cpu_percent", "app", "进程 CPU 使用率（单核为 100%）", "%"},
	{"process_memory_bytes", "app", "进程常驻内存", "bytes"},
	{"threads", "app", "进程线程", "count"},
	{"goroutines", "app", "协程", "count"},
	{"heap_bytes", "app", "堆内存使用量", "bytes"},
	{"gc_total", "app", "累计垃圾回收", "count"},
	{"gc_pause", "app", "最近一次 GC 暂停", "ms"},
	{"process_uptime", "app", "应用运行时间", "s"},
	{"unhealthy", "app", "异常检查项", "count"},
	{"offline_nodes", "app", "离线实例", "count"},
	{"config_drift", "app", "配置不一致实例", "count"},
	{"qps", "api", "近一分钟 QPS", "req/s"},
	{"requests", "api", "近五分钟请求", "count"},
	{"errors", "api", "近五分钟服务端错误", "count"},
	{"rejections", "api", "近五分钟客户端错误", "count"},
	{"error_percent", "api", "服务端错误率", "%"},
	{"latency_avg", "api", "平均耗时", "ms"},
	{"latency_p95", "api", "P95 耗时", "ms"},
	{"latency_p99", "api", "P99 耗时", "ms"},
	{"dropped_logs_total", "api", "累计未写入的访问日志", "count"},
	{"dropped_spans_total", "api", "累计丢弃的追踪记录", "count"},
	{"db_online", "database", "数据库可达", "bool"},
	{"db_latency", "database", "探活耗时", "ms"},
	{"db_open", "database", "打开连接", "count"},
	{"db_in_use", "database", "使用中连接", "count"},
	{"db_idle", "database", "空闲连接", "count"},
	{"db_max", "database", "连接上限", "count"},
	{"db_wait_total", "database", "累计连接等待", "count"},
	{"db_wait_seconds_total", "database", "累计连接等待时间", "s"},
	{"db_queries_total", "database", "累计执行语句", "count"},
	{"db_failed_total", "database", "累计执行失败", "count"},
	{"db_slow_total", "database", "累计慢查询（≥ 500 ms）", "count"},
	{"db_query_avg", "database", "平均驱动耗时", "ms"},
	{"db_query_max", "database", "最长驱动耗时", "ms"},
	{"db_disconnected_total", "database", "累计连接异常", "count"},
	{"cache_online", "cache", "缓存可达", "bool"},
	{"cache_latency", "cache", "缓存探活耗时", "ms"},
	{"cache_connections", "cache", "Redis 客户端连接", "count"},
	{"cache_idle", "cache", "Redis 空闲连接", "count"},
	{"cache_hit_percent", "cache", "应用缓存命中率", "%"},
	{"cache_memory_bytes", "cache", "Redis 实例已分配内存", "bytes"},
	{"cache_errors_total", "cache", "累计缓存错误", "count"},
	{"cache_entries", "cache", "本地缓存键", "count"},
	{"jobs_waiting", "jobs", "等待执行", "count"},
	{"jobs_running", "jobs", "执行中", "count"},
	{"jobs_failed", "jobs", "失败或超时", "count"},
	{"jobs_failed_recent", "jobs", "近五分钟结束且仍失败或超时", "count"},
	{"jobs_wait_oldest", "jobs", "可领取任务最长等待", "s"},
	{"events_pending", "events", "待投递事件", "count"},
	{"events_dead", "events", "待人工补偿事件", "count"},
	{"jobs_workers", "jobs", "在线执行节点", "count"},
	{"jobs_success_percent", "jobs", "任务成功率", "%"},
	{"jobs_duration", "jobs", "平均耗时", "ms"},
	{"sse_open", "streams", "SSE 在线", "count"},
	{"websocket_open", "streams", "WebSocket 在线", "count"},
	{"stream_reconnections_total", "streams", "累计重连", "count"},
	{"stream_failures_total", "streams", "累计异常断开", "count"},
}

// Values 未出现的指标一律标记为不可用，避免将采集失败解释为零或告警恢复。
type Values map[string]float64

func ValidMetric(key string) bool {
	for _, s := range signals {
		if s.key == key {
			return true
		}
	}
	return false
}
func (v Values) Metrics() []p.MonitorMetric {
	out := make([]p.MonitorMetric, 0, len(signals))
	for _, s := range signals {
		value, ok := v[s.key]
		if math.IsInf(value, 0) || math.IsNaN(value) {
			value, ok = 0, false
		}
		out = append(out, p.MonitorMetric{Key: s.key, Group: s.group, Label: s.label, Unit: s.unit, Value: value, Available: ok})
	}
	return out
}
func (v Values) SetBool(key string, ok bool) {
	v[key] = 0
	if ok {
		v[key] = 1
	}
}

// Sampler 保存两次读数之间的差分，无休眠。只读取本进程和系统聚合值。
type Sampler struct {
	mu       sync.Mutex
	previous Values
	at       time.Time
}

func (s *Sampler) System(ctx context.Context, dir string) Values {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	seconds := now.Sub(s.at).Seconds()
	v := Values{"cpu_cores": float64(runtime.NumCPU()), "goroutines": float64(runtime.NumGoroutine())}
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	v["heap_bytes"] = float64(stats.HeapAlloc)
	v["gc_total"] = float64(stats.NumGC)
	if stats.NumGC > 0 {
		v["gc_pause"] = float64(stats.PauseNs[(stats.NumGC-1)%256]) / 1e6
	}
	if dir == "" {
		dir = "."
	}
	if d, err := disk.UsageWithContext(ctx, dir); err == nil {
		v["disk_percent"] = d.UsedPercent
		v["disk_free_bytes"] = float64(d.Free)
	}
	if m, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		v["memory_percent"] = m.UsedPercent
		v["memory_bytes"] = float64(m.Total)
		v["memory_available_bytes"] = float64(m.Available)
	}
	if avg, err := load.AvgWithContext(ctx); err == nil {
		v["load_1"], v["load_5"], v["load_15"] = avg.Load1, avg.Load5, avg.Load15
	}
	if uptime, err := host.UptimeWithContext(ctx); err == nil {
		v["host_uptime"] = float64(uptime)
	}
	counts := Values{}
	if counters, err := network.IOCountersWithContext(ctx, false); err == nil && len(counters) > 0 {
		counts["network_receive"] = float64(counters[0].BytesRecv)
		counts["network_transmit"] = float64(counters[0].BytesSent)
	}
	if proc, err := process.NewProcessWithContext(ctx, int32(os.Getpid())); err == nil {
		if times, err := proc.TimesWithContext(ctx); err == nil {
			counts["process_cpu_percent"] = (times.User + times.System) * 100
		}
		if info, err := proc.MemoryInfoWithContext(ctx); err == nil {
			v["process_memory_bytes"] = float64(info.RSS)
		}
		if n, err := proc.NumThreadsWithContext(ctx); err == nil && n > 0 {
			v["threads"] = float64(n)
		}
	}
	for k, x := range counts {
		if last, ok := s.previous[k]; ok && x >= last && seconds > 0 {
			v[k] = (x - last) / seconds
		}
	}
	if times, err := cpu.TimesWithContext(ctx, false); err == nil && len(times) > 0 {
		t := times[0]
		work := t.User + t.Nice + t.System + t.Irq + t.Softirq + t.Steal
		total := work + t.Idle + t.Iowait
		counts["work"], counts["total"] = work, total
		if old, ok := s.previous["total"]; ok && total > old && work >= s.previous["work"] {
			v["cpu_percent"] = min(100, 100*(work-s.previous["work"])/(total-old))
		}
	}
	s.previous, s.at = counts, now
	return v
}

// Top 只对已记录过的操作排名，绝不以 URL 或请求内容作为分组字段。
func (m *Traffic) Top(now int64, limit int) []p.RankedAPI {
	out := []p.RankedAPI{}
	m.routes.Range(func(key, _ any) bool {
		op := key.(string)
		if op == "*" || op == "JobEvents" || op == "InboxEvents" || op == "InboxSocket" {
			return true
		}
		if t := m.Read(op, now); t.Requests > 0 {
			out = append(out, p.RankedAPI{Operation: op, Traffic: t})
		}
		return true
	})
	slices.SortFunc(out, func(a, b p.RankedAPI) int {
		if a.Traffic.Requests != b.Traffic.Requests {
			return int(b.Traffic.Requests - a.Traffic.Requests)
		}
		if a.Operation < b.Operation {
			return -1
		}
		if a.Operation > b.Operation {
			return 1
		}
		return 0
	})
	return out[:min(len(out), max(limit, 0))]
}
