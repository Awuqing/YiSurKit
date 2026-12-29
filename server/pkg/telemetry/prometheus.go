package telemetry

import (
	"bufio"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
)

// 不持锁进行排序、编码或向抓取端写入。
func (c *Collector) snapshot() []counters {
	c.mu.Lock()
	rows := make([]counters, 0, len(c.series))
	for _, values := range c.series {
		row := *values
		row.status = maps.Clone(values.status)
		rows = append(rows, row)
	}
	c.mu.Unlock()
	slices.SortFunc(rows, func(a, b counters) int { return strings.Compare(a.labels, b.labels) })
	return rows
}

// ServeHTTP 只提供 GET 和 HEAD /metrics，应挂载在监听回环或受访问控制的独立入口。
func (c *Collector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path != "/metrics" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	rows := c.snapshot()
	out := bufio.NewWriter(w)
	defer out.Flush()
	header := func(name, kind, help string) {
		fmt.Fprintf(out, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, kind)
	}
	for _, m := range []struct {
		name, kind, help string
		value            func(*counters) uint64
	}{
		{"yisur_http_in_flight", "gauge", "Requests currently being served.", func(v *counters) uint64 { return v.inFlight }},
		{"yisur_http_overloaded_total", "counter", "Requests rejected by the endpoint concurrency limit.", func(v *counters) uint64 { return v.overloaded }},
		{"yisur_http_aborted_total", "counter", "Handlers that did not return normally.", func(v *counters) uint64 { return v.aborted }},
		{"yisur_http_hijacked_total", "counter", "Connections taken over by handlers.", func(v *counters) uint64 { return v.hijacked }},
	} {
		header(m.name, m.kind, m.help)
		for i := range rows {
			v := &rows[i]
			fmt.Fprintf(out, "%s{%s} %d\n", m.name, v.labels, m.value(v))
		}
	}
	header("yisur_http_requests_total", "counter", "Completed requests by response status.")
	for _, row := range rows {
		for _, code := range slices.Sorted(maps.Keys(row.status)) {
			fmt.Fprintf(out, "yisur_http_requests_total{%s,status=%q} %d\n", row.labels, code, row.status[code])
		}
	}
	const duration = "yisur_http_request_duration_seconds"
	header(duration, "histogram", "Time spent in HTTP handlers including streaming until return.")
	for _, row := range rows {
		for i, d := range limits {
			fmt.Fprintf(out, "%s_bucket{%s,le=\"%g\"} %d\n", duration, row.labels, d.Seconds(), row.buckets[i])
		}
		fmt.Fprintf(out, "%s_bucket{%s,le=\"+Inf\"} %d\n", duration, row.labels, row.count)
		fmt.Fprintf(out, "%s_sum{%s} %g\n", duration, row.labels, row.seconds)
		fmt.Fprintf(out, "%s_count{%s} %d\n", duration, row.labels, row.count)
	}
}
