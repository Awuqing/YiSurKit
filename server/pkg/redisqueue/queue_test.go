package redisqueue

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/queue"
	"github.com/Awuqing/YiSurKit/server/pkg/queue/queuetest"
	"github.com/redis/go-redis/v9"
)

func TestOptions(t *testing.T) {
	if _, err := New(nil, "demo", Options{}); !errors.Is(err, queue.ErrInvalid) {
		t.Fatal(err)
	}
	c := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	defer c.Close()
	for _, o := range []Options{{Lease: -1}, {MaxPending: -1}, {Retention: 400 * 24 * time.Hour}, {RetryDelay: time.Nanosecond}} {
		if _, err := New(c, "topic", o); !errors.Is(err, queue.ErrInvalid) {
			t.Fatal("未拒绝错误配置")
		}
	}
	q, err := New(c, "topic", Options{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if q.Publish(ctx, " ", nil) != queue.ErrInvalid || q.Publish(ctx, "k", make([]byte, queue.MaxPayload+1)) != queue.ErrInvalid {
		t.Fatal("消息限制无效")
	}
}

func redisClients(t *testing.T, opts Options) (*Queue, *Queue) {
	t.Helper()
	addr := os.Getenv("YISURKIT_QUEUE_TEST_ADDR")
	if addr == "" {
		t.Skip("需独立 Redis 测试实例")
	}
	topic := t.Name() + time.Now().Format("20060102150405.000000000")
	open := func() *Queue {
		db := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1, ContextTimeoutEnabled: true})
		t.Cleanup(func() { db.Close() })
		q, err := New(db, topic, opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Del(context.Background(), q.keys...) })
		return q
	}
	return open(), open()
}

func TestRedisBroker(t *testing.T) {
	a, b := redisClients(t, Options{MaxFailures: 2, RetryDelay: 2 * time.Millisecond})
	queuetest.Check(t, a, b)
}

func TestRedisExpiry(t *testing.T) {
	a, b := redisClients(t, Options{Lease: 200 * time.Millisecond, Retention: 50 * time.Millisecond, MaxFailures: 1, MaxPending: 1})
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	take := func(q *Queue) *queue.Receipt {
		t.Helper()
		r, err := q.Receive(ctx)
		must(err)
		if r == nil {
			t.Fatal("缺少消息")
		}
		return r
	}
	must(a.Publish(ctx, "key", nil))
	r := take(a)
	if err := b.Publish(ctx, "another", nil); err != ErrFull {
		t.Fatal("未限制待处理消息", err)
	}
	time.Sleep(250 * time.Millisecond)
	s := take(b)
	if err := r.Resolve(ctx, queue.Ack); err != queue.ErrLeaseLost {
		t.Fatal("过期后仍可确认", err)
	}
	must(s.Resolve(ctx, queue.Retry))
	dead, err := a.Dead(ctx, 10)
	must(err)
	if len(dead) != 1 || dead[0] != "key" {
		t.Fatal("隔离列表有误")
	}
	must(a.RetryDead(ctx, "key"))
	must(take(a).Resolve(ctx, queue.Ack))
	if err := b.Publish(ctx, "key", []byte("after")); err != queue.ErrConflict {
		t.Fatal("过早清除已确认消息的摘要")
	}
	time.Sleep(80 * time.Millisecond)
	must(b.Publish(ctx, "key", []byte("after")))
	next := take(a)
	if string(next.Payload) != "after" {
		t.Fatal("超出去重窗口后未保留新内容")
	}
	must(next.Resolve(ctx, queue.Ack))
}
