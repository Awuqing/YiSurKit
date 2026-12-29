package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testModule struct {
	name string
	init func(context.Context, *App) error
	stop func(context.Context) error
}

func (m testModule) Name() string { return m.name }
func (m testModule) Init(ctx context.Context, a *App) error {
	if m.init != nil {
		return m.init(ctx, a)
	}
	return nil
}
func (m testModule) Stop(ctx context.Context) error {
	if m.stop != nil {
		return m.stop(ctx)
	}
	return nil
}

func TestPartialInitializationRollback(t *testing.T) {
	for _, crash := range []bool{false, true} {
		a := New()
		initErr := errors.New("初始化中断")
		stopErr := errors.New("清理失败")
		order := []string{}
		a.Use(
			testModule{name: "first", init: func(context.Context, *App) error { order = append(order, "init1"); return nil },
				stop: func(ctx context.Context) error { order = append(order, "stop1"); return ctx.Err() }},
			testModule{name: "second", init: func(context.Context, *App) error {
				order = append(order, "init2")
				if crash {
					panic("synthetic-private-value")
				}
				return initErr
			}, stop: func(context.Context) error { order = append(order, "stop2"); return stopErr }},
			testModule{name: "never", init: func(context.Context, *App) error { t.Error("后续模块仍在初始化"); return nil }},
		)
		err := a.Start(context.Background())
		if !errors.Is(err, stopErr) || !crash && !errors.Is(err, initErr) || strings.Contains(err.Error(), "synthetic-private-value") {
			t.Fatal("未汇总错误或泄漏 panic", err)
		}
		if !reflect.DeepEqual(order, []string{"init1", "init2", "stop2", "stop1"}) {
			t.Fatal("逆序回滚错误", order)
		}
		if a.Wait() != err || a.Close() != err || a.Ready(context.Background()) {
			t.Fatal("启动失败没有进入终态")
		}
	}
}

func TestListenerFailureRollsBackEarlierPort(t *testing.T) {
	hold, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	first, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := first.Addr().String()
	first.Close()
	a := New()
	var stopped atomic.Int32
	a.Use(testModule{name: "resources", init: func(ctx context.Context, a *App) error {
		a.HTTP(Endpoint{Name: "first", Address: addr, Handler: http.NotFoundHandler()})
		a.HTTP(Endpoint{Name: "occupied", Address: hold.Addr().String(), Handler: http.NotFoundHandler()})
		return nil
	}, stop: func(context.Context) error { stopped.Add(1); return nil }})
	if err := a.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "occupied") {
		t.Fatal("没有报告第二个端口失败", err)
	}
	if a.Address("first") != "" || stopped.Load() != 1 {
		t.Fatal("未完整回滚监听失败", stopped.Load())
	}
	again, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal("首个监听端口未释放", err)
	}
	again.Close()
}

func TestWorkerFailureAndStopErrors(t *testing.T) {
	workerErr, secondErr, stopErr := errors.New("任务失败"), errors.New("后台收尾失败"), errors.New("模块清理失败")
	for _, tc := range []struct {
		name string
		run  Worker
	}{
		{"error", func(context.Context) error { return workerErr }},
		{"early", func(context.Context) error { return nil }},
		{"panic", func(context.Context) error { panic("do-not-log") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := New()
			a.Use(testModule{name: "worker", init: func(ctx context.Context, a *App) error { a.Worker(tc.run); return nil }, stop: func(context.Context) error { return stopErr }})
			a.Worker(func(ctx context.Context) error { <-ctx.Done(); return secondErr })
			err := a.Run(context.Background())
			if !errors.Is(err, secondErr) || !errors.Is(err, stopErr) || strings.Contains(err.Error(), "do-not-log") {
				t.Fatal("后台任务错误未汇总", err)
			}
			if tc.name == "error" && !errors.Is(err, workerErr) || tc.name == "early" && !strings.Contains(err.Error(), "意外退出") || tc.name == "panic" && !strings.Contains(err.Error(), "panic") {
				t.Fatal("未上报首个任务失败", err)
			}
			if a.Ready(context.Background()) || a.Close() != err {
				t.Fatal("运行失败后状态不一致")
			}
		})
	}
}

func TestGracefulWorkerAndRepeatedClose(t *testing.T) {
	a := New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var clean atomic.Int32
	var workerDone atomic.Bool
	a.Use(testModule{name: "module", init: func(ctx context.Context, a *App) error {
		a.Worker(func(ctx context.Context) error { <-ctx.Done(); workerDone.Store(true); return ctx.Err() })
		a.Check(func(ctx context.Context) error { return ctx.Err() })
		return nil
	}, stop: func(ctx context.Context) error {
		if !workerDone.Load() {
			return errors.New("清理早于后台退出")
		}
		clean.Add(1)
		return ctx.Err()
	}})
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if !a.Ready(ctx) || a.Start(ctx) == nil {
		t.Fatal("未就绪或重复启动")
	}
	cancel()
	if a.Ready(context.Background()) {
		t.Fatal("取消后仍就绪")
	}
	for range 2 {
		if err := a.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if clean.Load() != 1 {
		t.Fatal("模块清理次数错误")
	}
}

func TestCloseDrainsDirectProbeAndPreservesCleanupFailure(t *testing.T) {
	a := New()
	cleanup := errors.New("取消后资源清理失败")
	enter := make(chan struct{})
	var finished atomic.Bool
	a.Check(func(ctx context.Context) error {
		close(enter)
		<-ctx.Done()
		finished.Store(true)
		return ctx.Err()
	})
	a.Worker(func(ctx context.Context) error {
		<-ctx.Done()
		return errors.Join(ctx.Err(), cleanup)
	})
	a.Use(testModule{name: "resource", stop: func(context.Context) error {
		if !finished.Load() {
			t.Error("探针仍在使用模块资源")
		}
		return nil
	}})
	if err := a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	result := make(chan bool, 1)
	go func() { result <- a.Ready(context.Background()) }()
	<-enter
	if err := a.Close(); !errors.Is(err, cleanup) {
		t.Fatal("遗漏关联清理错误", err)
	}
	if <-result {
		t.Fatal("取消后探针仍就绪")
	}
}

func TestCloseDuringListenerStart(t *testing.T) {
	for range 12 {
		a := New()
		a.HTTP(Endpoint{Name: "entry", Address: "127.0.0.1:0", Handler: http.NotFoundHandler()})
		started := make(chan error, 1)
		go func() { started <- a.Start(context.Background()) }()
		for {
			a.mu.Lock()
			used := a.used
			a.mu.Unlock()
			if used {
				break
			}
			time.Sleep(time.Microsecond)
		}
		closeErr := a.Close()
		startErr := <-started
		if startErr != nil && !errors.Is(startErr, context.Canceled) {
			t.Fatal("取消监听时返回异常", startErr)
		}
		if closeErr != nil && !errors.Is(closeErr, context.Canceled) {
			t.Fatal("启动中关闭返回异常", closeErr)
		}
		if a.Address("entry") != "" || a.Ready(context.Background()) {
			t.Fatal("启动中断后端口未回收")
		}
	}
}

func TestCloseWhileInitializing(t *testing.T) {
	a := New()
	enter := make(chan struct{})
	var stops atomic.Int32
	a.Use(testModule{name: "slow", init: func(ctx context.Context, a *App) error {
		close(enter)
		<-ctx.Done()
		a.Worker(func(context.Context) error { return errors.New("不应启动") })
		return nil
	}, stop: func(context.Context) error { stops.Add(1); return nil }})
	started := make(chan error, 1)
	go func() { started <- a.Start(context.Background()) }()
	<-enter
	if err := a.Close(); !errors.Is(err, context.Canceled) {
		t.Fatal("Close 没有等待启动回滚", err)
	}
	if err := <-started; !errors.Is(err, context.Canceled) || stops.Load() != 1 {
		t.Fatal("启动取消未释放资源", err)
	}
}

func TestConcurrentStartWaitAndClose(t *testing.T) {
	for range 100 {
		a := New()
		a.Worker(func(ctx context.Context) error { <-ctx.Done(); return nil })
		begin := make(chan struct{})
		var wg sync.WaitGroup
		for _, fn := range []func(){
			func() { _ = a.Start(context.Background()) },
			func() { _ = a.Close() },
			func() { _ = a.Wait() },
			func() {
				_ = a.Ready(context.Background())
				_ = a.Address("not-set")
				a.Check(func(context.Context) error { return nil })
				_ = a.Close()
			},
		} {
			wg.Add(1)
			go func() { defer wg.Done(); <-begin; fn() }()
		}
		close(begin)
		wg.Wait()
		if a.Ready(context.Background()) || a.Start(context.Background()) == nil {
			t.Fatal("关闭后继续服务")
		}
	}
}

func TestBoundedShutdown(t *testing.T) {
	for _, unresponsive := range []string{"worker", "module"} {
		t.Run(unresponsive, func(t *testing.T) {
			a := New()
			a.ShutdownTimeout(35 * time.Millisecond)
			block := make(chan struct{})
			finished := make(chan struct{})
			hang := func(context.Context) error { <-block; close(finished); return nil }
			if unresponsive == "worker" {
				a.Worker(hang)
			} else {
				a.Worker(func(ctx context.Context) error { <-ctx.Done(); return nil })
				a.Use(testModule{name: "slow", stop: hang})
			}
			if err := a.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
			err := a.Close()
			close(block)
			<-finished
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal("未报告停机超时", err)
			}
		})
	}
}

func TestInvalidStartup(t *testing.T) {
	for _, init := range []func(*App){
		func(*App) {},
		func(a *App) { a.Worker(nil) },
		func(a *App) { a.Worker(func(ctx context.Context) error { <-ctx.Done(); return nil }); a.Check(nil) },
		func(a *App) { a.Use(testModule{name: "same"}, testModule{name: "same"}) },
		func(a *App) { a.HTTP(Endpoint{Name: "missing"}) },
	} {
		a := New()
		init(a)
		if err := a.Start(context.Background()); err == nil {
			a.Close()
			t.Fatal("配置不全的应用被启动")
		}
	}
}
