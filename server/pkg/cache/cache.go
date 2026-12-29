// Package cache 提供进程内或 Redis 短期缓存、固定窗口限流与运行指标。
// 显式配置 Redis 后不会在故障时退回独立的本地计数器。
package cache

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	MaxValueBytes = 1 << 20
	maxKeyBytes   = 4096
)

var (
	ErrInvalid     = errors.New("缓存参数无效")
	ErrUnavailable = errors.New("缓存服务不可用")
	ErrCapacity    = errors.New("本地缓存容量不足")
	ErrClosed      = errors.New("缓存已关闭")
	namespace      = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,80}$`)
)

type Options struct {
	Addr       string `json:"-"`
	Username   string `json:"-"`
	Password   string `json:"-"`
	DB         int
	TLS        bool
	Prefix     string
	Timeout    time.Duration
	MaxEntries int // 本地容量，默认 8192 个键。
}

func (Options) String() string     { return "cache.Options{redacted}" }
func (o Options) GoString() string { return o.String() }

func (o Options) Validate() error {
	if o.Timeout < 0 || o.MaxEntries < 0 || o.DB < 0 || o.Prefix != "" && !namespace.MatchString(o.Prefix) {
		return ErrInvalid
	}
	if o.Addr == "" {
		if o.Username != "" || o.Password != "" || o.DB != 0 || o.TLS {
			return ErrInvalid
		}
		return nil
	}
	host, port, err := net.SplitHostPort(o.Addr)
	n, e := strconv.ParseUint(port, 10, 16)
	if err != nil || e != nil || n == 0 || host == "" || strings.ContainsAny(host, "@/\\?# \r\n\t") || o.Username != "" && o.Password == "" {
		return ErrInvalid
	}
	return nil
}

type Stats struct {
	Backend     string `json:"backend"`
	Healthy     bool   `json:"healthy"`
	LatencyMs   int64  `json:"latencyMs"`
	Hits        uint64 `json:"hits"`
	Misses      uint64 `json:"misses"`
	Writes      uint64 `json:"writes"`
	Allowed     uint64 `json:"allowed"`
	Denied      uint64 `json:"denied"`
	Errors      uint64 `json:"errors"`
	Entries     int64  `json:"entries"` // Redis 不扫描共享库，返回 -1。
	Connections uint32 `json:"connections"`
	Idle        uint32 `json:"idle"`
}

type Client struct {
	prefix                                          string
	timeout                                         time.Duration
	remote                                          *redis.Client
	local                                           *memory
	hits, misses, writes, allowed, denied, failures atomic.Uint64
	closed                                          atomic.Bool
}

func (o Options) Open(ctx context.Context) (*Client, error) { return Open(ctx, o) }

func NewLocal() *Client {
	c, _ := Open(context.Background(), Options{})
	return c
}

func Open(ctx context.Context, o Options) (*Client, error) {
	return open(ctx, o, nil)
}

func open(ctx context.Context, o Options, dialer func(context.Context, string, string) (net.Conn, error)) (*Client, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if o.Prefix == "" {
		o.Prefix = "yisurkit"
	}
	if o.Timeout == 0 {
		o.Timeout = 2 * time.Second
	}
	c := &Client{prefix: o.Prefix + ":", timeout: o.Timeout}
	if o.Addr == "" {
		c.local = newMemory(o.MaxEntries)
		return c, nil
	}
	opts := &redis.Options{Addr: o.Addr, Username: o.Username, Password: o.Password, DB: o.DB, Dialer: dialer,
		Protocol: 2, DisableIdentity: true, ContextTimeoutEnabled: true, MaxRetries: -1, DialerRetries: 1,
		PoolSize: 8, MaxActiveConns: 16, DialTimeout: o.Timeout, ReadTimeout: o.Timeout, WriteTimeout: o.Timeout, PoolTimeout: o.Timeout}
	if o.TLS {
		host, _, _ := net.SplitHostPort(o.Addr)
		opts.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}
	}
	c.remote = redis.NewClient(opts)
	if err := c.Ping(ctx); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	if c.remote != nil {
		if err := c.remote.Close(); err != nil {
			return ErrUnavailable
		}
	} else {
		c.local.close()
	}
	return nil
}

func (c *Client) failure(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	c.failures.Add(1)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == ErrCapacity || err == ErrClosed {
		return err
	}
	return ErrUnavailable
}

func (c *Client) Ping(ctx context.Context) error {
	if c.closed.Load() {
		return ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.remote == nil {
		return nil
	}
	probe, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	return c.failure(ctx, c.remote.Ping(probe).Err())
}

func (c *Client) Stats(ctx context.Context) Stats {
	start := time.Now()
	ok := c.Ping(ctx) == nil
	s := Stats{Backend: "local", Healthy: ok, LatencyMs: time.Since(start).Milliseconds(),
		Hits: c.hits.Load(), Misses: c.misses.Load(), Writes: c.writes.Load(), Allowed: c.allowed.Load(),
		Denied: c.denied.Load(), Errors: c.failures.Load()}
	if c.remote != nil {
		pool := c.remote.PoolStats()
		s.Backend, s.Entries, s.Connections, s.Idle = "redis", -1, pool.TotalConns, pool.IdleConns
	} else {
		s.Entries = c.local.count()
	}
	return s
}

func (c *Client) name(ctx context.Context, scope, key string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if c.closed.Load() {
		return "", ErrClosed
	}
	if key == "" || len(key) > maxKeyBytes {
		return "", ErrInvalid
	}
	sum := sha256.Sum256([]byte(key))
	return c.prefix + scope + ":" + hex.EncodeToString(sum[:]), nil
}

func (c *Client) Get(ctx context.Context, key string) ([]byte, bool, error) {
	k, err := c.name(ctx, "cache", key)
	if err != nil {
		return nil, false, err
	}
	var value []byte
	var found bool
	if c.remote != nil {
		value, err = c.remote.Get(ctx, k).Bytes()
		found = err == nil
		if err == redis.Nil {
			err = nil
		}
		if len(value) > MaxValueBytes {
			err = ErrInvalid
		}
	} else {
		value, found, err = c.local.get(k)
	}
	if err != nil {
		return nil, false, c.failure(ctx, err)
	}
	if found {
		c.hits.Add(1)
	} else {
		c.misses.Add(1)
	}
	return value, found, nil
}

func (c *Client) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if ttl < time.Millisecond || len(value) > MaxValueBytes {
		return ErrInvalid
	}
	k, err := c.name(ctx, "cache", key)
	if err != nil {
		return err
	}
	ttl = ttl.Truncate(time.Millisecond)
	if c.remote != nil {
		err = c.remote.Set(ctx, k, value, ttl).Err()
	} else {
		err = c.local.set(k, value, ttl)
	}
	if err != nil {
		return c.failure(ctx, err)
	}
	c.writes.Add(1)
	return nil
}

func (c *Client) Delete(ctx context.Context, key string) error {
	k, err := c.name(ctx, "cache", key)
	if err != nil {
		return err
	}
	if c.remote != nil {
		err = c.remote.Del(ctx, k).Err()
	} else {
		err = c.local.delete(k)
	}
	if err != nil {
		return c.failure(ctx, err)
	}
	c.writes.Add(1)
	return nil
}

// 一次脚本内完成首个计数和过期设置。拒绝时不延长窗口，网络结果不明确时不自动重试。
const fixedWindow = `
local used = redis.call('GET', KEYS[1])
if not used then
  redis.call('SET', KEYS[1], 1, 'PX', ARGV[2])
  return 1
end
if tonumber(used) >= tonumber(ARGV[1]) then return 0 end
redis.call('INCR', KEYS[1])
return 1`

// Allow 在首次允许时开始计时。返回 false,nil 表示超限，返回 false,error 时调用方应拒绝请求。
func (c *Client) Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, error) {
	if limit < 1 || int64(limit) > 1<<53-1 || window < time.Millisecond {
		return false, ErrInvalid
	}
	k, err := c.name(ctx, "rate", key)
	if err != nil {
		return false, err
	}
	window = window.Truncate(time.Millisecond)
	var ok bool
	if c.remote != nil {
		var result int64
		result, err = c.remote.Eval(ctx, fixedWindow, []string{k}, limit, window.Milliseconds()).Int64()
		if result != 0 && result != 1 {
			err = ErrUnavailable
		}
		ok = result == 1
	} else {
		ok, err = c.local.allow(k, limit, window)
	}
	if err != nil {
		return false, c.failure(ctx, err)
	}
	if ok {
		c.allowed.Add(1)
	} else {
		c.denied.Add(1)
	}
	return ok, nil
}
