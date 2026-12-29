package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStreamCapacity(t *testing.T) {
	entered, leave := make(chan struct{}), make(chan struct{})
	h := New().handler(Endpoint{MaxInflight: 1, MaxStreams: 1, IsStream: func(r *http.Request) bool { return r.URL.Path == "/events" }, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/events" {
			close(entered)
			<-leave
		}
		w.WriteHeader(204)
	})}, nil)
	call := func(path string) int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Code
	}
	done := make(chan int, 1)
	go func() { done <- call("/events") }()
	<-entered
	normal, extra := call("/orders"), call("/events")
	close(leave)
	if <-done != 204 || normal != 204 || extra != 503 {
		t.Fatal("独立容量没有生效", normal, extra)
	}
}

func TestStreamSharesSlotsAndStops(t *testing.T) {
	a := New()
	run, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.run = run
	started := make(chan struct{})
	done := make(chan struct{})
	h := a.handler(Endpoint{MaxInflight: 1, IsStream: func(r *http.Request) bool { return r.URL.Path == "/events" }, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/events" {
			close(started)
			<-r.Context().Done()
		}
		w.WriteHeader(204)
	})}, nil)
	ctx, release := context.WithCancel(context.Background())
	defer release()
	go func() {
		defer close(done)
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/events", nil).WithContext(ctx))
	}()
	<-started
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/orders", nil))
	if w.Code != 503 {
		t.Fatal("共享容量应限制新请求", w.Code)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("关机应主动中止共享容量的订阅")
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/orders", nil))
	if w.Code != 204 {
		t.Fatal("订阅结束没有释放容量", w.Code)
	}
}
