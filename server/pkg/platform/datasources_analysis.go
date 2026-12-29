package platform

import (
	"context"
	"database/sql"
	"strings"
	"time"

	ds "github.com/Awuqing/YiSurKit/server/pkg/datasources"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const sourceAnalysisSchema = `ALTER TABLE kit_source_runs ADD COLUMN operation VARCHAR(128) NOT NULL DEFAULT '';
ALTER TABLE kit_source_runs ADD COLUMN request_id VARCHAR(128) NOT NULL DEFAULT '';
CREATE INDEX kit_source_run_dataset ON kit_source_runs(set_key,created_at);
CREATE TABLE kit_number_rules(
 rule_key VARCHAR(40) PRIMARY KEY,sequence_id VARCHAR(40) NOT NULL UNIQUE,display_name VARCHAR(128) NOT NULL,
 prefix_text VARCHAR(32) NOT NULL,with_date INTEGER NOT NULL,width_n INTEGER NOT NULL,enabled INTEGER NOT NULL,revision BIGINT NOT NULL
);`

const sourceRunSQL = `SELECT id,node_key,set_key,purpose,state,row_count_n,elapsed_ms,created_at,actor_id,operation,request_id FROM kit_source_runs`

func scanRunLog(r scanner) (v p.SourceRun, e error) {
	e = r.Scan(&v.ID, &v.Node, &v.Dataset, &v.Purpose, &v.State, &v.Count, &v.DurationMs, &v.CreatedAt, &v.Actor, &v.Operation, &v.RequestID)
	return
}
func sourceTrends(c *request, in p.SourceTrendQuery) (out p.SourceTrends, err error) {
	if in.Dataset != "" && !ds.Alias(in.Dataset) {
		return out, bad("dataset")
	}
	if in.Days < 1 || in.Days > 90 || in.Threshold < 1 || in.Threshold > 60000 {
		return out, bad("range")
	}
	step := int64(86400)
	n := in.Days
	if in.Days == 1 {
		step = 3600
		n = 24
	}
	now := c.now()
	start := now/step*step - int64(n-1)*step
	frame := "(created_at - (created_at % 86400))"
	if step == 3600 {
		frame = "(created_at - (created_at % 3600))"
	}
	where := " WHERE created_at>=? AND created_at<=?"
	args := []any{start, now}
	if in.Dataset != "" {
		where += " AND set_key=?"
		args = append(args, in.Dataset)
	}
	rows, e := storage.List(c.ctx(), c.s.db, "SELECT "+frame+`,COUNT(*),SUM(CASE WHEN state='hit' THEN 1 ELSE 0 END),SUM(CASE WHEN state='error' THEN 1 ELSE 0 END),
 SUM(CASE WHEN elapsed_ms>=? THEN 1 ELSE 0 END),SUM(elapsed_ms),MAX(elapsed_ms) FROM kit_source_runs`+where+" GROUP BY "+frame, append([]any{in.Threshold}, args...), func(r scanner) (v p.SourceTrendPoint, e error) {
		e = r.Scan(&v.Start, &v.Calls, &v.Hits, &v.Failed, &v.Slow, &v.TotalMs, &v.MaxMs)
		return
	})
	if e != nil {
		return out, e
	}
	out.Points = make([]p.SourceTrendPoint, n)
	for i := range out.Points {
		out.Points[i].Start = start + int64(i)*step
	}
	for _, v := range rows {
		out.Points[(v.Start-start)/step] = v
	}
	out.Slow, out.Total, err = page(c, in.Page, sourceRunSQL+where+" AND elapsed_ms>=? ORDER BY elapsed_ms DESC,created_at DESC,id", append(args, in.Threshold), scanRunLog)
	if err != nil {
		return out, err
	}
	out.System = []p.SlowCall{}
	if info, ok := storage.QueryStats(c.s.db); ok {
		out.Errors = info.Failed
		out.ConnectionsLost = info.ConnectionErrors
		for _, v := range storage.SlowQueries(c.s.db) {
			out.System = append(out.System, p.SlowCall{Operation: v.Source, Started: v.Started.Unix(), DurationMs: v.Duration.Milliseconds(), Failed: v.Failed})
		}
	}
	return out, nil
}

const sequenceQuery = `SELECT r.rule_key,r.display_name,r.prefix_text,r.with_date,r.width_n,r.enabled,r.revision,
 EXISTS(SELECT 1 FROM kit_source_sequences v WHERE v.sequence_key=r.sequence_id)
 FROM kit_number_rules r`

func scanSequence(row scanner) (v p.SequenceRule, e error) {
	e = row.Scan(&v.Key, &v.Name, &v.Prefix, &v.WithDate, &v.Width, &v.Enabled, &v.Revision, &v.Issued)
	return
}
func sequenceRules(c *request, in p.Page) (out p.SequenceRules, err error) {
	out.Items, out.Total, err = page(c, in, sequenceQuery+" ORDER BY r.rule_key", nil, scanSequence)
	return
}
func sequence(v p.SequenceRule) ds.NumberRule {
	return ds.NumberRule{Key: "ui_" + v.Key, Prefix: v.Prefix, WithDate: v.WithDate, Width: v.Width}
}
func saveSequence(c *request, in p.SequenceRule) (p.SequenceRule, error) {
	in.Name = strings.TrimSpace(in.Name)
	rule := sequence(in)
	if !ds.Alias(in.Key) || c.path("key") != in.Key || !rule.Valid() || !textOK(in.Name, 80) || in.Revision < 0 {
		return in, bad("sequence")
	}
	return mutate(c, in, in.Key, func(tx *sql.Tx) (p.SequenceRule, error) {
		var err error
		if in.Revision == 0 {
			err = revisionUpdated(tx.ExecContext(c.ctx(), `INSERT INTO kit_number_rules(rule_key,sequence_id,display_name,prefix_text,with_date,width_n,enabled,revision) VALUES(?,?,?,?,?,?,?,1)`, in.Key, rule.Key, in.Name, in.Prefix, in.WithDate, in.Width, in.Enabled))
		} else {
			old, e := scanSequence(tx.QueryRowContext(c.ctx(), sequenceQuery+" WHERE r.rule_key=?"+lockRow(c.s.db), in.Key))
			if e != nil {
				return in, e
			}
			if old.Issued && sequence(old) != rule {
				return in, fail(409, "number_issued", "编号已使用，请新建规则调整格式")
			}
			err = revisionUpdated(tx.ExecContext(c.ctx(), `UPDATE kit_number_rules SET display_name=?,prefix_text=?,with_date=?,width_n=?,enabled=?,revision=revision+1 WHERE rule_key=? AND revision=?`, in.Name, in.Prefix, in.WithDate, in.Width, in.Enabled, in.Key, in.Revision))
		}
		if err != nil {
			return in, err
		}
		return scanSequence(tx.QueryRowContext(c.ctx(), sequenceQuery+" WHERE r.rule_key=?", in.Key))
	})
}

// 使用与业务写入相同的事务。停用、格式修改和分配按规则行串行执行。
func (s *Server) nextNumber(ctx context.Context, tx *sql.Tx, key string) (string, error) {
	return s.issueSequence(ctx, tx, key, 0)
}
func (s *Server) issueSequence(ctx context.Context, tx *sql.Tx, key string, revision int64) (string, error) {
	if !s.cfg.active["datasources"] || tx == nil || !ds.Alias(key) {
		return "", bad("rule")
	}
	v, e := scanSequence(tx.QueryRowContext(ctx, sequenceQuery+" WHERE r.rule_key=?"+lockRow(s.db), key))
	if e != nil {
		return "", e
	}
	if !v.Enabled {
		return "", fail(409, "number_disabled", "该编号规则已停用")
	}
	if revision != 0 && revision != v.Revision {
		return "", identity.ErrRevision
	}
	return ds.NextNumber(ctx, tx, storage.DialectFor(s.db), sequence(v), time.Unix(s.now(), 0))
}
func issueNumber(c *request, in p.Revision) (out p.SequenceValue, err error) {
	key := c.path("key")
	if in.Revision < 1 || !ds.Alias(key) {
		return out, bad("rule")
	}
	out.Number, err = c.s.auth.Once(c.ctx(), c.session.User.ID, "number."+key, c.r.Header.Get("Idempotency-Key"), in, func(tx *sql.Tx) (string, error) {
		if e := c.authenticate(tx); e != nil {
			return "", e
		}
		v, e := c.s.issueSequence(c.ctx(), tx, key, in.Revision)
		if e != nil {
			return "", e
		}
		return v, c.audit(tx, c.login.UserID, key)
	})
	return
}
