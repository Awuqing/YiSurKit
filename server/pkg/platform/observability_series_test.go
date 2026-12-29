package platform

import (
	"context"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"sync/atomic"
	"testing"
	"time"
)

func TestObservationTrendsAndBoundedProbes(t *testing.T) {
	var b metricBuffer
	for i := range 100 {
		for j := range 2 {
			b.add(p.MonitorSnapshot{At: int64(i*10 + j), Metrics: []p.MonitorMetric{{Key: "cpu_percent", Available: i != 98, Value: float64(i)}}})
		}
	}
	got := b.points("cpu_percent", 992)
	if len(got) != 90 || got[0].At != 101 || got[88].Available || got[89].Value != 99 {
		t.Fatal("采样保留上限、替换或缺测标记错误")
	}
	if len(b.points("cpu_percent", 2000)) != 0 {
		t.Fatal("过期采样仍在显示")
	}
	var calls atomic.Int32
	stop := make(chan struct{})
	defer close(stop)
	x := &observationRuntime{probes: map[string]func(context.Context) error{
		"a": func(context.Context) error { calls.Add(1); <-stop; return nil },
		"b": func(context.Context) error { return nil },
		"c": func(context.Context) error { panic("禁止外泄") },
	}}
	bounded, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	first := x.dependencies(bounded)
	second := x.dependencies(ctx)
	if len(first) != 3 || len(second) != 3 || calls.Load() != 1 || first[0].State != "unhealthy" || first[1].State != "healthy" || first[2].State != "unhealthy" || second[0].State != "unhealthy" || time.Since(start) > time.Second {
		t.Fatal("健康检查未隔离阻塞、重复请求或异常", first, second)
	}
}

func TestObservationMissingSample(t *testing.T) {
	f := start(t, func(c *Config) { c.Modules = []string{"observability"} })
	x := f.app.observer()
	rule := must(f.admin.SaveAlertRule(ctx, "signal", p.AlertRule{Name: "无法连续采样", Metric: "cpu_percent", Enabled: true, Level: "warning", Threshold: 50, Compare: "gt", Seconds: 20}))
	sample := func(available bool) {
		now := f.clock.Add(10)
		n := x.node
		n.LastSeen = now
		if err := x.evaluate(ctx, p.MonitorSnapshot{At: now, Node: n, Metrics: []p.MonitorMetric{{Key: rule.Metric, Value: 99, Available: available}}}); err != nil {
			t.Fatal(err)
		}
	}
	sample(true)
	sample(false)
	sample(true)
	if must(f.admin.AlertEvents(ctx, p.AlertSearch{})).Total != 0 {
		t.Fatal("采样中断时不应触发持续告警")
	}
	sample(true)
	sample(true)
	if must(f.admin.AlertEvents(ctx, p.AlertSearch{Level: "warning", Node: x.node.ID})).Total != 1 {
		t.Fatal("持续告警未触发")
	}
}
