package cluster

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Discovery 返回可信服务的根地址快照，实现须响应 ctx 取消。
type Discovery interface {
	Resolve(ctx context.Context) ([]string, error)
}

type DiscoveryFunc func(context.Context) ([]string, error)

func (f DiscoveryFunc) Resolve(ctx context.Context) ([]string, error) {
	if f == nil {
		return nil, ErrDiscovery
	}
	return f(ctx)
}

type static []string

// Static 在构造时复制地址，不依赖注册中心或后台刷新任务。
func Static(addresses ...string) Discovery {
	return static(append([]string(nil), addresses...))
}

func (s static) Resolve(ctx context.Context) ([]string, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return append([]string(nil), s...), nil
}

// DNS 适合 Kubernetes Service 和无头服务。TLS 证书按服务名验证，连接池按解析的 IP 分开。
type DNS struct {
	Name     string
	Port     int
	Scheme   string
	Resolver *net.Resolver
}

var label = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func validName(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if len(host) > 253 || host == "" {
		return false
	}
	for _, part := range strings.Split(host, ".") {
		if !label.MatchString(part) {
			return false
		}
	}
	return true
}

func (d DNS) valid() bool {
	return validName(d.Name) && d.Port > 0 && d.Port <= 65535 &&
		(d.Scheme == "" || d.Scheme == "http" || d.Scheme == "https")
}

func (d DNS) Resolve(ctx context.Context) ([]string, error) {
	if !d.valid() {
		return nil, ErrOptions
	}
	if d.Scheme == "" {
		d.Scheme = "https"
	}
	r := d.Resolver
	if r == nil {
		r = net.DefaultResolver
	}
	ips, err := r.LookupNetIP(ctx, "ip", d.Name)
	if err != nil || len(ips) == 0 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrDiscovery
	}
	out := make([]string, 0, len(ips))
	for _, ip := range ips {
		out = append(out, d.Scheme+"://"+net.JoinHostPort(ip.Unmap().String(), strconv.Itoa(d.Port)))
	}
	sort.Strings(out)
	return out, nil
}

type endpoint struct{ scheme, host string }

func parseEndpoints(values []string, httpsOnly bool) ([]endpoint, error) {
	if len(values) == 0 || len(values) > 4096 {
		return nil, ErrDiscovery
	}
	out := make([]endpoint, 0, len(values))
	seen := make(map[endpoint]bool)
	for _, raw := range values {
		u, err := url.Parse(raw)
		if err != nil || u.User != nil || u.Host == "" || strings.HasSuffix(u.Host, ":") ||
			(u.Path != "" && u.Path != "/") || u.RawPath != "" || strings.ContainsAny(raw, "?#\\") ||
			(u.Scheme != "https" && (u.Scheme != "http" || httpsOnly)) ||
			len(out) > 0 && out[0].scheme != u.Scheme {
			return nil, ErrDiscovery
		}
		name := strings.ToLower(u.Hostname())
		if ip, err := netip.ParseAddr(name); err == nil {
			if ip.Zone() != "" {
				return nil, ErrDiscovery
			}
			name = ip.Unmap().String()
		} else if strings.HasPrefix(u.Host, "[") || !validName(name) {
			return nil, ErrDiscovery
		}
		port := u.Port()
		if port == "" {
			if u.Scheme == "https" {
				port = "443"
			} else {
				port = "80"
			}
		}
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, ErrDiscovery
		}
		key := endpoint{u.Scheme, net.JoinHostPort(name, strconv.Itoa(int(n)))}
		if !seen[key] {
			out = append(out, key)
			seen[key] = true
		}
	}
	return out, nil
}

func (e endpoint) address() string { return e.scheme + "://" + e.host }

// install 保留仍在服务的实例状态。已移除实例不会被用于新请求。
func (c *Client) install(snapshot []endpoint) {
	old := make(map[endpoint]*instance, len(c.instances))
	for _, node := range c.instances {
		old[node.endpoint] = node
	}
	nodes := make([]*instance, 0, len(snapshot))
	for _, e := range snapshot {
		node := old[e]
		if node == nil {
			node = &instance{endpoint: e}
		}
		nodes = append(nodes, node)
	}
	c.instances = nodes
	c.httpsOnly = snapshot[0].scheme == "https"
}

// refresh 合并并发解析。失效快照无法刷新时明确失败，不继续按过期地址发请求。
func (c *Client) refresh(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return ErrClosed
		}
		if c.fixed || time.Now().Before(c.nextRefresh) {
			err := c.discoveryErr
			c.mu.Unlock()
			return err
		}
		if pending := c.resolving; pending != nil {
			c.mu.Unlock()
			select {
			case <-pending:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		done := make(chan struct{})
		c.resolving = done
		httpsOnly := c.httpsOnly
		c.mu.Unlock()

		raw, err := c.options.Discovery.Resolve(ctx)
		var snapshot []endpoint
		if err == nil {
			snapshot, err = parseEndpoints(raw, httpsOnly)
		}
		c.mu.Lock()
		switch {
		case c.closed:
			err = ErrClosed
		case ctx.Err() != nil:
			err = ctx.Err()
		case err != nil:
			err = ErrDiscovery
			c.stats.DiscoveryErrors++
			c.discoveryErr = err
			c.nextRefresh = time.Now().Add(min(c.options.RefreshInterval, time.Second))
		default:
			c.install(snapshot)
			c.discoveryErr = nil
			c.nextRefresh = time.Now().Add(c.options.RefreshInterval)
		}
		c.resolving = nil
		close(done)
		c.mu.Unlock()
		return err
	}
}

func (c *Client) initDiscovery() error {
	switch d := c.options.Discovery.(type) {
	case nil:
		return ErrOptions
	case static:
		snapshot, err := parseEndpoints(d, c.httpsOnly)
		if err != nil {
			return ErrOptions
		}
		c.install(snapshot)
		c.fixed = true
	case *DNS:
		if d == nil {
			return ErrOptions
		}
		c.options.Discovery = *d
		return c.initDiscovery()
	case DNS:
		if !d.valid() || d.Scheme == "http" && c.httpsOnly {
			return ErrOptions
		}
		host := strings.TrimSuffix(d.Name, ".")
		c.authority = net.JoinHostPort(host, strconv.Itoa(d.Port))
		if c.tlsConfig.ServerName == "" {
			c.tlsConfig.ServerName = host
		}
	}
	return nil
}

func (c *Client) target(req *http.Request, e endpoint) {
	req.URL.Scheme = e.scheme
	req.URL.Host = e.host
	req.Host = c.authority
}
