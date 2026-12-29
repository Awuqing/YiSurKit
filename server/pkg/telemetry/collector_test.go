package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/app"
)

func scrape(c *Collector) string {
	w := httptest.NewRecorder()
	c.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return w.Body.String()
}

func TestPrometheusCountersHistogramAndMethods(t *testing.T) {
	c := New(nil)
	req := app.RequestStart{Endpoint: "demo", Route: "items.get", Method: "GET"}
	open := c.start(req)
	for _, end := range []app.RequestEnd{
		{Status: 200, Duration: 5 * time.Millisecond},
		{Status: 503, Overloaded: true, Duration: 6 * time.Millisecond},
		{Status: 503, Duration: 14 * time.Millisecond},
		{Aborted: true, Duration: 500 * time.Millisecond},
		{Hijacked: true, Duration: 11 * time.Second},
	} {
		c.start(req)(end)
	}
	body := scrape(c)
	const labels = `endpoint="demo",method="GET",route="items.get"`
	for _, want := range []string{
		"# TYPE yisur_http_request_duration_seconds histogram",
		"yisur_http_in_flight{" + labels + "} 1",
		"yisur_http_overloaded_total{" + labels + "} 1",
		"yisur_http_aborted_total{" + labels + "} 1",
		"yisur_http_hijacked_total{" + labels + "} 1",
		"yisur_http_requests_total{" + labels + `,status="503"} 2`,
		"yisur_http_requests_total{" + labels + `,status="aborted"} 1`,
		"yisur_http_request_duration_seconds_bucket{" + labels + `,le="0.005"} 1`,
		"yisur_http_request_duration_seconds_bucket{" + labels + `,le="0.01"} 2`,
		"yisur_http_request_duration_seconds_bucket{" + labels + `,le="10"} 4`,
		"yisur_http_request_duration_seconds_bucket{" + labels + `,le="+Inf"} 5`,
		"yisur_http_request_duration_seconds_sum{" + labels + "} 11.525",
		"yisur_http_request_duration_seconds_count{" + labels + "} 5",
	} {
		if !strings.Contains(body, want+"\n") {
			t.Error("缺少指标", want)
		}
	}
	if body != scrape(c) {
		t.Fatal("拉取改变计数或输出顺序")
	}
	open(app.RequestEnd{Status: 204})
	for _, tc := range []struct {
		method, path string
		code         int
	}{{"HEAD", "/metrics", 200}, {"POST", "/metrics", 405}, {"GET", "/", 404}} {
		w := httptest.NewRecorder()
		c.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.code || w.Body.Len() != 0 {
			t.Fatal("抓取端点返回错误", tc)
		}
	}
}

func TestRoutePrivacyAndOverload(t *testing.T) {
	var logs bytes.Buffer
	c := New(slog.New(slog.NewJSONHandler(&logs, nil)))
	a := app.New()
	entered := make(chan struct{})
	release := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") == "private-order" {
			close(entered)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		w.WriteHeader(204)
	})
	a.HTTP(app.Endpoint{Name: "store", Address: "127.0.0.1:0", Handler: mux, MaxInflight: 1, TrustRequestID: true,
		Observer: c.Observer(map[string]string{"GET /orders/{id}": "orders.read"})})
	if err := a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	client := &http.Client{Transport: &http.Transport{}, Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	call := func(path string) int {
		r, err := http.NewRequest("GET", "http://"+a.Address("store")+path+"?secret=hidden-query", nil)
		if err != nil {
			t.Error(err)
			return 0
		}
		r.Header.Set("Authorization", "Bearer private-access")
		r.Header.Set("X-Request-ID", "private-request")
		r.Header.Set("Cookie", "session=private-cookie")
		r.Header.Set("User-Agent", "private-agent")
		r.Header.Set("traceparent", "invalid-parent")
		res, err := client.Do(r)
		if err != nil {
			t.Error(err)
			return 0
		}
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.Header.Get("X-Request-ID") != "private-request" {
			t.Error("不应重写受信任请求号")
		}
		return res.StatusCode
	}
	done := make(chan int, 1)
	go func() { done <- call("/orders/private-order") }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("首请求未到达")
	}
	if code := call("/orders/13900000000"); code != 503 {
		t.Fatal("未限流", code)
	}
	const fields = `endpoint="store",method="GET",route="orders.read"`
	live := scrape(c)
	if !strings.Contains(live, "yisur_http_in_flight{"+fields+"} 1\n") || !strings.Contains(live, "yisur_http_overloaded_total{"+fields+"} 1\n") {
		t.Fatal("未按路由统计并发或过载")
	}
	close(release)
	if <-done != 204 || call("/orders/private-other") != 204 || call("/private-unmatched") != 404 {
		t.Fatal("业务状态被观测改变")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	out := scrape(c)
	if !strings.Contains(out, "yisur_http_in_flight{"+fields+"} 0\n") || !strings.Contains(out, "yisur_http_requests_total{"+fields+`,status="204"} 2`) || len(c.snapshot()) != 2 {
		t.Fatal("路由基数或终态统计有误")
	}
	for _, forbidden := range []string{"private-", "13900000000", "hidden-query", "/orders/", "{id}", "127.0.0.1", "invalid-parent", "secret="} {
		if strings.Contains(out, forbidden) || strings.Contains(logs.String(), forbidden) {
			t.Fatal("观测结果泄漏原始请求数据")
		}
	}
	lines := bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte{'\n'})
	if len(lines) != 4 {
		t.Fatal("未按请求记录日志")
	}
	for _, line := range lines {
		var row map[string]any
		if err := json.Unmarshal(line, &row); err != nil {
			t.Fatal(err)
		}
		for key, n := range map[string]int{"trace_id": 32, "span_id": 16, "request_ref": 24} {
			v, _ := row[key].(string)
			if len(v) != n || strings.Contains(out, v) {
				t.Fatal("日志字段错误或高基数字段进入指标", key)
			}
		}
	}
}

func TestConcurrentScrapes(t *testing.T) {
	c := New(nil)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 32 {
				end := c.start(app.RequestStart{Endpoint: "demo", Route: "orders", Method: "POST"})
				if i%4 == 0 {
					_ = scrape(c)
				}
				end(app.RequestEnd{Status: 200})
			}
		}()
	}
	wg.Wait()
	rows := c.snapshot()
	if len(rows) != 1 || rows[0].inFlight != 0 || rows[0].count != 256 {
		t.Fatal("并发计数发生丢失")
	}
}
