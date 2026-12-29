package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
)

// Observer 只暴露固定字段。Routes 使用 Go ServeMux 模板映射到短名称，
// 未匹配的请求只标记为 unmatched。Start 可返回一次性的结束回调。
type Observer struct {
	Routes map[string]string
	Start  func(RequestStart) func(RequestEnd)
}

type RequestStart struct {
	Endpoint, Method, Route                  string
	RequestID, TraceID, SpanID, ParentSpanID string
}

type RequestEnd struct {
	Status                        int // 未提交 HTTP 状态就劫持或异常中断时为 0。
	Duration                      time.Duration
	Overloaded, Hijacked, Aborted bool
}

type observation struct {
	endpoint string
	mux      *http.ServeMux
	start    func(RequestStart) func(RequestEnd)
}

type routeName string

func (routeName) ServeHTTP(http.ResponseWriter, *http.Request) {}

var metricName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func compileObserver(e Endpoint) (*observation, error) {
	if e.Observer == nil {
		return nil, nil
	}
	errInvalid := errors.New("HTTP 观测回调、入口名或路由模板无效")
	if e.Observer.Start == nil || !metricName.MatchString(e.Name) {
		return nil, errInvalid
	}
	o := &observation{endpoint: e.Name, mux: http.NewServeMux(), start: e.Observer.Start}
	// 映射在启动时冻结。提前匹配模板，让在途和过载请求也能使用相同的低基数标签。
	err := invoke("路由观测配置", func() error {
		for pattern, name := range e.Observer.Routes {
			if !metricName.MatchString(name) || name == "unmatched" || name == "livez" || name == "readyz" {
				return errInvalid
			}
			o.mux.Handle(pattern, routeName(name))
		}
		return nil
	})
	if err != nil {
		return nil, errInvalid
	}
	return o, nil
}

func (o *observation) route(r *http.Request, probe bool) string {
	if probe {
		if r.URL.Path == "/livez" {
			return "livez"
		}
		return "readyz"
	}
	h, _ := o.mux.Handler(r)
	if name, ok := h.(routeName); ok {
		return string(name)
	}
	return "unmatched"
}

func methodLabel(method string) string {
	switch method {
	case "GET", "HEAD", "POST", "PUT", "DELETE", "PATCH", "OPTIONS", "CONNECT", "TRACE":
		return method
	default:
		return "OTHER"
	}
}

func randomTracePart(size int) string {
	var buf [16]byte
	if _, err := rand.Read(buf[:size]); err != nil || buf == [16]byte{} {
		return ""
	}
	return hex.EncodeToString(buf[:size])
}

// 来自 cluster 的头已经过语法和非零检查。只更新向下游发送的上下文，保留处理器原有入站头。
func (s *RequestStart) outgoing(h http.Header) http.Header {
	flags := "00"
	if v := h.Get("traceparent"); v != "" {
		s.TraceID, s.ParentSpanID, flags = v[3:35], v[36:52], v[53:]
	} else {
		s.TraceID = randomTracePart(16)
	}
	s.SpanID = randomTracePart(8)
	if s.TraceID == "" || s.SpanID == "" {
		return h
	}
	next := h.Clone()
	next.Set("traceparent", "00-"+s.TraceID+"-"+s.SpanID+"-"+flags)
	return next
}

func (o *observation) observe(w http.ResponseWriter, r *http.Request, h http.Header, probe bool, serve func(http.ResponseWriter, *http.Request, http.Header, bool) bool) {
	event := RequestStart{Endpoint: o.endpoint, Method: methodLabel(r.Method), Route: o.route(r, probe), RequestID: h.Get("X-Request-ID")}
	in := r.WithContext(cluster.WithHeaders(r.Context(), event.outgoing(h)))
	var finish func(RequestEnd)
	_ = invoke("请求观测", func() error { finish = o.start(event); return nil })
	if finish == nil {
		serve(w, in, h, probe)
		return
	}
	state := &observedWriter{ResponseWriter: w}
	started := time.Now()
	result := RequestEnd{Aborted: true}
	defer func() {
		result.Duration = time.Since(started)
		result.Hijacked, result.Status = state.hijacked, state.status
		if result.Status == 0 && !result.Hijacked && !result.Aborted {
			result.Status = http.StatusOK
		}
		// 观测失败不改变响应。业务 panic 继续向上层传播，原始错误不会传给观测回调。
		_ = invoke("请求结束观测", func() error { finish(result); return nil })
	}()
	result.Overloaded = serve(state.wrap(), in, h, probe)
	result.Aborted = false
}
