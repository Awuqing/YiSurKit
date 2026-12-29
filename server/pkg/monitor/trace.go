package monitor

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

type Span struct {
	p.TraceEntry
	start  time.Time
	end    time.Time
	export bool
}

type Tracer struct {
	instance, version string
	mu                sync.Mutex
	recent            [512]p.TraceEntry
	size              int
	head              int
	url               string
	auth              string
	pending           chan Span
	dropped           atomic.Int64
	client            *http.Client
}

// NewTracer 接受部署端指定的 OTLP/HTTP 接收路径。本机模式只允许回环地址。
// 导出使用独立队列和严格超时，不重定向，不记录下游响应。
func NewTracer(endpoint, token string, local bool) (*Tracer, error) {
	t := &Tracer{}
	if endpoint == "" && token == "" {
		return t, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.Path == "" || u.Scheme != "https" && !(local && u.Scheme == "http") || local && !net.ParseIP(u.Hostname()).IsLoopback() {
		return nil, errors.New("请配置有效的 OTLP traces 接收地址")
	}
	t.url = endpoint
	t.auth = token
	t.pending = make(chan Span, 1024)
	t.client = &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return t, nil
}
func (t *Tracer) Pending() bool  { return len(t.pending) > 0 }
func (t *Tracer) Enabled() bool  { return t.pending != nil }
func (t *Tracer) Dropped() int64 { return t.dropped.Load() }

func traceBytes(n int) string {
	var b [16]byte
	if _, err := rand.Read(b[:n]); err != nil || b == [16]byte{} {
		return ""
	}
	return hex.EncodeToString(b[:n])
}

var traceOperation = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,127}$`)

// Start 优先复用 app.Observer / cluster 传递的合法追踪头，生成当前服务的子 Span。
func (t *Tracer) Start(ctx context.Context, in http.Header, start time.Time) (context.Context, Span) {
	h := cluster.Headers(ctx)
	previous := h.Get("Traceparent")
	if previous == "" {
		previous = cluster.Headers(cluster.WithHeaders(ctx, in)).Get("Traceparent")
	}
	s := Span{start: start}
	s.Kind, s.Instance = "server", t.instance
	s.StartedMs = start.UnixMilli()
	flags := "01"
	if previous != "" {
		s.TraceID, s.ParentID, flags = previous[3:35], previous[36:52], previous[53:]
	} else {
		s.TraceID = traceBytes(16)
	}
	s.SpanID = traceBytes(8)
	if s.TraceID == "" || s.SpanID == "" {
		return ctx, Span{}
	}
	n, _ := strconv.ParseUint(flags, 16, 8)
	s.export = t.Enabled() && n&1 != 0
	h.Set("Traceparent", "00-"+s.TraceID+"-"+s.SpanID+"-"+flags)
	return context.WithValue(cluster.WithHeaders(ctx, h), tracerKey{}, t), s
}

type tracerKey struct{}

// SetResource 在服务启动时登记实例与版本，后续只读。
func (t *Tracer) SetResource(instance, version string) { t.instance, t.version = instance, version }

// Work 只关联已校验的 traceparent，不在任务队列中保存请求凭据。
func (t *Tracer) Work(ctx context.Context, parent, op string) (context.Context, func(bool)) {
	if parent != "" {
		h := cluster.Headers(ctx)
		h.Set("Traceparent", parent)
		ctx = cluster.WithHeaders(ctx, h)
	}
	return t.child(ctx, op, "consumer")
}

// Child 在当前请求链路上记录子操作。未启用采样时不影响业务。
func Child(ctx context.Context, op, kind string) (context.Context, func(bool)) {
	t, _ := ctx.Value(tracerKey{}).(*Tracer)
	if t == nil {
		return ctx, func(bool) {}
	}
	return t.child(ctx, op, kind)
}
func (t *Tracer) child(ctx context.Context, op, kind string) (context.Context, func(bool)) {
	ctx, span := t.Start(ctx, nil, time.Now())
	span.Kind = kind
	return ctx, func(ok bool) {
		status := 200
		if !ok {
			status = 500
		}
		t.End(span, op, status, time.Now())
	}
}

func (t *Tracer) End(s Span, op string, status int, at time.Time) {
	if s.TraceID == "" || !traceOperation.MatchString(op) {
		return
	}
	s.end = at
	s.Operation, s.Status, s.DurationMs = op, status, max(0, at.Sub(s.start).Milliseconds())
	t.mu.Lock()
	t.recent[t.head] = s.TraceEntry
	t.head = (t.head + 1) % len(t.recent)
	t.size = min(t.size+1, len(t.recent))
	t.mu.Unlock()
	if s.export {
		select {
		case t.pending <- s:
		default:
			t.dropped.Add(1)
		}
	}
}

func (t *Tracer) Recent(id string) []p.TraceEntry {
	t.mu.Lock()
	defer t.mu.Unlock()
	items := []p.TraceEntry{}
	for i := 0; i < t.size && len(items) < 100; i++ {
		x := t.recent[(t.head+len(t.recent)-1-i)%len(t.recent)]
		if id == "" || x.TraceID == id {
			items = append(items, x)
		}
	}
	return items
}

// Flush 每次至多 128 条。按 OTLP/HTTP JSON 规范编码十六进制 ID、整数枚举与十进制字符串时间戳。
func (t *Tracer) Flush(ctx context.Context) {
	n := min(128, len(t.pending))
	if n == 0 {
		return
	}
	data := make([]map[string]any, 0, n)
	for range n {
		var s Span
		select {
		case s = <-t.pending:
		default:
			continue
		}
		code := 0
		if s.Status >= 500 {
			code = 2
		}
		kind := map[string]int{"internal": 1, "server": 2, "client": 3, "consumer": 5}[s.Kind]
		span := map[string]any{"name": s.Operation, "traceId": s.TraceID, "spanId": s.SpanID, "kind": kind,
			"startTimeUnixNano": strconv.FormatInt(s.start.UnixNano(), 10), "endTimeUnixNano": strconv.FormatInt(s.end.UnixNano(), 10),
			"status": map[string]int{"code": code}}
		if s.Kind == "server" {
			span["attributes"] = []any{map[string]any{"key": "http.response.status_code", "value": map[string]string{"intValue": strconv.Itoa(s.Status)}}}
		}
		if s.ParentID != "" {
			span["parentSpanId"] = s.ParentID
		}
		data = append(data, span)
	}
	if len(data) == 0 {
		return
	}
	attrs := []any{map[string]any{"key": "service.name", "value": map[string]string{"stringValue": "yisurkit"}}}
	if t.instance != "" {
		attrs = append(attrs, map[string]any{"key": "service.instance.id", "value": map[string]string{"stringValue": t.instance}})
	}
	if t.version != "" {
		attrs = append(attrs, map[string]any{"key": "service.version", "value": map[string]string{"stringValue": t.version}})
	}
	scope := map[string]any{"scope": map[string]string{"name": "github.com/Awuqing/YiSurKit/server/platform"}, "spans": data}
	body, err := json.Marshal(map[string]any{"resourceSpans": []any{map[string]any{"resource": map[string]any{"attributes": attrs}, "scopeSpans": []any{scope}}}})
	if err != nil {
		t.dropped.Add(int64(len(data)))
		return
	}
	accepted := t.post(ctx, body, len(data))
	t.dropped.Add(int64(len(data) - accepted))
}
func (t *Tracer) post(ctx context.Context, body []byte, n int) int {
	req, err := http.NewRequestWithContext(ctx, "POST", t.url, bytes.NewReader(body))
	if err != nil {
		return 0
	}
	req.Header.Set("Content-Type", "application/json")
	if t.auth != "" {
		req.Header.Set("Authorization", "Bearer "+t.auth)
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0
	}
	var result struct {
		PartialSuccess struct {
			RejectedSpans json.Number `json:"rejectedSpans"`
		} `json:"partialSuccess"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&result) != nil {
		return 0
	}
	if result.PartialSuccess.RejectedSpans == "" {
		return n
	}
	rejected, err := result.PartialSuccess.RejectedSpans.Int64()
	if err != nil || rejected < 0 || rejected > int64(n) {
		return 0
	}
	return n - int(rejected)
}
