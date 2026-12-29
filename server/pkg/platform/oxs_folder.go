package platform

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/Awuqing/YiSurKit/server/pkg/oxs"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const oxsFolderSchema = `CREATE TABLE kit_oxs_folders(
 owner_id VARCHAR(128) NOT NULL,folder_path VARCHAR(256) NOT NULL,
 access_mode VARCHAR(16) NOT NULL,subject_key VARCHAR(128) NOT NULL,revision BIGINT NOT NULL,
 PRIMARY KEY(owner_id,folder_path)
);
CREATE TABLE kit_oxs_tickets(
 ticket_hash VARCHAR(64) PRIMARY KEY, owner_id VARCHAR(128) NOT NULL,
 folder_path VARCHAR(256) NOT NULL,ref_text VARCHAR(128) NOT NULL,expires_at BIGINT NOT NULL
);
CREATE INDEX kit_oxs_tickets_expiry ON kit_oxs_tickets(expires_at);`

func validOxsAccess(ctx context.Context, tx *sql.Tx, mode, subject string) error {
	switch mode {
	case "private", "scope", "tenant":
		if subject != "" {
			return bad("subject")
		}
	case "role", "user", "unit":
		if !oxs.Subject(subject) {
			return bad("subject")
		}
		q := map[string]string{"user": "SELECT EXISTS(SELECT 1 FROM kit_accounts WHERE id=?)", "role": `SELECT EXISTS(SELECT 1 FROM kit_roles WHERE "key"=?)`, "unit": `SELECT EXISTS(SELECT 1 FROM kit_units WHERE "key"=? AND enabled=1)`}[mode]
		var exists bool
		if err := tx.QueryRowContext(ctx, q, subject).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return bad("subject")
		}
	default:
		return bad("access")
	}
	return nil
}

func oxsFolders(ctx context.Context, db reader, uid string) ([]p.OxsFolder, error) {
	return storage.List(ctx, db, `SELECT folder_path,access_mode,subject_key,revision FROM kit_oxs_folders WHERE owner_id=? ORDER BY folder_path`, []any{uid}, func(row scanner) (v p.OxsFolder, e error) {
		e = row.Scan(&v.Path, &v.Access, &v.Subject, &v.Revision)
		return
	})
}
func handleOxsFolders(c *request, _ p.Empty) (p.OxsFolders, error) {
	rows, err := oxsFolders(c.ctx(), c.s.db, c.session.User.ID)
	return p.OxsFolders{Items: rows}, err
}
func insideOxsFolder(path, base string) bool {
	return path == base || strings.HasPrefix(path, base+"/")
}

// 最近的父目录指定新文件的默认权限。历史文件逐个保留 ACL，删除空目录不会放开权限。
func folderDefault(ctx context.Context, tx *sql.Tx, uid, path string) (p.OxsFolder, error) {
	if path == "" {
		return p.OxsFolder{}, nil
	}
	list, err := oxsFolders(ctx, tx, uid)
	var best p.OxsFolder
	for _, row := range list {
		if len(row.Path) > len(best.Path) && insideOxsFolder(path, row.Path) {
			best = row
		}
	}
	return best, err
}

// 批量移动以 Target 为父目录，原目录末级名保留。批内各路径不能互相覆盖。
func handleOxsFolder(c *request, in p.OxsFolderChange) (p.Empty, error) {
	if len(in.Items) == 0 {
		if in.Path == "" || !validFolder(in.Path) {
			return p.Empty{}, bad("path")
		}
		return mutate(c, in, oxs.Digest([]byte(in.Path)), func(tx *sql.Tx) (p.Empty, error) { return c.applyOxsFolder(tx, in) })
	}
	if len(in.Items) > 20 || in.Path != "" || in.Revision != 0 || in.Action == "move" && !validFolder(in.Target) {
		return p.Empty{}, bad("items")
	}
	changes := make([]p.OxsFolderChange, 0, len(in.Items))
	for i, item := range in.Items {
		if item.Path == "" || !validFolder(item.Path) || item.Revision < 1 {
			return p.Empty{}, bad("path")
		}
		if in.Action == "move" && insideOxsFolder(in.Target, item.Path) {
			return p.Empty{}, bad("target")
		}
		for _, prior := range in.Items[:i] {
			if insideOxsFolder(item.Path, prior.Path) || insideOxsFolder(prior.Path, item.Path) {
				return p.Empty{}, fail(400, "folder_overlap", "请勿同时选择同一目录及其子目录")
			}
		}
		v := in
		v.Path, v.Revision, v.Items = item.Path, item.Revision, nil
		if in.Action == "move" {
			v.Target = item.Path[strings.LastIndex(item.Path, "/")+1:]
			if in.Target != "" {
				v.Target = in.Target + "/" + v.Target
			}
		}
		changes = append(changes, v)
	}
	return mutate(c, in, oxs.Digest([]byte(encoded(in.Items))), func(tx *sql.Tx) (p.Empty, error) {
		for _, change := range changes {
			if _, e := c.applyOxsFolder(tx, change); e != nil {
				return p.Empty{}, e
			}
		}
		return p.Empty{}, nil
	})
}
func (c *request) applyOxsFolder(tx *sql.Tx, in p.OxsFolderChange) (p.Empty, error) {
	ctx := c.ctx()
	var out p.Empty
	uid := c.session.User.ID
	list, err := oxsFolders(ctx, tx, uid)
	if err != nil {
		return out, err
	}
	var match p.OxsFolder
	for _, row := range list {
		if row.Path == in.Path {
			match = row
		}
	}
	if match.Revision != in.Revision {
		return out, conflict
	}
	// 文件所属人和目录组成唯一命名空间。路径里的 % 和 _ 都是普通字符。
	prefix := in.Path + "/"
	args := []any{uid, in.Path, utf8.RuneCountInString(prefix), prefix}
	where := "file_id IN(SELECT id FROM kit_files WHERE owner=?) AND (folder_path=? OR substr(folder_path,1,?)=?)"
	switch in.Action {
	case "set":
		if err = validOxsAccess(ctx, tx, in.Access, in.Subject); err != nil {
			return out, err
		}
		if match.Path == "" {
			if len(list) >= 256 {
				return out, limited
			}
			_, err = tx.ExecContext(ctx, "INSERT INTO kit_oxs_folders(owner_id,folder_path,access_mode,subject_key,revision) VALUES(?,?,?,?,1)", uid, in.Path, in.Access, in.Subject)
			if err != nil {
				return out, err
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE kit_oxs_folders SET access_mode=?,subject_key=?,revision=revision+1 WHERE owner_id=? AND ((folder_path=? AND revision=?) OR substr(folder_path,1,?)=?)", in.Access, in.Subject, uid, in.Path, in.Revision, utf8.RuneCountInString(prefix), prefix)
		if err != nil {
			return out, err
		}
		_, err = tx.ExecContext(ctx, "UPDATE kit_oxs_media SET access_mode=?,subject_key=?,revision=revision+1 WHERE "+where, append([]any{in.Access, in.Subject}, args...)...)
	case "remove":
		if match.Path == "" {
			return out, missing
		}
		for _, row := range list {
			if strings.HasPrefix(row.Path, prefix) {
				return out, conflict
			}
		}
		var exists bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_oxs_media WHERE "+where+")", args...).Scan(&exists); err != nil {
			return out, err
		}
		if exists {
			return out, fail(409, "folder_busy", "请先移走目录中的文件，包括回收站内的文件")
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM kit_oxs_folders WHERE owner_id=? AND folder_path=?", uid, in.Path)
	case "move":
		if match.Path == "" || in.Target == "" || !validFolder(in.Target) || insideOxsFolder(in.Target, in.Path) || insideOxsFolder(in.Path, in.Target) {
			return out, bad("target")
		}
		for _, row := range list {
			if insideOxsFolder(row.Path, in.Target) {
				return out, conflict
			}
			if insideOxsFolder(row.Path, in.Path) && !validFolder(in.Target+strings.TrimPrefix(row.Path, in.Path)) {
				return out, bad("target")
			}
		}
		target := in.Target + "/"
		var exists bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_oxs_media WHERE "+where+")", uid, in.Target, utf8.RuneCountInString(target), target).Scan(&exists); err != nil {
			return out, err
		}
		if exists {
			return out, conflict
		}
		paths, e := storage.List(ctx, tx, "SELECT DISTINCT folder_path FROM kit_oxs_media WHERE "+where+" LIMIT 4097", args, scanOxsID)
		if e != nil {
			return out, e
		}
		if len(paths) > 4096 {
			return out, limited
		}
		for _, path := range paths {
			if !validFolder(in.Target + strings.TrimPrefix(path, in.Path)) {
				return out, bad("target")
			}
		}
		next := append([]any{in.Target, utf8.RuneCountInString(in.Path) + 1}, args...)
		_, err = tx.ExecContext(ctx, "UPDATE kit_oxs_folders SET folder_path=? || substr(folder_path,?),revision=revision+1 WHERE owner_id=? AND (folder_path=? OR substr(folder_path,1,?)=?)", next...)
		if err != nil {
			return out, err
		}
		_, err = tx.ExecContext(ctx, "UPDATE kit_oxs_media SET folder_path=? || substr(folder_path,?),revision=revision+1 WHERE "+where, next...)
	default:
		return out, bad("action")
	}
	return out, err
}

// 扫码凭证不授予登录态。只有同一租户同一账号能使用，文件发布时在同一事务中消费。
func (c *request) oxsTicket(tx *sql.Tx, hash string) (p.OxsTicketInfo, error) {
	var v p.OxsTicketInfo
	err := tx.QueryRowContext(c.ctx(), "SELECT folder_path,ref_text,expires_at FROM kit_oxs_tickets WHERE ticket_hash=? AND owner_id=? AND expires_at>?", hash, c.session.User.ID, c.now()).Scan(&v.Folder, &v.Reference, &v.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = fail(404, "ticket_expired", "上传码已失效或账号不符")
	}
	return v, err
}
func handleOxsTicket(c *request, in p.OxsTicketRequest) (p.OxsTicketInfo, error) {
	var info p.OxsTicketInfo
	if err := c.limit("oxs-ticket:"+c.session.User.ID, 30, 60); err != nil {
		return info, err
	}
	return mutate(c, nil, "oxs", func(tx *sql.Tx) (p.OxsTicketInfo, error) {
		if in.Ticket != "" {
			return c.oxsTicket(tx, oxs.Digest([]byte(in.Ticket)))
		}
		if !validFolder(in.Folder) || in.Reference != "" && !textOK(in.Reference, 128) || in.ExpiresIn < 60 || in.ExpiresIn > 3600 {
			return info, bad("ticket")
		}
		token := random(32)
		info = p.OxsTicketInfo{Path: c.s.cfg.BasePath + "/?oxs_ticket=" + token + "#/media", Folder: in.Folder, Reference: in.Reference, ExpiresAt: c.now() + in.ExpiresIn}
		_, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_oxs_tickets(ticket_hash,owner_id,folder_path,ref_text,expires_at) VALUES(?,?,?,?,?)", oxs.Digest([]byte(token)), c.session.User.ID, info.Folder, info.Reference, info.ExpiresAt)
		return info, err
	})
}
