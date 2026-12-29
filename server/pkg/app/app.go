// Package app 管理按需组合的模块、HTTP 入口和后台任务。无需系统后台、数据库或服务注册中心。
package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"
)

// Module 的 Init 可注册 HTTP、Worker 和 Check。只要开始执行 Init，就会逆序调用一次 Stop，
// 包括 Init 自身失败的情况。Stop 应能清理部分初始化的资源，并响应上下文取消。
type Module interface {
	Name() string
	Init(context.Context, *App) error
	Stop(context.Context) error
}

// Worker 应运行至 ctx 取消。提前退出会停止整个应用。
type Worker func(context.Context) error
type Probe func(context.Context) error
type Endpoint struct {
	Name, Address string
	Handler       http.Handler
	TLS           *tls.Config
	// Observer 按入口启用请求观测。nil 时不包装响应、不改写链路标记。
	Observer *Observer
	// Probes 为本入口增加 /livez、/readyz 两个最小响应。私有协议端口可保持关闭。
	Probes      bool
	MaxInflight int
	// MaxStreams 为已识别的长连接设置独立容量。未配置时共用普通请求容量。
	MaxStreams int
	IsStream   func(*http.Request) bool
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
	mu                  sync.Mutex
	endpoints           []Endpoint
	workers             []Worker
	modules             []Module
	checks              []Probe
	probes              int
	probesDone          chan struct{}
	timeout             time.Duration
	used, frozen, ready bool
	active              []listener
	run                 context.Context
	cancel              context.CancelFunc
	done                chan struct{}
	err                 error
}

func New() *App { return &App{done: make(chan struct{}), timeout: 15 * time.Second} }

// Use 只在首次 Start 前登记模块。HTTP、Worker、Check 还可在模块初始化时登记。
func (a *App) Use(m ...Module) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.used {
		a.modules = append(a.modules, m...)
	}
}
func (a *App) HTTP(e Endpoint) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.frozen {
		a.endpoints = append(a.endpoints, e)
	}
}
func (a *App) Worker(w Worker) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.frozen {
		a.workers = append(a.workers, w)
	}
}
func (a *App) Check(c Probe) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.frozen {
		a.checks = append(a.checks, c)
	}
}
func (a *App) ShutdownTimeout(d time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.frozen && d > 0 {
		a.timeout = d
	}
}
func (a *App) Address(name string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, v := range a.active {
		if v.cfg.Name == name {
			return v.ln.Addr().String()
		}
	}
	return ""
}

func (a *App) Ready(ctx context.Context) bool {
	a.mu.Lock()
	if !a.ready || a.run.Err() != nil || ctx.Err() != nil {
		a.mu.Unlock()
		return false
	}
	checks, run := a.checks, a.run
	if len(checks) == 0 {
		a.mu.Unlock()
		return true
	}
	if a.probes == 0 {
		a.probesDone = make(chan struct{})
	}
	a.probes++
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.probes--
		if a.probes == 0 {
			close(a.probesDone)
			a.probesDone = nil
		}
		a.mu.Unlock()
	}()
	bounded, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	unlink := context.AfterFunc(run, stop)
	defer unlink()
	for _, f := range checks {
		if bounded.Err() != nil || invoke("就绪探针", func() error { return f(bounded) }) != nil {
			return false
		}
	}
	return bounded.Err() == nil && run.Err() == nil
}

func (a *App) doneLocked() chan struct{} {
	if a.done == nil {
		a.done = make(chan struct{})
	}
	return a.done
}

func (a *App) finish(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.active = nil
	a.ready = false
	a.err = err
	close(a.done)
}

// Start 先完成全部模块初始化和监听，任何一项失败时回收已占用的资源。
// 一个 App 只有一次生命周期。启动后需要调用 Wait 或 Close 收取运行错误。
func (a *App) Start(ctx context.Context) (err error) {
	a.mu.Lock()
	if a.used {
		a.mu.Unlock()
		return errors.New("应用已启动或关闭")
	}
	a.used = true
	a.doneLocked()
	run, cancel := context.WithCancel(ctx)
	a.run, a.cancel = run, cancel
	a.mu.Unlock()

	var started []Module
	var bound []listener
	defer func() {
		if err != nil {
			cancel()
			a.freeze()
			for _, e := range bound {
				_ = e.ln.Close()
			}
			err = errors.Join(err, stopModules(started, a.timeout))
			a.finish(err)
		}
	}()
	names := make(map[string]bool)
	for _, m := range a.modules {
		if err = run.Err(); err != nil {
			return err
		}
		err = invoke("模块初始化", func() error {
			if m == nil {
				return errors.New("模块无效")
			}
			name := m.Name()
			if name == "" || names[name] {
				return errors.New("模块名重复或无效")
			}
			names[name] = true
			started = append(started, m)
			if e := m.Init(run, a); e != nil {
				return fmt.Errorf("初始化 %s: %w", name, e)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	a.freeze()
	if err = run.Err(); err != nil {
		return err
	}
	if len(a.endpoints)+len(a.workers) == 0 {
		return errors.New("没有注册服务或任务")
	}
	for _, w := range a.workers {
		if w == nil {
			return errors.New("后台任务无效")
		}
	}
	for _, f := range a.checks {
		if f == nil {
			return errors.New("就绪探针无效")
		}
	}
	names = make(map[string]bool)
	for _, v := range a.endpoints {
		if names[v.Name] {
			return errors.New("服务入口名称重复")
		}
		names[v.Name] = true
		e, listenErr := a.listen(run, v)
		if listenErr != nil {
			return listenErr
		}
		bound = append(bound, e)
	}
	a.mu.Lock()
	if err = run.Err(); err != nil {
		a.mu.Unlock()
		return err
	}
	a.active = bound
	a.ready = true
	a.mu.Unlock()
	a.launch(run, cancel, bound, started)
	return nil
}

func (a *App) freeze() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.frozen = true
	if a.timeout == 0 {
		a.timeout = 15 * time.Second
	}
}

func (a *App) Wait() error {
	a.mu.Lock()
	done := a.doneLocked()
	a.mu.Unlock()
	<-done
	return a.err
}
func (a *App) Run(ctx context.Context) error {
	if err := a.Start(ctx); err != nil {
		return err
	}
	return a.Wait()
}

// Close 可与 Start 并发，可重复调用。启动前关闭也会终结当前生命周期。
// 回调中需要停止应用时应取消父上下文，不能在应用自身的回调中等待 Close。
func (a *App) Close() error {
	a.mu.Lock()
	done := a.doneLocked()
	if !a.used {
		a.used, a.frozen = true, true
		close(done)
	}
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	<-done
	return a.err
}
