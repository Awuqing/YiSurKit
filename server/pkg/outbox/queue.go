// Package outbox 在业务 SQL 事务中写入事件，提交后由消费者至少一次投递。
package outbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

var (
	ErrInvalid    = errors.New("outbox 参数无效")
	ErrConflict   = errors.New("同一 outbox 键已用于不同内容")
	ErrLeaseLost  = errors.New("outbox 租约无效或已过期")
	ErrNotPending = errors.New("outbox 消息不存在、已被领取或已结束")
)

// Options 的零值使用默认值。消费同一主题的各进程应采用一致的配置。
type Options struct {
	Lease        time.Duration // 默认 30 秒
	RetryDelay   time.Duration // 默认 5 秒
	PollInterval time.Duration // 空队列的查询间隔，默认 1 秒
	MaxFailures  int           // 默认 5 次失败后进入 dead
}

type Queue struct {
	db      *sql.DB
	dialect storage.Dialect
	topic   string
	options Options
	now     func() time.Time
}

// Message 的 Key 在对应主题内唯一。Failures 仅统计已确认的失败次数。
type Message struct {
	Key      string
	Payload  []byte
	Failures int
}

// Delivery 携带本次领取的私有凭据。应原样传给 Ack、Fail 或 Release。
type Delivery struct {
	Message
	LeaseUntil time.Time
	token      string
}

func validKey(s string) bool {
	return len(s) > 0 && len(s) <= 191 && utf8.ValidString(s) && strings.TrimSpace(s) == s && !strings.ContainsRune(s, 0)
}

// Open 校验配置并按需运行迁移。调用方持有连接池，应先停 worker 再关闭数据库。
func Open(ctx context.Context, db *sql.DB, topic string, opts Options) (*Queue, error) {
	if db == nil || !validKey(topic) {
		return nil, ErrInvalid
	}
	if opts.Lease == 0 {
		opts.Lease = 30 * time.Second
	}
	if opts.PollInterval == 0 {
		opts.PollInterval = time.Second
	}
	if opts.RetryDelay == 0 {
		opts.RetryDelay = 5 * time.Second
	}
	if opts.MaxFailures == 0 {
		opts.MaxFailures = 5
	}
	if opts.MaxFailures < 1 || opts.MaxFailures > 1_000_000 || opts.Lease < time.Millisecond || opts.PollInterval < time.Millisecond || opts.RetryDelay < time.Millisecond {
		return nil, ErrInvalid
	}
	d, err := storage.DialectOf(db)
	if err != nil {
		return nil, err
	}
	if err = storage.Migrate(ctx, db, "kit.outbox", migrations(d)...); err != nil {
		return nil, err
	}
	return &Queue{db: db, dialect: d, topic: topic, options: opts, now: time.Now}, nil
}

// Enqueue 只使用传入的业务事务。重复提交相同键和内容不会重置现有进度。
func (q *Queue) Enqueue(ctx context.Context, tx *sql.Tx, key string, payload []byte) error {
	if tx == nil || !validKey(key) || len(payload) > 256<<10 {
		return ErrInvalid
	}
	if payload == nil {
		payload = []byte{}
	}
	now := q.now().UnixMilli()
	result, err := tx.ExecContext(ctx, q.insertSQL(), q.topic, key, payload, now, now)
	if err != nil {
		return err
	}
	// MySQL 即使原值未变，也可能因 clientFoundRows 报告一行受影响。
	if q.dialect != storage.MySQL {
		n, err := result.RowsAffected()
		if err != nil || n > 0 {
			return err
		}
	}
	var existing []byte
	err = tx.QueryRowContext(ctx, q.bind("SELECT payload FROM kit_outbox WHERE topic=? AND event_key=?")+q.lock(false), q.topic, key).Scan(&existing)
	if err != nil {
		return err
	}
	if !bytes.Equal(existing, payload) {
		return ErrConflict
	}
	return nil
}

// Cancel 撤销没有有效租约的待投递消息，保留幂等键。已发生的外部副作用无法撤回。
func (q *Queue) Cancel(ctx context.Context, tx *sql.Tx, key string) error {
	if tx == nil || !validKey(key) {
		return ErrInvalid
	}
	now := q.now().UnixMilli()
	result, err := tx.ExecContext(ctx, q.bind(`UPDATE kit_outbox SET state='canceled',lease_token='',updated_at=?
        WHERE topic=? AND event_key=? AND state='pending' AND (lease_token='' OR ready_at<=?)`), now, q.topic, key, now)
	return changed(result, err, ErrNotPending)
}

// Claim 在短事务中领取最多 limit 条可投递消息，包含上一次领取后未完成且已过期的记录。
func (q *Queue) Claim(ctx context.Context, limit int) ([]Delivery, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	var batch []Delivery
	err := storage.Write(ctx, q.db, func(tx *sql.Tx) error {
		query := q.bind(`SELECT event_key,payload,failures FROM kit_outbox
            WHERE topic=? AND state='pending' AND ready_at<=?
            ORDER BY ready_at,event_key LIMIT ?`) + q.lock(true)
		now := q.now().UnixMilli()
		var err error
		batch, err = storage.List(ctx, tx, query, []any{q.topic, now, limit}, func(row storage.Scanner) (Delivery, error) {
			var item Delivery
			err := row.Scan(&item.Key, &item.Payload, &item.Failures)
			return item, err
		})
		if err != nil {
			return err
		}
		until := q.now().Add(q.options.Lease).Truncate(time.Millisecond)
		update := q.bind(`UPDATE kit_outbox SET lease_token=?,ready_at=?,updated_at=?
            WHERE topic=? AND event_key=? AND state='pending' AND ready_at<=?`)
		for i := range batch {
			item := &batch[i]
			var token [16]byte
			if _, err = rand.Read(token[:]); err != nil {
				return err
			}
			item.token = hex.EncodeToString(token[:])
			item.LeaseUntil = until
			result, err := tx.ExecContext(ctx, update, item.token, until.UnixMilli(), now, q.topic, item.Key, now)
			if err = changed(result, err, ErrLeaseLost); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return batch, nil
}

func changed(result sql.Result, err, missing error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return missing
	}
	return err
}

// Ack 确认已完成，消息不会再次领取。
func (q *Queue) Ack(ctx context.Context, item Delivery) error { return q.finish(ctx, item, "sent") }

// Fail 记录一次失败，延迟重试。达到 MaxFailures 后进入 dead。
func (q *Queue) Fail(ctx context.Context, item Delivery) error { return q.finish(ctx, item, "retry") }

// Release 主动交还本次租约，立即允许重新领取，不累计失败。
func (q *Queue) Release(ctx context.Context, item Delivery) error {
	return q.finish(ctx, item, "pending")
}

func (q *Queue) finish(ctx context.Context, item Delivery, state string) error {
	if item.token == "" {
		return ErrLeaseLost
	}
	return storage.Write(ctx, q.db, func(tx *sql.Tx) error {
		// 拿到锁后再检查时间，防止等待写锁期间租约过期。次数与截止时间以数据库为准。
		var failures int
		var until int64
		const held = " WHERE topic=? AND event_key=? AND state='pending' AND lease_token=?"
		err := tx.QueryRowContext(ctx, q.bind("SELECT failures,ready_at FROM kit_outbox"+held)+q.lock(false),
			q.topic, item.Key, item.token).Scan(&failures, &until)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrLeaseLost
		}
		if err != nil {
			return err
		}
		now := q.now()
		if until <= now.UnixMilli() {
			return ErrLeaseLost
		}
		due := now
		if state == "retry" {
			failures++
			if failures >= q.options.MaxFailures {
				state = "dead"
			} else {
				state = "pending"
				due = now.Add(q.options.RetryDelay)
			}
		}
		result, err := tx.ExecContext(ctx, q.bind(`UPDATE kit_outbox SET state=?,failures=?,ready_at=?,lease_token='',updated_at=?`+held),
			state, failures, due.UnixMilli(), now.UnixMilli(), q.topic, item.Key, item.token)
		return changed(result, err, ErrLeaseLost)
	})
}
