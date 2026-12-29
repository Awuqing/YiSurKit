package cache

import (
	"bytes"
	"context"
	"sync"
	"time"
)

// 本地数据有独立内存上限。满载时拒绝创建新键，不驱逐有效限流记录。
const maxLocalBytes = 16 << 20

type entry struct {
	value   []byte
	expires time.Time
	uses    int
}

type memory struct {
	sync.Mutex
	clock       func() time.Time
	nextSweep   time.Time
	entries     map[string]entry
	limit, size int
}

func newMemory(limit int) *memory {
	if limit == 0 {
		limit = 8192
	}
	return &memory{clock: time.Now, entries: make(map[string]entry), limit: limit}
}
func (m *memory) remove(k string) {
	m.size -= len(m.entries[k].value)
	delete(m.entries, k)
}
func (m *memory) sweep(now time.Time) {
	m.nextSweep = time.Time{}
	for k, v := range m.entries {
		if !now.Before(v.expires) {
			m.remove(k)
		} else {
			m.trackExpiry(v.expires)
		}
	}
}

func (m *memory) trackExpiry(at time.Time) {
	if m.nextSweep.IsZero() || at.Before(m.nextSweep) {
		m.nextSweep = at
	}
}
func (m *memory) lookup(k string, now time.Time) (entry, bool) {
	if !m.nextSweep.IsZero() && !now.Before(m.nextSweep) {
		m.sweep(now)
	}
	v, ok := m.entries[k]
	return v, ok
}
func (m *memory) Get(_ context.Context, k string) ([]byte, bool, error) {
	m.Lock()
	defer m.Unlock()
	if m.entries == nil {
		return nil, false, ErrClosed
	}
	v, ok := m.lookup(k, m.clock())
	return bytes.Clone(v.value), ok, nil
}
func (m *memory) Set(_ context.Context, k string, value []byte, ttl time.Duration) error {
	m.Lock()
	defer m.Unlock()
	if m.entries == nil {
		return ErrClosed
	}
	now := m.clock()
	old, found := m.lookup(k, now)
	size := m.size - len(old.value) + len(value)
	if !found && len(m.entries) >= m.limit || size > maxLocalBytes {
		return ErrCapacity
	}
	m.size = size
	at := now.Add(ttl)
	m.trackExpiry(at)
	m.entries[k] = entry{value: bytes.Clone(value), expires: at}
	return nil
}
func (m *memory) Delete(_ context.Context, k string) error {
	m.Lock()
	defer m.Unlock()
	if m.entries == nil {
		return ErrClosed
	}
	m.remove(k)
	return nil
}
func (m *memory) Allow(_ context.Context, k string, limit int, window time.Duration) (bool, error) {
	m.Lock()
	defer m.Unlock()
	if m.entries == nil {
		return false, ErrClosed
	}
	now := m.clock()
	v, found := m.lookup(k, now)
	if !found {
		if len(m.entries) >= m.limit {
			return false, ErrCapacity
		}
		v.expires = now.Add(window)
		m.trackExpiry(v.expires)
	}
	if v.uses >= limit {
		return false, nil
	}
	v.uses++
	m.entries[k] = v
	return true, nil
}
func (m *memory) count() int64 {
	m.Lock()
	defer m.Unlock()
	m.sweep(m.clock())
	return int64(len(m.entries))
}
func (m *memory) Ping(ctx context.Context) error { return ctx.Err() }
func (m *memory) Close() error {
	m.Lock()
	defer m.Unlock()
	m.entries = nil
	m.size = 0
	return nil
}

func (m *memory) Acquire(_ context.Context, name, token string, ttl time.Duration) (bool, error) {
	return m.changeLease(name, token, ttl, true)
}
func (m *memory) ChangeLease(_ context.Context, name, token string, ttl time.Duration) (bool, error) {
	return m.changeLease(name, token, ttl, false)
}
