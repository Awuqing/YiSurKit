package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
)

func get(t *testing.T, c *http.Client, u string, code int) *http.Response {
	t.Helper()
	r, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	_, _ = io.Copy(io.Discard, r.Body)
	if r.StatusCode != code {
		t.Fatalf("HTTP %d，期望 %d", r.StatusCode, code)
	}
	return r
}

func TestTwoTLSListenersAndProbes(t *testing.T) {
	pair := httptest.NewTLSServer(http.NotFoundHandler())
	roots := x509.NewCertPool()
	roots.AddCert(pair.Certificate())
	tlsConfig := &tls.Config{Certificates: pair.TLS.Certificates, MinVersion: tls.VersionTLS12}
	pair.Close()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}, Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	const parent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	a := New()
	var ready atomic.Int32
	a.Check(func(ctx context.Context) error {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("探针缺少超时")
		}
		switch ready.Load() {
		case 1:
			return nil
		case 2:
			panic("synthetic provider state")
		default:
			return errors.New("not ready")
		}
	})
	for _, name := range []string{"public", "internal"} {
		a.HTTP(Endpoint{Name: name, Address: "127.0.0.1:0", Probes: name == "public", TrustRequestID: name == "internal", TLS: tlsConfig,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.TLS == nil {
					t.Error("未使用 TLS")
				}
				if r.URL.Path == "/livez" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				h := cluster.Headers(r.Context())
				if RequestID(r.Context()) != w.Header().Get("X-Request-ID") || RequestID(r.Context()) != r.Header.Get("X-Request-ID") || h.Get("traceparent") != parent || len(h) != 2 {
					t.Error("上下文追踪字段错误")
				}
				w.Header().Set("X-Endpoint", name)
				w.WriteHeader(204)
			}),
		})
	}
	if err := a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if a.Address("public") == a.Address("internal") || a.Address("other") != "" {
		t.Fatal("地址分配错误")
	}
	for _, name := range []string{"public", "internal"} {
		url := "https://" + a.Address(name)
		req, _ := http.NewRequest("GET", url+"/service", nil)
		req.Header.Set("X-Request-ID", "from-gateway")
		req.Header.Set("traceparent", parent)
		req.Header.Set("Authorization", "unused")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		id := res.Header.Get("X-Request-ID")
		rawID, decodeErr := base64.RawURLEncoding.Strict().DecodeString(id)
		generated := len(id) == 22 && decodeErr == nil && len(rawID) == 16
		if res.StatusCode != 204 || res.Header.Get("X-Endpoint") != name || name == "public" && !generated || name == "internal" && id != "from-gateway" {
			t.Fatal("可信入口请求号处理错误")
		}
	}
	base := "https://" + a.Address("public")
	if get(t, client, base+"/livez", 200).Header.Get("Cache-Control") != "no-store" {
		t.Fatal("健康响应可缓存")
	}
	get(t, client, "https://"+a.Address("internal")+"/livez", 404)
	get(t, client, base+"/readyz", 503)
	ready.Store(1)
	get(t, client, base+"/readyz", 200)
	ready.Store(2)
	get(t, client, base+"/readyz", 503)
	if err := a.Close(); err != nil || a.Address("public") != "" || len(tlsConfig.NextProtos) != 0 {
		t.Fatal("端口未回收或修改调用方 TLS 配置", err)
	}
}

func TestInvalidTLSRollback(t *testing.T) {
	for _, cfg := range []*tls.Config{{}, {Certificates: []tls.Certificate{{}}}, {Certificates: []tls.Certificate{{Certificate: [][]byte{{1}}, PrivateKey: struct{}{}}}}} {
		a := New()
		a.HTTP(Endpoint{Name: "tls", Address: "127.0.0.1:0", Handler: http.NotFoundHandler(), TLS: cfg})
		if err := a.Start(context.Background()); err == nil {
			a.Close()
			t.Fatal("无效 TLS 配置可启动")
		}
	}
}

func TestOverloadBypassesHealthAndDrains(t *testing.T) {
	a := New()
	a.ShutdownTimeout(time.Second)
	entered := make(chan struct{})
	release := make(chan struct{})
	draining := make(chan struct{})
	a.Worker(func(ctx context.Context) error { <-ctx.Done(); close(draining); return nil })
	a.HTTP(Endpoint{Name: "public", Address: "127.0.0.1:0", MaxInflight: 1, Probes: true, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-release:
			w.WriteHeader(204)
		case <-r.Context().Done():
			t.Error("在宽限期内取消了请求")
		}
	})})
	if err := a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	client := &http.Client{Transport: &http.Transport{}, Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	base := "http://" + a.Address("public")
	result := make(chan int, 1)
	go func() {
		res, err := client.Get(base + "/first")
		if err != nil {
			result <- 0
			return
		}
		res.Body.Close()
		result <- res.StatusCode
	}()
	<-entered
	if h := get(t, client, base+"/second", 503).Header; h.Get("Retry-After") != "1" || len(h.Get("X-Request-ID")) != 22 {
		t.Error("缺少过载重试提示")
	}
	get(t, client, base+"/livez", 200)
	get(t, client, base+"/readyz", 200)
	closed := make(chan error, 1)
	go func() { closed <- a.Close() }()
	<-draining
	if a.Ready(context.Background()) {
		t.Error("停止期间仍就绪")
	}
	close(release)
	if status := <-result; status != 204 {
		t.Fatal("未完成存量请求", status)
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
}

func TestActiveHTTPIsForcedClosedAfterTimeout(t *testing.T) {
	a := New()
	a.ShutdownTimeout(50 * time.Millisecond)
	entered := make(chan struct{})
	left := make(chan struct{})
	a.HTTP(Endpoint{Name: "public", Address: "127.0.0.1:0", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(left)
	})})
	if err := a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	client := &http.Client{Transport: &http.Transport{}, Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	done := make(chan error, 1)
	go func() {
		res, err := client.Get("http://" + a.Address("public"))
		if res != nil {
			res.Body.Close()
		}
		done <- err
	}()
	<-entered
	if err := a.Close(); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("超时停机未返回错误", err)
	}
	<-left
	if err := <-done; err == nil {
		t.Fatal("未强制关闭超时请求")
	}
}
