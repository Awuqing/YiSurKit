package monitor

import (
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"math"
	"sync"
	"time"
)

// Traffic 按已注册操作分桶，键中不包含用户输入。直方图避免保留每个请求的明细。
type Traffic struct{ routes sync.Map }

var bounds = [...]int64{0, 1, 2, 3, 4, 5, 8, 10, 15, 20, 25, 30, 40, 50, 75, 100, 150, 200, 300, 500, 750, 1000, 1500, 2000, 3000, 5000, 10000, 30000, 60000, 120000}

type slot struct {
	minute                                int64
	n, bad, rejected, bytes, micros, peak int64
	latency                               [len(bounds) + 1]int64
}
type flight struct {
	mu      sync.Mutex
	parts   [5]slot
	seconds [60]struct{ when, n int64 }
}

func (m *Traffic) Record(key string, now int64, status int, size int64, took time.Duration) {
	if now <= 0 || key == "" {
		return
	}
	value, ok := m.routes.Load(key)
	if !ok {
		value, _ = m.routes.LoadOrStore(key, &flight{})
	}
	f := value.(*flight)
	ms := took.Milliseconds()
	i := 0
	for i < len(bounds) && ms > bounds[i] {
		i++
	}
	f.mu.Lock()
	b := &f.parts[now/60%5]
	if b.minute != now/60 {
		*b = slot{minute: now / 60}
	}
	b.n++
	b.micros += took.Microseconds()
	b.peak = max(ms, b.peak)
	b.latency[i]++
	b.bytes += size
	if status >= 500 {
		b.bad++
	} else if status >= 400 {
		b.rejected++
	}
	sec := &f.seconds[now%60]
	if sec.when != now {
		sec.when = now
		sec.n = 0
	}
	sec.n++
	f.mu.Unlock()
}
func (m *Traffic) Read(key string, now int64) (v p.Traffic) {
	value, ok := m.routes.Load(key)
	if !ok {
		return v
	}
	f := value.(*flight)
	var sum, peak, recent int64
	var hist [len(bounds) + 1]int64
	f.mu.Lock()
	for _, b := range f.parts {
		if b.minute <= now/60-5 || b.minute > now/60 {
			continue
		}
		v.Requests += b.n
		v.Failures += b.bad
		v.Rejections += b.rejected
		v.Bytes += b.bytes
		sum += b.micros
		peak = max(peak, b.peak)
		for i, n := range b.latency {
			hist[i] += n
		}
	}
	for _, s := range f.seconds {
		if s.when > now-60 && s.when <= now {
			recent += s.n
		}
	}
	f.mu.Unlock()
	if v.Requests == 0 {
		return v
	}
	v.AverageMs = sum / v.Requests / 1000
	v.Rate = math.Round(float64(recent)*100/60) / 100
	quantile := func(p int64) int64 {
		n := (p*v.Requests + 99) / 100
		for i, b := range bounds {
			n -= hist[i]
			if n <= 0 {
				return min(peak, b)
			}
		}
		return peak
	}
	v.P95, v.P99 = quantile(95), quantile(99)
	return v
}
