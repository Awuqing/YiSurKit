package platform

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/monitor"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

type observationRuntime struct {
	s           *Server
	local       *blob.Local
	node        p.MonitorNode
	access      []byte
	traces      *monitor.Tracer
	traffic     monitor.Traffic
	streams     monitor.Streams
	sampler     monitor.Sampler
	latest      atomic.Pointer[p.MonitorSnapshot]
	collect     sync.Mutex
	storageAt   int64
	lastStorage p.MonitorHealth
	series      metricBuffer
	probeBusy   map[string]time.Time
	probesMu    sync.RWMutex
	probes      map[string]func(context.Context) error
	mu          sync.Mutex
	stopWorker  context.CancelFunc
	stopped     bool
	done        chan struct{}
	next        int64
}

func (s *Server) observer() *observationRuntime {
	x, _ := s.modules["observability"].(*observationRuntime)
	return x
}

// TrackConnection 在 SSE 或 WebSocket 成功建立后调用，返回幂等的结束函数。
// 结束分类为 complete、client、timeout、error，不记录用户的断线文本。
func (s *Server) TrackConnection(kind string, reconnected bool) func(string) {
	if x := s.observer(); x != nil {
		return x.streams.Open(kind, reconnected)
	}
	return func(string) {}
}

func (s *Server) observeWork(ctx context.Context, parent, operation string) (context.Context, func(bool)) {
	if x := s.observer(); x != nil {
		return x.traces.Work(ctx, parent, operation)
	}
	return ctx, func(bool) {}
}

func (s *Server) observeRequest(r *http.Request, w *statusWriter, start time.Time) (*http.Request, func()) {
	x := s.observer()
	if x == nil {
		return r, func() {}
	}
	ctx, span := x.traces.Start(r.Context(), r.Header, start)
	r = r.WithContext(ctx)
	if span.TraceID != "" {
		w.Header().Set("X-Trace-ID", span.TraceID)
	}
	return r, func() {
		if w.current == nil || w.current.op.Name == "" {
			return
		}
		op := w.current.op.Name
		now := time.Now()
		x.traces.End(span, op, w.status, now)
		// 流式请求的连接时长单独统计，不能合并为普通接口响应耗时。
		if IsStream(r) {
			return
		}
		x.traffic.Record("*", s.now(), w.status, w.size, now.Sub(start))
		if s.gateway == nil {
			x.traffic.Record(op, s.now(), w.status, w.size, now.Sub(start))
		}
	}
}
