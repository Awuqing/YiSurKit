// Package telemetry 提供可选的进程内 HTTP 指标和结构化日志，无全局注册或后台任务。
package telemetry

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"maps"
	"strconv"
	"sync"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/app"
)

var limits = [...]time.Duration{
	5 * time.Millisecond, 10 * time.Millisecond, 25 * time.Millisecond, 50 * time.Millisecond,
	100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond,
	time.Second, 2500 * time.Millisecond, 5 * time.Second, 10 * time.Second,
}

type labels struct{ endpoint, method, route string }
type counters struct {
	labels                                  string
	inFlight, overloaded, hijacked, aborted uint64
	status                                  map[string]uint64
	buckets                                 [len(limits)]uint64
	count                                   uint64
	seconds                                 float64
}

type Collector struct {
	mu     sync.Mutex
	series map[labels]*counters
	log    *slog.Logger
}

// New 的 logger 可为 nil，此时仅采集指标。
func New(logger *slog.Logger) *Collector {
	return &Collector{series: make(map[labels]*counters), log: logger}
}

// Observer 将 ServeMux 路由模板映射为稳定短名，配置随调用复制。
// 例如 map[string]string{"GET /orders/{id}":"orders.read"}。
func (c *Collector) Observer(routes map[string]string) *app.Observer {
	return &app.Observer{Routes: maps.Clone(routes), Start: c.start}
}

func statusLabel(end app.RequestEnd) string {
	switch {
	case end.Status >= 100 && end.Status <= 599:
		return strconv.Itoa(end.Status)
	case end.Hijacked:
		return "hijacked"
	case end.Aborted:
		return "aborted"
	default:
		return "other"
	}
}

func (c *Collector) start(event app.RequestStart) func(app.RequestEnd) {
	key := labels{event.Endpoint, event.Method, event.Route}
	c.mu.Lock()
	s := c.series[key]
	if s == nil {
		// 三个标签由 app 限定为 ASCII 短名，不含 URL、请求号或头部。
		s = &counters{labels: fmt.Sprintf(`endpoint=%q,method=%q,route=%q`, key.endpoint, key.method, key.route), status: map[string]uint64{}}
		c.series[key] = s
	}
	s.inFlight++
	c.mu.Unlock()
	return func(end app.RequestEnd) {
		status := statusLabel(end)
		c.mu.Lock()
		s.inFlight--
		s.count++
		s.status[status]++
		s.seconds += end.Duration.Seconds()
		for i, d := range limits {
			if end.Duration <= d {
				s.buckets[i]++
			}
		}
		if end.Overloaded {
			s.overloaded++
		}
		if end.Hijacked {
			s.hijacked++
		}
		if end.Aborted {
			s.aborted++
		}
		c.mu.Unlock()
		if c.log != nil {
			// 即使信任了上游请求号，也不能把调用方提供的任意文本写入日志。
			ref := sha256.Sum256([]byte(event.RequestID))
			c.log.Info("http.request",
				"endpoint", event.Endpoint, "method", event.Method, "route", event.Route, "status", status,
				"duration_ms", float64(end.Duration)/float64(time.Millisecond),
				"request_ref", hex.EncodeToString(ref[:12]), "trace_id", event.TraceID,
				"span_id", event.SpanID, "parent_span_id", event.ParentSpanID,
				"overloaded", end.Overloaded, "hijacked", end.Hijacked, "aborted", end.Aborted)
		}
	}
}
