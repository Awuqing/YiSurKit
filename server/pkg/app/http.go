package app

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
)

func timeout(v, def time.Duration) time.Duration {
	if v > 0 {
		return v
	}
	return def
}

func (a *App) listen(ctx context.Context, v Endpoint) (listener, error) {
	if v.Name == "" || v.Handler == nil || v.Address == "" || v.MaxInflight < 0 || v.MaxStreams < 0 || v.MaxStreams > 0 && v.IsStream == nil || v.ReadTimeout < 0 || v.WriteTimeout < 0 || v.IdleTimeout < 0 {
		return listener{}, errors.New("服务入口配置错误")
	}
	obs, err := compileObserver(v)
	if err != nil {
		return listener{}, err
	}
	srv := &http.Server{Handler: a.handler(v, obs), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: timeout(v.ReadTimeout, 15*time.Second), WriteTimeout: timeout(v.WriteTimeout, 30*time.Second),
		IdleTimeout: timeout(v.IdleTimeout, time.Minute), MaxHeaderBytes: 32 << 10}
	if c := v.TLS; c != nil {
		if len(c.Certificates) == 0 && c.GetCertificate == nil && c.GetConfigForClient == nil {
			return listener{}, fmt.Errorf("%s 缺少 TLS 证书", v.Name)
		}
		if c.MaxVersion != 0 && c.MaxVersion < c.MinVersion {
			return listener{}, fmt.Errorf("%s TLS 版本无效", v.Name)
		}
		for _, cert := range c.Certificates {
			if len(cert.Certificate) == 0 || cert.PrivateKey == nil {
				return listener{}, fmt.Errorf("%s TLS 证书无效", v.Name)
			}
			if _, err := x509.ParseCertificate(cert.Certificate[0]); err != nil {
				return listener{}, fmt.Errorf("%s TLS 证书格式无效", v.Name)
			}
		}
		srv.TLSConfig = c.Clone()
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", v.Address)
	if err != nil {
		return listener{}, fmt.Errorf("%s 监听失败: %w", v.Name, err)
	}
	return listener{cfg: v, srv: srv, ln: ln}, nil
}

func (e listener) serve() error {
	defer e.ln.Close()
	if e.srv.TLSConfig != nil {
		return e.srv.ServeTLS(e.ln, "", "")
	}
	return e.srv.Serve(e.ln)
}

func (e listener) shutdown(ctx context.Context) error {
	if err := e.srv.Shutdown(ctx); err != nil {
		_ = e.srv.Close()
		return err
	}
	return nil
}
func RequestID(ctx context.Context) string { return cluster.Headers(ctx).Get("X-Request-ID") }
func (a *App) handler(e Endpoint, obs *observation) http.Handler {
	var slots chan struct{}
	if e.MaxInflight > 0 {
		slots = make(chan struct{}, e.MaxInflight)
	}
	var streams chan struct{}
	if e.MaxStreams > 0 {
		streams = make(chan struct{}, e.MaxStreams)
	}
	serve := func(w http.ResponseWriter, r *http.Request, h http.Header, probe bool) (overloaded bool) {
		if probe {
			w.Header().Set("Cache-Control", "no-store")
			if r.URL.Path == "/readyz" && !a.Ready(r.Context()) {
				w.WriteHeader(503)
				return
			}
			w.WriteHeader(200)
			return
		}
		pool := slots
		if e.IsStream != nil && e.IsStream(r) {
			if streams != nil {
				pool = streams
			}
			// 关机时主动唤醒等待推送的连接，普通请求仍可处理完再退出。
			if a.run != nil {
				ctx, cancel := context.WithCancel(r.Context())
				defer cancel()
				stop := context.AfterFunc(a.run, cancel)
				defer stop()
				r = r.WithContext(ctx)
			}
		}
		if pool != nil {
			select {
			case pool <- struct{}{}:
				defer func() { <-pool }()
			default:
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusServiceUnavailable)
				return true
			}
		}
		// 兼容直接读取请求头的旧处理器，避免请求头、上下文与响应号不一致。
		r.Header = r.Header.Clone()
		if r.Header == nil {
			r.Header = make(http.Header)
		}
		for k := range r.Header {
			if strings.EqualFold(k, "X-Request-ID") || strings.EqualFold(k, "traceparent") {
				delete(r.Header, k)
			}
		}
		for k, v := range h {
			r.Header[k] = v
		}
		e.Handler.ServeHTTP(w, r)
		return false
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := cluster.Headers(cluster.WithHeaders(r.Context(), r.Header))
		if !e.TrustRequestID || h.Get("X-Request-ID") == "" {
			var b [16]byte
			if _, err := rand.Read(b[:]); err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			h.Set("X-Request-ID", base64.RawURLEncoding.EncodeToString(b[:]))
		}
		w.Header().Set("X-Request-ID", h.Get("X-Request-ID"))
		probe := e.Probes && (r.Method == http.MethodGet || r.Method == http.MethodHead) && (r.URL.Path == "/livez" || r.URL.Path == "/readyz")
		if obs == nil {
			serve(w, r.WithContext(cluster.WithHeaders(r.Context(), h)), h, probe)
			return
		}
		obs.observe(w, r, h, probe, serve)
	})
}
