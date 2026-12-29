// Package queuetest 为自定义队列适配器提供同一套发布、确认和重试契约检查。
package queuetest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/queue"
)

// Check 使用同一独立空主题的两个客户端。将失败上限设为 2，重试延迟不超过 1 秒，
// 租约至少 5 秒。确认后的去重窗口应覆盖测试。请勿指向运行中的业务主题。
func Check(t *testing.T, a, b queue.Broker) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	next := func(q queue.Broker) *queue.Receipt {
		t.Helper()
		for ctx.Err() == nil {
			v, err := q.Receive(ctx)
			must(err)
			if v != nil {
				return v
			}
			time.Sleep(time.Millisecond * 5)
		}
		t.Fatal("未能领取消息")
		return nil
	}
	empty := func(q queue.Broker) {
		t.Helper()
		v, err := q.Receive(ctx)
		must(err)
		if v != nil {
			t.Fatal("意外的重复消息", v.Key)
		}
	}
	key, body := "message", []byte{0, 1, 2, 255}
	must(a.Publish(ctx, key, body))
	must(b.Publish(ctx, key, body))
	if !errors.Is(a.Publish(ctx, key, []byte("different")), queue.ErrConflict) {
		t.Fatal("相同键的不同正文没有冲突")
	}
	first := next(b)
	if !bytes.Equal(first.Payload, body) || first.Key != key || first.Failures != 0 || !first.HandleBy.After(time.Now()) {
		t.Fatal("消息或期限错误")
	}
	empty(a)
	must(first.Resolve(ctx, queue.Release))
	second := next(a)
	if !errors.Is(first.Resolve(ctx, queue.Ack), queue.ErrLeaseLost) {
		t.Fatal("过期确认影响新租约")
	}
	if second.Failures != 0 {
		t.Fatal("主动释放被计为失败")
	}
	must(second.Resolve(ctx, queue.Retry))
	third := next(b)
	if third.Failures != 1 {
		t.Fatal("失败次数异常")
	}
	must(third.Resolve(ctx, queue.Retry))
	empty(a)
	must(a.RetryDead(ctx, key))
	if !errors.Is(b.RetryDead(ctx, key), queue.ErrNotPending) {
		t.Fatal("重复重放")
	}
	final := next(b)
	if final.Failures != 0 || !bytes.Equal(final.Payload, body) {
		t.Fatal("重试未重置状态")
	}
	must(final.Resolve(ctx, queue.Ack))
	must(b.Publish(ctx, key, body))
	empty(a)

	// 两个客户端并发发布相同记录。后续并行领取必须各自持有不同的消息。
	const count = 32
	for i := 0; i < count; i++ {
		k := fmt.Sprintf("shared-%d", i)
		done := make(chan error, 1)
		go func() { done <- a.Publish(ctx, k, nil) }()
		must(b.Publish(ctx, k, nil))
		must(<-done)
	}
	var workers sync.WaitGroup
	seen := make(chan string, count+1)
	for _, client := range []queue.Broker{a, b} {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for {
				r, err := client.Receive(ctx)
				if err != nil {
					t.Error(err)
					return
				}
				if r == nil {
					return
				}
				if err := r.Resolve(ctx, queue.Ack); err != nil {
					t.Error(err)
					return
				}
				select {
				case seen <- r.Key:
				default:
					t.Error("消息数量超过发布数")
					return
				}
			}
		}()
	}
	workers.Wait()
	close(seen)
	keys := map[string]bool{}
	for key := range seen {
		if keys[key] {
			t.Errorf("重复领取 %s", key)
		}
		keys[key] = true
	}
	for i := 0; i < count; i++ {
		if !keys[fmt.Sprintf("shared-%d", i)] {
			t.Errorf("未消费 %d", i)
		}
	}
	empty(a)
}
