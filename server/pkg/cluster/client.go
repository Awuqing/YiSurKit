// Package cluster 提供可选的 HTTP 服务发现、轮询和实例熔断。单进程应用无需初始化。
package cluster

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

var (
	ErrOptions     = errors.New("服务调用配置无效")
	ErrDiscovery   = errors.New("服务实例发现失败")
	ErrRequest     = errors.New("请求必须使用受支持的方法和服务内绝对路径")
	ErrBusy        = errors.New("服务调用并发已满")
	ErrUnavailable = errors.New("没有可用的服务实例")
	ErrTransport   = errors.New("服务调用传输失败")
	ErrClosed      = errors.New("服务客户端已关闭")
)

type Options struct {
	Discovery        Discovery
	Timeout          time.Duration // 单次调用全程预算，含发现、重试和读取响应体。
	RefreshInterval  time.Duration
	MaxInFlight      int
	FailureThreshold int
	OpenFor          time.Duration
	DisableRetry     bool
	TLSConfig        *tls.Config
}

type Client struct {
	options       Options
	tlsConfig     *tls.Config
	reads, writes *http.Transport
	life          context.Context
	stop          context.CancelFunc
	authority     string

	mu                       sync.Mutex
	closed, fixed, httpsOnly bool
	resolving                chan struct{}
	nextRefresh              time.Time
	discoveryErr             error
	instances                []*instance
	next                     int
	stats                    Stats
}

func New(o Options) (*Client, error) {
	if o.Timeout < 0 || o.RefreshInterval < 0 || o.MaxInFlight < 0 || o.FailureThreshold < 0 || o.OpenFor < 0 {
		return nil, ErrOptions
	}
	if o.Timeout == 0 {
		o.Timeout = 5 * time.Second
	}
	if o.RefreshInterval == 0 {
		o.RefreshInterval = 15 * time.Second
	}
	if o.MaxInFlight == 0 {
		o.MaxInFlight = 64
	}
	if o.FailureThreshold == 0 {
		o.FailureThreshold = 3
	}
	if o.OpenFor == 0 {
		o.OpenFor = 15 * time.Second
	}
	conf := &tls.Config{}
	if o.TLSConfig != nil {
		conf = o.TLSConfig.Clone()
		if conf.InsecureSkipVerify || conf.MaxVersion != 0 && conf.MaxVersion < tls.VersionTLS12 {
			return nil, ErrOptions
		}
	}
	conf.MinVersion = max(conf.MinVersion, tls.VersionTLS12)
	if conf.MaxVersion != 0 && conf.MinVersion > conf.MaxVersion {
		return nil, ErrOptions
	}
	conf.NextProtos = []string{"http/1.1"}
	c := &Client{options: o, tlsConfig: conf, httpsOnly: o.TLSConfig != nil}
	if err := c.initDiscovery(); err != nil {
		return nil, err
	}
	c.life, c.stop = context.WithCancel(context.Background())
	c.reads = &http.Transport{
		DialContext:     (&net.Dialer{Timeout: o.Timeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig: conf, TLSHandshakeTimeout: o.Timeout, ResponseHeaderTimeout: o.Timeout,
		MaxConnsPerHost: o.MaxInFlight, MaxIdleConns: o.MaxInFlight, MaxIdleConnsPerHost: min(o.MaxInFlight, 16),
		IdleConnTimeout: 90 * time.Second, ExpectContinueTimeout: time.Second,
		TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{},
	}
	// net/http 对复用连接上的 Idempotency-Key 请求可自动重试。写操作使用独立的新连接，
	// 即使业务自行设置该头也只发送一次，读操作继续复用连接池。
	c.writes = c.reads.Clone()
	c.writes.DisableKeepAlives = true
	return c, nil
}

// Close 禁止新请求、取消进行中的调用并关闭空闲连接，可重复调用。
func (c *Client) Close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.stop()
	c.reads.CloseIdleConnections()
	c.writes.CloseIdleConnections()
	return nil
}

func validRequest(req *http.Request) bool {
	if req == nil || req.URL == nil || req.Host != "" || req.RequestURI != "" {
		return false
	}
	u := req.URL
	if u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" || u.Fragment != "" ||
		!strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") || strings.ContainsAny(u.Path, "\\\x00\r\n") ||
		strings.ContainsAny(u.RawQuery, "\x00\r\n") {
		return false
	}
	switch req.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return true
	}
	return false
}

func (c *Client) outgoing(ctx context.Context, req *http.Request, e endpoint) *http.Request {
	// 构造新请求而非克隆入站请求。凭据、Cookie、代理头、任意自定义头均不隐式传播。
	u := *req.URL
	out := &http.Request{Method: req.Method, URL: &u, Header: Headers(ctx), Body: req.Body, ContentLength: req.ContentLength}
	for _, k := range []string{"Accept", "Content-Type", "Content-Encoding", "If-Match", "If-None-Match", "If-Modified-Since", "If-Unmodified-Since", "Idempotency-Key", "Range"} {
		for _, v := range req.Header.Values(k) {
			out.Header.Add(k, v)
		}
	}
	c.target(out, e)
	return out.WithContext(ctx)
}

func (c *Client) callErr(ctx context.Context, fallback error) error {
	if c.life.Err() != nil {
		return ErrClosed
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fallback
}

// Do 仅接受新建的服务内请求，例如 http.NewRequestWithContext(ctx, "GET", "/items", nil)。
// 只读 GET、HEAD 默认最多尝试两个不同实例。调用方必须读取或关闭响应体。
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	sent := false
	defer func() {
		if !sent && req != nil && req.Body != nil {
			_ = req.Body.Close()
		}
	}()
	if !validRequest(req) {
		return nil, ErrRequest
	}
	parent := req.Context()
	if err := parent.Err(); err != nil {
		return nil, err
	}
	if err := c.begin(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(parent, c.options.Timeout)
	unlink := context.AfterFunc(c.life, cancel)
	done := func(a attempt, failed bool) {
		canceled := parent.Err() != nil || c.life.Err() != nil
		if a.node != nil {
			c.finish(a, failed, canceled)
		}
		c.end(failed && !canceled)
		unlink()
		cancel()
	}
	if err := c.refresh(ctx); err != nil {
		err = c.callErr(ctx, err)
		done(attempt{}, true)
		return nil, err
	}

	read := (req.Method == http.MethodGet || req.Method == http.MethodHead) && (req.Body == nil || req.Body == http.NoBody) && req.ContentLength == 0
	transport := c.writes
	if read {
		transport = c.reads
	}
	a := c.pick(nil)
	if a.node == nil {
		err := c.callErr(ctx, ErrUnavailable)
		done(a, true)
		return nil, err
	}
	retry := read && !c.options.DisableRetry
	for {
		sent = true
		resp, err := transport.RoundTrip(c.outgoing(ctx, req, a.node.endpoint))
		if retry && ctx.Err() == nil && (err != nil || retryable(resp.StatusCode)) {
			if next := c.pick(a.node); next.node != nil {
				if resp != nil {
					_ = resp.Body.Close()
				}
				c.finish(a, true, false)
				a, retry = next, false
				continue
			}
		}
		if err != nil {
			err = c.callErr(ctx, ErrTransport)
			done(a, true)
			return nil, err
		}
		failed := resp.StatusCode >= 500
		if resp.Body == http.NoBody {
			done(a, failed)
		} else {
			wrapBody(ctx, resp, func(readError bool) { done(a, failed || readError) })
		}
		return resp, nil
	}
}

func retryable(status int) bool {
	return status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

type responseBody struct {
	io.ReadCloser
	finish func(bool)
}

// 并发槽位和熔断状态覆盖整个响应读取过程。调用方遗漏 Close 时由总超时释放槽位。
func wrapBody(ctx context.Context, resp *http.Response, done func(bool)) {
	var once sync.Once
	complete := func(failed bool) { once.Do(func() { done(failed) }) }
	stop := context.AfterFunc(ctx, func() { complete(true) })
	resp.Body = &responseBody{ReadCloser: resp.Body, finish: func(failed bool) {
		stop()
		complete(failed || ctx.Err() != nil)
	}}
}

func (b *responseBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.finish(err != io.EOF)
	}
	return n, err
}

func (b *responseBody) Close() error {
	err := b.ReadCloser.Close()
	b.finish(err != nil)
	return err
}
