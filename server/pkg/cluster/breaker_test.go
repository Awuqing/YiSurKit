package cluster

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBreakerAndSingleRecoveryProbe(t *testing.T) {
	probe := make(chan struct{}, 1)
	resume := make(chan struct{})
	var calls atomic.Int32
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(502)
			return
		}
		select {
		case probe <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
			return
		case <-resume:
		}
		_, _ = io.WriteString(w, "a")
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "b") }))
	defer b.Close()
	c := clientFor(t, Options{Discovery: Static(a.URL, b.URL), FailureThreshold: 1, OpenFor: time.Minute})
	defer c.Close()
	for range 2 {
		resp, err := c.Do(request("GET"))
		if consume(t, resp, err) != "b" {
			t.Fatal("未排除故障实例")
		}
	}
	if state := c.Stats(); state.Instances[0].State != "open" || state.Instances[1].State != "ready" ||
		state.Instances[0].Failures != 1 || state.Retries != 1 || state.Failures != 0 || calls.Load() != 1 {
		t.Fatal("故障状态或最终失败数错误", state)
	}
	c.mu.Lock()
	c.instances[0].nextProbe = time.Now().Add(-time.Second)
	c.mu.Unlock()
	result := make(chan string, 1)
	go func() {
		resp, err := c.Do(request("GET"))
		if err != nil {
			result <- err.Error()
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		result <- string(body)
	}()
	select {
	case <-probe:
	case <-time.After(time.Second):
		t.Fatal("未发起半开探测")
	}
	for range 3 {
		resp, err := c.Do(request("GET"))
		if consume(t, resp, err) != "b" {
			t.Fatal("探测未结束时额外流量进入故障实例")
		}
	}
	if s := c.Stats(); s.Instances[0].State != "half_open" || calls.Load() != 2 {
		t.Fatal("未限制探测并发", s)
	}
	close(resume)
	if got := <-result; got != "a" {
		t.Fatal("探测请求未成功", got)
	}
	if s := c.Stats(); s.Instances[0].State != "ready" || s.Instances[0].ConsecutiveFailures != 0 {
		t.Fatal("未恢复实例", s)
	}
}

func TestPendingResponsesCannotCloseBreaker(t *testing.T) {
	c := clientFor(t, Options{Discovery: Static("https://svc.invalid"), FailureThreshold: 1})
	pending, failed := c.pick(nil), c.pick(nil)
	c.finish(failed, true, false)
	c.finish(pending, false, false)
	if _, err := c.Do(request("GET")); err != ErrUnavailable {
		t.Fatal("迟到成功导致错误恢复", err)
	}
}

func TestDiscoveryRefreshIsSharedAndFailClosed(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer server.Close()
	gate := make(chan struct{})
	d := DiscoveryFunc(func(ctx context.Context) ([]string, error) {
		switch calls.Add(1) {
		case 1:
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-gate:
			}
		case 2:
			return nil, errors.New("synthetic provider error")
		}
		return []string{server.URL}, nil
	})
	c := clientFor(t, Options{Discovery: d})
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := c.Do(request("GET"))
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
		}()
	}
	close(gate)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("并发重复发现实例")
	}
	expire := func() { c.mu.Lock(); c.nextRefresh = time.Time{}; c.mu.Unlock() }
	expire()
	for range 2 {
		if _, err := c.Do(request("GET")); err != ErrDiscovery {
			t.Fatal("发现失败后使用了过期地址或泄漏上游错误", err)
		}
	}
	if s := c.Stats(); calls.Load() != 2 || s.DiscoveryErrors != 1 || s.Attempts != 16 || s.Discovery != "failed" {
		t.Fatal("失败缓存错误", s)
	}
	expire()
	resp, err := c.Do(request("GET"))
	consume(t, resp, err)
	if c.Stats().Instances[0].Attempts != 17 {
		t.Fatal("刷新时丢失仍在服务的节点统计")
	}
}

func TestDiscoveryHonorsDeadlineAndCallerCancellation(t *testing.T) {
	d := DiscoveryFunc(func(ctx context.Context) ([]string, error) { <-ctx.Done(); return nil, ctx.Err() })
	c := clientFor(t, Options{Discovery: d, Timeout: 25 * time.Millisecond})
	if _, err := c.Do(request("GET")); err != context.DeadlineExceeded {
		t.Fatal("发现超时没有生效", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Do(request("GET").WithContext(ctx)); err != context.Canceled || c.Stats().InFlight != 0 {
		t.Fatal("取消未生效", err)
	}
}

func TestNoReplayWhenWriteResponseLost(t *testing.T) {
	var hits atomic.Int32
	fail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}))
	defer fail.Close()
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.WriteHeader(204) }))
	defer ok.Close()
	c := clientFor(t, Options{Discovery: Static(fail.URL, ok.URL)})
	req, _ := http.NewRequest("POST", "/orders", strings.NewReader("payload"))
	req.Header.Set("Idempotency-Key", "attempt-1")
	if _, err := c.Do(req); err != ErrTransport || hits.Load() != 1 {
		t.Fatal("结果不确定时写操作被重放", err)
	}
	reader := clientFor(t, Options{Discovery: Static(fail.URL, ok.URL)})
	resp, err := reader.Do(request("GET"))
	consume(t, resp, err)
	if hits.Load() != 3 || reader.Stats().Retries != 1 {
		t.Fatal("连接中断时只读请求没有换实例")
	}
}
