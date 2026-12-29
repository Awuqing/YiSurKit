// Package monitor 采集经过聚合且不包含请求内容的服务状态。
package monitor

import (
	"context"
	"database/sql"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"sync"
	"time"
)

// 只在进程内按分钟聚合耗时和状态。不记录 URL、请求正文或请求者信息。
type Metrics struct {
	mu      sync.Mutex
	buckets [5]bucket
}

type bucket struct {
	minute, total, failures int64
	sum, longest            time.Duration
}

func (m *Metrics) Record(now int64, status int, elapsed time.Duration) {
	minute := now / 60
	if minute < 0 || elapsed < 0 {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	b := &m.buckets[minute%int64(len(m.buckets))]
	if b.minute != minute {
		*b = bucket{minute: minute}
	}
	b.total++
	if status >= 500 {
		b.failures++
	}
	b.sum += elapsed
	b.longest = max(b.longest, elapsed)
}

func (m *Metrics) Snapshot(now int64) p.APIStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out bucket
	for _, b := range m.buckets {
		if b.minute > now/60-int64(len(m.buckets)) && b.minute <= now/60 {
			out.total += b.total
			out.failures += b.failures
			out.sum += b.sum
			out.longest = max(out.longest, b.longest)
		}
	}
	v := p.APIStatus{Requests: out.total, Failures: out.failures, LongestMs: out.longest.Milliseconds()}
	if out.total > 0 {
		v.AverageMs = (out.sum / time.Duration(out.total)).Milliseconds()
	}
	return v
}

func Database(ctx context.Context, db *sql.DB) p.DatabaseStatus {
	start := time.Now()
	bounded, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var ready int
	err := db.QueryRowContext(bounded, "SELECT 1").Scan(&ready)
	stats := db.Stats()
	return p.DatabaseStatus{Reachable: err == nil && ready == 1, LatencyMs: time.Since(start).Milliseconds(), Open: stats.OpenConnections, InUse: stats.InUse, MaxOpen: stats.MaxOpenConnections, WaitCount: stats.WaitCount}
}
