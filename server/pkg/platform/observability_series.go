package platform

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/monitor"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

// 只保留白名单聚合值。十秒一个桶，手动反复自检不会挤掉历史数据。
type metricBuffer struct {
	mu      sync.RWMutex
	samples []metricSample
}
type metricSample struct {
	at     int64
	values monitor.Values
}

func (b *metricBuffer) add(s p.MonitorSnapshot) {
	v := make(monitor.Values, len(s.Metrics))
	for _, m := range s.Metrics {
		if m.Available && monitor.ValidMetric(m.Key) {
			v[m.Key] = m.Value
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if n := len(b.samples); n > 0 {
		prev := b.samples[n-1].at
		if prev > s.At {
			b.samples = nil
		} else if prev/10 == s.At/10 {
			b.samples = b.samples[:n-1]
		}
	}
	if len(b.samples) == 90 {
		b.samples = slices.Delete(b.samples, 0, 1)
	}
	b.samples = append(b.samples, metricSample{at: s.At, values: v})
}
func (b *metricBuffer) points(key string, now int64) []p.MetricPoint {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]p.MetricPoint, 0, len(b.samples))
	for _, v := range b.samples {
		if v.at <= now-900 || v.at > now {
			continue
		}
		value, ok := v.values[key]
		out = append(out, p.MetricPoint{At: v.at, Value: value, Available: ok})
	}
	return out
}

func handleMetricHistory(c *request, in p.MetricQuery) (p.MetricHistory, error) {
	if !monitor.ValidMetric(in.Metric) {
		return p.MetricHistory{}, bad("metric")
	}
	x := c.s.observer()
	x.snapshot(c.ctx(), false)
	return p.MetricHistory{Metric: in.Metric, Node: x.node.ID, Items: x.series.points(in.Metric, c.now())}, nil
}

// 依赖检查共享一秒预算。即便业务探针忽略取消信号，每个探针同时也只会有一次调用。
func (x *observationRuntime) dependencies(ctx context.Context) []p.MonitorHealth {
	x.probesMu.Lock()
	if len(x.probes) == 0 {
		x.probesMu.Unlock()
		return nil
	}
	if x.probeBusy == nil {
		x.probeBusy = map[string]time.Time{}
	}
	start := time.Now()
	probe, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	waiting := make(map[string]bool, len(x.probes))
	done := make(chan p.MonitorHealth, len(x.probes))
	result := make([]p.MonitorHealth, 0, len(x.probes))
	for key, fn := range x.probes {
		if since, ok := x.probeBusy[key]; ok {
			result = append(result, health("dependency."+key, false, time.Since(since).Milliseconds()))
			continue
		}
		x.probeBusy[key] = start
		waiting["dependency."+key] = true
		go func() {
			v := runProbe(probe, key, fn)
			x.probesMu.Lock()
			delete(x.probeBusy, key)
			x.probesMu.Unlock()
			done <- v
		}()
	}
	x.probesMu.Unlock()
	for len(waiting) > 0 {
		select {
		case v := <-done:
			result = append(result, v)
			delete(waiting, v.Key)
		case <-probe.Done():
			for key := range waiting {
				result = append(result, health(key, false, time.Since(start).Milliseconds()))
			}
			clear(waiting)
		}
	}
	slices.SortFunc(result, func(a, b p.MonitorHealth) int {
		return strings.Compare(a.Key, b.Key)
	})
	return result
}
