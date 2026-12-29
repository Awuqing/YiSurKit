package cache

import (
	"context"
	"regexp"
	"time"

	"github.com/redis/go-redis/v9"
)

// Backend 由单个 Client 持有。键已按环境和用途分组，值不得自行改变，所有方法须支持并发。
// Allow、Acquire 和 ChangeLease 必须原子执行。后端故障返回错误，不能当作成功或未命中。
type Backend interface {
	Ping(context.Context) error
	Close() error
	Get(context.Context, string) ([]byte, bool, error)
	Set(context.Context, string, []byte, time.Duration) error
	Delete(context.Context, string) error
	Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, error)
	Acquire(ctx context.Context, key, token string, ttl time.Duration) (bool, error)
	// ChangeLease 仅在 token 与未过期的当前持有者匹配时执行。ttl 为零表示释放。
	ChangeLease(ctx context.Context, key, token string, ttl time.Duration) (bool, error)
}

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// OpenBackend 在当前实例装配第三方缓存。只接受前缀和超时，连接参数归驱动管理。
// 参数校验通过后移交资源所有权。探活失败时关闭后端，不回退至进程内缓存。
func OpenBackend(ctx context.Context, name string, backend Backend, opts Options) (*Client, error) {
	if backend == nil || !namePattern.MatchString(name) || name == "redis" || name == "local" || opts.Validate() != nil || opts.Addr != "" || opts.MaxEntries != 0 {
		return nil, ErrInvalid
	}
	if opts.Prefix == "" {
		opts.Prefix = "yisurkit"
	}
	if opts.Timeout == 0 {
		opts.Timeout = 2 * time.Second
	}
	c := &Client{driver: name, backend: backend, custom: true, timeout: opts.Timeout, prefix: opts.Prefix + ":"}
	if err := c.Ping(ctx); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// 内置驱动使用各自的本地互斥或连接超时，外部驱动统一传递操作期限。
func (c *Client) call(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.custom {
		return context.WithTimeout(ctx, c.timeout)
	}
	return ctx, func() {}
}

type redisBackend struct{ client *redis.Client }

func (r redisBackend) Ping(ctx context.Context) error { return r.client.Ping(ctx).Err() }
func (r redisBackend) Close() error                   { return r.client.Close() }
func (r redisBackend) Get(ctx context.Context, k string) ([]byte, bool, error) {
	data, err := r.client.Get(ctx, k).Bytes()
	if err == redis.Nil {
		return nil, false, nil
	}
	return data, err == nil, err
}
func (r redisBackend) Set(ctx context.Context, k string, v []byte, ttl time.Duration) error {
	return r.client.Set(ctx, k, v, ttl).Err()
}
func (r redisBackend) Delete(ctx context.Context, k string) error { return r.client.Del(ctx, k).Err() }
func (r redisBackend) Allow(ctx context.Context, k string, limit int, window time.Duration) (bool, error) {
	result, err := r.client.Eval(ctx, fixedWindow, []string{k}, limit, window.Milliseconds()).Int64()
	if result != 0 && result != 1 {
		return false, ErrUnavailable
	}
	return result == 1, err
}
func (r redisBackend) Acquire(ctx context.Context, key, token string, ttl time.Duration) (bool, error) {
	return r.client.SetNX(ctx, key, token, ttl).Result()
}
func (r redisBackend) ChangeLease(ctx context.Context, key, token string, ttl time.Duration) (bool, error) {
	n, err := r.client.Eval(ctx, changeLease, []string{key}, token, ttl.Milliseconds()).Int64()
	return n == 1, err
}
