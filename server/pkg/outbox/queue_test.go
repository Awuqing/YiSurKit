package outbox

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func openQueue(t *testing.T, path, topic string, opts Options) *Queue {
	t.Helper()
	ctx := context.Background()
	db, err := storage.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	q, err := Open(ctx, db, topic, opts)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func enqueue(t *testing.T, q *Queue, keys ...string) {
	t.Helper()
	ctx := context.Background()
	err := storage.Write(ctx, q.db, func(tx *sql.Tx) error {
		for _, key := range keys {
			if err := q.Enqueue(ctx, tx, key, []byte(key)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func claim(t *testing.T, q *Queue, limit, want int) []Delivery {
	t.Helper()
	batch, err := q.Claim(context.Background(), limit)
	if err != nil || len(batch) != want {
		t.Fatalf("领取 %d，预期 %d：%v", len(batch), want, err)
	}
	return batch
}

func expect(t *testing.T, q *Queue, key, state string, failures int) {
	t.Helper()
	var got string
	var count int
	err := q.db.QueryRow(q.bind("SELECT state,failures FROM kit_outbox WHERE topic=? AND event_key=?"), q.topic, key).Scan(&got, &count)
	if err != nil || got != state || count != failures {
		t.Fatalf("%s: %s/%d，预期 %s/%d：%v", key, got, count, state, failures, err)
	}
}

func TestTransactionAndIdempotency(t *testing.T) {
	ctx := context.Background()
	q := openQueue(t, filepath.Join(t.TempDir(), "queue.db"), "demo", Options{})
	if _, err := q.db.Exec("CREATE TABLE notes(id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("撤销修改")
	write := func(payload []byte, end error) error {
		return storage.Write(ctx, q.db, func(tx *sql.Tx) error {
			if _, err := tx.Exec("INSERT INTO notes DEFAULT VALUES"); err != nil {
				return err
			}
			if err := q.Enqueue(ctx, tx, "one", payload); err != nil {
				return err
			}
			// 独立连接只能看到已提交数据。
			var outside int
			if err := q.db.QueryRow("SELECT COUNT(*) FROM kit_outbox").Scan(&outside); err != nil {
				return err
			}
			if outside != 0 {
				return errors.New("事务提交前已可见")
			}
			return end
		})
	}
	if err := write([]byte("one"), rollback); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	claim(t, q, 1, 0)
	if err := write([]byte("one"), nil); err != nil {
		t.Fatal(err)
	}
	if err := write([]byte("changed"), nil); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	var count int
	if err := q.db.QueryRow("SELECT COUNT(*) FROM notes").Scan(&count); err != nil || count != 1 {
		t.Fatalf("业务写入次数 %d: %v", count, err)
	}
	enqueue(t, q, "one", "one")
	item := claim(t, q, 3, 1)[0]
	if string(item.Payload) != "one" || item.Key != "one" {
		t.Fatal("原内容已被改写")
	}
	enqueue(t, q, "one")
	claim(t, q, 1, 0)
	if err := q.Ack(ctx, item); err != nil {
		t.Fatal(err)
	}
	enqueue(t, q, "one")
	claim(t, q, 1, 0)
	expect(t, q, "one", "sent", 0)
}

func TestLeaseRestartRetryAndTerminalState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	ctx := context.Background()
	opts := Options{Lease: time.Minute, RetryDelay: time.Second, MaxFailures: 2}
	now := time.Unix(1700000000, 0)
	clock := func() time.Time { return now }
	q := openQueue(t, path, "demo", opts)
	q.now = clock
	enqueue(t, q, "one")
	old := claim(t, q, 1, 1)[0]
	if err := q.db.Close(); err != nil {
		t.Fatal(err)
	}
	q = openQueue(t, path, "demo", opts)
	q.now = clock
	now = old.LeaseUntil.Add(-time.Millisecond)
	claim(t, q, 1, 0)
	now = old.LeaseUntil
	old.LeaseUntil = now.Add(time.Hour)
	if err := q.Ack(ctx, old); !errors.Is(err, ErrLeaseLost) {
		t.Fatal(err)
	}
	current := claim(t, q, 1, 1)[0]
	for _, finish := range []func(context.Context, Delivery) error{q.Ack, q.Fail, q.Release} {
		if err := finish(ctx, old); !errors.Is(err, ErrLeaseLost) {
			t.Fatal(err)
		}
	}
	if current.Failures != 0 {
		t.Fatal("中断不应计作失败")
	}
	current.Failures = 999
	if err := q.Fail(ctx, current); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second - time.Millisecond)
	claim(t, q, 1, 0)
	now = now.Add(time.Millisecond)
	retry := claim(t, q, 1, 1)[0]
	if retry.Failures != 1 {
		t.Fatal("重试次数错误")
	}
	if err := q.Fail(ctx, retry); err != nil {
		t.Fatal(err)
	}
	now = now.Add(24 * time.Hour)
	enqueue(t, q, "one")
	claim(t, q, 1, 0)
	expect(t, q, "one", "dead", 2)
	enqueue(t, q, "stale")
	stale := claim(t, q, 1, 1)[0]
	now = stale.LeaseUntil
	if err := storage.Write(ctx, q.db, func(tx *sql.Tx) error { return q.Cancel(ctx, tx, "stale") }); err != nil {
		t.Fatal(err)
	}
	if err := q.Ack(ctx, stale); !errors.Is(err, ErrLeaseLost) {
		t.Fatal(err)
	}
	expect(t, q, "stale", "canceled", 0)
}

func TestClaimAtomicityIsolationAndCancel(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	q := openQueue(t, path, "A", Options{})
	other := openQueue(t, path, "a", Options{})
	enqueue(t, q, "a", "b", "c")
	enqueue(t, other, "a")
	if _, err := q.db.Exec(`CREATE TRIGGER reject_second BEFORE UPDATE ON kit_outbox WHEN NEW.event_key='b' BEGIN SELECT RAISE(ABORT,'test'); END`); err != nil {
		t.Fatal(err)
	}
	if batch, err := q.Claim(ctx, 2); err == nil || len(batch) != 0 {
		t.Fatalf("批量领取未回滚: %v", err)
	}
	if _, err := q.db.Exec("DROP TRIGGER reject_second"); err != nil {
		t.Fatal(err)
	}
	batch := claim(t, q, 2, 2)
	if batch[0].Key != "a" || batch[1].Key != "b" {
		t.Fatal("领取顺序或批量回滚错误")
	}
	claim(t, other, 1, 1)
	wrong := batch[0]
	wrong.Key = batch[1].Key
	if !errors.Is(q.Ack(ctx, wrong), ErrLeaseLost) || !errors.Is(other.Ack(ctx, batch[0]), ErrLeaseLost) {
		t.Fatal("租约跨消息或跨主题生效")
	}
	cancel := func() error {
		return storage.Write(ctx, q.db, func(tx *sql.Tx) error { return q.Cancel(ctx, tx, "a") })
	}
	if !errors.Is(cancel(), ErrNotPending) {
		t.Fatal("不应撤销处理中消息")
	}
	if err := q.Release(ctx, batch[0]); err != nil {
		t.Fatal(err)
	}
	if err := cancel(); err != nil {
		t.Fatal(err)
	}
	enqueue(t, q, "a")
	expect(t, q, "a", "canceled", 0)
	if got := claim(t, q, 3, 1)[0].Key; got != "c" {
		t.Fatal(got)
	}
}

func TestOptionsAndSQL(t *testing.T) {
	ctx := context.Background()
	q := openQueue(t, filepath.Join(t.TempDir(), "db"), "local", Options{})
	for _, opts := range []Options{{Lease: -1}, {PollInterval: 1}, {RetryDelay: -1}, {MaxFailures: -1}} {
		if _, err := Open(ctx, q.db, "topic", opts); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	for _, n := range []int{0, 101} {
		if _, err := q.Claim(ctx, n); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	if err := storage.Write(ctx, q.db, func(tx *sql.Tx) error {
		for _, bad := range []string{"", " x", "a\x00b", strings.Repeat("k", 192)} {
			if !errors.Is(q.Enqueue(ctx, tx, bad, nil), ErrInvalid) {
				return errors.New("非法消息键被接受")
			}
		}
		if !errors.Is(q.Enqueue(ctx, tx, "big", make([]byte, (256<<10)+1)), ErrInvalid) {
			return errors.New("超长载荷被接受")
		}
		return q.Enqueue(ctx, tx, "empty", nil)
	}); err != nil {
		t.Fatal(err)
	}
	if len(claim(t, q, 1, 1)[0].Payload) != 0 {
		t.Fatal("应支持空载荷")
	}
	for _, tc := range []struct {
		d                 storage.Dialect
		body, key, insert string
	}{
		{storage.PostgreSQL, "BYTEA", `COLLATE "C"`, "VALUES($1,$2,$3,'pending',0,$4,'',$5) ON CONFLICT"},
		{storage.MySQL, "MEDIUMBLOB", "VARBINARY(191)", "VALUES(?,?,?,'pending',0,?,'',?) ON DUPLICATE KEY UPDATE"},
	} {
		dialect := Queue{dialect: tc.d}
		schema := migrations(tc.d)[0].SQL
		if !strings.Contains(schema, tc.body) || !strings.Contains(schema, tc.key) || !strings.Contains(dialect.insertSQL(), tc.insert) || dialect.lock(true) != " FOR UPDATE SKIP LOCKED" || dialect.lock(false) != " FOR UPDATE" {
			t.Fatal(tc.d)
		}
	}
}
