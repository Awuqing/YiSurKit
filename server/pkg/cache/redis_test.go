package cache

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// 使用内存管道接收 go-redis 编码后的 RESP 请求，不使用本机 Redis 或外部服务。
func redisCommand(r *bufio.Reader) ([]string, error) {
	readCount := func(marker byte) (int, error) {
		line, err := r.ReadString('\n')
		if err != nil {
			return 0, err
		}
		if len(line) < 4 || line[0] != marker {
			return 0, ErrInvalid
		}
		return strconv.Atoi(strings.TrimSpace(line[1:]))
	}
	count, err := readCount('*')
	if err != nil {
		return nil, err
	}
	if count < 1 || count > 16 {
		return nil, ErrInvalid
	}
	result := make([]string, count)
	for n := range result {
		size, e := readCount('$')
		if e != nil || size < 0 || size > 8192 {
			return nil, ErrInvalid
		}
		data := make([]byte, size+2)
		if _, e = io.ReadFull(r, data); e != nil {
			return nil, e
		}
		result[n] = string(data[:size])
	}
	return result, nil
}

func TestRedisCommandLifecycle(t *testing.T) {
	ctx := context.Background()
	var offline atomic.Bool
	var wg sync.WaitGroup
	dial := func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer server.Close()
			reader := bufio.NewReader(server)
			var saved string
			var calls int
			for {
				cmd, err := redisCommand(reader)
				if err != nil {
					return
				}
				reply := "+OK\r\n"
				switch strings.ToLower(cmd[0]) {
				case "hello":
					reply = "-ERR unsupported HELLO\r\n"
				case "auth":
					if len(cmd) != 3 || cmd[1] != "worker" || cmd[2] != "fixture" {
						t.Error("没有按配置验证 Redis 账号")
					}
				case "select":
					if cmd[1] != "2" {
						t.Error("未按配置选择逻辑库")
					}
				case "ping":
					reply = "+PONG\r\n"
				case "set":
					if !strings.HasPrefix(cmd[1], "kit:cache:") || strings.Contains(cmd[1], "private-key") ||
						!strings.EqualFold(cmd[3], "px") || cmd[4] != "1500" {
						t.Error("缓存前缀、键脱敏或过期时间错误")
					}
					saved = cmd[2]
				case "get":
					if saved == "" {
						reply = "$-1\r\n"
					} else {
						reply = fmt.Sprintf("$%d\r\n%s\r\n", len(saved), saved)
					}
				case "del":
					saved = ""
					reply = ":1\r\n"
				case "eval":
					if len(cmd) != 6 || cmd[1] != fixedWindow || cmd[2] != "1" || !strings.HasPrefix(cmd[3], "kit:rate:") || cmd[4] != "1" || cmd[5] != "2400" {
						t.Error("Redis 限流必须以单次 EVAL 提交计数与有效期")
					}
					calls++
					if calls == 1 {
						reply = ":1\r\n"
					} else {
						reply = ":0\r\n"
					}
				default:
					t.Error("意外 Redis 命令", cmd[0])
				}
				if offline.Load() {
					reply = "-ERR fixture-failure\r\n"
				}
				if _, err = io.WriteString(server, reply); err != nil {
					return
				}
			}
		}()
		return client, nil
	}
	cfg := Options{Addr: "127.0.0.1:6379", DB: 2, Username: "worker", Password: "fixture", Prefix: "kit"}
	defer wg.Wait()
	c, err := open(ctx, cfg, dial)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err = c.Set(ctx, "private-key", []byte("a\r\nb"), 1500*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if v, ok, e := c.Get(ctx, "private-key"); !ok || e != nil || string(v) != "a\r\nb" {
		t.Fatal("Redis 二进制值错误")
	}
	if err = c.Delete(ctx, "private-key"); err != nil {
		t.Fatal(err)
	}
	if _, ok, e := c.Get(ctx, "private-key"); ok || e != nil {
		t.Fatal("删除后仍然命中")
	}
	for _, want := range []bool{true, false} {
		if ok, e := c.Allow(ctx, "private-key", 1, 2400*time.Millisecond); ok != want || e != nil {
			t.Fatal("限流回执错误")
		}
	}
	if s := c.Stats(ctx); s.Backend != "redis" || !s.Healthy || s.Connections == 0 || s.Entries != -1 || s.Allowed != 1 || s.Denied != 1 || s.Misses != 1 {
		t.Fatalf("Redis 指标不完整 %+v", s)
	}
	offline.Store(true)
	if ok, e := c.Allow(ctx, "private-key", 1, 2400*time.Millisecond); ok || e != ErrUnavailable {
		t.Fatal("Redis 故障时限流不应放行")
	}
	if _, ok, e := c.Get(ctx, "private-key"); ok || e != ErrUnavailable {
		t.Fatal("Redis 故障不能作为正常未命中")
	}
	if s := c.Stats(ctx); s.Healthy || s.Errors < 3 {
		t.Fatal("Redis 故障未反映在健康指标")
	}
	if bad, e := open(ctx, cfg, dial); bad != nil || e != ErrUnavailable {
		t.Fatal("Redis 启动探活失败时不应退回本地")
	}
}
