package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const schema = `CREATE TABLE kit_job_settings(
 singleton INTEGER PRIMARY KEY, capacity INTEGER NOT NULL, revision BIGINT NOT NULL, change_no BIGINT NOT NULL
){{opt}};
INSERT INTO kit_job_settings(singleton,capacity,revision,change_no) VALUES(1,2,1,1);
CREATE TABLE kit_job_schedules(
 schedule_key VARCHAR(64) PRIMARY KEY, next_at BIGINT NOT NULL, payload TEXT NOT NULL
){{opt}};
CREATE INDEX kit_job_schedule_due ON kit_job_schedules(next_at);
CREATE TABLE kit_job_queue(
 id VARCHAR(32) PRIMARY KEY, dedup VARCHAR(64) NOT NULL UNIQUE, seq_no BIGINT NOT NULL UNIQUE,
 method VARCHAR(64) NOT NULL, queue_name VARCHAR(64) NOT NULL, schedule_key VARCHAR(64) NOT NULL,
 parallelism INTEGER NOT NULL, priority INTEGER NOT NULL, desired_node VARCHAR(128) NOT NULL,
 state VARCHAR(24) NOT NULL, node_id VARCHAR(128) NOT NULL, lease_until BIGINT NOT NULL,
 ready_at BIGINT NOT NULL, wait_until BIGINT NOT NULL, created_at BIGINT NOT NULL,
 expires_at BIGINT NOT NULL, duration_ms BIGINT NOT NULL, payload TEXT NOT NULL
){{opt}};
CREATE INDEX kit_job_queue_available ON kit_job_queue(state,ready_at,priority,seq_no);
CREATE INDEX kit_job_queue_lease ON kit_job_queue(state,lease_until);
CREATE INDEX kit_job_queue_expiry ON kit_job_queue(expires_at);
CREATE INDEX kit_job_queue_schedule ON kit_job_queue(schedule_key,state);
CREATE TABLE kit_job_attempts(
 job_id VARCHAR(32) NOT NULL, attempt INTEGER NOT NULL, payload TEXT NOT NULL,
 PRIMARY KEY(job_id,attempt), FOREIGN KEY(job_id) REFERENCES kit_job_queue(id)
){{opt}};
CREATE TABLE kit_job_effects(
 job_id VARCHAR(32) NOT NULL, effect_key VARCHAR(128) NOT NULL,
 PRIMARY KEY(job_id,effect_key), FOREIGN KEY(job_id) REFERENCES kit_job_queue(id)
){{opt}};
CREATE TABLE kit_job_nodes(
 node_id VARCHAR(128) PRIMARY KEY, last_seen BIGINT NOT NULL
){{opt}};`

func migrate(ctx context.Context, db *sql.DB) error {
	opts := ""
	if storage.DialectFor(db) == storage.MySQL {
		opts = " ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin"
	}
	source, end := "json_extract(payload,'$.source')", "json_extract(payload,'$.endedAt')"
	switch storage.DialectFor(db) {
	case storage.MySQL:
		source, end = "JSON_UNQUOTE(JSON_EXTRACT(payload,'$.source'))", "CAST(JSON_UNQUOTE(JSON_EXTRACT(payload,'$.endedAt')) AS SIGNED)"
	case storage.PostgreSQL:
		source, end = "(payload::jsonb ->> 'source')", "(payload::jsonb ->> 'endedAt')::bigint"
	}
	indexes := `ALTER TABLE kit_job_queue ADD COLUMN source_kind VARCHAR(16) NOT NULL DEFAULT '';
ALTER TABLE kit_job_queue ADD COLUMN ended_at BIGINT NOT NULL DEFAULT 0;
UPDATE kit_job_queue SET source_kind=COALESCE(` + source + `,''),ended_at=COALESCE(` + end + `,0);
CREATE INDEX kit_job_queue_source ON kit_job_queue(source_kind,state);
CREATE INDEX kit_job_queue_end ON kit_job_queue(state,ended_at);`
	return storage.Migrate(ctx, db, "kit.jobs", storage.Migration{Version: 1, SQL: strings.ReplaceAll(schema, "{{opt}}", opts)},
		storage.Migration{Version: 2, SQL: "ALTER TABLE kit_job_queue ADD COLUMN sort_no BIGINT NOT NULL DEFAULT 0"}, storage.Migration{Version: 3, SQL: indexes})
}

type submission struct {
	EventResource string
	EventVersion  int
	EventID       string
	ScheduleAt    int64
	p.JobSubmit
	Source, Event, Actor, Schedule string
	Parallelism                    int
	SkipBusy                       bool
}

type record struct {
	Parent string
	p.JobItem
	Fingerprint, Token                           string
	Parallelism, Failures                        int
	LeaseUntil, WaitUntil, StartedMs, DurationMs int64
}

func scanJSON[T any](row storage.Scanner) (v T, err error) {
	var raw string
	if err = row.Scan(&raw); err != nil {
		return
	}
	err = json.Unmarshal([]byte(raw), &v)
	return
}

// guard 只串行化调度、领取与状态转换，不在执行任务期间持锁。
// 统一锁顺序为 settings → schedule/queue，跨进程共享并发上限与调度游标。
func (e *Engine) guard(ctx context.Context, tx *sql.Tx) (p.JobConcurrency, error) {
	var c p.JobConcurrency
	err := tx.QueryRowContext(ctx, "SELECT capacity,revision FROM kit_job_settings WHERE singleton=1"+e.lock).Scan(&c.Limit, &c.Revision)
	c.Limit = min(c.Limit, e.maximum)
	return c, err
}

func change(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, "UPDATE kit_job_settings SET change_no=change_no+1 WHERE singleton=1")
	return err
}

func (e *Engine) Change(ctx context.Context) (int64, error) {
	var n int64
	err := e.db.QueryRowContext(ctx, "SELECT change_no FROM kit_job_settings WHERE singleton=1").Scan(&n)
	return n, err
}

func (e *Engine) Configure(ctx context.Context, tx *sql.Tx, in p.JobConcurrency) (p.JobConcurrency, error) {
	if in.Limit < 1 || in.Limit > e.maximum {
		return p.JobConcurrency{}, ErrInvalid
	}
	cur, err := e.guard(ctx, tx)
	if err != nil {
		return cur, err
	}
	if cur.Revision != in.Revision {
		return cur, ErrConflict
	}
	in.Revision++
	_, err = tx.ExecContext(ctx, "UPDATE kit_job_settings SET capacity=?,revision=?,change_no=change_no+1 WHERE singleton=1", in.Limit, in.Revision)
	return in, err
}

func (e *Engine) insert(ctx context.Context, tx *sql.Tx, in submission, now int64) (p.JobItem, error) {
	key := digest(strings.Join([]string{in.Source, in.Event, in.Actor, in.Schedule, in.IdempotencyKey}, "\x00"))
	fp := digest(encode(in.Spec))
	old, err := scanJSON[record](tx.QueryRowContext(ctx, "SELECT payload FROM kit_job_queue WHERE dedup=?"+e.lock, key))
	if err == nil {
		if old.Fingerprint != fp {
			return p.JobItem{}, ErrConflict
		}
		return old.view(now), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return p.JobItem{}, err
	}
	if in.SkipBusy {
		busy, err := busySchedule(ctx, tx, in.Schedule)
		if err != nil {
			return p.JobItem{}, err
		}
		if busy {
			return p.JobItem{}, ErrConflict
		}
	}
	if err = change(ctx, tx); err != nil {
		return p.JobItem{}, err
	}
	item := p.JobItem{ID: uid(), EventResource: in.EventResource, EventVersion: in.EventVersion, EventID: in.EventID, ScheduleAt: in.ScheduleAt, Method: in.Spec.Method, Spec: in.Spec, Source: in.Source, Schedule: in.Schedule, Event: in.Event, State: Queued, Actor: in.Actor, CreatedAt: now, ReadyAt: now, Revision: 1}
	parent := cluster.Headers(ctx).Get("Traceparent")
	if len(parent) == 55 {
		item.TraceID = parent[3:35]
	}
	r := record{JobItem: item, Parent: parent, Fingerprint: fp, Parallelism: in.Parallelism, WaitUntil: now + in.Spec.WaitSeconds}
	_, err = tx.ExecContext(ctx, `INSERT INTO kit_job_queue(id,dedup,seq_no,method,queue_name,schedule_key,parallelism,priority,desired_node,state,node_id,lease_until,ready_at,wait_until,created_at,expires_at,duration_ms,payload,source_kind)
 SELECT ?,?,change_no,?,?,?,?,?,?,'queued','',0,?,?,?,0,0,?,? FROM kit_job_settings WHERE singleton=1`,
		item.ID, key, in.Spec.Method, in.Spec.Queue, in.Schedule, in.Parallelism, in.Spec.Priority, in.Spec.Node, now, r.WaitUntil, now, encode(r), in.Source)
	return item, err
}

func (e *Engine) find(ctx context.Context, tx *sql.Tx, id string) (record, error) {
	return scanJSON[record](tx.QueryRowContext(ctx, "SELECT payload FROM kit_job_queue WHERE id=?"+e.lock, id))
}

func (r *record) save(ctx context.Context, tx *sql.Tx) error {
	r.Revision++
	if _, err := tx.ExecContext(ctx, `UPDATE kit_job_queue SET state=?,node_id=?,lease_until=?,ready_at=?,wait_until=?,expires_at=?,duration_ms=?,payload=?,ended_at=? WHERE id=?`,
		r.State, r.Node, r.LeaseUntil, r.ReadyAt, r.WaitUntil, r.ExpiresAt, r.DurationMs, encode(r), r.EndedAt, r.ID); err != nil {
		return err
	}
	return change(ctx, tx)
}

func (r record) view(now int64) p.JobItem {
	if r.ExpiresAt > 0 && r.ExpiresAt <= now {
		r.Result = ""
		r.FileID = ""
	}
	return r.JobItem
}

func (e *Engine) List(ctx context.Context, q p.JobQuery) (p.JobItems, error) {
	suffix := " FROM kit_job_queue WHERE 1=1"
	var args []any
	for _, entry := range []struct{ key, val string }{{"state", q.State}, {"queue_name", q.Queue}, {"method", q.Method}, {"schedule_key", q.Schedule}, {"source_kind", q.Source}} {
		if entry.val != "" {
			suffix += " AND " + entry.key + "=?"
			args = append(args, entry.val)
		}
	}
	now := e.now().Unix()
	sortBy := " ORDER BY CASE WHEN state='queued' THEN 0 ELSE 1 END,CASE WHEN state='queued' THEN priority ELSE 0 END DESC,CASE WHEN state='queued' THEN COALESCE(NULLIF(sort_no,0),seq_no) ELSE -seq_no END"
	items, total, err := storage.PageApplication(ctx, e.db, "SELECT COUNT(*)"+suffix, "SELECT payload"+suffix+sortBy, args, q.Limit, q.Offset, func(row storage.Scanner) (p.JobItem, error) {
		r, err := scanJSON[record](row)
		return r.view(now), err
	})
	return p.JobItems{Items: items, Total: total}, err
}

func (e *Engine) Detail(ctx context.Context, id string) (out p.JobDetail, err error) {
	err = e.write(ctx, func(tx *sql.Tx) error {
		r, x := e.find(ctx, tx, id)
		if x != nil {
			return x
		}
		now := e.now().Unix()
		out.Job = r.view(now)
		out.WaitUntil, out.DurationMs = r.WaitUntil, r.DurationMs
		out.Expired = r.ExpiresAt > 0 && r.ExpiresAt <= now
		out.Attempts, x = storage.List(ctx, tx, "SELECT payload FROM kit_job_attempts WHERE job_id=? ORDER BY attempt DESC", []any{id}, scanJSON[p.JobAttempt])
		return x
	})
	return
}
