package platform

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"sync/atomic"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/secret"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const retentionSchema = `CREATE TABLE kit_record_policies(
 kind VARCHAR(24) PRIMARY KEY,age_days INTEGER NOT NULL,keep_days INTEGER NOT NULL,automatic INTEGER NOT NULL,
 revision BIGINT NOT NULL,next_run BIGINT NOT NULL,last_run BIGINT NOT NULL,last_state VARCHAR(32) NOT NULL,editor VARCHAR(128) NOT NULL
);
CREATE TABLE kit_record_archive(
 id VARCHAR(64) PRIMARY KEY,kind VARCHAR(24) NOT NULL,object_id VARCHAR(64) NOT NULL,version_no BIGINT NOT NULL,
 updated_at BIGINT NOT NULL,captured_at BIGINT NOT NULL,expires_at BIGINT NOT NULL,purged_at BIGINT NOT NULL,
 UNIQUE(kind,object_id,version_no)
);
CREATE INDEX kit_record_expiry ON kit_record_archive(purged_at,expires_at);
CREATE INDEX kit_record_captured ON kit_record_archive(captured_at,id);
CREATE TABLE kit_record_parts(
 archive_id VARCHAR(64) NOT NULL,part_no INTEGER NOT NULL,body TEXT NOT NULL,PRIMARY KEY(archive_id,part_no),
 FOREIGN KEY(archive_id) REFERENCES kit_record_archive(id) ON DELETE CASCADE
);`
const policyCols = "kind,automatic,age_days,keep_days,revision,last_run,last_state,next_run"

type retentionRuntime struct {
	box  *secret.Box
	next atomic.Int64
}

func setupRetention(ctx context.Context, s *Server) error {
	x, err := secret.New(s.auth.Secret, "kit.business-archive.v1")
	if err != nil {
		return err
	}
	if err = migrateModule(ctx, s, "recycle", recycleSchema, retentionSchema); err == nil {
		s.modules["recycle"] = &retentionRuntime{box: x}
	}
	return err
}
func (s *Server) retention() *retentionRuntime { return s.modules["recycle"].(*retentionRuntime) }
func (s *Server) canArchive(kind string) bool {
	return kind == "ticket" && s.cfg.active["tickets"] || kind == "article" && s.cfg.active["articles"]
}
func (s *Server) readRetention(ctx context.Context, db reader, kind string) (v p.RetentionStatus, e error) {
	if kind != "ticket" && kind != "article" {
		return v, bad("kind")
	}
	v.Available = s.canArchive(kind)
	e = db.QueryRowContext(ctx, "SELECT "+policyCols+" FROM kit_record_policies WHERE kind=?", kind).Scan(&v.Kind, &v.Automatic, &v.AgeDays, &v.KeepDays, &v.Revision, &v.LastRun, &v.LastState, &v.NextRun)
	if errors.Is(e, sql.ErrNoRows) {
		v.RetentionRule = p.RetentionRule{Kind: kind, AgeDays: 90}
		e = nil
	}
	return
}
func retentionRules(c *request, _ p.Empty) (out p.RetentionRules, err error) {
	out.Items = []p.RetentionStatus{}
	for _, kind := range []string{"ticket", "article"} {
		v, e := c.s.readRetention(c.ctx(), c.s.db, kind)
		if e != nil {
			return out, e
		}
		if v.Available || v.Revision > 0 {
			out.Items = append(out.Items, v)
		}
	}
	if len(out.Items) == 0 {
		err = c.s.db.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_record_archive WHERE purged_at=0 AND (expires_at=0 OR expires_at>?))", c.now()).Scan(&out.HasArchives)
	}
	return out, err
}
func setRetention(c *request, in p.RetentionRule) (p.RetentionStatus, error) {
	if c.path("kind") != in.Kind || !c.s.canArchive(in.Kind) || in.Revision < 0 || in.AgeDays < 0 || in.AgeDays > 3650 || in.KeepDays < 0 || in.KeepDays > 36500 {
		return p.RetentionStatus{}, bad("rule")
	}
	var next int64
	if in.Automatic {
		next = c.now()
	}
	out, err := mutate(c, in, in.Kind, func(tx *sql.Tx) (p.RetentionStatus, error) {
		var e error
		if in.Revision == 0 {
			e = revisionUpdated(tx.ExecContext(c.ctx(), `INSERT INTO kit_record_policies(kind,automatic,age_days,keep_days,revision,last_run,last_state,next_run,editor) VALUES(?,?,?,?,1,0,'',?,?)`, in.Kind, in.Automatic, in.AgeDays, in.KeepDays, next, c.login.UserID))
		} else {
			e = revisionUpdated(tx.ExecContext(c.ctx(), `UPDATE kit_record_policies SET automatic=?,age_days=?,keep_days=?,revision=revision+1,next_run=?,editor=? WHERE kind=? AND revision=?`, in.Automatic, in.AgeDays, in.KeepDays, next, c.login.UserID, in.Kind, in.Revision))
		}
		if e != nil {
			return p.RetentionStatus{}, e
		}
		return c.s.readRetention(c.ctx(), tx, in.Kind)
	})
	if err == nil {
		c.s.retention().next.Store(0)
		c.s.Wake()
	}
	return out, err
}

const archivePageSize = 10

func (s *Server) planArchive(ctx context.Context, db reader, in p.ArchiveRange, rule p.RetentionRule) (out p.ArchivePreview, err error) {
	if !s.canArchive(in.Kind) || in.Kind != rule.Kind || in.From < 0 || in.Until < 0 || in.Until != 0 && in.From >= in.Until {
		return out, bad("range")
	}
	q := `SELECT a.id,a.subject,a.updated_at,a.revision FROM kit_tickets a WHERE a.state='closed'`
	if in.Kind == "article" {
		q = `SELECT a.id,v.title,a.updated_at,a.revision FROM kit_articles a JOIN kit_article_versions v ON a.id=v.article_id AND v.version_no=a.revision WHERE a.state='archived' AND a.live_revision=0`
	}
	end := s.now() - int64(rule.AgeDays)*86400 + 1
	if in.Until != 0 && in.Until < end {
		end = in.Until
	}
	q += ` AND a.updated_at>=? AND a.updated_at<? AND NOT EXISTS(
 SELECT 1 FROM kit_record_archive h WHERE h.kind=? AND h.object_id=a.id AND h.version_no=a.revision)
 ORDER BY a.updated_at,a.id LIMIT ?`
	out.Items, err = storage.List(ctx, db, q, []any{in.From, end, in.Kind, archivePageSize + 1}, func(row scanner) (v p.ArchiveCandidate, e error) {
		e = row.Scan(&v.ObjectID, &v.Title, &v.Updated, &v.Revision)
		return
	})
	if err != nil {
		return
	}
	if len(out.Items) > archivePageSize {
		out.More = true
		out.Items = out.Items[:archivePageSize]
	}
	if len(out.Items) > 0 {
		out.Proof = identity.MAC(s.auth.Secret, "kit.retention.selection:"+encoded([]any{in, rule, out.Items}))
	}
	return
}
func previewBusinessArchive(c *request, in p.ArchiveRange) (p.ArchivePreview, error) {
	rule, e := c.s.readRetention(c.ctx(), c.s.db, in.Kind)
	if e != nil {
		return p.ArchivePreview{}, e
	}
	return c.s.planArchive(c.ctx(), c.s.db, in, rule.RetentionRule)
}
func archiveRecords(c *request, in p.ArchiveSelection) (p.ArchiveResult, error) {
	if in.Proof == "" {
		return p.ArchiveResult{}, bad("proof")
	}
	return mutate(c, in, in.Kind, func(tx *sql.Tx) (p.ArchiveResult, error) {
		rule, e := c.s.readRetention(c.ctx(), tx, in.Kind)
		if e != nil {
			return p.ArchiveResult{}, e
		}
		return c.s.captureRecords(c.ctx(), tx, in.ArchiveRange, rule.RetentionRule, in.Proof)
	})
}
func (s *Server) captureRecords(ctx context.Context, tx *sql.Tx, in p.ArchiveRange, rule p.RetentionRule, proof string) (out p.ArchiveResult, err error) {
	plan, e := s.planArchive(ctx, tx, in, rule)
	if e != nil {
		return out, e
	}
	if proof != "" && !hmac.Equal([]byte(proof), []byte(plan.Proof)) {
		return out, fail(409, "archive_changed", "归档范围已变化，请重新预览")
	}
	now := s.now()
	for _, v := range plan.Items {
		record := p.BusinessRecord{ID: identity.ID(), ObjectID: v.ObjectID, Revision: v.Revision, Kind: in.Kind, Updated: v.Updated, Captured: now}
		if rule.KeepDays > 0 {
			record.Expires = now + int64(rule.KeepDays)*86400
		}
		if e = s.captureSnapshot(ctx, tx, record, v.Title); e != nil {
			return p.ArchiveResult{}, e
		}
		out.Count++
	}
	out.More = plan.More
	return out, nil
}
