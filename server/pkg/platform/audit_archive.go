package platform

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func auditStatus(c *request, _ p.Empty) (v p.AuditStatus, err error) {
	x := c.s.auditor()
	h, err := x.readHead(c.ctx(), x.db, false)
	if err != nil {
		return v, err
	}
	v.Latest, v.Plan, v.Archived, v.NextAt = h.Latest, h.Plan, h.Archived, h.NextAt
	v.Dropped, v.SeparateKey = x.gateway.dropped.Load(), x.independent
	err = x.db.QueryRowContext(c.ctx(), "SELECT COUNT(*) FROM kit_audit_archives WHERE expires_at<=?", x.now()).Scan(&v.Expired)
	return
}
func saveAuditPlan(c *request, in p.AuditPlan) (p.AuditPlan, error) {
	if in.RetainDays < 1 || in.RetainDays > 3650 {
		return in, bad("retainDays")
	}
	return mutate(c, nil, "auditplus", func(tx *sql.Tx) (p.AuditPlan, error) {
		x := c.s.auditor()
		h, err := x.readHead(c.ctx(), tx, true)
		if err != nil {
			return in, err
		}
		if h.Plan.Revision != in.Revision {
			return in, conflict
		}
		in.Revision++
		h.Plan = in
		h.NextAt = 0
		if in.Enabled {
			h.NextAt = x.now() + 86400
		}
		return in, x.saveHead(c.ctx(), tx, h)
	})
}

const archiveFields = `id,first_seq,last_seq,created_at,expires_at,digest,prior_mac,signature`

type auditFile struct {
	info              p.AuditArchive
	previous, content string
}

func (x *auditRuntime) archiveSignature(a p.AuditArchive, previous string) string {
	a.Signature = ""
	return x.mac("archive", previous+"/"+encoded(a))
}
func auditDigest(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}
func (x *auditRuntime) scanArchive(row scanner, full bool, extra ...any) (f auditFile, err error) {
	v := &f.info
	fields := []any{&v.ID, &v.First, &v.Last, &v.CreatedAt, &v.ExpiresAt, &v.Digest, &f.previous, &v.Signature}
	if full {
		fields = append(fields, &f.content)
	}
	if err = row.Scan(append(fields, extra...)...); err != nil {
		return
	}
	if !sameSeal(v.Signature, x.archiveSignature(*v, f.previous)) || full && auditDigest(f.content) != v.Digest {
		return f, invalidAudit
	}
	return
}
func (x *auditRuntime) readArchive(ctx context.Context, db reader, where string, arg any) (auditFile, error) {
	return x.scanArchive(db.QueryRowContext(ctx, "SELECT "+archiveFields+",content FROM kit_audit_archives"+where, arg), true)
}
func auditArchives(c *request, in p.Page) (v p.AuditArchives, err error) {
	x := c.s.auditor()
	v.Items, v.Total, err = page(c, in, "SELECT "+archiveFields+" FROM kit_audit_archives ORDER BY first_seq DESC", nil, func(r scanner) (p.AuditArchive, error) {
		f, e := x.scanArchive(r, false)
		return f.info, e
	})
	return
}
func auditLines(rows []auditRow) (string, error) {
	var data strings.Builder
	enc := json.NewEncoder(&data)
	for _, r := range rows {
		if err := enc.Encode(r.Event); err != nil {
			return "", err
		}
		if data.Len() > 4<<20 {
			return "", fail(409, "audit_export_large", "请缩小导出日期或增加筛选条件")
		}
	}
	return data.String(), nil
}
func archiveAudit(c *request, _ p.Empty) (p.AuditArchive, error) {
	c.s.gateway.flush(c.ctx(), 4096)
	id := identity.ID()
	x := c.s.auditor()
	v, err := mutate(c, nil, id, func(tx *sql.Tx) (p.AuditArchive, error) { return x.pack(c.ctx(), tx, id, false) })
	if err == nil {
		_ = x.mirror(c.ctx(), v)
	}
	return v, err
}
func (x *auditRuntime) pack(ctx context.Context, tx *sql.Tx, id string, scheduled bool) (v p.AuditArchive, err error) {
	h, err := x.readHead(ctx, tx, true)
	if err != nil {
		return v, err
	}
	now := x.now()
	if scheduled && (!h.Plan.Enabled || h.NextAt > now) {
		return v, nil
	}
	if h.Archived >= h.Latest.Sequence {
		if !scheduled {
			return v, fail(409, "already_archived", "当前没有新的审计记录")
		}
		h.NextAt = now + 86400
		return v, x.saveHead(ctx, tx, h)
	}
	first, last := h.Archived+1, min(h.Archived+200, h.Latest.Sequence)
	prior := ""
	if h.Archived > 0 {
		prev, e := x.readArchive(ctx, tx, " WHERE last_seq=?", h.Archived)
		if e != nil || !sameSeal(prev.info.Signature, h.ArchiveMAC) {
			return v, invalidAudit
		}
		row, e := x.scan(tx.QueryRowContext(ctx, auditStreamSQL+" WHERE seq=?", h.Archived))
		if e != nil {
			return v, e
		}
		prior = row.MAC
	}
	batch, err := x.chainSlice(ctx, tx, first, last, prior)
	if err != nil {
		return v, err
	}
	if last == h.Latest.Sequence && !sameSeal(batch[len(batch)-1].MAC, h.Latest.Proof) {
		return v, invalidAudit
	}
	if err = x.checkSources(ctx, tx, batch); err != nil {
		return v, err
	}
	content, err := auditLines(batch)
	if err != nil {
		return v, err
	}
	v = p.AuditArchive{ID: id, First: first, Last: last, CreatedAt: now, ExpiresAt: now + int64(h.Plan.RetainDays)*86400, Digest: auditDigest(content)}
	v.Signature = x.archiveSignature(v, h.ArchiveMAC)
	if _, err = tx.ExecContext(ctx, "INSERT INTO kit_audit_archives("+archiveFields+",content) VALUES(?,?,?,?,?,?,?,?,?)", id, first, last, now, v.ExpiresAt, v.Digest, h.ArchiveMAC, v.Signature, content); err != nil {
		return v, err
	}
	h.Archived, h.ArchiveMAC = last, v.Signature
	if scheduled {
		h.NextAt = now + 86400
		if last < h.Latest.Sequence {
			h.NextAt = now + 2
		}
	}
	return v, x.saveHead(ctx, tx, h)
}
func tickAudit(ctx context.Context, s *Server) {
	x := s.auditor()
	_ = x.securityDigest(ctx)
	var due bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_audit_head WHERE enabled=1 AND next_at<=?)", s.now()).Scan(&due); err != nil || !due {
		return
	}
	work, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var v p.AuditArchive
	if err := storage.Write(work, s.db, func(tx *sql.Tx) error {
		var e error
		v, e = x.pack(work, tx, identity.ID(), true)
		return e
	}); err == nil {
		_ = x.mirror(work, v)
	}
}
func downloadAudit(c *request, _ p.Empty) (p.AuditDownload, error) {
	id := c.path("id")
	f, err := c.s.auditor().readArchive(c.ctx(), c.s.db, " WHERE id=?", id)
	if errors.Is(err, sql.ErrNoRows) {
		return p.AuditDownload{}, missing
	}
	if err != nil {
		return p.AuditDownload{}, err
	}
	name := logName(f.info)
	return p.AuditDownload{Name: name, Digest: f.info.Digest, Content: f.content}, nil
}
