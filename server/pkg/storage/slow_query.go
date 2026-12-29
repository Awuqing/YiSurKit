package storage

import (
	"context"
	"database/sql"
	"regexp"
	"sync"
	"time"
)

type querySourceKey struct{}

var sourceLabel = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,127}$`)

// WithQuerySource 使用稳定的操作名标记调用来源。不要传入原始地址、请求参数或 SQL。
func WithQuerySource(ctx context.Context, name string) context.Context {
	if !sourceLabel.MatchString(name) {
		return ctx
	}
	return context.WithValue(ctx, querySourceKey{}, name)
}

type SlowQuery struct {
	Source   string
	Started  time.Time
	Duration time.Duration
	Failed   bool
}
type slowHistory struct {
	mu   sync.Mutex
	list [100]SlowQuery
	next int
}

func (h *slowHistory) add(ctx context.Context, at time.Time, elapsed time.Duration, failed bool) {
	label, _ := ctx.Value(querySourceKey{}).(string)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.list[h.next] = SlowQuery{Source: label, Started: at, Duration: elapsed, Failed: failed}
	h.next = (h.next + 1) % len(h.list)
}

// SlowQueries 返回本连接池最近 100 次耗时不低于 500 ms 的调用，最新记录排在前面。
func SlowQueries(db *sql.DB) []SlowQuery {
	if db == nil {
		return nil
	}
	d, ok := db.Driver().(*applicationDriver)
	if !ok || d.connector.metrics == nil {
		return nil
	}
	h := &d.connector.metrics.history
	h.mu.Lock()
	defer h.mu.Unlock()
	var result []SlowQuery
	for i := 0; i < len(h.list); i++ {
		record := h.list[(h.next+len(h.list)-1-i)%len(h.list)]
		if record.Started.IsZero() {
			break
		}
		result = append(result, record)
	}
	return result
}
