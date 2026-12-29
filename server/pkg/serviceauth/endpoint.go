// Package serviceauth 让独立的业务服务通过专用 mTLS 入口复用 Kit 当前用户、权限和数据范围。
// 主体引用只在已认证的内部链路上传递，不能作为浏览器登录凭据。
package serviceauth

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/app"
)

var (
	ErrOptions     = errors.New("内部服务授权配置无效")
	ErrDenied      = errors.New("内部服务拒绝该操作")
	ErrUnavailable = errors.New("内部授权服务不可用")
	ErrInvalid     = errors.New("主体引用、操作或归属用户无效")
)

const defaultTimeout = 2 * time.Second

// Server 单独监听内部 HTTPS。ClientCAs 只应包含签发服务身份的专用信任根。
type Server struct {
	Name        string
	Address     string
	Certificate tls.Certificate
	ClientCAs   *x509.CertPool
	MaxInflight int
	Timeout     time.Duration
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func validName(name string) bool {
	if len(name) > 253 || net.ParseIP(name) != nil {
		return false
	}
	for _, part := range strings.Split(name, ".") {
		if !dnsLabel.MatchString(part) {
			return false
		}
	}
	return true
}

// 只接受专用客户端证书和唯一的精确 DNS SAN。禁止通配符、别名合并和 CN 回退。
func clientName(cert *x509.Certificate) string {
	if cert == nil || cert.IsCA || len(cert.ExtKeyUsage) != 1 || cert.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth ||
		len(cert.UnknownExtKeyUsage) != 0 || len(cert.DNSNames) != 1 || !validName(cert.DNSNames[0]) ||
		len(cert.EmailAddresses)+len(cert.IPAddresses)+len(cert.URIs) != 0 {
		return ""
	}
	return cert.DNSNames[0]
}

func peer(state *tls.ConnectionState) string {
	if state == nil || len(state.VerifiedChains) == 0 || len(state.VerifiedChains[0]) == 0 {
		return ""
	}
	return clientName(state.VerifiedChains[0][0])
}

type callerKey struct{}

// Caller 返回 Endpoint 从已验证客户端证书取得的服务标识。
func Caller(ctx context.Context) string {
	id, _ := ctx.Value(callerKey{}).(string)
	return id
}

// Endpoint 约束网关到业务服务的入口，白名单只由启动配置提供。
func (s Server) Endpoint(callers []string, h http.Handler) (app.Endpoint, error) {
	if h == nil || s.Address == "" || s.Name == "" || s.ClientCAs == nil || len(callers) == 0 ||
		s.Timeout < 0 || s.MaxInflight < 0 || len(s.Certificate.Certificate) == 0 || s.Certificate.PrivateKey == nil {
		return app.Endpoint{}, ErrOptions
	}
	allowed := make(map[string]bool, len(callers))
	for _, id := range callers {
		if !validName(id) || allowed[id] {
			return app.Endpoint{}, ErrOptions
		}
		allowed[id] = true
	}
	if s.Timeout == 0 {
		s.Timeout = defaultTimeout
	}
	if s.MaxInflight == 0 {
		s.MaxInflight = 64
	}
	conf := &tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{s.Certificate},
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: s.ClientCAs.Clone(),
		// 标准库先完成证书链和用途验证。额外校验用于限制允许访问当前端口的服务。
		VerifyConnection: func(cs tls.ConnectionState) error {
			if !allowed[peer(&cs)] {
				return ErrDenied
			}
			return nil
		},
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := peer(r.TLS)
		if !allowed[id] {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		for _, k := range []string{"Cookie", "Authorization", "Proxy-Authorization", "X-CSRF-Token"} {
			if len(r.Header.Values(k)) != 0 {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
		ctx, stop := context.WithTimeout(r.Context(), s.Timeout)
		defer stop()
		h.ServeHTTP(w, r.WithContext(context.WithValue(ctx, callerKey{}, id)))
	})
	return app.Endpoint{Name: s.Name, Address: s.Address, Handler: handler, TLS: conf, TrustRequestID: true,
		ReadTimeout: s.Timeout, WriteTimeout: s.Timeout, MaxInflight: s.MaxInflight}, nil
}
