package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/events"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const eventTrackingSchema = `CREATE TABLE kit_event_origins (
 event_id VARCHAR(64) PRIMARY KEY, source_id VARCHAR(96) NOT NULL, traceparent VARCHAR(55) NOT NULL,
 FOREIGN KEY(event_id) REFERENCES kit_events(id) ON DELETE CASCADE
);
CREATE INDEX kit_event_sources ON kit_event_origins(source_id);
CREATE TABLE kit_event_attempts (
 id VARCHAR(64) PRIMARY KEY, delivery_id VARCHAR(64) NOT NULL, attempt_no INTEGER NOT NULL, result VARCHAR(24) NOT NULL,
 status_code INTEGER NOT NULL,elapsed_ms BIGINT NOT NULL, created_at BIGINT NOT NULL,job_id VARCHAR(64) NOT NULL,
 FOREIGN KEY(delivery_id) REFERENCES kit_event_deliveries(id) ON DELETE CASCADE
);
CREATE INDEX kit_event_attempt_order ON kit_event_attempts(delivery_id,attempt_no);
CREATE TABLE kit_event_jobs (
 binding_key VARCHAR(64) PRIMARY KEY, event_name VARCHAR(128) NOT NULL,event_version INTEGER NOT NULL,enabled INTEGER NOT NULL,
 revision BIGINT NOT NULL,payload TEXT NOT NULL
);
CREATE INDEX kit_event_jobs_event ON kit_event_jobs(event_name,enabled);`

func (x *eventRuntime) source(name string) string {
	if owner := x.owners[name]; owner != "" {
		return "plugin/" + owner
	}
	if key := moduleByOp[name]; key != "" {
		return key
	}
	if strings.HasPrefix(name, "Workflow") {
		return "workflow"
	}
	return "system"
}

func scanEventJob(r scanner) (v p.EventJob, err error) {
	var raw string
	if err = r.Scan(&v.Key, &v.Event, &v.Version, &v.Enabled, &v.Revision, &raw); err == nil {
		err = json.Unmarshal([]byte(raw), &v.Spec)
	}
	return
}

func saveEventJob(c *request, in p.EventJob) (p.EventJob, error) {
	if err := c.confirmedLogin(); err != nil {
		return p.EventJob{}, err
	}
	if !validKey(in.Key) || !opName.MatchString(in.Event) || in.Revision < 0 || in.Version < 1 || in.Version > 9999 || in.Revision == 0 && !in.Enabled {
		return p.EventJob{}, bad("binding")
	}
	return jobMutation(c, in.Key, func(tx *sql.Tx) (p.EventJob, error) {
		q := c.s.Jobs()
		if q == nil || !c.allowed("jobs.manage") || !c.allowed("jobs.execute") {
			return p.EventJob{}, denied
		}
		var result sql.Result
		var err error
		if !in.Enabled {
			// 允许在事件类型或任务方法已下线后仍然停用规则。忽略请求中附带的参数。
			result, err = tx.ExecContext(c.ctx(), "UPDATE kit_event_jobs SET enabled=0,revision=revision+1 WHERE binding_key=? AND event_name=? AND revision=?", in.Key, in.Event, in.Revision)
		} else {
			if c.s.events().definitions[in.Event].Version != in.Version {
				return p.EventJob{}, bad("version")
			}
			if err = q.Validate(in.Spec); err != nil {
				return p.EventJob{}, err
			}
			if in.Revision == 0 {
				result, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_event_jobs VALUES(?,?,?,1,1,?)", in.Key, in.Event, in.Version, encoded(in.Spec))
			} else {
				result, err = tx.ExecContext(c.ctx(), "UPDATE kit_event_jobs SET enabled=1,event_version=?,payload=?,revision=revision+1 WHERE binding_key=? AND event_name=? AND revision=?", in.Version, encoded(in.Spec), in.Key, in.Event, in.Revision)
			}
		}
		if err = revisionUpdated(result, err); err != nil {
			return p.EventJob{}, err
		}
		return scanEventJob(tx.QueryRowContext(c.ctx(), "SELECT binding_key,event_name,event_version,enabled,revision,payload FROM kit_event_jobs WHERE binding_key=?", in.Key))
	})
}

func insertEventAttempt(ctx context.Context, tx *sql.Tx, id string, entry p.EventAttempt) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO kit_event_attempts VALUES(?,?,?,?,?,?,?,?)", identity.ID(), id, entry.Number, entry.Result, entry.Status, entry.DurationMs, entry.CreatedAt, entry.JobID)
	return err
}

func eventAttempts(c *request, in p.Page) (out p.EventAttempts, err error) {
	out.Items, out.Total, err = page(c, in, `SELECT id,attempt_no,result,status_code,elapsed_ms,created_at,job_id FROM kit_event_attempts WHERE delivery_id=?
 ORDER BY attempt_no DESC,CASE WHEN result='retry' THEN 0 ELSE 1 END,id`, []any{c.path("id")}, func(r scanner) (v p.EventAttempt, e error) {
		e = r.Scan(&v.ID, &v.Number, &v.Result, &v.Status, &v.DurationMs, &v.CreatedAt, &v.JobID)
		return
	})
	return
}

func (s *Server) fireJob(ctx context.Context, tx *sql.Tx, e events.Event, id, key string, revision int64, entry *p.EventAttempt) error {
	rule, err := scanEventJob(tx.QueryRowContext(ctx, "SELECT binding_key,event_name,event_version,enabled,revision,payload FROM kit_event_jobs WHERE binding_key=?"+lockRow(s.db), key))
	if errors.Is(err, sql.ErrNoRows) || err == nil && (!rule.Enabled || rule.Revision != revision || rule.Event != e.Name || rule.Version != e.Version) {
		entry.Result = "skipped"
		return nil
	}
	if err != nil {
		return err
	}
	if s.Jobs() == nil {
		return events.ErrInvalid
	}
	item, err := s.Jobs().EventTx(ctx, tx, rule.Spec, e.Name, e.ID, id, e.ResourceID, e.Version)
	if err == nil {
		entry.JobID = item.ID
	}
	return err
}

// 先锁定消费记录，再调用只使用本地事务的处理函数。提交后、确认发件箱前的重复投递不再执行业务。
func (s *Server) recordAttempt(ctx context.Context, id string, start time.Time, entry p.EventAttempt, run func(*sql.Tx, *p.EventAttempt) error) error {
	return storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		var outcome string
		err := tx.QueryRowContext(ctx, "SELECT outcome,attempts FROM kit_event_deliveries WHERE id=?"+lockRow(s.db), id).Scan(&outcome, &entry.Number)
		if err != nil || outcome != "" {
			return err
		}
		if run != nil {
			if err = run(tx, &entry); err != nil {
				return err
			}
		}
		if entry.Result == "sent" || entry.Result == "skipped" {
			outcome = entry.Result
		}
		entry.CreatedAt = s.now()
		entry.DurationMs = time.Since(start).Milliseconds()
		entry.Number++
		if _, err = tx.ExecContext(ctx, "UPDATE kit_event_deliveries SET last_at=?,attempts=?,status_code=?,outcome=? WHERE id=?", entry.CreatedAt, entry.Number, entry.Status, outcome, id); err != nil {
			return err
		}
		return insertEventAttempt(ctx, tx, id, entry)
	})
}
