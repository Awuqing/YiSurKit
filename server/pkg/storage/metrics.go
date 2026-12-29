package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"time"
)

// OpenObservedApplication 只为指定应用池启用计时。未选择监控时不会在驱动路径上计时或加锁。
func OpenObservedApplication(ctx context.Context, opts Options) (*sql.DB, error) {
	return newPool(ctx, opts, true, &queryMetrics{})
}

type queryMetrics struct {
	total, failed, slow, nanos, longest, disconnected atomic.Int64
	history                                           slowHistory
}

// QueryStatistics 统计驱动层 Exec/Query 返回耗时，不存储 SQL、参数、结果或错误文本。
type QueryStatistics struct {
	Total, Failed, Slow, ConnectionErrors int64
	Elapsed, Longest                      time.Duration
}

func QueryStats(db *sql.DB) (QueryStatistics, bool) {
	if db == nil {
		return QueryStatistics{}, false
	}
	d, ok := db.Driver().(*applicationDriver)
	if !ok || d.connector.metrics == nil {
		return QueryStatistics{}, false
	}
	m := d.connector.metrics
	return QueryStatistics{Total: m.total.Load(), Failed: m.failed.Load(), Slow: m.slow.Load(), ConnectionErrors: m.disconnected.Load(), Elapsed: time.Duration(m.nanos.Load()), Longest: time.Duration(m.longest.Load())}, true
}

func (m *queryMetrics) record(ctx context.Context, start time.Time, err error) {
	// MySQL 等驱动可返回 ErrSkip，由 database/sql 改用预处理语句。只统计实际执行的一次。
	if err == driver.ErrSkip {
		return
	}
	duration := time.Since(start)
	m.total.Add(1)
	m.nanos.Add(duration.Nanoseconds())
	if duration >= 500*time.Millisecond {
		m.slow.Add(1)
		m.history.add(ctx, start, duration, err != nil)
	}
	if err != nil {
		m.failed.Add(1)
		if errors.Is(err, driver.ErrBadConn) {
			m.disconnected.Add(1)
		}
	}
	for old := m.longest.Load(); old < duration.Nanoseconds(); old = m.longest.Load() {
		if m.longest.CompareAndSwap(old, duration.Nanoseconds()) {
			break
		}
	}
}

type measuredSession struct {
	applicationSession
	metrics *queryMetrics
}

func (s *measuredSession) CheckNamedValue(v *driver.NamedValue) error {
	if checker, ok := s.applicationSession.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(v)
	}
	return driver.ErrSkip
}
func (s *measuredSession) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	start := time.Now()
	r, err := s.applicationSession.ExecContext(ctx, q, args)
	s.metrics.record(ctx, start, err)
	return r, err
}
func (s *measuredSession) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	start := time.Now()
	r, err := s.applicationSession.QueryContext(ctx, q, args)
	s.metrics.record(ctx, start, err)
	return r, err
}

type prepared interface {
	driver.Stmt
	driver.StmtExecContext
	driver.StmtQueryContext
}
type measuredStatement struct {
	prepared
	session *measuredSession
}

func (s *measuredSession) observePrepare(stmt driver.Stmt, err error) (driver.Stmt, error) {
	if err != nil {
		return nil, err
	}
	if p, ok := stmt.(prepared); ok {
		return &measuredStatement{prepared: p, session: s}, nil
	}
	return stmt, nil
}
func (s *measuredSession) PrepareContext(ctx context.Context, q string) (driver.Stmt, error) {
	return s.observePrepare(s.applicationSession.PrepareContext(ctx, q))
}
func (s *measuredSession) Prepare(q string) (driver.Stmt, error) {
	return s.observePrepare(s.applicationSession.Prepare(q))
}
func (s *measuredStatement) CheckNamedValue(v *driver.NamedValue) error {
	if checker, ok := s.prepared.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(v)
	}
	return s.session.CheckNamedValue(v)
}
func (s *measuredStatement) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	start := time.Now()
	r, err := s.prepared.ExecContext(ctx, args)
	s.session.metrics.record(ctx, start, err)
	return r, err
}
func (s *measuredStatement) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	start := time.Now()
	r, err := s.prepared.QueryContext(ctx, args)
	s.session.metrics.record(ctx, start, err)
	return r, err
}
