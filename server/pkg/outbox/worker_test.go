package outbox

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestConcurrentProducersAndWorkers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	opts := Options{PollInterval: 5 * time.Millisecond}
	queues := []*Queue{openQueue(t, path, "changes", opts), openQueue(t, path, "changes", opts)}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	const total = 24
	const workers = 4
	done := make(chan error, workers)
	for i := range workers {
		q := queues[i%len(queues)]
		go func() {
			done <- storage.Write(ctx, q.db, func(tx *sql.Tx) error {
				for n := range total {
					if err := q.Enqueue(ctx, tx, fmt.Sprint(n), []byte{byte(n)}); err != nil {
						return err
					}
				}
				return nil
			})
		}()
	}
	for range workers {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	seen := map[string]int{}
	// 所有 worker 均持有不同消息后才允许首轮完成，确认 handler 不在写事务内。
	ready := make(chan struct{})
	var started atomic.Int32
	handle := func(call context.Context, msg Message) error {
		n := started.Add(1)
		if n == workers {
			close(ready)
		}
		select {
		case <-ready:
		case <-call.Done():
			return call.Err()
		}
		mu.Lock()
		defer mu.Unlock()
		seen[msg.Key]++
		if len(seen) == total {
			cancel()
		}
		return nil
	}
	for i := range workers {
		q := queues[i%len(queues)]
		go func() { done <- q.Run(ctx, handle) }()
	}
	for range workers {
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("worker: %v", err)
			cancel()
		}
	}
	if len(seen) != total || started.Load() != total {
		t.Fatalf("处理 %d 条，调用 %d 次", len(seen), started.Load())
	}
	for n := range total {
		key := fmt.Sprint(n)
		if seen[key] != 1 {
			t.Fatalf("%s 被投递 %d 次", key, seen[key])
		}
		expect(t, queues[0], key, "sent", 0)
	}
	claim(t, queues[1], 100, 0)
}

func TestWorkerStopReleasesAndKeepsIdempotency(t *testing.T) {
	q := openQueue(t, filepath.Join(t.TempDir(), "db"), "topic", Options{})
	enqueue(t, q, "event")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// 模拟对端已接收，但结果未知。停止时归还消息，再次投递由对端幂等处理。
	accepted := map[string]bool{}
	calls := 0
	handler := func(call context.Context, msg Message) error {
		calls++
		if accepted[msg.Key] {
			cancel()
			return nil
		}
		accepted[msg.Key] = true
		cancel()
		<-call.Done()
		return call.Err()
	}
	if err := q.Run(ctx, handler); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	expect(t, q, "event", "pending", 0)
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := q.Run(ctx, handler); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	expect(t, q, "event", "sent", 0)
	if calls != 2 || len(accepted) != 1 {
		t.Fatalf("尝试 %d 次，接收 %d 条", calls, len(accepted))
	}
}

func TestWorkerRetryAndPanicIsolation(t *testing.T) {
	q := openQueue(t, filepath.Join(t.TempDir(), "db"), "topic", Options{Lease: time.Second, PollInterval: 2 * time.Millisecond, RetryDelay: 5 * time.Millisecond})
	enqueue(t, q, "job")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	calls := 0
	err := q.Run(ctx, func(call context.Context, msg Message) error {
		if _, ok := call.Deadline(); !ok {
			t.Error("缺少处理超时")
		}
		if msg.Failures != calls {
			t.Errorf("失败次数 %d，预期 %d", msg.Failures, calls)
		}
		calls++
		switch calls {
		case 1:
			panic("handler failed")
		case 2:
			return errors.New("temporary")
		case 3:
			<-call.Done()
			return call.Err()
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || calls != 4 {
		t.Fatalf("调用 %d 次：%v", calls, err)
	}
	expect(t, q, "job", "sent", 3)
}

func TestCanceledTransactionAndWorker(t *testing.T) {
	q := openQueue(t, filepath.Join(t.TempDir(), "db"), "topic", Options{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := storage.Write(ctx, q.db, func(tx *sql.Tx) error {
		if err := q.Enqueue(ctx, tx, "discard", nil); err != nil {
			return err
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	claim(t, q, 1, 0)
	if err = q.Run(ctx, func(context.Context, Message) error {
		t.Fatal("取消后不应再投递")
		return nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err = q.Run(context.Background(), nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}
