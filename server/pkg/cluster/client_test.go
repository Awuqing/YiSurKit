package cluster

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const parentHeader = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

func clientFor(t *testing.T, o Options) *Client {
	t.Helper()
	c, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func request(method string) *http.Request {
	r, err := http.NewRequest(method, "/items?limit=4", nil)
	if err != nil {
		panic(err)
	}
	return r
}

func consume(t *testing.T, r *http.Response, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	v, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(v)
}

func TestTraceWhitelist(t *testing.T) {
	source := http.Header{"X-Request-ID": {"req_1"}, "traceparent": {parentHeader}, "Authorization": {"private"}}
	ctx := WithHeaders(context.Background(), source)
	source["X-Request-ID"][0] = "edited"
	Headers(ctx).Set("X-Request-ID", "edited")
	h := Headers(ctx)
	if len(h) != 2 || h.Get("X-Request-ID") != "req_1" || h.Get("traceparent") != parentHeader {
		t.Fatal("头部未隔离")
	}
	for _, bad := range []http.Header{
		{"X-Request-ID": {"x"}, "x-request-id": {"other"}},
		{"X-Request-ID": {"ok", "also-ok"}},
		{"X-Request-ID": {"a\r\nx-unsafe: 1"}},
		{"X-Request-ID": {strings.Repeat("x", 129)}},
		{"traceparent": {"00-00000000000000000000000000000000-00f067aa0ba902b7-01"}},
		{"traceparent": {"00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01"}},
		{"traceparent": {strings.ToUpper(parentHeader)}},
		{"traceparent": {parentHeader, parentHeader}},
	} {
		if len(Headers(WithHeaders(ctx, bad))) != 0 {
			t.Fatal("接受无效入站标记或串用上次标记")
		}
	}
}

func TestFrontToTwoBackends(t *testing.T) {
	var peers sync.Map
	backend := func(label string) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.RequestURI() != "/items?limit=4" || r.Header.Get("X-Request-ID") != "front.123" ||
				r.Header.Get("traceparent") != parentHeader || r.Header.Get("Accept") != "text/plain" {
				t.Error("路径、追踪或请求格式丢失")
			}
			for _, k := range []string{"Authorization", "Cookie", "X-Forwarded-For", "X-Internal", "Baggage"} {
				if r.Header.Get(k) != "" {
					t.Errorf("转发了非白名单字段 %s", k)
				}
			}
			peers.Store(r.RemoteAddr, true)
			_, _ = io.WriteString(w, label)
		}))
		t.Cleanup(s.Close)
		return s
	}
	a, b := backend("A"), backend("B")
	addresses := []string{a.URL, b.URL, a.URL + "/"}
	static := Static(addresses...)
	addresses[0] = "bad"
	c := clientFor(t, Options{Discovery: static})
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out := request("GET").WithContext(WithHeaders(r.Context(), r.Header))
		out.Header = r.Header.Clone()
		resp, err := c.Do(out)
		if err != nil {
			t.Error(err)
			w.WriteHeader(502)
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(w, resp.Body)
	}))
	defer front.Close()
	for _, want := range []string{"A", "B", "A", "B"} {
		req, _ := http.NewRequest("GET", front.URL, nil)
		req.Header.Set("X-Request-ID", "front.123")
		req.Header.Set("traceparent", parentHeader)
		req.Header.Set("Accept", "text/plain")
		for _, key := range []string{"Authorization", "Cookie", "X-Forwarded-For", "X-Internal", "Baggage"} {
			req.Header.Set(key, "example")
		}
		res, err := front.Client().Do(req)
		if got := consume(t, res, err); got != want {
			t.Fatalf("轮询结果 %s，期望 %s", got, want)
		}
	}
	n := 0
	peers.Range(func(k, v any) bool { n++; return true })
	if n != 2 {
		t.Fatalf("读取连接未按地址复用，共 %d 条", n)
	}
	s := c.Stats()
	if len(s.Instances) != 2 || s.InFlight != 0 || s.Attempts != 4 || s.Instances[0].Attempts != 2 {
		t.Fatalf("请求统计 %+v", s)
	}
}

func TestReadsRetryOnlyAndNoRedirect(t *testing.T) {
	var first, second atomic.Int32
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.Add(1)
		if r.Method == "POST" {
			v, _ := io.ReadAll(r.Body)
			if string(v) != "payload" || r.Header.Get("Idempotency-Key") != "once" {
				t.Error("业务请求未保留")
			}
		}
		w.WriteHeader(503)
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { second.Add(1); w.WriteHeader(204) }))
	defer b.Close()
	for _, tc := range []struct {
		method        string
		disable, body bool
		status        int
	}{
		{"GET", false, false, 204}, {"HEAD", false, false, 204}, {"GET", true, false, 503}, {"GET", false, true, 503},
		{"POST", false, true, 503}, {"PUT", false, false, 503}, {"DELETE", false, false, 503}, {"PATCH", false, true, 503},
	} {
		c := clientFor(t, Options{Discovery: Static(a.URL, b.URL), DisableRetry: tc.disable})
		var data io.Reader
		if tc.body {
			data = strings.NewReader("payload")
		}
		req, _ := http.NewRequest(tc.method, "/create", data)
		req.Header.Set("Idempotency-Key", "once")
		resp, err := c.Do(req)
		consume(t, resp, err)
		if resp.StatusCode != tc.status || c.Stats().Retries > 1 {
			t.Fatal("不应重放请求", tc.method)
		}
	}
	if first.Load() != 8 || second.Load() != 2 {
		t.Fatal("写操作或有请求体的调用被重试")
	}
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, b.URL, http.StatusTemporaryRedirect) }))
	defer redir.Close()
	c := clientFor(t, Options{Discovery: Static(redir.URL, b.URL)})
	resp, err := c.Do(request("POST"))
	consume(t, resp, err)
	if resp.StatusCode != 307 || second.Load() != 2 {
		t.Fatal("客户端跟随重定向")
	}
}

func TestRefuseUnsafeTarget(t *testing.T) {
	for _, o := range []Options{
		{}, {Discovery: Static()}, {Discovery: Static("http://a", "https://b")}, {Discovery: Static("https://user@example.invalid")},
		{Discovery: Static("https://svc:0")}, {Discovery: Static("https://svc/private")}, {Discovery: Static("http://svc"), TLSConfig: &tls.Config{}},
		{Discovery: Static("https://svc"), TLSConfig: &tls.Config{InsecureSkipVerify: true}},
		{Discovery: DNS{Name: "svc.bad:invalid", Port: 8080}}, {Discovery: DNS{Name: "svc", Port: -1}},
	} {
		if _, err := New(o); err != ErrOptions {
			t.Fatal("接受了无效实例或 TLS 配置")
		}
	}
	c := clientFor(t, Options{Discovery: Static("https://svc.invalid")})
	for _, location := range []string{"https://outside.invalid/a", "//outside.invalid", "/%2foutside.invalid", "../item", "/items#secret", "/items%0afoo"} {
		r, err := http.NewRequest("GET", location, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = c.Do(r); err != ErrRequest {
			t.Fatal("接受外部或非法路径", location, err)
		}
	}
	if c.Stats().Attempts != 0 {
		t.Fatal("非法请求进入传输层")
	}
}

func TestConcurrencyBodyTimeoutAndClose(t *testing.T) {
	waiting := make(chan struct{}, 1)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			waiting <- struct{}{}
		} else {
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
		}
		<-r.Context().Done()
	}))
	defer s.Close()
	c := clientFor(t, Options{Discovery: Static(s.URL), MaxInFlight: 1, Timeout: 100 * time.Millisecond})
	resp, err := c.Do(request("GET"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Do(request("GET")); err != ErrBusy {
		t.Fatal("响应体在读时丢失并发保护")
	}
	_, err = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err == nil || c.Stats().InFlight != 0 || c.Stats().Rejected != 1 || c.Stats().Failures != 1 {
		t.Fatal("响应超时后未释放槽位", err, c.Stats())
	}
	run := make(chan error, 1)
	go func() { _, err := c.Do(request("POST")); run <- err }()
	select {
	case <-waiting:
	case <-time.After(time.Second):
		t.Fatal("没有写请求")
	}
	_ = c.Close()
	_ = c.Close()
	if err := <-run; err != ErrClosed {
		t.Fatal("关闭未取消请求", err)
	}
	if _, err = c.Do(request("GET")); err != ErrClosed || !c.Stats().Closed {
		t.Fatal("关闭后仍可调用")
	}
}
