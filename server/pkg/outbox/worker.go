package outbox

import (
	"context"
	"database/sql"

	"github.com/Awuqing/YiSurKit/server/pkg/queue"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

var _ queue.Broker = (*Queue)(nil)

// Publish 单独提交一条消息。业务写入与消息需要原子提交时请在同一事务使用 Enqueue。
func (q *Queue) Publish(ctx context.Context, key string, payload []byte) error {
	return storage.Write(ctx, q.db, func(tx *sql.Tx) error { return q.Enqueue(ctx, tx, key, payload) })
}

func (q *Queue) RetryDead(ctx context.Context, key string) error {
	return storage.Write(ctx, q.db, func(tx *sql.Tx) error { return q.Retry(ctx, tx, key) })
}

func (q *Queue) Receive(ctx context.Context) (*queue.Receipt, error) {
	batch, err := q.Claim(ctx, 1)
	if err != nil || len(batch) == 0 {
		return nil, err
	}
	item := batch[0]
	return &queue.Receipt{Message: item.Message, HandleBy: item.LeaseUntil.Add(-q.options.Lease / 5), Resolve: func(ctx context.Context, status queue.Outcome) error {
		switch status {
		case queue.Ack:
			return q.Ack(ctx, item)
		case queue.Release:
			return q.Release(ctx, item)
		case queue.Retry:
			return q.Fail(ctx, item)
		default:
			return ErrInvalid
		}
	}}, nil
}

// Run 启动单个消费者，多个消费者可复用同一队列。
func (q *Queue) Run(ctx context.Context, handler func(context.Context, Message) error) error {
	return queue.Run(ctx, q, q.options.PollInterval, handler)
}
