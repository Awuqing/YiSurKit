package cache

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// 测试驱动刻意复用读写缓冲，检查公共边界；原子操作沿用内存实现。
type exampleBackend struct {
	*memory
	value       []byte
	key         string
	unavailable bool
	stalled     bool
	closed      int
}

var errDriver = errors.New("driver: internal details")

func (b *exampleBackend) Ping(ctx context.Context) error {
	if b.unavailable {
		return errDriver
	}
	return ctx.Err()
}
func (b *exampleBackend) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if b.stalled {
		<-ctx.Done()
		return nil, false, ctx.Err()
	}
	if b.unavailable {
		return nil, false, errDriver
	}
	return b.value, b.key == key, nil
}
func (b *exampleBackend) Set(_ context.Context, key string, v []byte, _ time.Duration) error {
	b.key, b.value = key, v
	return nil
}
func (b *exampleBackend) Delete(_ context.Context, key string) error {
	if b.key == key {
		b.key = ""
		b.value = nil
	}
	return nil
}
func (b *exampleBackend) Allow(ctx context.Context, key string, limit int, d time.Duration) (bool, error) {
	if b.unavailable {
		return true, errDriver
	}
	return b.memory.Allow(ctx, key, limit, d)
}
func (b *exampleBackend) Close() error { b.closed++; return b.memory.Close() }

func TestExternalCache(t *testing.T) {
	ctx := context.Background()
	d := &exampleBackend{memory: newMemory(10)}
	client, err := OpenBackend(ctx, "example", d, Options{Prefix: "demo", Timeout: 25 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	const key = "internal-identifier"
	input := []byte("hello")
	if err := client.Set(ctx, key, input, time.Minute); err != nil {
		t.Fatal(err)
	}
	input[0] = '!'
	if strings.Contains(d.key, key) || !strings.HasPrefix(d.key, "demo:cache:") {
		t.Fatal("未保留键的命名空间隔离")
	}
	read, ok, err := client.Get(ctx, key)
	if !ok || err != nil || string(read) != "hello" {
		t.Fatal("写缓冲被复用")
	}
	read[0] = '!'
	if string(d.value) != "hello" {
		t.Fatal("读缓冲被复用")
	}
	if got, ok, err := client.Get(ctx, "other"); got != nil || ok || err != nil {
		t.Fatal("未命中时不应返回缓存内容")
	}
	if err = client.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	d.clock = func() time.Time { return now }
	testLease(t, client, client, func() { now = now.Add(time.Second) })
	if allowed, err := client.Allow(ctx, key, 1, time.Minute); !allowed || err != nil {
		t.Fatal("首次调用被拒绝")
	}
	if allowed, err := client.Allow(ctx, key, 1, time.Minute); allowed || err != nil {
		t.Fatal("限流未生效")
	}
	d.unavailable = true
	if allowed, err := client.Allow(ctx, key, 1, time.Minute); allowed || err != ErrUnavailable {
		t.Fatal("后端失败时没有拒绝请求")
	}
	if _, _, err := client.Get(ctx, key); err != ErrUnavailable {
		t.Fatal("向上层暴露了驱动错误")
	}
	d.unavailable = false
	d.stalled = true
	if _, _, err = client.Get(ctx, key); err != ErrUnavailable {
		t.Fatal("驱动超时被当作未命中")
	}
	stats := client.Stats(ctx)
	if stats.Backend != "example" || stats.Hits < 1 || stats.Denied != 1 || stats.Errors != 3 || !stats.Healthy || stats.Entries != -1 {
		t.Fatalf("监控统计错误 %+v", stats)
	}
	if client.Close() != nil || client.Close() != nil || d.closed != 1 {
		t.Fatal("关闭驱动应幂等")
	}
	if _, _, err = client.Get(ctx, key); err != ErrClosed {
		t.Fatal("已关闭驱动仍被调用")
	}
}
func TestExternalCacheStartup(t *testing.T) {
	ctx := context.Background()
	d := &exampleBackend{memory: newMemory(10), unavailable: true}
	for _, key := range []string{"", "redis", "local", "bad name"} {
		if _, err := OpenBackend(ctx, key, d, Options{}); err != ErrInvalid {
			t.Fatal("非法驱动名")
		}
	}
	if _, err := OpenBackend(ctx, "external", d, Options{Addr: "127.0.0.1:1"}); err != ErrInvalid {
		t.Fatal("不应混合驱动配置")
	}
	if _, err := OpenBackend(ctx, "external", d, Options{}); err != ErrUnavailable || d.closed != 1 {
		t.Fatal("探活失败时没有回收资源")
	}
}
