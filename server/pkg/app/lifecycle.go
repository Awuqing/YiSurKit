package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// 模块和任务边界捕获 panic，避免输出可能含敏感值的原始内容。
func invoke(name string, fn func() error) (err error) {
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("%s 发生 panic", name)
		}
	}()
	return fn()
}

func stopModules(stack []Module, timeout time.Duration) error {
	if len(stack) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		var err error
		for i := len(stack) - 1; i >= 0; i-- {
			err = errors.Join(err, invoke("模块清理", func() error { return stack[i].Stop(ctx) }))
		}
		done <- err
	}()
	select {
	case err := <-done:
		return errors.Join(err, ctx.Err())
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *App) launch(run context.Context, cancel context.CancelFunc, bound []listener, started []Module) {
	// 每个执行单元只写一条结果。即使停机已超时，迟到的返回也不会阻塞。
	total := len(bound) + len(a.workers)
	results := make(chan error, total)
	launch := func(name string, server bool, fn func() error) {
		go func() {
			err := invoke(name, fn)
			if cause := run.Err(); cause != nil {
				if onlyCancellation(err, cause) || server && err == http.ErrServerClosed {
					err = nil
				}
				results <- err
				return
			}
			if err == nil {
				err = fmt.Errorf("%s 意外退出", name)
			}
			results <- err
			cancel()
		}()
	}
	for _, e := range bound {
		launch(e.cfg.Name, true, e.serve)
	}
	for _, w := range a.workers {
		launch("后台任务", false, func() error { return w(run) })
	}
	go func() {
		<-run.Done()
		a.mu.Lock()
		a.ready = false
		probes := a.probesDone
		a.mu.Unlock()
		err := drain(bound, total, results, probes, a.timeout)
		a.finish(errors.Join(err, stopModules(started, a.timeout)))
	}()
}

// 包装的取消可正常退出，errors.Join 中并列上报的清理错误必须保留。
func onlyCancellation(err, cause error) bool {
	for err != nil {
		if err == cause {
			return true
		}
		err = errors.Unwrap(err)
	}
	return false
}

func drain(bound []listener, total int, results <-chan error, probes <-chan struct{}, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	shutdown := make(chan error, len(bound))
	for _, e := range bound {
		go func() { shutdown <- e.shutdown(ctx) }()
	}
	var err error
	for range bound {
		err = errors.Join(err, <-shutdown)
	}
	for range total {
		select {
		case e := <-results:
			err = errors.Join(err, e)
		case <-ctx.Done():
			// HTTP 已用完宽限期时仍保留触发停机的原始任务错误。
			for len(results) > 0 {
				err = errors.Join(err, <-results)
			}
			return errors.Join(err, ctx.Err())
		}
	}
	if probes != nil {
		select {
		case <-probes:
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		}
	}
	return err
}
