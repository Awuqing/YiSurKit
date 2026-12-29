// Package redisqueue 实现独立主题的 Redis 可靠队列。应用持有连接池，消息按键去重。
// 需要和 SQL 业务一起提交时，先写 outbox，再通过 queue.Forward 投递。
package redisqueue

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/queue"
	"github.com/redis/go-redis/v9"
)

var (
	ErrUnavailable = errors.New("消息服务暂不可用")
	ErrFull        = errors.New("队列已满")
)

type Options struct {
	Lease, RetryDelay, Retention time.Duration
	MaxFailures, MaxPending      int
}
type Queue struct {
	db   redis.Scripter
	keys []string
	opts Options
}

var _ queue.Broker = (*Queue)(nil)

// New 不创建连接。不同环境应使用独立的主题。Retention 仅限制成功消息的去重窗口。
func New(client redis.Scripter, topic string, o Options) (*Queue, error) {
	if o.Lease == 0 {
		o.Lease = 30 * time.Second
	}
	if o.RetryDelay == 0 {
		o.RetryDelay = 5 * time.Second
	}
	if o.Retention == 0 {
		o.Retention = 24 * time.Hour
	}
	if o.MaxFailures == 0 {
		o.MaxFailures = 5
	}
	if o.MaxPending == 0 {
		o.MaxPending = 10000
	}
	if client == nil || !queue.ValidKey(topic) || o.Lease < time.Millisecond || o.Lease > 24*time.Hour ||
		o.RetryDelay < time.Millisecond || o.RetryDelay > 24*time.Hour || o.Retention < time.Millisecond || o.Retention > 366*24*time.Hour ||
		o.MaxFailures < 1 || o.MaxFailures > 1000000 || o.MaxPending < 1 || o.MaxPending > 1000000 {
		return nil, queue.ErrInvalid
	}
	o.Lease = o.Lease.Truncate(time.Millisecond)
	digest := sha256.Sum256([]byte(topic))
	prefix := "kitq:{" + hex.EncodeToString(digest[:]) + "}:"
	keys := []string{"ready", "body", "lease", "failures", "digest", "sent", "dead"}
	for i, k := range keys {
		keys[i] = prefix + k
	}
	return &Queue{db: client, keys: keys, opts: o}, nil
}

func unavailable(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return ErrUnavailable
}

func (q *Queue) Publish(ctx context.Context, key string, payload []byte) error {
	if !queue.ValidKey(key) || len(payload) > queue.MaxPayload {
		return queue.ErrInvalid
	}
	digest := sha256.Sum256(payload)
	n, err := publish.Run(ctx, q.db, q.keys, key, payload, digest[:], q.opts.MaxPending).Int64()
	if err != nil {
		return unavailable(ctx)
	}
	switch n {
	case 1:
		return nil
	case -1:
		return queue.ErrConflict
	case -2:
		return ErrFull
	}
	return ErrUnavailable
}

func (q *Queue) Receive(ctx context.Context) (*queue.Receipt, error) {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return nil, ErrUnavailable
	}
	// 服务端负责租约时钟。客户端从请求发出时开始预留确认时间，网络拥塞不会延长租约。
	by := time.Now().Add(q.opts.Lease * 4 / 5)
	data, err := receive.Run(ctx, q.db, q.keys, token[:], q.opts.Lease.Milliseconds()).Slice()
	if err != nil {
		return nil, unavailable(ctx)
	}
	if len(data) == 0 {
		return nil, nil
	}
	if len(data) != 3 {
		return nil, ErrUnavailable
	}
	key, ok := data[0].(string)
	body, valid := data[1].(string)
	failures, numeric := data[2].(int64)
	if !ok || !valid || !numeric || !queue.ValidKey(key) || len(body) > queue.MaxPayload || failures < 0 || failures > 1000000 {
		return nil, ErrUnavailable
	}
	r := &queue.Receipt{Message: queue.Message{Key: key, Payload: []byte(body), Failures: int(failures)}, HandleBy: by}
	r.Resolve = func(ctx context.Context, result queue.Outcome) error {
		var action string
		switch result {
		case queue.Ack:
			action = "sent"
		case queue.Retry:
			action = "retry"
		case queue.Release:
			action = "release"
		default:
			return queue.ErrInvalid
		}
		n, err := settle.Run(ctx, q.db, q.keys, key, token[:], action, q.opts.Retention.Milliseconds(), q.opts.MaxFailures, q.opts.RetryDelay.Milliseconds()).Int64()
		if err != nil {
			return unavailable(ctx)
		}
		if n != 1 {
			return queue.ErrLeaseLost
		}
		return nil
	}
	return r, nil
}

func (q *Queue) RetryDead(ctx context.Context, key string) error {
	if !queue.ValidKey(key) {
		return queue.ErrInvalid
	}
	n, err := redrive.Run(ctx, q.db, q.keys, key).Int64()
	if err != nil {
		return unavailable(ctx)
	}
	if n != 1 {
		return queue.ErrNotPending
	}
	return nil
}

// Dead 按进入隔离队列的时间列出消息键，不返回正文。
func (q *Queue) Dead(ctx context.Context, limit int) ([]string, error) {
	if limit < 1 || limit > 100 {
		return nil, queue.ErrInvalid
	}
	rows, err := dead.Run(ctx, q.db, q.keys, limit-1).StringSlice()
	if err != nil {
		return nil, unavailable(ctx)
	}
	return rows, nil
}
