package platform

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 原始访问和操作日志各批量读取一次。只将结果的认证摘要与审计记录比较。
func (x *auditRuntime) checkSources(ctx context.Context, db reader, batch []auditRow) error {
	for _, access := range []bool{true, false} {
		args := []any{}
		tags := map[string]string{}
		for _, r := range batch {
			if (r.Event.Kind == "access" || r.Event.Kind == "login") == access {
				args = append(args, r.SourceID)
				tags[r.SourceID] = r.SourceTag
			}
		}
		if len(args) == 0 {
			continue
		}
		q := "SELECT id,actor_id,action,resource_id,result,request_id,created_at FROM audit_logs WHERE id IN (?"
		if access {
			q = `SELECT id,request_id,trace_id,operation,method,pattern,actor_id,source_addr,status_code,elapsed_ms,bytes_sent,created_at,error_code,bytes_received,application_id,credential_id FROM kit_access_log WHERE id IN (?`
		}
		rows, err := db.QueryContext(ctx, q+strings.Repeat(",?", len(args)-1)+")", args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, tag string
			if access {
				var a p.AccessLog
				err = rows.Scan(&a.ID, &a.RequestID, &a.TraceID, &a.Action, &a.Method, &a.Path, &a.Actor, &a.Source, &a.Status, &a.Elapsed, &a.Bytes, &a.CreatedAt, &a.Error, &a.Received, &a.Application, &a.Credential)
				id, tag = a.ID, x.accessTag(a)
			} else {
				var actor, op, resource, result, request string
				var at int64
				err = rows.Scan(&id, &actor, &op, &resource, &result, &request, &at)
				tag = x.operationTag(id, actor, op, resource, result, request, at)
			}
			if err != nil || !sameSeal(tag, tags[id]) {
				rows.Close()
				return invalidAudit
			}
			delete(tags, id)
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if len(tags) != 0 {
			return invalidAudit
		}
	}
	return nil
}
func (x *auditRuntime) chainSlice(ctx context.Context, db reader, start, end int64, previous string) ([]auditRow, error) {
	rows, err := storage.List(ctx, db, auditStreamSQL+" WHERE seq>=? AND seq<=? ORDER BY seq", []any{start, end}, x.scan)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 || int64(len(rows)) != end-start+1 {
		return nil, invalidAudit
	}
	for i, r := range rows {
		if r.Event.Sequence != start+int64(i) || !sameSeal(r.Prior, previous) {
			return nil, invalidAudit
		}
		previous = r.MAC
	}
	return rows, nil
}
func verifyAudit(c *request, in p.AuditCheckpoint) (out p.AuditVerification, err error) {
	if in.Sequence < 0 || len(in.Proof) > 64 || (in.Sequence == 0) != (in.Proof == "") {
		return out, bad("checkpoint")
	}
	x := c.s.auditor()
	if !x.verify.TryLock() {
		return out, limited
	}
	defer x.verify.Unlock()
	x.gateway.flush(c.ctx(), 4096)
	options := &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}
	if storage.DialectFor(x.db) == storage.SQLite {
		options.Isolation = sql.LevelDefault
	}
	tx, err := x.db.BeginTx(c.ctx(), options)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	out.Reason = "head"
	h, err := x.readHead(c.ctx(), tx, false)
	if errors.Is(err, invalidAudit) || errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	var count int64
	if err = tx.QueryRowContext(c.ctx(), "SELECT COUNT(*) FROM kit_audit_events").Scan(&count); err != nil {
		return out, err
	}
	if count != h.Latest.Sequence {
		return out, nil
	}
	if in.Sequence > count {
		out.Reason = "checkpoint"
		return out, nil
	}
	prev := ""
	for first := int64(1); first <= count; first += 200 {
		out.Reason = "chain"
		rows, e := x.chainSlice(c.ctx(), tx, first, min(first+199, count), prev)
		if errors.Is(e, invalidAudit) {
			return out, nil
		}
		if e != nil {
			return out, e
		}
		for _, r := range rows {
			if r.Event.Sequence == in.Sequence && !sameSeal(in.Proof, r.MAC) {
				out.Reason = "checkpoint"
				return out, nil
			}
			prev = r.MAC
		}
		out.Reason = "source"
		e = x.checkSources(c.ctx(), tx, rows)
		if errors.Is(e, invalidAudit) {
			return out, nil
		}
		if e != nil {
			return out, e
		}
		out.Checked += int64(len(rows))
	}
	if !sameSeal(prev, h.Latest.Proof) {
		out.Reason = "chain"
		return out, nil
	}
	out.Reason = "archive"
	var archives int64
	if err = tx.QueryRowContext(c.ctx(), "SELECT COUNT(*) FROM kit_audit_archives").Scan(&archives); err != nil {
		return out, err
	}
	var last int64
	var prior string
	for {
		archive, e := x.readArchive(c.ctx(), tx, " WHERE last_seq>? ORDER BY last_seq LIMIT 1", last)
		if errors.Is(e, sql.ErrNoRows) {
			break
		}
		if errors.Is(e, invalidAudit) {
			return out, nil
		}
		if e != nil {
			return out, e
		}
		if archive.info.First != last+1 || archive.info.Last < archive.info.First || !sameSeal(archive.previous, prior) {
			return out, nil
		}
		last, prior = archive.info.Last, archive.info.Signature
		out.Archives++
	}
	if archives != out.Archives || last != h.Archived || last > count || !sameSeal(prior, h.ArchiveMAC) {
		return out, nil
	}
	out.Latest, out.Valid, out.Reason = h.Latest, true, ""
	return out, nil
}
