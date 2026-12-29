package serviceauth

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
)

// Dial 用于内部业务链路。必须显式提供服务端信任根和一份专用客户端证书。
func Dial(o cluster.Options) (*cluster.Client, error) {
	cfg := o.TLSConfig
	if cfg == nil || cfg.InsecureSkipVerify || cfg.RootCAs == nil || cfg.GetClientCertificate != nil ||
		len(cfg.Certificates) != 1 || len(cfg.Certificates[0].Certificate) == 0 || cfg.Certificates[0].PrivateKey == nil {
		return nil, ErrOptions
	}
	leaf, err := x509.ParseCertificate(cfg.Certificates[0].Certificate[0])
	if err != nil || clientName(leaf) == "" {
		return nil, ErrOptions
	}
	o.TLSConfig = cfg.Clone()
	o.TLSConfig.RootCAs = cfg.RootCAs.Clone()
	o.TLSConfig.MinVersion = max(cfg.MinVersion, tls.VersionTLS13)
	if o.Timeout == 0 {
		o.Timeout = defaultTimeout
	}
	return cluster.New(o)
}

type Client struct{ rpc *cluster.Client }

func NewClient(o cluster.Options) (*Client, error) {
	rpc, err := Dial(o)
	if err != nil {
		return nil, err
	}
	return &Client{rpc: rpc}, nil
}
func (c *Client) Close() error { return c.rpc.Close() }

// Check 检查一条业务记录的实际归属用户。只有返回 nil 才能继续操作。
func (c *Client) Check(ctx context.Context, s Subject, permission, owner string) error {
	allowed, err := c.Filter(ctx, s, permission, []string{owner})
	if err != nil {
		return err
	}
	if len(allowed) != 1 {
		return ErrDenied
	}
	return nil
}

// Filter 为当前批次返回通过授权的归属用户集合，按 ID 排序且不重复。
// 结果只用于本次操作。失败时不得沿用先前的允许结果。
func (c *Client) Filter(ctx context.Context, s Subject, permission string, owners []string) ([]string, error) {
	q := query{Subject: s, Permission: permission, Owners: owners}
	if !q.valid() {
		return nil, ErrInvalid
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	payload, err := json.Marshal(q)
	if err != nil {
		return nil, ErrInvalid
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(payload))
	if err != nil {
		return nil, ErrInvalid
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.rpc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusForbidden {
		return nil, ErrDenied
	}
	var v answer
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "application/json" ||
		!decode(res.Body, &v) || v.Allowed == nil || len(v.Allowed) > len(owners) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrUnavailable
	}
	for i, id := range v.Allowed {
		if !slices.Contains(owners, id) || i > 0 && id <= v.Allowed[i-1] {
			return nil, ErrUnavailable
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return v.Allowed, nil
}
