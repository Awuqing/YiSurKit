package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const auditFilesSchema = `
CREATE TABLE kit_audit_mirrors(
 archive_id VARCHAR(64) PRIMARY KEY, state VARCHAR(16) NOT NULL, proof VARCHAR(64) NOT NULL,
 FOREIGN KEY (archive_id) REFERENCES kit_audit_archives(id)
);
CREATE TABLE kit_audit_security(
 singleton INTEGER PRIMARY KEY, last_seq BIGINT NOT NULL, next_at BIGINT NOT NULL
);
INSERT INTO kit_audit_security(singleton,last_seq,next_at) VALUES(1,0,0);
`

func logName(a p.AuditArchive) string {
	return "audit-" + strconv.FormatInt(a.First, 10) + "-" + strconv.FormatInt(a.Last, 10) + ".jsonl"
}

var logFileName = regexp.MustCompile(`^audit-([1-9][0-9]{0,17})-([1-9][0-9]{0,17})\.jsonl$`)

func auditLogFiles(c *request, in p.AuditFilesQuery) (out p.AuditLogFiles, err error) {
	if in.Until > 0 && in.Until <= in.From {
		return out, bad("dates")
	}
	x := c.s.auditor()
	out.Mirroring = x.dir != ""
	q := "SELECT " + archiveFields + ",coalesce(m.state,''),coalesce(m.proof,'') FROM kit_audit_archives a LEFT JOIN kit_audit_mirrors m ON a.id=m.archive_id WHERE 1=1"
	var args []any
	if in.From > 0 {
		q += " AND created_at>=?"
		args = append(args, in.From)
	}
	if in.Until > 0 {
		q += " AND created_at<?"
		args = append(args, in.Until)
	}
	if in.Name != "" {
		parts := logFileName.FindStringSubmatch(in.Name)
		if len(parts) != 3 {
			return out, bad("name")
		}
		q += " AND first_seq=? AND last_seq=?"
		for _, n := range parts[1:] {
			seq, _ := strconv.ParseInt(n, 10, 64)
			args = append(args, seq)
		}
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY first_seq DESC", args, func(row scanner) (p.AuditLogFile, error) {
		var state, proof string
		f, e := x.scanArchive(row, false, &state, &proof)
		a := f.info
		if e != nil {
			return p.AuditLogFile{}, e
		}
		if state == "" {
			state = "archive"
		} else if !sameSeal(proof, x.mirrorProof(a, state)) {
			return p.AuditLogFile{}, invalidAudit
		}
		return p.AuditLogFile{ID: a.ID, Name: logName(a), CreatedAt: a.CreatedAt, ExpiresAt: a.ExpiresAt, Digest: a.Digest, Lines: a.Last - a.First + 1, State: state, Expired: a.ExpiresAt <= x.now()}, nil
	})
	return
}

// 仅允许已有的专用绝对目录。拒绝软链接、父目录替换及可由组或其他用户写入的目录。
func auditDirectory(name string) (string, os.FileInfo, error) {
	if name == "" {
		return "", nil, nil
	}
	dir := filepath.Clean(name)
	real, err := filepath.EvalSymlinks(dir)
	info, e := os.Lstat(dir)
	if !filepath.IsAbs(dir) || dir == filepath.Dir(dir) || err != nil || e != nil || real != dir || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return "", nil, errors.New("审计日志目录必须为已存在、独立可控且不含软链接的绝对目录")
	}
	return dir, info, nil
}
func (x *auditRuntime) mirrorPath(a p.AuditArchive) (string, error) {
	dir, info, err := auditDirectory(x.dir)
	if err != nil || info == nil || !os.SameFile(x.root, info) {
		return "", invalidAudit
	}
	return filepath.Join(dir, logName(a)), nil
}
func (x *auditRuntime) mirrorProof(a p.AuditArchive, state string) string {
	return x.mac("mirror", a.Signature+"/"+state)
}

// 只为本次生成的脱敏档案建立文件副本，先完整写入，再用硬链接发布，绝不覆盖同名文件。
func (x *auditRuntime) mirror(ctx context.Context, a p.AuditArchive) error {
	if x.dir == "" || a.ID == "" {
		return nil
	}
	f, err := x.readArchive(ctx, x.db, " WHERE id=?", a.ID)
	if err != nil {
		return err
	}
	path, err := x.mirrorPath(f.info)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(x.dir, ".kit-audit-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(f.content)
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return err
	}
	if err = os.Link(tmp.Name(), path); err != nil {
		return err
	}
	_, err = x.db.ExecContext(ctx, "INSERT INTO kit_audit_mirrors(archive_id,state,proof) VALUES(?,?,?)", a.ID, "ready", x.mirrorProof(f.info, "ready"))
	return err
}

func (x *auditRuntime) checkMirror(ctx context.Context, db reader, f auditFile) (string, error) {
	var state, proof string
	err := db.QueryRowContext(ctx, "SELECT state,proof FROM kit_audit_mirrors WHERE archive_id=?", f.info.ID).Scan(&state, &proof)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !sameSeal(proof, x.mirrorProof(f.info, state)) {
		return "", invalidAudit
	}
	if state == "purged" {
		return "", nil
	}
	if state != "ready" {
		return "", invalidAudit
	}
	path, err := x.mirrorPath(f.info)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(f.content)) {
		return "", invalidAudit
	}
	fp, err := os.Open(path)
	if err != nil {
		return "", invalidAudit
	}
	defer fp.Close()
	actual, err := fp.Stat()
	if err != nil || !os.SameFile(actual, info) {
		return "", invalidAudit
	}
	data, err := io.ReadAll(io.LimitReader(fp, int64(len(f.content))+1))
	if err != nil || string(data) != f.content {
		return "", invalidAudit
	}
	return path, nil
}

func logLevel(v p.AuditEvent) string {
	if v.Result == "failed" {
		return "error"
	}
	if v.Result != "success" {
		return "warn"
	}
	return "info"
}
func auditLogRead(c *request, in p.AuditLogQuery) (out p.AuditDownload, err error) {
	if in.Level != "" && in.Level != "info" && in.Level != "warn" && in.Level != "error" {
		return out, bad("level")
	}
	x := c.s.auditor()
	f, err := x.readArchive(c.ctx(), x.db, " WHERE id=?", c.path("id"))
	if err != nil {
		return out, err
	}
	if _, err = x.checkMirror(c.ctx(), x.db, f); err != nil {
		return out, err
	}
	out.Name = logName(f.info)
	word := strings.ToLower(strings.TrimSpace(in.Word))
	if in.Level == "" && word == "" {
		return p.AuditDownload{Name: out.Name, Content: f.content, Digest: f.info.Digest}, nil
	}
	var buf strings.Builder
	for _, line := range strings.Split(strings.TrimSuffix(f.content, "\n"), "\n") {
		var v p.AuditEvent
		if json.Unmarshal([]byte(line), &v) != nil {
			return out, invalidAudit
		}
		if (in.Level == "" || logLevel(v) == in.Level) && strings.Contains(strings.ToLower(line), word) {
			buf.WriteString(line)
			buf.WriteByte('\n')
		}
	}
	out.Name = strings.TrimSuffix(out.Name, ".jsonl") + "-filtered.jsonl"
	out.Content = buf.String()
	out.Digest = auditDigest(out.Content)
	return
}

// 只清理本系统写入且已到期、内容与签名档案完全一致的磁盘副本。档案与原始链始终保留。
func cleanupAuditLog(c *request, in p.AuditLogCleanup) (p.Empty, error) {
	id := c.path("id")
	return mutate(c, in, id, func(tx *sql.Tx) (p.Empty, error) {
		if err := c.confirmedLogin(); err != nil {
			return p.Empty{}, err
		}
		x := c.s.auditor()
		f, err := x.readArchive(c.ctx(), tx, " WHERE id=?", id)
		if err != nil {
			return p.Empty{}, err
		}
		if !sameSeal(in.Digest, f.info.Digest) || f.info.ExpiresAt > x.now() {
			return p.Empty{}, conflict
		}
		path, err := x.checkMirror(c.ctx(), tx, f)
		if err != nil {
			return p.Empty{}, err
		}
		if path == "" {
			return p.Empty{}, conflict
		}
		if err = identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_audit_mirrors SET state='purged',proof=? WHERE archive_id=? AND state='ready'", x.mirrorProof(f.info, "purged"), id)); err != nil {
			return p.Empty{}, err
		}
		return p.Empty{}, os.Remove(path)
	})
}

// 聚合网关 403 访问。每五分钟最多提醒一次，在后台处理，避免投递故障阻塞审计链写入。
func (x *auditRuntime) securityDigest(ctx context.Context) error {
	if !x.cfg.active["messages"] {
		return nil
	}
	var due bool
	if err := x.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_audit_security WHERE next_at<=?)", x.now()).Scan(&due); err != nil || !due {
		return err
	}
	return storage.Write(ctx, x.db, func(tx *sql.Tx) error {
		var last, at int64
		if err := tx.QueryRowContext(ctx, "SELECT last_seq,next_at FROM kit_audit_security WHERE singleton=1"+lockRow(x.db)).Scan(&last, &at); err != nil || at > x.now() {
			return err
		}
		head, err := x.readHead(ctx, tx, false)
		if err != nil {
			return err
		}
		var count int
		if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_audit_events WHERE seq>? AND seq<=? AND kind='access' AND result='denied' AND payload LIKE ?", last, head.Latest.Sequence, `%"reason":"permission"%`).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			var owner string
			if err = tx.QueryRowContext(ctx, "SELECT id FROM users WHERE phone_key=?", x.auth.OwnerKey()).Scan(&owner); err != nil {
				return err
			}
			if err = x.inbox(ctx, tx, owner, "security", "访问权限拒绝提醒", "本批次有 "+strconv.Itoa(count)+" 条访问因权限不足被拒绝，请在审计中心按结果筛选拒绝记录。", "/auditplus"); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE kit_audit_security SET last_seq=?,next_at=? WHERE singleton=1", head.Latest.Sequence, x.now()+300)
		return err
	})
}
