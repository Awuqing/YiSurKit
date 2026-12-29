package cache

import (
	"context"
	"testing"
)

func TestMemoryMetric(t *testing.T) {
	c := NewLocal()
	defer c.Close()
	if _, ok := c.MemoryUsage(context.Background()); ok {
		t.Fatal("本地缓存不应报告 Redis 用量")
	}
	for _, item := range []struct {
		input string
		bytes int64
		ok    bool
	}{
		{"# Memory\r\nused_memory_human:1M\r\nused_memory:1048576\r\n", 1048576, true}, {"used_memory_rss:512", 0, false}, {"used_memory:no", 0, false}, {"used_memory:-3", 0, false},
	} {
		if n, ok := usedMemory(item.input); n != item.bytes || ok != item.ok {
			t.Fatal(n, ok)
		}
	}
}
