package monitor

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
)

func TestOTLP(t *testing.T) {
	var sent []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/traces" || r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("OTLP 路径或请求方法错误")
		}
		sent, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"partialSuccess":{"rejectedSpans":"1"}}`)
	}))
	defer server.Close()
	if _, err := NewTracer(server.URL+"/v1/traces", "", false); err == nil {
		t.Fatal("非本机模式接受了 HTTP")
	}
	if _, err := NewTracer("https://example.org/v1/traces", "", true); err == nil {
		t.Fatal("本机调试不应访问外部收集器")
	}
	tracer, err := NewTracer(server.URL+"/v1/traces", "", true)
	if err != nil {
		t.Fatal(err)
	}
	tracer.SetResource("worker-example", "2.0.0")
	now := time.Now()
	trace, parent := strings.Repeat("1", 32), strings.Repeat("2", 16)
	in := make(http.Header)
	in.Set("Traceparent", "00-"+trace+"-"+parent+"-01")
	in.Set("Cookie", "never-export")
	in.Set("X-Request-ID", "request-1")
	ctx := cluster.WithHeaders(context.Background(), in)
	child, span := tracer.Start(ctx, http.Header{}, now)
	out := cluster.Headers(child)
	if span.TraceID != trace || span.ParentID != parent || out.Get("Traceparent") != "00-"+trace+"-"+span.SpanID+"-01" || out.Get("X-Request-ID") != "request-1" || out.Get("Cookie") != "" {
		t.Fatal("未沿用上游追踪信息")
	}
	tracer.End(span, "CreateItem", 200, now.Add(3*time.Millisecond))
	_, span2 := tracer.Start(child, http.Header{}, now)
	if span2.ParentID != span.SpanID {
		t.Fatal("下游没有继承父 Span")
	}
	tracer.End(span2, "ListItems", 503, now.Add(50*time.Millisecond))
	tracer.End(span2, "/users?never-export", 404, now)
	worker, finish := tracer.Work(context.Background(), out.Get("Traceparent"), "events.Created")
	_, end := Child(worker, "payments.jd_pay.query", "client")
	end(true)
	finish(true)
	tracer.Flush(ctx)
	var envelope struct {
		ResourceSpans []struct {
			ScopeSpans []struct {
				Spans []struct {
					TraceID string `json:"traceId"`
					SpanID  string `json:"spanId"`
					Parent  string `json:"parentSpanId"`
					Kind    int
					Start   string `json:"startTimeUnixNano"`
					Status  struct{ Code int }
				}
			}
		}
	}
	if json.Unmarshal(sent, &envelope) != nil || strings.Contains(string(sent), "never-export") || len(envelope.ResourceSpans) != 1 || len(envelope.ResourceSpans[0].ScopeSpans) != 1 {
		t.Fatal("OTLP 编码或脱敏失败")
	}
	spans := envelope.ResourceSpans[0].ScopeSpans[0].Spans
	if len(spans) != 4 || spans[0].TraceID != trace || spans[0].Kind != 2 || spans[0].Start == "" || spans[1].Status.Code != 2 || tracer.Dropped() != 1 {
		t.Fatal("OTLP 批量或部分拒绝处理失败")
	}
	if spans[2].Kind != 3 || spans[3].Kind != 5 || spans[2].Parent != spans[3].SpanID || spans[3].Parent != span.SpanID || !strings.Contains(string(sent), "worker-example") || !strings.Contains(string(sent), "service.version") {
		t.Fatal("未导出实例版本或异步传播关系")
	}
	if len(tracer.Recent(trace)) != 4 || tracer.Recent(trace)[2].DurationMs != 50 {
		t.Fatal("本地链路不完整")
	}
	in.Set("Traceparent", "00-"+trace+"-"+parent+"-00")
	_, ignored := tracer.Start(context.Background(), in, now)
	tracer.End(ignored, "Unsampled", 200, now)
	if tracer.Pending() {
		t.Fatal("忽略上游未采样标志")
	}
}
func TestHostAndConnections(t *testing.T) {
	var system Sampler
	first := system.System(context.Background(), t.TempDir())
	if first["goroutines"] <= 0 || first["cpu_cores"] <= 0 {
		t.Fatal("采样未提供 Go 运行指标")
	}
	if _, ok := first["cpu_percent"]; ok {
		t.Fatal("第一轮不应伪造 CPU 读数")
	}
	seen := map[string]bool{}
	for _, m := range first.Metrics() {
		if seen[m.Key] || !ValidMetric(m.Key) {
			t.Fatal("指标配置错误", m.Key)
		}
		seen[m.Key] = true
	}
	var streams Streams
	closeA := streams.Open("websocket", true)
	closeB := streams.Open("sse", false)
	if streams.Snapshot()[1].Open != 1 {
		t.Fatal("活动连接丢失")
	}
	closeA("timeout")
	closeA("error")
	closeB("client")
	counts := streams.Snapshot()
	if counts[1].Open != 0 || counts[1].Reconnected != 1 || counts[1].TimedOut != 1 || counts[1].Failed != 0 || counts[0].Interrupted != 1 {
		t.Fatal(counts)
	}
	var traffic Traffic
	traffic.Record("Read", 120, 500, 10, time.Second)
	traffic.Record("Write", 121, 200, 10, time.Millisecond)
	traffic.Record("Write", 122, 200, 10, time.Second)
	if got := traffic.Top(122, 1); len(got) != 1 || got[0].Operation != "Write" || got[0].Traffic.P95 != 1000 {
		t.Fatal("接口排行错误", got)
	}
	for _, op := range []string{"*", "JobEvents", "InboxEvents", "InboxSocket"} {
		traffic.Record(op, 122, 200, 10, time.Minute)
	}
	if len(traffic.Top(122, 10)) != 2 {
		t.Fatal("流式连接计入普通接口排行")
	}
	if len(traffic.Top(600, 10)) != 0 {
		t.Fatal("过期指标残留")
	}
}
