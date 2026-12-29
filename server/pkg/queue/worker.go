package queue

import (
	"context"
	"errors"
	"time"
)

// Run 启动单个串行消费者。可并发运行多个 Run，共用并发安全的 Receiver。
// 投递发生在事务外。handler 应遵守 ctx，按主题和消息键去重，完成副作用后才返回 nil。
func Run(ctx context.Context, input Receiver, interval time.Duration, handler func(context.Context, Message) error) error {
	if handler == nil || input == nil || interval < time.Millisecond {
		return ErrInvalid
	}
	for ctx.Err() == nil {
		// 只领取当前能立即处理的消息，避免同一批后面的租约在排队期间过期。
		item, err := input.Receive(ctx)
		if err != nil {
			return err
		}
		if item != nil {
			if item.Resolve == nil || item.HandleBy.IsZero() || !ValidKey(item.Key) || len(item.Payload) > MaxPayload || item.Failures < 0 {
				return ErrInvalid
			}
			err = consume(ctx, item, handler)
			if err == nil {
				continue
			}
			if !errors.Is(err, ErrLeaseLost) {
				return err
			}
		}
		// 空队列及租约失效都稍后再试，避免短租约下连续争抢。
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	return ctx.Err()
}

func consume(ctx context.Context, item *Receipt, handler func(context.Context, Message) error) error {
	// 预留部分租约写回状态。业务执行完毕后即使应用正在停止，也给确认或释放一个有限的窗口。
	call, cancel := context.WithDeadline(ctx, item.HandleBy)
	started := call.Err() == nil
	ok := started && delivered(call, item.Message, handler)
	cancel()
	cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer stop()
	switch {
	case ok:
		return item.Resolve(cleanup, Ack)
	case !started || ctx.Err() != nil:
		return item.Resolve(cleanup, Release)
	default:
		return item.Resolve(cleanup, Retry)
	}
}

// 单条消息处理异常按本次失败处理。避免持久化可能含敏感信息的业务错误或 panic 内容。
func delivered(ctx context.Context, msg Message, handler func(context.Context, Message) error) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return handler(ctx, msg) == nil
}
