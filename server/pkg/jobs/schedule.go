package jobs

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
	"github.com/robfig/cron/v3"
)

type scheduleRule func(int64) int64

func rule(s p.JobSchedule) (scheduleRule, error) {
	switch s.Kind {
	case "interval":
		if s.IntervalSeconds < 5 || s.IntervalSeconds > 365*86400 {
			return nil, ErrInvalid
		}
		return func(now int64) int64 { return now + s.IntervalSeconds }, nil
	case "once":
		if s.At <= 0 || s.At > 253402300799 {
			return nil, ErrInvalid
		}
		return func(now int64) int64 {
			if now < s.At {
				return s.At
			}
			return 0
		}, nil
	case "cron":
		if len(s.Expression) > 160 || len(s.Timezone) > 64 || strings.Contains(s.Expression, "=") || len(strings.Fields(s.Expression)) != 5 {
			return nil, ErrInvalid
		}
		loc, err := time.LoadLocation(s.Timezone)
		if err != nil {
			return nil, ErrInvalid
		}
		c, err := cron.ParseStandard(s.Expression)
		if err != nil {
			return nil, ErrInvalid
		}
		return func(now int64) int64 {
			n := c.Next(time.Unix(now, 0).In(loc))
			if n.IsZero() {
				return 0
			}
			return n.Unix()
		}, nil
	default:
		return nil, ErrInvalid
	}
}

// Preview 与正式调度共用解析器和服务器时钟，只返回未来的实际触发时间。
func (e *Engine) Preview(in p.JobRule) (p.JobTimes, error) {
	var out p.JobTimes
	s := p.JobSchedule{Kind: in.Kind, Expression: strings.TrimSpace(in.Expression), Timezone: in.Timezone, At: in.At, IntervalSeconds: in.IntervalSeconds}
	if s.Timezone == "" {
		s.Timezone = "UTC"
	}
	next, err := rule(s)
	if err != nil {
		return out, err
	}
	at := e.now().Unix()
	for len(out.Times) < 5 {
		v := next(at)
		if v <= at {
			break
		}
		out.Times = append(out.Times, v)
		at = v
	}
	if len(out.Times) == 0 {
		return out, ErrInvalid
	}
	return out, nil
}

func (e *Engine) schedule(ctx context.Context, tx *sql.Tx, key string) (p.JobSchedule, error) {
	return scanJSON[p.JobSchedule](tx.QueryRowContext(ctx, "SELECT payload FROM kit_job_schedules WHERE schedule_key=?"+e.lock, key))
}

func (e *Engine) Schedules(ctx context.Context, q p.Page) (p.JobSchedules, error) {
	items, total, err := storage.PageApplication(ctx, e.db, "SELECT COUNT(*) FROM kit_job_schedules", "SELECT payload FROM kit_job_schedules ORDER BY schedule_key", nil, q.Limit, q.Offset, scanJSON[p.JobSchedule])
	return p.JobSchedules{Items: items, Total: total}, err
}

func storeSchedule(ctx context.Context, tx *sql.Tx, s p.JobSchedule) error {
	if _, err := tx.ExecContext(ctx, "UPDATE kit_job_schedules SET next_at=?,payload=? WHERE schedule_key=?", s.NextAt, encode(s), s.Key); err != nil {
		return err
	}
	return change(ctx, tx)
}

func (e *Engine) SaveSchedule(ctx context.Context, tx *sql.Tx, key string, s p.JobSchedule) (p.JobSchedule, error) {
	if !validKey(key) || s.Key != "" && key != s.Key || strings.TrimSpace(s.Name) == "" || !validText(s.Name, 160) || e.validate(&s.Spec) != nil {
		return s, ErrInvalid
	}
	s.Key = key
	if s.Overlap == "" {
		s.Overlap = "queue"
	}
	if s.Missed == "" {
		s.Missed = "once"
	}
	if s.Timezone == "" {
		s.Timezone = "UTC"
	}
	if !slices.Contains([]string{"skip", "queue", "parallel"}, s.Overlap) || !slices.Contains([]string{"skip", "once", "all"}, s.Missed) {
		return s, ErrInvalid
	}
	if s.Overlap != "parallel" {
		s.Parallelism = 1
	}
	if s.Parallelism < 1 || s.Parallelism > e.maximum {
		return s, ErrInvalid
	}
	switch s.Kind {
	case "cron":
		s.At, s.IntervalSeconds = 0, 0
	case "once":
		s.Expression, s.IntervalSeconds = "", 0
	case "interval":
		s.Expression, s.At = "", 0
	}
	s.Expression = strings.TrimSpace(s.Expression)
	next, err := rule(s)
	if err != nil {
		return s, err
	}
	if _, err = e.guard(ctx, tx); err != nil {
		return s, err
	}
	cur, err := e.schedule(ctx, tx, key)
	fresh := errors.Is(err, sql.ErrNoRows)
	if err != nil && !fresh {
		return s, err
	}
	if s.Revision != cur.Revision {
		return s, ErrConflict
	}
	s.LastAt, s.Skipped, s.Revision = cur.LastAt, cur.Skipped, cur.Revision+1
	s.NextAt = 0
	if s.Enabled {
		s.NextAt = next(e.now().Unix())
		if s.NextAt == 0 {
			return s, ErrInvalid
		}
	}
	if fresh {
		if _, err = tx.ExecContext(ctx, "INSERT INTO kit_job_schedules(schedule_key,next_at,payload) VALUES(?,?,?)", key, s.NextAt, encode(s)); err != nil {
			return s, err
		}
		return s, change(ctx, tx)
	}
	return s, storeSchedule(ctx, tx, s)
}

func (e *Engine) DeleteSchedule(ctx context.Context, tx *sql.Tx, key string, revision int64) error {
	if _, err := e.guard(ctx, tx); err != nil {
		return err
	}
	cur, err := e.schedule(ctx, tx, key)
	if err != nil {
		return err
	}
	if cur.Revision != revision {
		return ErrConflict
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM kit_job_schedules WHERE schedule_key=?", key); err != nil {
		return err
	}
	return change(ctx, tx)
}

func (e *Engine) Trigger(ctx context.Context, tx *sql.Tx, key string, in p.JobTrigger, actor string) (p.JobItem, error) {
	if !validID(in.IdempotencyKey) || actor == "" {
		return p.JobItem{}, ErrInvalid
	}
	if _, err := e.guard(ctx, tx); err != nil {
		return p.JobItem{}, err
	}
	s, err := e.schedule(ctx, tx, key)
	if err != nil {
		return p.JobItem{}, err
	}
	if s.Revision != in.Revision || !s.Enabled {
		return p.JobItem{}, ErrConflict
	}
	if e.validate(&s.Spec) != nil {
		return p.JobItem{}, ErrInvalid
	}
	return e.insert(ctx, tx, submission{JobSubmit: p.JobSubmit{Spec: s.Spec, IdempotencyKey: in.IdempotencyKey}, Actor: actor, Source: "manual", Schedule: key, Parallelism: s.Parallelism, SkipBusy: s.Overlap == "skip"}, e.now().Unix())
}

func busySchedule(ctx context.Context, tx *sql.Tx, key string) (bool, error) {
	var count int
	err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_job_queue WHERE schedule_key=? AND state IN ('queued','running','pausing','paused','cancelling')", key).Scan(&count)
	return count != 0, err
}

// 每轮最多补发 8 次错过的触发点，避免长时间停机后一个计划占满整轮调度。
func (e *Engine) scheduleDue(ctx context.Context, tx *sql.Tx, now int64) error {
	rows, err := storage.List(ctx, tx, "SELECT payload FROM kit_job_schedules WHERE next_at>0 AND next_at<=? ORDER BY next_at,schedule_key LIMIT 16"+e.lock, []any{now}, scanJSON[p.JobSchedule])
	if err != nil {
		return err
	}
	for _, s := range rows {
		next, err := rule(s)
		if err != nil {
			return err
		}
		for i := 0; i < 8 && s.NextAt > 0 && s.NextAt <= now; i++ {
			due := s.NextAt
			missed := due < now-5
			skip := missed && s.Missed == "skip"
			if !skip && s.Overlap == "skip" {
				skip, err = busySchedule(ctx, tx, s.Key)
				if err != nil {
					return err
				}
			}
			if skip {
				s.Skipped++
			} else {
				input := submission{JobSubmit: p.JobSubmit{Spec: s.Spec, IdempotencyKey: strconv.FormatInt(due, 10)}, Source: "schedule", Schedule: s.Key, ScheduleAt: due, Parallelism: s.Parallelism}
				if _, err = e.insert(ctx, tx, input, now); err != nil {
					return err
				}
				s.LastAt = due
			}
			s.NextAt = next(due)
			if s.Missed != "all" && s.NextAt > 0 && s.NextAt <= now {
				if s.Kind == "interval" {
					// 固定间隔保留原始相位，不随处理时长漂移。
					n := (now-s.NextAt)/s.IntervalSeconds + 1
					s.Skipped += n
					s.NextAt += n * s.IntervalSeconds
				} else {
					s.Skipped++
					s.NextAt = next(now)
				}
			}
		}
		if s.NextAt == 0 {
			s.Enabled = false
		}
		if err = storeSchedule(ctx, tx, s); err != nil {
			return err
		}
	}
	return nil
}
