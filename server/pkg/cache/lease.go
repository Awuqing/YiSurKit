package cache

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"
)

// ErrLeaseLost 表示持有期已结束。续期或释放失败后调用方应停止依赖该租约。
var ErrLeaseLost = errors.New("租约已失效")

// Lease 只允许当前持有者续期和释放。进程内缓存只协调同一 Client 的调用方。
// 执行不可重复的业务写入仍需数据库唯一约束或条件更新。
type Lease struct {
	c           *Client
	name, token string
}

func (l *Lease) String() string   { return "cache.Lease{redacted}" }
func (l *Lease) GoString() string { return l.String() }

func validDuration(ttl time.Duration) bool {
	return ttl >= time.Millisecond && ttl <= 24*time.Hour
}

// Acquire 尝试一次，争用时返回 nil, false, nil。超时后不会自动重新获取。
func (c *Client) Acquire(ctx context.Context, key string, ttl time.Duration) (*Lease, bool, error) {
	if !validDuration(ttl) {
		return nil, false, ErrInvalid
	}
	name, err := c.name(ctx, "lease", key)
	if err != nil {
		return nil, false, err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, false, ErrUnavailable
	}
	l := &Lease{c: c, name: name, token: hex.EncodeToString(id[:])}
	ttl = ttl.Truncate(time.Millisecond)
	call, cancel := c.call(ctx)
	defer cancel()
	ok, err := c.backend.Acquire(call, name, l.token, ttl)
	if err != nil {
		return nil, false, c.failure(ctx, err)
	}
	if !ok {
		return nil, false, nil
	}
	c.writes.Add(1)
	return l, true, nil
}

const changeLease = `if redis.call('get',KEYS[1]) ~= ARGV[1] then return 0 end
if ARGV[2] == '0' then return redis.call('del',KEYS[1]) end
return redis.call('pexpire',KEYS[1],ARGV[2])`

func (l *Lease) Renew(ctx context.Context, ttl time.Duration) error {
	if !validDuration(ttl) {
		return ErrInvalid
	}
	return l.change(ctx, ttl.Truncate(time.Millisecond))
}
func (l *Lease) Release(ctx context.Context) error { return l.change(ctx, 0) }

func (l *Lease) change(ctx context.Context, ttl time.Duration) error {
	if l == nil || l.c == nil {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c := l.c
	if c.closed.Load() {
		return ErrClosed
	}
	call, cancel := c.call(ctx)
	defer cancel()
	ok, err := c.backend.ChangeLease(call, l.name, l.token, ttl)
	if err != nil {
		return c.failure(ctx, err)
	}
	if !ok {
		return ErrLeaseLost
	}
	c.writes.Add(1)
	return nil
}

func (m *memory) changeLease(name, token string, ttl time.Duration, acquire bool) (bool, error) {
	m.Lock()
	defer m.Unlock()
	if m.entries == nil {
		return false, ErrClosed
	}
	now := m.clock()
	v, found := m.lookup(name, now)
	if acquire {
		if found {
			return false, nil
		}
		if len(m.entries) >= m.limit || m.size+len(token) > maxLocalBytes {
			return false, ErrCapacity
		}
		v.value = []byte(token)
		m.size += len(v.value)
	} else if !found || string(v.value) != token {
		return false, nil
	}
	if ttl == 0 {
		m.remove(name)
		return true, nil
	}
	v.expires = now.Add(ttl)
	m.entries[name] = v
	m.trackExpiry(v.expires)
	return true, nil
}

// LocalUsage 只统计当前客户端缓存值的字节数，不包含键和运行时管理开销。
func (c *Client) LocalUsage() (int64, bool) {
	if c == nil || c.closed.Load() {
		return 0, false
	}
	m, ok := c.backend.(*memory)
	if !ok {
		return 0, false
	}
	m.Lock()
	defer m.Unlock()
	if m.entries == nil {
		return 0, false
	}
	m.sweep(m.clock())
	return int64(m.size), true
}
