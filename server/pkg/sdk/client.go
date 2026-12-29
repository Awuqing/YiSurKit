// Package sdk 是只依赖标准库和公共 DTO 的 HTTP 客户端。一份 Client 对应一个登录账号。
package sdk

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

type Client struct {
	origin string
	client *http.Client
	mu     sync.RWMutex
	csrf   string
	bearer string
}
type APIError struct {
	Status int
	p.Problem
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s (%d, %s) %s", e.Code, e.Status, e.RequestID, e.Message)
}
func New(origin string) (*Client, error) { return NewWithTransport(origin, nil) }

// NewBearer 创建无 Cookie 的独立客户端，可用于服务账号令牌和短期访问令牌。
func NewBearer(origin, token string) (*Client, error) {
	if len(token) == 0 || len(token) > 8192 || strings.ContainsAny(token, " \t\r\n,") {
		return nil, errors.New("访问凭据格式不正确")
	}
	c, err := New(origin)
	if err != nil {
		return nil, err
	}
	c.client.Jar = nil
	c.bearer = token
	return c, nil
}

// NewTLS 使用指定的服务端 CA 和可选客户端证书。nil 的 roots 使用系统信任库。
func NewTLS(origin string, roots *x509.CertPool, cert *tls.Certificate) (*Client, error) {
	if !strings.HasPrefix(origin, "https://") {
		return nil, errors.New("部署证书要求 HTTPS 服务")
	}
	cfg := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}
	if cert != nil {
		cfg.Certificates = []tls.Certificate{*cert}
	}
	return NewWithTransport(origin, &http.Transport{TLSClientConfig: cfg, IdleConnTimeout: 60 * time.Second})
}
func NewWithTransport(origin string, transport http.RoundTripper) (*Client, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || u.RawPath != "" || u.Path != "" && u.Path != "/" && !tenantURL.MatchString(u.Path) ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (net.ParseIP(u.Hostname()).IsLoopback() || u.Hostname() == "localhost"))) {
		return nil, errors.New("服务地址需为 HTTPS 站点或本机 HTTP 站点")
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	cl := &http.Client{Jar: jar, Transport: transport, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Client{origin: u.Scheme + "://" + u.Host + strings.TrimSuffix(u.Path, "/"), client: cl}, nil
}

// NewKey 生成新的业务幂等键。重试同一操作时复用原值。
func NewKey() string {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		panic("系统随机源不可用")
	}
	return p.Encode(bytes[:])
}

var tenantURL = regexp.MustCompile(`^/t/[a-z][a-z0-9_]{1,39}/?$`)
var segment = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
var parameter = regexp.MustCompile(`\{\w+\}`)

func invoke[T any](ctx context.Context, c *Client, method, path string, args []string, input any, key string) (out T, err error) {
	for _, v := range args {
		if !segment.MatchString(v) || v == "." || v == ".." {
			return out, errors.New("路径参数无效")
		}
	}
	path = parameter.ReplaceAllStringFunc(path, func(string) string { v := args[0]; args = args[1:]; return v })
	var body io.Reader
	if method == http.MethodGet && input != nil {
		params := url.Values{}
		v := reflect.ValueOf(input)
		for _, meta := range reflect.VisibleFields(v.Type()) {
			key, _, _ := strings.Cut(meta.Tag.Get("json"), ",")
			if key == "" || key == "-" || v.FieldByIndex(meta.Index).IsZero() {
				continue
			}
			params.Set(key, fmt.Sprint(v.FieldByIndex(meta.Index).Interface()))
		}
		if len(params) > 0 {
			path += "?" + params.Encode()
		}
	} else if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return out, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.origin+path, body)
	if err != nil {
		return out, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	c.mu.RLock()
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	} else if method != "GET" && c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	c.mu.RUnlock()
	res, err := c.client.Do(req)
	if err != nil {
		return out, err
	}
	defer res.Body.Close()
	const maxResponse = 16 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil {
		return out, err
	}
	if len(data) > maxResponse {
		return out, errors.New("服务响应超过大小限制")
	}
	if res.StatusCode != http.StatusOK {
		problem := &APIError{Status: res.StatusCode}
		if json.Unmarshal(data, &problem.Problem) != nil || problem.Code == "" {
			return out, fmt.Errorf("服务响应异常 (%d)", res.StatusCode)
		}
		return out, problem
	}
	if err = json.Unmarshal(data, &out); err != nil {
		return out, errors.New("服务响应格式不正确")
	}
	if session, ok := any(out).(p.Session); !strings.HasPrefix(path, "/v1/plugins/") && (ok || method == "DELETE" && path == "/v1/session") {
		c.mu.Lock()
		c.csrf = session.CSRFToken
		c.mu.Unlock()
	}
	return out, nil
}
