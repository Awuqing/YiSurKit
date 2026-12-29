package cache

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"testing"
	"time"
)

func TestLeaseLocal(t *testing.T) {
	c := NewLocal()
	defer c.Close()
	now := time.Now()
	c.backend.(*memory).clock = func() time.Time { return now }
	testLease(t, c, c, func() { now = now.Add(100 * time.Millisecond) })
	if n, ok := c.LocalUsage(); !ok || n != 0 {
		t.Fatalf("租约释放后占用 %d", n)
	}
}

func TestLeaseRedis(t *testing.T) {
	addr := os.Getenv("YISURKIT_LEASE_TEST_ADDR")
	if addr == "" {
		t.Skip("需独立 Redis 测试实例")
	}
	var id [12]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	cfg := Options{Addr: addr, Prefix: "kit_lease_test_" + hex.EncodeToString(id[:])}
	open := func() *Client {
		c, err := Open(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	testLease(t, open(), open(), func() { time.Sleep(100 * time.Millisecond) })
}

func testLease(t *testing.T, a, b *Client, advance func()) {
	t.Helper()
	ctx := context.Background()
	const key = "generation"
	if _, _, err := a.Acquire(ctx, key, 0); err != ErrInvalid {
		t.Fatal("空期限应失败")
	}
	if err := a.Set(ctx, key, []byte("data"), time.Minute); err != nil {
		t.Fatal(err)
	}
	defer a.Delete(ctx, key)
	first, ok, err := a.Acquire(ctx, key, time.Second*2)
	if !ok || err != nil {
		t.Fatal("获取失败", err)
	}
	if _, ok, err := b.Acquire(ctx, key, time.Second); ok || err != nil {
		t.Fatal("重复获取")
	}
	if err := first.Renew(ctx, 30*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	advance()
	second, ok, err := b.Acquire(ctx, key, time.Second*3)
	if !ok || err != nil {
		t.Fatal("过期后未重新获取", err)
	}
	if !errors.Is(first.Renew(ctx, time.Hour), ErrLeaseLost) || !errors.Is(first.Release(ctx), ErrLeaseLost) {
		t.Fatal("旧租约误操作")
	}
	if err := second.Renew(ctx, time.Second*5); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := a.Acquire(ctx, key, time.Second); ok || err != nil {
		t.Fatal("续期后失去互斥")
	}
	if err := second.Release(ctx); err != nil {
		t.Fatal(err)
	}
	if err := second.Release(ctx); err != ErrLeaseLost {
		t.Fatal("重复释放")
	}
	if v, ok, err := b.Get(ctx, key); err != nil || !ok || string(v) != "data" {
		t.Fatal("普通缓存受影响")
	}
	if err := a.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := b.Get(ctx, key); err != nil || ok {
		t.Fatal("缓存未清理")
	}
}
