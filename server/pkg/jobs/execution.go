package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

// Execution 持有本次尝试的租约，外部幂等请求始终使用 Job().ID。
type Execution struct {
	job    p.JobItem
	token  string
	engine *Engine
}

func (x *Execution) Job() p.JobItem { return x.job }

func (x *Execution) Decode(dst any) error {
	return json.Unmarshal([]byte(x.job.Spec.Arguments), dst)
}

func (x *Execution) Progress(ctx context.Context, processed, total int64) error {
	if processed < 0 || total < 0 || total > 0 && processed > total {
		return ErrInvalid
	}
	e := x.engine
	return e.write(ctx, func(tx *sql.Tx) error {
		r, err := e.owner(ctx, tx, x.job.ID, x.token)
		if err != nil {
			return err
		}
		if r.State != Running {
			return context.Canceled
		}
		r.Processed, r.Total = processed, total
		if err = writeAttempt(ctx, tx, r.ID, r.attempt(0, Running, false)); err != nil {
			return err
		}
		// 进度只刷新列表，不使操作者最新看到的控制版本失效。
		if _, err = tx.ExecContext(ctx, "UPDATE kit_job_queue SET payload=? WHERE id=?", encode(r), r.ID); err != nil {
			return err
		}
		return change(ctx, tx)
	})
}

// Once 在本库的同一短事务中写业务结果和去重标记；禁止在 fn 内等待网络或递归调用队列。
// 外部服务应使用业务方支持的幂等键，并遵守任务的取消信号。
func (x *Execution) Once(ctx context.Context, key string, fn func(*sql.Tx) error) error {
	if fn == nil || !validID(key) {
		return ErrInvalid
	}
	e := x.engine
	return e.write(ctx, func(tx *sql.Tx) error {
		r, err := e.owner(ctx, tx, x.job.ID, x.token)
		if err != nil {
			return err
		}
		if r.State != Running {
			return context.Canceled
		}
		var exists int
		err = tx.QueryRowContext(ctx, "SELECT 1 FROM kit_job_effects WHERE job_id=? AND effect_key=?", r.ID, key).Scan(&exists)
		if err == nil {
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err = fn(tx); err != nil {
			return err
		}
		if e.now().Unix() >= r.LeaseUntil {
			return ErrLease
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO kit_job_effects(job_id,effect_key) VALUES(?,?)", r.ID, key)
		return err
	})
}
