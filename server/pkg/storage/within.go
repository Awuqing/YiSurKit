package storage

import (
	"context"
	"database/sql"
	"errors"
	"sync"
)

var (
	ErrNoTransaction    = errors.New("当前没有可用事务")
	ErrTransactionScope = errors.New("嵌套事务必须沿用同一数据库与外层事务选项")
	ErrRollbackOnly     = errors.New("嵌套调用失败，事务只能回滚")
)

// CommittedError 表示数据已经提交，只有后续通知失败。调用方不能重新执行原业务写入。
type CommittedError struct{ Cause error }

func (e *CommittedError) Error() string { return "数据已提交，但提交后处理未完成" }
func (e *CommittedError) Unwrap() error { return e.Cause }

type txKey struct{}
type work struct {
	db     *sql.DB
	tx     *sql.Tx
	mu     sync.Mutex
	closed bool
	failed error
	hooks  []func(context.Context) error
}

func currentWork(ctx context.Context) *work {
	parent, _ := ctx.Value(txKey{}).(*work)
	return parent
}

// AfterCommit 按登记顺序在最外层事务提交后执行。传给回调的是外层原始上下文。
// 需要进程退出后仍能重试的业务事件应先在事务中写入 outbox。
func AfterCommit(ctx context.Context, hook func(context.Context) error) error {
	w := currentWork(ctx)
	if w == nil || hook == nil {
		return ErrNoTransaction
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return ErrNoTransaction
	}
	w.hooks = append(w.hooks, hook)
	return nil
}

// Within 将事务沿回调上下文向下传播。按调用栈依次使用，不将事务交给后台协程。
// 同一事务中任一嵌套调用失败，即使调用者处理了错误，外层也不能提交部分结果。
func Within(ctx context.Context, db *sql.DB, fn func(context.Context, *sql.Tx) error) error {
	if parent := currentWork(ctx); parent != nil {
		return parent.join(ctx, db, nil, func(tx *sql.Tx) error { return fn(ctx, tx) })
	}
	w := &work{db: db}
	err := Transaction(ctx, db, nil, func(tx *sql.Tx) (err error) {
		w.tx = tx
		defer func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.closed = true
			if w.failed != nil && err == nil {
				err = errors.Join(ErrRollbackOnly, w.failed)
			}
		}()
		return fn(context.WithValue(ctx, txKey{}, w), tx)
	})
	if err != nil {
		return err
	}
	var issues []error
	for _, f := range w.hooks {
		if e := runHook(ctx, f); e != nil {
			issues = append(issues, e)
		}
	}
	if len(issues) != 0 {
		return &CommittedError{Cause: errors.Join(issues...)}
	}
	return nil
}
func (w *work) join(ctx context.Context, db *sql.DB, opts *sql.TxOptions, fn func(*sql.Tx) error) (err error) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return ErrNoTransaction
	}
	if w.failed != nil {
		w.mu.Unlock()
		return ErrRollbackOnly
	}
	w.mu.Unlock()
	finished := false
	defer func() {
		if !finished || err != nil {
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.failed == nil {
				w.failed = err
				if !finished {
					w.failed = ErrRollbackOnly
				}
			}
		}
	}()
	if db != w.db || opts != nil {
		err = ErrTransactionScope
	} else if err = ctx.Err(); err == nil {
		err = fn(w.tx)
		if err == nil {
			err = ctx.Err()
		}
	}
	finished = true
	return err
}
func runHook(ctx context.Context, f func(context.Context) error) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("提交后处理发生异常")
		}
	}()
	return f(ctx)
}
