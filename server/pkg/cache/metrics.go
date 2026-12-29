package cache

import (
	"context"
	"strconv"
	"strings"
)

// MemoryUsage 只读取当前 Redis 的分配字节数。无 INFO 权限或使用本地缓存时不返回虚构值。
func (c *Client) MemoryUsage(ctx context.Context) (int64, bool) {
	if c == nil || c.closed.Load() {
		return 0, false
	}
	backend, ok := c.backend.(redisBackend)
	if !ok {
		return 0, false
	}
	call, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	report, err := backend.client.Info(call, "memory").Result()
	if err != nil {
		return 0, false
	}
	return usedMemory(report)
}

func usedMemory(report string) (int64, bool) {
	for _, line := range strings.Split(report, "\n") {
		if text, ok := strings.CutPrefix(line, "used_memory:"); ok {
			value, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
			if err == nil && value >= 0 {
				return value, true
			}
			break
		}
	}
	return 0, false
}
