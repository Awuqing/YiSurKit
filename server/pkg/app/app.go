// Package app 管理按需组合的模块、HTTP 入口和后台任务。无需系统后台、数据库或服务注册中心。
package app

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
)

type Module interface {
	Name() string
	Init(context.Context, *App) error
	Stop(context.Context) error
}
type Worker func(context.Context) error
type Probe func(context.Context) error
type Endpoint struct {
	Name, Address string
	Handler       http.Handler
	TLS           *tls.Config
	// Probes 为本入口增加 /livez、/readyz 两个最小响应。私有协议端口可保持关闭。
	Probes      bool
	MaxInflight int
	// TrustRequestID 仅在可信上游已经清洗或重建请求号时开启。
	TrustRequestID                         bool
	ReadTimeout, WriteTimeout, IdleTimeout time.Duration
}
type listener struct {
	cfg Endpoint
	srv *http.Server
	ln  net.Listener
}
type App struct {
	endpoints []listener
	workers   []Worker
	modules   []Module
	started   []Module
	checks    []Probe
	timeout   time.Duration
	used      atomic.Bool
	ready     atomic.Bool
	done      chan struct{}
	cancel    context.CancelFunc
	err       error
}

func New() *App                { return &App{done: make(chan struct{}), timeout: 15 * time.Second} }
func (a *App) Use(m ...Module) { a.modules = append(a.modules, m...) }
func (a *App) HTTP(e Endpoint) { a.endpoints = append(a.endpoints, listener{cfg: e}) }
func (a *App) Worker(w Worker) { a.workers = append(a.workers, w) }
func (a *App) Check(c Probe)   { a.checks = append(a.checks, c) }
func (a *App) ShutdownTimeout(d time.Duration) {
	if d > 0 {
		a.timeout = d
	}
}
func (a *App) Address(name string) string {
	for _, v := range a.endpoints {
		if v.cfg.Name == name && v.ln != nil {
			return v.ln.Addr().String()
		}
	}
	return ""
}
func (a *App) Ready(ctx context.Context) bool {
	if !a.ready.Load() {
		return false
	}
	bounded, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	for _, f := range a.checks {
		if f(bounded) != nil || bounded.Err() != nil {
			return false
		}
	}
	return a.ready.Load()
}
func (a *App) stopModules() error {
	ctx, cancel := context.WithTimeout(context.Background(), a.timeout)
	defer cancel()
	var err error
	for i := len(a.started) - 1; i >= 0; i-- {
		err = errors.Join(err, a.started[i].Stop(ctx))
	}
	return err
}
func timeout(v, def time.Duration) time.Duration {
	if v > 0 {
		return v
	}
	return def
}

// Start 先完成全部初始化和监听，任何一项失败时回收已占用的资源。
func (a *App) Start(ctx context.Context) (err error) {
	if !a.used.CompareAndSwap(false, true) {
		return errors.New("应用已启动")
	}
	run, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	defer func() {
		if err != nil {
			cancel()
			for _, endpoint := range a.endpoints {
				if endpoint.ln != nil {
					_ = endpoint.ln.Close()
				}
			}
			err = errors.Join(err, a.stopModules())
			a.err = err
			close(a.done)
		}
	}()
	modules := map[string]bool{}
	for _, m := range a.modules {
		if m == nil || m.Name() == "" || modules[m.Name()] {
			return errors.New("模块名重复或无效")
		}
		modules[m.Name()] = true
		if e := m.Init(run, a); e != nil {
			return fmt.Errorf("初始化 %s: %w", m.Name(), e)
		}
		a.started = append(a.started, m)
	}
	if len(a.endpoints)+len(a.workers) == 0 {
		return errors.New("没有注册服务或任务")
	}
	names := map[string]bool{}
	for i := range a.endpoints {
		e := &a.endpoints[i]
		v := e.cfg
		if names[v.Name] || v.Name == "" || v.Handler == nil || v.Address == "" || v.MaxInflight < 0 {
			return errors.New("服务入口配置错误")
		}
		names[v.Name] = true
		if v.TLS != nil && len(v.TLS.Certificates) == 0 && v.TLS.GetCertificate == nil && v.TLS.GetConfigForClient == nil {
			return fmt.Errorf("%s 缺少 TLS 证书", v.Name)
		}
		ln, err := (&net.ListenConfig{}).Listen(run, "tcp", v.Address)
		if err != nil {
			return fmt.Errorf("%s 监听失败: %w", v.Name, err)
		}
		e.ln = ln
		e.srv = &http.Server{Handler: a.handler(v), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: timeout(v.ReadTimeout, 15*time.Second), WriteTimeout: timeout(v.WriteTimeout, 30*time.Second), IdleTimeout: timeout(v.IdleTimeout, time.Minute), MaxHeaderBytes: 32 << 10}
		if v.TLS != nil {
			e.srv.TLSConfig = v.TLS.Clone()
		}
	}
	if err := run.Err(); err != nil {
		return err
	}
	var wg sync.WaitGroup
	failures := make(chan error, 1)
	launch := func(f func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e := f()
			if run.Err() == nil {
				if e == nil {
					e = errors.New("后台任务意外退出")
				}
				select {
				case failures <- e:
				default:
				}
				cancel()
			}
		}()
	}
	for _, e := range a.endpoints {
		launch(func() error {
			if e.cfg.TLS != nil {
				return e.srv.ServeTLS(e.ln, "", "")
			}
			return e.srv.Serve(e.ln)
		})
	}
	for _, w := range a.workers {
		launch(func() error { return w(run) })
	}
	a.ready.Store(true)
	go func() {
		<-run.Done()
		a.ready.Store(false)
		drain, stop := context.WithTimeout(context.Background(), a.timeout)
		defer stop()
		errs := make(chan error, len(a.endpoints))
		for _, e := range a.endpoints {
			go func() {
				e2 := e.srv.Shutdown(drain)
				if e2 != nil {
					_ = e.srv.Close()
				}
				errs <- e2
			}()
		}
		for range a.endpoints {
			a.err = errors.Join(a.err, <-errs)
		}
		workersDone := make(chan struct{})
		go func() { wg.Wait(); close(workersDone) }()
		select {
		case <-workersDone:
		case <-drain.Done():
			a.err = errors.Join(a.err, drain.Err())
		}
		select {
		case failure := <-failures:
			a.err = errors.Join(a.err, failure)
		default:
		}
		a.err = errors.Join(a.err, a.stopModules())
		close(a.done)
	}()
	return nil
}
func (a *App) Wait() error { <-a.done; return a.err }
func (a *App) Run(ctx context.Context) error {
	if err := a.Start(ctx); err != nil {
		return err
	}
	return a.Wait()
}
func (a *App) Close() error {
	if a.cancel == nil {
		return nil
	}
	a.cancel()
	return a.Wait()
}
func RequestID(ctx context.Context) string { return cluster.Headers(ctx).Get("X-Request-ID") }
func (a *App) handler(e Endpoint) http.Handler {
	var slots chan struct{}
	if e.MaxInflight > 0 {
		slots = make(chan struct{}, e.MaxInflight)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if e.Probes && (r.Method == "GET" || r.Method == "HEAD") && (r.URL.Path == "/livez" || r.URL.Path == "/readyz") {
			w.Header().Set("Cache-Control", "no-store")
			if r.URL.Path == "/readyz" && !a.Ready(r.Context()) {
				w.WriteHeader(503)
				return
			}
			w.WriteHeader(200)
			return
		}
		if slots != nil {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		}
		h := cluster.Headers(cluster.WithHeaders(r.Context(), r.Header))
		if !e.TrustRequestID || h.Get("X-Request-ID") == "" {
			var b [16]byte
			if _, err := rand.Read(b[:]); err != nil {
				w.WriteHeader(500)
				return
			}
			h.Set("X-Request-ID", hex.EncodeToString(b[:]))
		}
		w.Header().Set("X-Request-ID", h.Get("X-Request-ID"))
		e.Handler.ServeHTTP(w, r.WithContext(cluster.WithHeaders(r.Context(), h)))
	})
}
