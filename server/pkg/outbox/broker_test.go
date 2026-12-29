package outbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/queue"
	"github.com/Awuqing/YiSurKit/server/pkg/queue/queuetest"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestBroker(t *testing.T) {
	opts := storage.Options{Driver: storage.SQLite, DSN: filepath.Join(t.TempDir(), "broker.db")}
	if d := os.Getenv("YISURKIT_QUEUE_TEST_DRIVER"); d != "" {
		opts = storage.Options{Driver: storage.Dialect(d), DSN: os.Getenv("YISURKIT_QUEUE_TEST_DSN")}
	}
	ctx := context.Background()
	topic := t.Name() + time.Now().Format("20060102150405.000000000")
	open := func() *Queue {
		db, err := storage.OpenWithOptions(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		q, err := Open(ctx, db, topic, Options{MaxFailures: 2, RetryDelay: time.Millisecond * 2})
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	a, b := open(), open()
	queuetest.Check(t, a, b)

	target, err := Open(ctx, a.db, topic+".target", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Publish(ctx, "forward", []byte("done")); err != nil {
		t.Fatal(err)
	}
	transfer, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	handler := queue.Forward(target)
	err = a.Run(transfer, func(ctx context.Context, msg Message) error {
		err := handler(ctx, msg)
		cancel()
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("停止转发 %v", err)
	}
	r, err := target.Receive(ctx)
	if err != nil || r == nil || r.Key != "forward" || string(r.Payload) != "done" {
		t.Fatal("转发失败", err)
	}
	if err = r.Resolve(ctx, queue.Ack); err != nil {
		t.Fatal(err)
	}
	expect(t, a, "forward", "sent", 0)
}
