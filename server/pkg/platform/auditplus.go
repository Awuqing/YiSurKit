package platform

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerModule(moduleSpec{Key: "auditplus", Title: "审计中心", Description: "查询敏感操作，核对日志完整性并归档", Dependencies: []string{"gateway"},
		Menus:       []p.Menu{moduleMenu("auditplus", "kit_ops", "审计中心", "Audit center", "auditplus.read", 80)},
		Permissions: []p.Permission{{Key: "auditplus.read", Name: "查看全站脱敏审计记录", Global: true}},
		Routes: []route{
			endpoint("AuditEvents", "GET", "/auditplus", "auditplus.read", "按日期和授权结果查询脱敏记录", auditEvents),
			endpoint("AuditStatus", "GET", "/auditplus/status", "owner", "查看校验点和归档进度", auditStatus),
			endpoint("VerifyAudit", "POST", "/auditplus/verify", "owner", "验证原始日志、审计链和归档签名", verifyAudit),
			endpoint("ExportAudit", "POST", "/auditplus/export", "owner", "导出所选日期的脱敏审计记录", exportAudit),
			endpoint("SaveAuditPlan", "PUT", "/auditplus/plan", "owner", "设置自动归档和建议保留期", saveAuditPlan),
			endpoint("AuditLogFiles", "GET", "/auditplus/files", "owner", "按日期和文件浏览审计日志", auditLogFiles),
			endpoint("AuditLogRead", "GET", "/auditplus/files/{id}", "owner", "按日志级别与关键词读取脱敏日志", auditLogRead),
			endpoint("CleanupAuditLog", "POST", "/auditplus/files/{id}/cleanup", "owner", "校验并清理到期的审计日志磁盘副本", cleanupAuditLog),
			endpoint("AuditArchives", "GET", "/auditplus/archives", "owner", "查看归档批次和校验摘要", auditArchives),
			endpoint("ArchiveAudit", "POST", "/auditplus/archives", "owner", "归档下一批脱敏审计记录", archiveAudit),
			endpoint("DownloadAudit", "POST", "/auditplus/archives/{id}/download", "owner", "校验并下载脱敏档案", downloadAudit),
		}, Setup: setupAudit, Worker: tickAudit})
}

const auditSchema = `
CREATE TABLE kit_audit_head(
 singleton INTEGER PRIMARY KEY, last_seq BIGINT NOT NULL, last_mac VARCHAR(64) NOT NULL,
 archive_seq BIGINT NOT NULL, archive_mac VARCHAR(64) NOT NULL, enabled INTEGER NOT NULL, retain_days INTEGER NOT NULL,
 next_at BIGINT NOT NULL, revision BIGINT NOT NULL, proof VARCHAR(64) NOT NULL
);
CREATE TABLE kit_audit_events(
 seq BIGINT PRIMARY KEY, created_at BIGINT NOT NULL, kind VARCHAR(16) NOT NULL, operation VARCHAR(128) NOT NULL,
 subject_key VARCHAR(32) NOT NULL, request_key VARCHAR(32) NOT NULL, result VARCHAR(16) NOT NULL, source_id VARCHAR(64) NOT NULL,
 source_tag VARCHAR(64) NOT NULL, payload TEXT NOT NULL, prior_mac VARCHAR(64) NOT NULL, entry_mac VARCHAR(64) NOT NULL
);
CREATE INDEX kit_audit_time ON kit_audit_events(created_at,seq);
CREATE INDEX kit_audit_actor ON kit_audit_events(subject_key,seq);
CREATE INDEX kit_audit_request ON kit_audit_events(request_key);
CREATE TABLE kit_audit_archives(
 id VARCHAR(64) PRIMARY KEY, first_seq BIGINT NOT NULL UNIQUE, last_seq BIGINT NOT NULL UNIQUE,
 created_at BIGINT NOT NULL, expires_at BIGINT NOT NULL, digest VARCHAR(64) NOT NULL, prior_mac VARCHAR(64) NOT NULL,
 signature VARCHAR(64) NOT NULL, content TEXT NOT NULL
);
`
const auditHeadSQL = `SELECT last_seq,last_mac,archive_seq,archive_mac,enabled,retain_days,next_at,revision,proof FROM kit_audit_head WHERE singleton=1`
const auditStreamSQL = `SELECT seq,created_at,kind,operation,subject_key,request_key,result,source_id,source_tag,payload,prior_mac,entry_mac FROM kit_audit_events`

var invalidAudit = fail(409, "audit_integrity", "审计记录校验失败，请核对独立校验点和密钥")

type auditRuntime struct {
	*Server
	key         []byte
	dir         string
	root        os.FileInfo
	independent bool
	verify      sync.Mutex
}
type auditHead struct {
	Latest     p.AuditCheckpoint
	Archived   int64
	ArchiveMAC string
	Plan       p.AuditPlan
	NextAt     int64
}

func (s *Server) auditor() *auditRuntime {
	if s.embedded {
		return nil
	}
	x, _ := s.modules["auditplus"].(*auditRuntime)
	return x
}
func (x *auditRuntime) mac(purpose, value string) string {
	return identity.MAC(x.key, "audit/v1/"+purpose+"/"+value)
}
func sameSeal(a, b string) bool { return hmac.Equal([]byte(a), []byte(b)) }
func setupAudit(ctx context.Context, s *Server) error {
	root := []byte(s.env("AUDIT_KEY"))
	separate := len(root) > 0
	if !separate {
		root = s.auth.Secret
	}
	if len(root) < 32 {
		return errors.New("审计密钥至少需要 32 字节")
	}
	x := &auditRuntime{Server: s, key: []byte(identity.MAC(root, "audit-plus")), independent: separate}
	script := auditSchema
	if storage.DialectFor(s.db) == storage.MySQL {
		script = strings.Replace(script, "content TEXT", "content MEDIUMTEXT", 1)
	}
	if err := migrateModule(ctx, s, "auditplus", script, auditFilesSchema); err != nil {
		return err
	}
	err := storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		_, e := x.readHead(ctx, tx, true)
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		var existing bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kit_audit_events) OR EXISTS(SELECT 1 FROM kit_audit_archives)`).Scan(&existing); err != nil {
			return err
		}
		if existing {
			return invalidAudit
		}
		h := auditHead{Plan: p.AuditPlan{RetainDays: 365, Revision: 1}}
		_, e = tx.ExecContext(ctx, `INSERT INTO kit_audit_head(singleton,last_seq,last_mac,archive_seq,archive_mac,enabled,retain_days,next_at,revision,proof) VALUES(1,0,'',0,'',0,365,0,1,?)`, x.mac("head", encoded(h)))
		return e
	})
	if err != nil {
		return err
	}
	if s.cfg.Mode == Single && s.cfg.TenantKey == "" {
		x.dir, x.root, err = auditDirectory(s.env("AUDIT_LOG_DIR"))
		if err != nil {
			return err
		}
	}
	s.modules["auditplus"] = x
	return nil
}
func (x *auditRuntime) readHead(ctx context.Context, db reader, lock bool) (v auditHead, err error) {
	q := auditHeadSQL
	if lock {
		q += lockRow(x.db)
	}
	var proof string
	if err = db.QueryRowContext(ctx, q).Scan(&v.Latest.Sequence, &v.Latest.Proof, &v.Archived, &v.ArchiveMAC, &v.Plan.Enabled, &v.Plan.RetainDays, &v.NextAt, &v.Plan.Revision, &proof); err != nil {
		return
	}
	if !sameSeal(proof, x.mac("head", encoded(v))) {
		err = invalidAudit
	}
	return
}
func (x *auditRuntime) saveHead(ctx context.Context, tx *sql.Tx, h auditHead) error {
	return identity.Updated(tx.ExecContext(ctx, `UPDATE kit_audit_head SET last_seq=?,last_mac=?,archive_seq=?,archive_mac=?,enabled=?,retain_days=?,next_at=?,revision=?,proof=? WHERE singleton=1`, h.Latest.Sequence, h.Latest.Proof, h.Archived, h.ArchiveMAC, h.Plan.Enabled, h.Plan.RetainDays, h.NextAt, h.Plan.Revision, x.mac("head", encoded(h))))
}

type auditRow struct {
	auditEntry
	Prior, MAC string
}

func (x *auditRuntime) sign(row auditRow) string {
	return x.mac("row", row.Prior+"/"+encoded(row.auditEntry))
}

// 每批只锁一次链尾，在调用方的原始日志事务内顺序分配编号。
func (x *auditRuntime) append(ctx context.Context, tx *sql.Tx, batch []auditEntry) error {
	if len(batch) == 0 {
		return nil
	}
	h, err := x.readHead(ctx, tx, true)
	if err != nil {
		return err
	}
	values := make([]any, 0, len(batch)*12)
	for _, entry := range batch {
		h.Latest.Sequence++
		entry.Event.Sequence = h.Latest.Sequence
		row := auditRow{auditEntry: entry, Prior: h.Latest.Proof}
		h.Latest.Proof = x.sign(row)
		v := entry.Event
		values = append(values, v.Sequence, v.CreatedAt, v.Kind, v.Action, v.Actor, v.Request, v.Result, entry.SourceID, entry.SourceTag, encoded(v), row.Prior, h.Latest.Proof)
	}
	const one = "(?,?,?,?,?,?,?,?,?,?,?,?)"
	if _, err = tx.ExecContext(ctx, "INSERT INTO kit_audit_events VALUES "+one+strings.Repeat(","+one, len(batch)-1), values...); err != nil {
		return err
	}
	return x.saveHead(ctx, tx, h)
}
func (x *auditRuntime) scan(row scanner) (r auditRow, err error) {
	var seq, at int64
	var kind, op, subject, req, result, raw string
	if err = row.Scan(&seq, &at, &kind, &op, &subject, &req, &result, &r.SourceID, &r.SourceTag, &raw, &r.Prior, &r.MAC); err != nil {
		return
	}
	if json.Unmarshal([]byte(raw), &r.Event) != nil || encoded(r.Event) != raw {
		return r, invalidAudit
	}
	v := r.Event
	if seq != v.Sequence || at != v.CreatedAt || kind != v.Kind || op != v.Action || subject != v.Actor || req != v.Request || result != v.Result || !sameSeal(r.MAC, x.sign(r)) {
		return r, invalidAudit
	}
	return r, nil
}

type accessQueueItem struct {
	p.AccessLog
	extra *auditEntry
}

func (g *gateway) enqueueEntry(c *request, v p.AccessLog) accessQueueItem {
	item := accessQueueItem{AccessLog: v}
	if x := g.s.auditor(); x != nil {
		entry := x.access(c, v)
		item.extra = &entry
	}
	return item
}
func (g *gateway) insertBatch(ctx context.Context, q string, args []any, batch []auditEntry) error {
	x := g.s.auditor()
	if x == nil {
		_, err := g.s.db.ExecContext(ctx, q, args...)
		return err
	}
	return storage.Write(ctx, g.s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			return err
		}
		return x.append(ctx, tx, batch)
	})
}
