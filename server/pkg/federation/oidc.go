package federation

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

type OpenIDOptions struct {
	Issuer, ClientID string
	Secret, RootPEM  string `json:"-"`
	ExtraOrigins     []string
	Clock            func() time.Time `json:"-"`
}

func (OpenIDOptions) String() string     { return "OpenIDOptions{redacted}" }
func (o OpenIDOptions) GoString() string { return o.String() }

type OpenID struct {
	opts     OpenIDOptions
	client   *http.Client
	allowed  map[string]bool
	mu       sync.Mutex
	metadata *metadata
}
type metadata struct {
	endpoint oauth2.Endpoint
	verifier *oidc.IDTokenVerifier
	at       time.Time
}

func rootCertificates(pem string) (*x509.CertPool, error) {
	if pem == "" {
		return nil, nil
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(pem)) {
		return nil, errors.New("身份源 CA 证书无效")
	}
	return pool, nil
}
func secureOrigin(raw string, originOnly bool) string {
	if strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(raw, "#\\") || originOnly && u.Path != "" && u.Path != "/" {
		return ""
	}
	if strings.HasSuffix(u.Host, ":") {
		return ""
	}
	if u.Port() != "" {
		if n, e := strconv.Atoi(u.Port()); e != nil || n < 1 || n > 65535 {
			return ""
		}
	}
	return strings.ToLower(u.Host)
}

// NewOpenID 在部署时固定可信发行者和允许访问的 HTTPS 来源。启动不发起第三方请求。
func NewOpenID(o OpenIDOptions) (*OpenID, error) {
	origin := secureOrigin(o.Issuer, false)
	if origin == "" || len(o.Issuer) > 2048 || strings.TrimSpace(o.ClientID) == "" || len(o.ClientID) > 256 || strings.ContainsAny(o.ClientID, "\x00\r\n") || strings.TrimSpace(o.Secret) == "" || len(o.Secret) > 4096 || len(o.ExtraOrigins) > 16 {
		return nil, ErrProvider
	}
	roots, err := rootCertificates(o.RootPEM)
	if err != nil {
		return nil, err
	}
	if o.Clock == nil {
		o.Clock = time.Now
	}
	x := &OpenID{opts: o, allowed: map[string]bool{origin: true}}
	for _, raw := range o.ExtraOrigins {
		host := secureOrigin(strings.TrimSpace(raw), true)
		if host == "" {
			return nil, ErrProvider
		}
		x.allowed[host] = true
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second, MaxResponseHeaderBytes: 32768}
	x.client = &http.Client{Timeout: 8 * time.Second, Transport: &oidcTransport{base: transport, allowed: x.allowed}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return x, nil
}
func (*OpenID) String() string     { return "OpenID{redacted}" }
func (x *OpenID) GoString() string { return x.String() }
func (x *OpenID) Close()           { x.client.CloseIdleConnections() }

// oidc.NewProvider 及远端公钥集共用此请求边界，限制目标、响应体大小和跳转。
type oidcTransport struct {
	base    *http.Transport
	allowed map[string]bool
}

func (t *oidcTransport) CloseIdleConnections() { t.base.CloseIdleConnections() }
func (t *oidcTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if !t.allowed[secureOrigin(r.URL.String(), false)] {
		return nil, ErrProvider
	}
	v, err := t.base.RoundTrip(r)
	if err != nil {
		return nil, ErrProvider
	}
	defer v.Body.Close()
	if v.StatusCode != http.StatusOK {
		return nil, ErrProvider
	}
	buf, err := io.ReadAll(io.LimitReader(v.Body, (1<<20)+1))
	if err != nil || len(buf) > 1<<20 {
		return nil, ErrProvider
	}
	v.Body = io.NopCloser(bytes.NewReader(buf))
	return v, nil
}

func (x *OpenID) load(ctx context.Context) (*metadata, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	now := x.opts.Clock()
	if x.metadata != nil && now.Before(x.metadata.at.Add(time.Hour)) {
		return x.metadata, nil
	}
	if ctx.Err() != nil {
		return nil, ErrProvider
	}
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, x.client), x.opts.Issuer)
	if err != nil {
		return nil, ErrProvider
	}
	var claims struct {
		JWKS string   `json:"jwks_uri"`
		PKCE []string `json:"code_challenge_methods_supported"`
		Auth []string `json:"token_endpoint_auth_methods_supported"`
	}
	endpoint := provider.Endpoint()
	if provider.Claims(&claims) != nil || !x.allowed[secureOrigin(endpoint.AuthURL, false)] || !x.allowed[secureOrigin(endpoint.TokenURL, false)] || !x.allowed[secureOrigin(claims.JWKS, false)] || len(claims.PKCE) > 0 && !slices.Contains(claims.PKCE, "S256") {
		return nil, ErrProvider
	}
	switch {
	case len(claims.Auth) == 0 || slices.Contains(claims.Auth, "client_secret_basic"):
		endpoint.AuthStyle = oauth2.AuthStyleInHeader
	case slices.Contains(claims.Auth, "client_secret_post"):
		endpoint.AuthStyle = oauth2.AuthStyleInParams
	default:
		return nil, ErrProvider
	}
	x.metadata = &metadata{endpoint: endpoint, at: now, verifier: provider.Verifier(&oidc.Config{
		ClientID: x.opts.ClientID, Now: x.opts.Clock, SupportedSigningAlgs: []string{oidc.RS256, oidc.PS256, oidc.ES256},
	})}
	return x.metadata, nil
}

func (x *OpenID) config(m *metadata, callback string) *oauth2.Config {
	return &oauth2.Config{ClientID: x.opts.ClientID, ClientSecret: x.opts.Secret, Endpoint: m.endpoint, RedirectURL: callback, Scopes: []string{oidc.ScopeOpenID}}
}
func (x *OpenID) AuthorizationURL(ctx context.Context, callback, state, verifier string) (string, error) {
	if len(state) < 16 || len(verifier) < 43 {
		return "", ErrProvider
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	m, err := x.load(ctx)
	if err != nil {
		return "", ErrProvider
	}
	return x.config(m, callback).AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(Challenge("oidc-nonce:"+verifier))), nil
}

// Exchange 只返回由验证通过的发行者与 sub 组成的身份，不使用邮件地址或姓名绑定本地用户。
func (x *OpenID) Exchange(ctx context.Context, code, callback, verifier string) (string, error) {
	if code == "" || len(code) > 2048 || len(verifier) < 43 {
		return "", ErrProvider
	}
	ctx, cancel := context.WithTimeout(oidc.ClientContext(ctx, x.client), 12*time.Second)
	defer cancel()
	m, err := x.load(ctx)
	if err != nil {
		return "", ErrProvider
	}
	token, err := x.config(m, callback).Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return "", ErrProvider
	}
	raw, ok := token.Extra("id_token").(string)
	if !ok || len(raw) > 65536 {
		return "", ErrProvider
	}
	id, err := m.verifier.Verify(ctx, raw)
	if err != nil {
		return "", ErrProvider
	}
	now := x.opts.Clock()
	var claims struct {
		Party string `json:"azp"`
	}
	if id.Claims(&claims) != nil || id.Issuer != x.opts.Issuer || id.Nonce != Challenge("oidc-nonce:"+verifier) ||
		id.Subject == "" || len(id.Subject) > 255 || strings.TrimSpace(id.Subject) != id.Subject || strings.ContainsRune(id.Subject, 0) ||
		id.IssuedAt.Unix() <= 0 || id.IssuedAt.After(now.Add(time.Minute)) || !id.Expiry.After(now) || !id.Expiry.After(id.IssuedAt) ||
		(claims.Party != "" || len(id.Audience) > 1) && claims.Party != x.opts.ClientID ||
		id.AccessTokenHash != "" && id.VerifyAccessToken(token.AccessToken) != nil {
		return "", ErrProvider
	}
	return x.opts.Issuer + "\x00" + id.Subject, nil
}
