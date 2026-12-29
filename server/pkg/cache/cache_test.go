package cache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLocalExpiryIsolationAndStats(t *testing.T) {
	ctx := context.Background()
	c := NewLocal()
	defer c.Close()
	now := time.Unix(10000, 0)
	c.backend.(*memory).clock = func() time.Time { return now }
	input := []byte("original")
	if err := c.Set(ctx, "shared", input, time.Second); err != nil {
		t.Fatal(err)
	}
	input[0] = '!'
	data, found, err := c.Get(ctx, "shared")
	if err != nil || !found || string(data) != "original" {
		t.Fatal("写入时未隔离字节切片")
	}
	data[0] = '!'
	data, found, err = c.Get(ctx, "shared")
	if err != nil || !found || string(data) != "original" {
		t.Fatal("读取时未隔离字节切片")
	}
	if ok, e := c.Allow(ctx, "shared", 1, 2*time.Second); !ok || e != nil {
		t.Fatal("限流与缓存键相互影响")
	}
	now = now.Add(time.Second)
	if _, found, err = c.Get(ctx, "shared"); err != nil || found {
		t.Fatal("缓存未按时过期")
	}
	if err = c.Delete(ctx, "shared"); err != nil {
		t.Fatal(err)
	}
	if ok, e := c.Allow(ctx, "shared", 1, 2*time.Second); ok || e != nil {
		t.Fatal("删除缓存不应清空限流")
	}
	now = now.Add(time.Second)
	if ok, e := c.Allow(ctx, "shared", 1, 2*time.Second); !ok || e != nil {
		t.Fatal("被拒绝的请求不应延长窗口")
	}
	s := c.Stats(ctx)
	if s.Backend != "local" || !s.Healthy || s.Hits != 2 || s.Misses != 1 || s.Writes != 2 || s.Allowed != 2 || s.Denied != 1 || s.Entries != 1 {
		t.Fatalf("指标错误 %+v", s)
	}
}

func TestLimitConcurrentPressure(t *testing.T) {
	ctx := context.Background()
	c, err := (Options{MaxEntries: 1}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, e := c.Allow(ctx, "shared", 7, time.Minute)
			if e != nil {
				t.Error(e)
			}
			if ok {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != 7 {
		t.Fatal("并发超限", accepted.Load())
	}
	if ok, e := c.Allow(ctx, "other", 1, time.Second); ok || !errors.Is(e, ErrCapacity) {
		t.Fatal("本地容量不足应拒绝")
	}
	if ok, e := c.Allow(ctx, "shared", 7, time.Minute); ok || e != nil {
		t.Fatal("容量压力驱逐了有效计数")
	}
	if err = c.Set(ctx, "shared", nil, time.Second); err != ErrCapacity {
		t.Fatal("不能挤掉有效限流键")
	}
	if err = c.Close(); err != nil {
		t.Fatal(err)
	}
	if ok, e := c.Allow(ctx, "after", 1, time.Hour); ok || e != ErrClosed || c.Stats(ctx).Healthy {
		t.Fatal("关闭后仍可用")
	}
}

func TestShortLivedKeysReleaseCapacity(t *testing.T) {
	ctx := context.Background()
	c, err := Open(ctx, Options{MaxEntries: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	now := time.Unix(1000, 0)
	c.backend.(*memory).clock = func() time.Time { return now }
	if err := c.Set(ctx, "one", nil, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Millisecond)
	if ok, err := c.Allow(ctx, "two", 1, time.Millisecond); !ok || err != nil {
		t.Fatal("已过期缓存仍占用容量", err)
	}
	now = now.Add(time.Millisecond)
	if err := c.Set(ctx, "three", nil, time.Second); err != nil {
		t.Fatal("已过期限流键仍占用容量", err)
	}
}

func TestInvalidCacheInputs(t *testing.T) {
	ctx := context.Background()
	for _, bad := range []Options{{Addr: "redis://server:123"}, {Addr: "host:0"}, {Addr: "host:bad"}, {Prefix: "bad prefix"}, {DB: -1}, {Password: "redacted"}, {TLS: true}} {
		if _, err := Open(ctx, bad); err != ErrInvalid {
			t.Fatal("配置未拦截")
		}
	}
	c := NewLocal()
	defer c.Close()
	if _, e := c.Allow(ctx, "x", 0, time.Minute); e != ErrInvalid {
		t.Fatal("限流阈值无效")
	}
	if e := c.Set(ctx, "x", nil, 100*time.Microsecond); e != ErrInvalid {
		t.Fatal("不能把过短有效期变成永久缓存")
	}
	if e := c.Set(ctx, "x", make([]byte, MaxValueBytes+1), time.Hour); e != ErrInvalid {
		t.Fatal("超大缓存未拒绝")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if ok, e := c.Allow(cancelled, "x", 1, time.Hour); ok || e != context.Canceled {
		t.Fatal("已取消仍放行")
	}
	if s := c.Stats(ctx); s.Entries != 0 {
		t.Fatal("非法请求写入缓存")
	}
}
