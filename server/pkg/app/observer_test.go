package app

import (
	"bufio"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
)

func observedHandler(t *testing.T, e Endpoint) http.Handler {
	t.Helper()
	o, err := compileObserver(e)
	if err != nil {
		t.Fatal(err)
	}
	return New().handler(e, o)
}

func TestObserverTraceAndTemplate(t *testing.T) {
	const original = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	var start RequestStart
	var end RequestEnd
	var active string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /items/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "42" || r.Header.Get("traceparent") != original ||
			RequestID(r.Context()) != start.RequestID || r.Header.Get("X-Request-ID") != start.RequestID || w.Header().Get("X-Request-ID") != start.RequestID {
			t.Error("原路由、跟踪头或请求号发生变化")
		}
		active = cluster.Headers(r.Context()).Get("traceparent")
		w.WriteHeader(202)
	})
	routes := map[string]string{"GET /items/{id}": "items.read"}
	h := observedHandler(t, Endpoint{Name: "front", Handler: mux, Probes: true, Observer: &Observer{
		Routes: routes, Start: func(v RequestStart) func(RequestEnd) { start = v; return func(result RequestEnd) { end = result } },
	}})
	routes["GET /items/{id}"] = "replaced"
	req := httptest.NewRequest(http.MethodGet, "/items/42?token=hidden", nil)
	req.Header.Set("traceparent", original)
	req.Header.Set("X-Request-ID", "untrusted")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if start.Endpoint != "front" || start.Route != "items.read" || start.Method != "GET" || len(start.RequestID) != 22 ||
		start.TraceID != original[3:35] || start.ParentSpanID != original[36:52] || len(start.SpanID) != 16 ||
		active != "00-"+start.TraceID+"-"+start.SpanID+"-01" || active == original || end.Status != 202 || end.Aborted {
		t.Fatal("未能创建并传递子链路", start, end)
	}
	req = httptest.NewRequest("SECRET", "/private/caller", nil)
	req.Header.Set("traceparent", "private")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if start.Method != "OTHER" || start.Route != "unmatched" || len(start.TraceID) != 32 || start.ParentSpanID != "" || end.Status != 404 {
		t.Fatal("未知请求未聚合或重建追踪号", start, end)
	}
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("HEAD", "/readyz", nil))
	if start.Route != "readyz" || end.Status != 503 || end.Overloaded {
		t.Fatal("就绪探针统计错误")
	}
}

func TestObserverIsolation(t *testing.T) {
	for _, stage := range []string{"begin", "end", "handler"} {
		t.Run(stage, func(t *testing.T) {
			var end RequestEnd
			h := observedHandler(t, Endpoint{Name: "api", Observer: &Observer{Start: func(RequestStart) func(RequestEnd) {
				if stage == "begin" {
					panic("observer")
				}
				return func(v RequestEnd) {
					end = v
					if stage == "end" {
						panic("observer")
					}
				}
			}}, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if stage == "handler" {
					panic(http.ErrAbortHandler)
				}
				w.WriteHeader(204)
			})})
			w := httptest.NewRecorder()
			var p any
			func() { defer func() { p = recover() }(); h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil)) }()
			if stage == "handler" {
				if p != http.ErrAbortHandler || end.Status != 0 || !end.Aborted {
					t.Fatal("业务中断被吞掉或错误标成正常响应")
				}
			} else if p != nil || w.Code != 204 {
				t.Fatal("观测错误改变了业务响应")
			}
		})
	}
	for _, routes := range []map[string]string{
		{"GET /api/{id}": "raw/path"},
		{"GET /api/{id}": "a", "GET /api/{user}": "b"},
		{"GET /api/{id}": "unmatched"},
		{"GET invalid": "a"},
	} {
		if _, err := compileObserver(Endpoint{Name: "api", Observer: &Observer{Routes: routes, Start: func(RequestStart) func(RequestEnd) { return nil }}}); err == nil {
			t.Fatal("观测配置未校验")
		}
	}
}

type minimalWriter struct {
	statuses []int
	deadline time.Time
}

func (w *minimalWriter) Header() http.Header                { return make(http.Header) }
func (w *minimalWriter) WriteHeader(status int)             { w.statuses = append(w.statuses, status) }
func (w *minimalWriter) Write(b []byte) (int, error)        { return len(b), nil }
func (w *minimalWriter) SetWriteDeadline(t time.Time) error { w.deadline = t; return nil }

type pushWriter struct {
	*minimalWriter
	flushed, pushed bool
}

func (w *pushWriter) Flush()                               { w.flushed = true }
func (w *pushWriter) Push(string, *http.PushOptions) error { w.pushed = true; return nil }
func (w *pushWriter) CloseNotify() <-chan bool             { return nil }

func TestObservedWriterPreservesUnderlyingCapabilities(t *testing.T) {
	base := &minimalWriter{}
	tracked := &observedWriter{ResponseWriter: base}
	w := tracked.wrap()
	if _, ok := w.(http.Hijacker); ok {
		t.Fatal("增加了不支持的劫持能力")
	}
	if _, ok := w.(http.Flusher); ok {
		t.Fatal("增加了不支持的刷新能力")
	}
	if _, ok := w.(http.Pusher); ok {
		t.Fatal("增加了不支持的推送能力")
	}
	controller := http.NewResponseController(w)
	if !errors.Is(controller.Flush(), http.ErrNotSupported) {
		t.Fatal("刷新错误未传递")
	}
	deadline := time.Now()
	if err := controller.SetWriteDeadline(deadline); err != nil || base.deadline != deadline {
		t.Fatal("ResponseController 无法穿透")
	}
	w.WriteHeader(103)
	w.WriteHeader(201)
	w.WriteHeader(204)
	if tracked.status != 201 || len(base.statuses) != 3 {
		t.Fatal("未以第一个最终状态为准")
	}
	push := &pushWriter{minimalWriter: &minimalWriter{}}
	tracked = &observedWriter{ResponseWriter: push}
	w = tracked.wrap()
	if err := http.NewResponseController(w).Flush(); err != nil {
		t.Fatal(err)
	}
	_ = w.(http.Pusher).Push("/resource", nil)
	if _, ok := w.(http.CloseNotifier); !ok || !push.pushed || !push.flushed || tracked.status != 200 {
		t.Fatal("流式响应或推送能力丢失")
	}
	if _, ok := w.(http.Hijacker); ok {
		t.Fatal("HTTP/2 不应暴露劫持接口")
	}
}

func TestObservedStreamsHijackAndHEAD(t *testing.T) {
	events := make(chan RequestEnd, 5)
	resume := make(chan struct{})
	h := observedHandler(t, Endpoint{Name: "api", Observer: &Observer{Start: func(RequestStart) func(RequestEnd) {
		return func(end RequestEnd) { events <- end }
	}}, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/events":
			_, _ = io.WriteString(w, "first\n")
			w.(http.Flusher).Flush()
			select {
			case <-resume:
			case <-r.Context().Done():
				return
			}
			_, _ = io.Copy(w, strings.NewReader("second\n"))
		case "/switch":
			conn, rw, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			_, _ = rw.WriteString("HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: 2\r\n\r\nOK")
			_ = rw.Flush()
		case "/head":
			w.WriteHeader(201)
			_, _ = io.WriteString(w, "body")
		}
	})})
	server := httptest.NewServer(h)
	defer server.Close()
	client := server.Client()
	client.Timeout = 2 * time.Second
	resp, err := client.Get(server.URL + "/events")
	if err != nil {
		t.Fatal(err)
	}
	stream := bufio.NewReader(resp.Body)
	line, err := stream.ReadString('\n')
	close(resume)
	rest, readErr := io.ReadAll(stream)
	resp.Body.Close()
	if err != nil || readErr != nil || line != "first\n" || string(rest) != "second\n" {
		t.Fatal("分块刷新被阻断", err, readErr)
	}
	if e := <-events; e.Status != 200 || e.Hijacked {
		t.Fatal("流式响应状态错误")
	}
	resp, err = client.Get(server.URL + "/switch")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if e := <-events; err != nil || string(body) != "OK" || e.Status != 0 || !e.Hijacked || e.Aborted {
		t.Fatal("未保留劫持语义", err, e)
	}
	resp, err = client.Head(server.URL + "/head")
	if err != nil {
		t.Fatal(err)
	}
	body, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	if e := <-events; err != nil || len(body) != 0 || resp.StatusCode != 201 || e.Status != 201 {
		t.Fatal("HEAD 行为改变")
	}
}
