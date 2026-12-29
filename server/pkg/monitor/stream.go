package monitor

import (
	"sync"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

type streamCount struct {
	p.ConnectionStats
	total  time.Duration
	active map[int64]time.Time
}

type Streams struct {
	mu     sync.Mutex
	counts [2]streamCount
}

func (s *Streams) Open(kind string, reconnected bool) func(string) {
	if kind != "sse" && kind != "websocket" {
		return func(string) {}
	}
	c := &s.counts[0]
	if kind == "websocket" {
		c = &s.counts[1]
	}
	s.mu.Lock()
	c.Accepted++
	if c.active == nil {
		c.active = map[int64]time.Time{}
	}
	id := c.Accepted
	c.active[id] = time.Now()
	if reconnected {
		c.Reconnected++
	}
	s.mu.Unlock()
	return func(reason string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		at, ok := c.active[id]
		if !ok {
			return
		}
		delete(c.active, id)
		c.total += time.Since(at)
		switch reason {
		case "complete":
			c.Completed++
		case "client":
			c.Interrupted++
		case "timeout":
			c.TimedOut++
		default:
			c.Failed++
		}
	}
}

func (s *Streams) Snapshot() []p.ConnectionStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]p.ConnectionStats, 2)
	for i, k := range []string{"sse", "websocket"} {
		c := &s.counts[i]
		v := c.ConnectionStats
		v.Kind, v.Open = k, int64(len(c.active))
		for _, at := range c.active {
			v.LongestSeconds = max(v.LongestSeconds, int64(time.Since(at).Seconds()))
		}
		if n := v.Accepted - v.Open; n > 0 {
			v.AverageSeconds = int64(c.total.Seconds()) / n
		}
		out[i] = v
	}
	return out
}
