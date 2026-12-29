package platform

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/jobs"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// TaskHandler 的周期只在首次注册时生效，运行后可通过管理接口修改。
// Run 需遵守 context 截止时间，外部副作用应可幂等重试。
type TaskHandler struct {
	// Async 显式允许任务中心调用此方法。只设置 Async 时不创建旧版周期任务。
	Async           *jobs.Method
	IntervalSeconds int64
	Run             func(context.Context) (int, error)
}

func intervalOK(n int64) bool { return n >= 5 && n <= 30*86400 }
func (s *Server) registerTasks(ctx context.Context) error {
	return storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		for key, task := range s.cfg.Tasks {
			if task.Async != nil && task.Run == nil && task.IntervalSeconds == 0 {
				continue
			}
			if !validKey(key) || key == "cleanup" || !intervalOK(task.IntervalSeconds) || task.Run == nil {
				return errors.New("自定义任务名称、周期或执行器无效")
			}
			suffix := ` ON CONFLICT("key") DO NOTHING`
			if storage.DialectFor(s.db) == storage.MySQL {
				suffix = ` ON DUPLICATE KEY UPDATE "key"="key"`
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO kit_tasks("key",interval_seconds,enabled,next_at) VALUES(?,?,1,?)`+suffix, key, task.IntervalSeconds, s.now()); err != nil {
				return err
			}
		}
		return nil
	})
}

const taskQuery = `SELECT "key",interval_seconds,enabled,next_at,CASE WHEN run_id<>'' THEN 'running' WHEN enabled=0 THEN 'disabled' ELSE 'idle' END,revision FROM kit_tasks`

func scanTask(row scanner) (v p.Task, err error) {
	err = row.Scan(&v.Key, &v.IntervalSeconds, &v.Enabled, &v.NextAt, &v.State, &v.Revision)
	return
}
func handleTasks(c *request, in p.Page) (v p.Tasks, err error) {
	v.Items, v.Total, err = page(c, in, taskQuery+` ORDER BY "key"`, nil, scanTask)
	return
}
func handleRuns(c *request, in p.Page) (v p.Runs, err error) {
	v.Items, v.Total, err = page(c, in, "SELECT id,task,state,started,ended,processed,error_code FROM kit_runs ORDER BY rowid DESC", nil, func(row scanner) (r p.Run, err error) {
		err = row.Scan(&r.ID, &r.TaskKey, &r.State, &r.StartedAt, &r.EndedAt, &r.Processed, &r.ErrorCode)
		return
	})
	return
}
func handleConfigureTask(c *request, in p.TaskChange) (p.Task, error) {
	if !intervalOK(in.IntervalSeconds) {
		return p.Task{}, bad("intervalSeconds")
	}
	return updateTask(c, in.Revision, &in)
}
func handleSchedule(c *request, in p.Revision) (p.Task, error) {
	return updateTask(c, in.Revision, nil)
}
func updateTask(c *request, rev int64, change *p.TaskChange) (p.Task, error) {
	key := c.path("key")
	return mutate(c, change, key, func(tx *sql.Tx) (p.Task, error) {
		v, err := scanTask(tx.QueryRowContext(c.ctx(), taskQuery+` WHERE "key"=?`+lockRow(c.s.db), key))
		if err != nil {
			return v, err
		}
		if v.Revision != rev {
			return v, conflict
		}
		if change == nil {
			if !v.Enabled || v.State == "running" {
				return v, fail(409, "task_busy", "请先启用任务或等待当前执行结束")
			}
			v.NextAt = c.now()
		} else {
			v.Enabled = change.Enabled
			v.IntervalSeconds = change.IntervalSeconds
			v.NextAt = c.now() + v.IntervalSeconds
		}
		_, err = tx.ExecContext(c.ctx(), `UPDATE kit_tasks SET interval_seconds=?,enabled=CASE WHEN ? THEN 1 ELSE 0 END,next_at=?,revision=revision+1 WHERE "key"=?`, v.IntervalSeconds, v.Enabled, v.NextAt, key)
		if err != nil {
			return v, err
		}
		return scanTask(tx.QueryRowContext(c.ctx(), taskQuery+` WHERE "key"=?`, key))
	})
}

// TaskError 向调用方提供稳定错误，避免把渠道地址、密钥或用户内容记入执行记录。
type TaskError struct{ Key, Code string }

func (e *TaskError) Error() string { return e.Key + ": " + e.Code }

// RunDue 领取一个到期任务。租约内不持有数据库锁，进程中断后可由下次调用接管。
func (s *Server) RunDue(ctx context.Context) (bool, error) {
	var key, prior, id string
	err := storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		now := s.now()
		err := tx.QueryRowContext(ctx, `SELECT "key",run_id FROM kit_tasks WHERE (run_id<>'' AND lease_until<=?) OR (run_id='' AND enabled=1 AND next_at<=?) ORDER BY next_at,"key" LIMIT 1`+lockRow(s.db), now, now).Scan(&key, &prior)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if prior != "" {
			if _, err = tx.ExecContext(ctx, "UPDATE kit_runs SET state='interrupted',error_code='interrupted',ended=? WHERE id=? AND state='running'", now, prior); err != nil {
				return err
			}
		}
		id = random(16)
		result, err := tx.ExecContext(ctx, `UPDATE kit_tasks SET run_id=?,lease_until=?,next_at=?+interval_seconds WHERE "key"=? AND enabled=1`, id, now+60, now, key)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n == 0 {
			id = ""
			_, err = tx.ExecContext(ctx, `UPDATE kit_tasks SET run_id='',lease_until=0 WHERE "key"=?`, key)
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO kit_runs(id,task,state,started) VALUES(?,?,'running',?)", id, key, now)
		return err
	})
	if err != nil || id == "" {
		return false, err
	}
	run, cancel := context.WithTimeout(ctx, 30*time.Second)
	n, runErr := s.runTask(run, key)
	cancel()
	state, code := "success", ""
	if runErr != nil {
		state = "failed"
		switch {
		case errors.Is(runErr, context.Canceled):
			code = "interrupted"
		case errors.Is(runErr, context.DeadlineExceeded):
			code = "deadline_exceeded"
		default:
			code = "task_failed"
		}
	}
	end, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	err = storage.Write(end, s.db, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(end, `UPDATE kit_tasks SET run_id='',lease_until=0 WHERE "key"=? AND run_id=?`, key, id)
		if err != nil {
			return err
		}
		if rows, _ := result.RowsAffected(); rows != 1 {
			return errors.New("任务租约已转移")
		}
		_, err = tx.ExecContext(end, "UPDATE kit_runs SET state=?,ended=?,processed=?,error_code=? WHERE id=?", state, s.now(), n, code, id)
		return err
	})
	if err == nil && code != "" {
		return true, &TaskError{Key: key, Code: code}
	}
	return true, err
}
func (s *Server) runTask(ctx context.Context, key string) (count int, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("任务执行异常")
		}
	}()
	switch key {
	case "cleanup":
		return s.cleanup(ctx)
	default:
		if task, ok := s.cfg.Tasks[key]; ok {
			return task.Run(ctx)
		}
		return 0, errors.New("任务执行器缺失")
	}
}

// RunWorker 由宿主进程启动，退出前等待最后的执行记录写入。
func (s *Server) RunWorker(ctx context.Context) error {
	if queue := s.Jobs(); queue != nil {
		worker, stop := context.WithCancel(ctx)
		ctx = worker
		defer func() { stop(); queue.Wait() }()
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	if s.tenants != nil {
		jobs, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			poll := time.NewTicker(time.Second)
			defer poll.Stop()
			for {
				s.tenants.poll(jobs)
				select {
				case <-jobs.Done():
					return
				case <-poll.C:
				}
			}
		}()
		defer func() { stop(); <-done }()
	}
	for {
		s.runPlugins(ctx)
		var taskErr *TaskError
		if _, err := s.RunDue(ctx); err != nil && ctx.Err() == nil && !errors.As(err, &taskErr) {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		case <-s.wake:
		}
	}
}
func (s *Server) cleanup(ctx context.Context) (int, error) {
	total := 0
	// 嵌入模式保留宿主的会话留存周期，不重复执行身份清理。
	if !s.embedded {
		until := s.now() - 86400
		if err := storage.Write(ctx, s.db, func(tx *sql.Tx) error {
			var err error
			total, err = identity.Prune(ctx, tx, until, until)
			return err
		}); err != nil {
			return 0, err
		}
	}
	if x := s.oxs(); x != nil {
		if _, err := x.prune(ctx); err != nil {
			return total, err
		}
	}
	for i := 0; i < 100; i++ {
		var key string
		err := s.db.QueryRowContext(ctx, "SELECT id FROM kit_removed_files LIMIT 1").Scan(&key)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return total, err
		}
		if err = s.cfg.Files.Delete(ctx, key); err != nil {
			return total, err
		}
		if _, err = s.db.ExecContext(ctx, "DELETE FROM kit_removed_files WHERE id=?", key); err != nil {
			return total, err
		}
		total++
	}
	return total, nil
}
