package app

import (
	"bufio"
	"io"
	"net"
	"net/http"
)

// observedWriter 只记录状态，直接转交内容，不缓存响应体。
type observedWriter struct {
	http.ResponseWriter
	status   int
	hijacked bool
}

func (w *observedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *observedWriter) implicitOK() {
	if w.status == 0 && !w.hijacked {
		w.status = http.StatusOK
	}
}
func (w *observedWriter) WriteHeader(status int) {
	w.ResponseWriter.WriteHeader(status)
	if w.status == 0 && !w.hijacked && (status >= 200 || status == http.StatusSwitchingProtocols) {
		w.status = status
	}
}
func (w *observedWriter) Write(data []byte) (int, error) {
	w.implicitOK()
	return w.ResponseWriter.Write(data)
}
func (w *observedWriter) WriteString(s string) (int, error) {
	w.implicitOK()
	return io.WriteString(w.ResponseWriter, s)
}
func (w *observedWriter) ReadFrom(r io.Reader) (int64, error) {
	if fast, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		n, err := fast.ReadFrom(r)
		if n > 0 {
			w.implicitOK()
		}
		return n, err
	}
	return io.Copy(struct{ io.Writer }{w}, r)
}

type flushSupport struct{ w *observedWriter }

func (f flushSupport) Flush() { _ = f.FlushError() }
func (f flushSupport) FlushError() error {
	f.w.implicitOK()
	return http.NewResponseController(f.w.ResponseWriter).Flush()
}

type hijackSupport struct{ w *observedWriter }

func (h hijackSupport) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := h.w.ResponseWriter.(http.Hijacker).Hijack()
	if err == nil {
		h.w.hijacked = true
	}
	return conn, rw, err
}

// 仅暴露原响应支持的可选接口。HTTP/2 不会被误判为可劫持，
// HTTP/1 不额外增加推送能力。ResponseController 的其它能力通过 Unwrap 透传。
func (w *observedWriter) wrap() http.ResponseWriter {
	_, f := w.ResponseWriter.(http.Flusher)
	_, h := w.ResponseWriter.(http.Hijacker)
	pusher, p := w.ResponseWriter.(http.Pusher)
	notifier, c := w.ResponseWriter.(http.CloseNotifier)
	switch {
	case f && h && p && c:
		return struct {
			*observedWriter
			flushSupport
			hijackSupport
			http.Pusher
			http.CloseNotifier
		}{w, flushSupport{w}, hijackSupport{w}, pusher, notifier}
	case h && p && c:
		return struct {
			*observedWriter
			hijackSupport
			http.Pusher
			http.CloseNotifier
		}{w, hijackSupport{w}, pusher, notifier}
	case f && p && c:
		return struct {
			*observedWriter
			flushSupport
			http.Pusher
			http.CloseNotifier
		}{w, flushSupport{w}, pusher, notifier}
	case p && c:
		return struct {
			*observedWriter
			http.Pusher
			http.CloseNotifier
		}{w, pusher, notifier}
	case f && h && c:
		return struct {
			*observedWriter
			flushSupport
			hijackSupport
			http.CloseNotifier
		}{w, flushSupport{w}, hijackSupport{w}, notifier}
	case h && c:
		return struct {
			*observedWriter
			hijackSupport
			http.CloseNotifier
		}{w, hijackSupport{w}, notifier}
	case f && c:
		return struct {
			*observedWriter
			flushSupport
			http.CloseNotifier
		}{w, flushSupport{w}, notifier}
	case c:
		return struct {
			*observedWriter
			http.CloseNotifier
		}{w, notifier}
	case f && h && p:
		return struct {
			*observedWriter
			flushSupport
			hijackSupport
			http.Pusher
		}{w, flushSupport{w}, hijackSupport{w}, pusher}
	case h && p:
		return struct {
			*observedWriter
			hijackSupport
			http.Pusher
		}{w, hijackSupport{w}, pusher}
	case f && p:
		return struct {
			*observedWriter
			flushSupport
			http.Pusher
		}{w, flushSupport{w}, pusher}
	case p:
		return struct {
			*observedWriter
			http.Pusher
		}{w, pusher}
	case f && h:
		return struct {
			*observedWriter
			flushSupport
			hijackSupport
		}{w, flushSupport{w}, hijackSupport{w}}
	case h:
		return struct {
			*observedWriter
			hijackSupport
		}{w, hijackSupport{w}}
	case f:
		return struct {
			*observedWriter
			flushSupport
		}{w, flushSupport{w}}
	default:
		return w
	}
}
