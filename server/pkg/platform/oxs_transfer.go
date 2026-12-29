package platform

import (
	"context"
	"database/sql"
	"errors"
	"mime"
	"net/http"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/oxs"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 每次只迁移一份实体。已切换的记录自然退出源节点清单，中断后再次调用即可继续。
// 目标回读和全文件摘要校验在事务外执行，事务内重新核对策略及原对象。
func handleOxsMigrate(c *request, in p.OxsMove) (p.OxsMoved, error) {
	var out p.OxsMoved
	x := c.s.oxs()
	ctx := c.ctx()
	policy, err := oxsPolicy(ctx, x.db)
	if err != nil {
		return out, err
	}
	if policy.Revision != in.Revision {
		return out, conflict
	}
	to, ok := oxs.Node(policy, in.Target)
	if _, found := oxs.Node(policy, in.Source); !ok || !found || in.Source == in.Target {
		return out, bad("target")
	}
	where := "COALESCE(m.node_alias,'default')=?"
	a, err := c.scanOxs(x.db.QueryRowContext(ctx, oxsSelect+where+" ORDER BY f.rowid LIMIT 1", in.Source))
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	id := a.File.ID
	original, err := location(ctx, x.db, id)
	if err != nil {
		return out, err
	}
	if original.Node.Alias != in.Source {
		return out, conflict
	}
	if err = storage.Write(ctx, x.db, func(tx *sql.Tx) error {
		return x.space(ctx, tx, to, a.File.Size, "")
	}); err != nil {
		return out, err
	}
	next, err := x.Copy(ctx, original, to, a.File, func() string { return random(24) })
	if err != nil {
		return out, fail(503, "migration_failed", "源文件或目标文件校验失败，可修复连接后继续")
	}
	result, err := mutate(c, in, id, func(tx *sql.Tx) (p.OxsMoved, error) {
		live, err := oxsPolicy(ctx, tx)
		if err != nil {
			return out, err
		}
		if live.Revision != in.Revision {
			return out, conflict
		}
		cur, err := c.scanOxs(tx.QueryRowContext(ctx, oxsSelect+"f.id=?", id))
		if err != nil {
			return out, err
		}
		loc, err := location(ctx, tx, id)
		if err != nil {
			return out, err
		}
		if loc.Keys[0] != original.Keys[0] || cur.File.Digest != a.File.Digest {
			return out, conflict
		}
		if err = x.space(ctx, tx, to, a.File.Size, ""); err != nil {
			return out, err
		}
		if cur.Revision == 0 {
			if err = addLocation(ctx, tx, id, next); err != nil {
				return out, err
			}
		} else {
			_, err = tx.ExecContext(ctx, "UPDATE kit_oxs_media SET node_alias=?,object_key=?,loc_json=? WHERE object_key=?", to.Alias, next.Keys[0], encoded(next), original.Keys[0])
			if err != nil {
				return out, err
			}
		}
		if err = queueLocation(ctx, tx, original); err != nil {
			return out, err
		}
		out.Migrated = id
		err = tx.QueryRowContext(ctx, "SELECT COUNT(*)"+oxsJoin+where, in.Source).Scan(&out.Remaining)
		return out, err
	})
	if err != nil {
		x.Rollback(ctx, next)
	}
	return result, err
}

func handleOxsShare(c *request, in p.OxsShareOptions) (p.OxsLink, error) {
	id := c.path("id")
	ctx := c.ctx()
	return mutate(c, in, id, func(tx *sql.Tx) (p.OxsLink, error) {
		var link p.OxsLink
		a, err := c.editAsset(tx, id, in.Revision)
		if err != nil {
			return link, err
		}
		if in.Revoke {
			_, err = tx.ExecContext(ctx, "DELETE FROM kit_oxs_links WHERE file_id=?", id)
			return link, err
		}
		if a.File.Size > blob.MaxBytes || a.TrashedAt > 0 || a.Parent != "" {
			return link, bad("share")
		}
		if in.Public {
			if !c.session.Owner || in.Uses != 0 || in.ExpiresIn != 0 || a.ExpiresAt != 0 || a.Module == "temporary" {
				return link, denied
			}
			if _, err = tx.ExecContext(ctx, "DELETE FROM kit_oxs_links WHERE file_id=? AND expires_at=0 AND uses_left=-1", id); err != nil {
				return link, err
			}
			in.Uses = -1
		} else if in.Uses < 1 || in.Uses > 100 || in.ExpiresIn < 60 || in.ExpiresIn > 7*86400 {
			return link, bad("share")
		}
		token := random(32)
		link.Path = c.s.cfg.BasePath + "/v1/oxs/open/" + token
		if !in.Public {
			link.ExpiresAt = c.now() + in.ExpiresIn
		}
		if a.ExpiresAt != 0 && link.ExpiresAt > a.ExpiresAt {
			return p.OxsLink{}, bad("expiresAt")
		}
		if in.PreviewOnly && !previewable(a.Media) {
			return p.OxsLink{}, bad("previewOnly")
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO kit_oxs_links(token_hash,file_id,revision,expires_at,uses_left,preview_only) VALUES(?,?,?,?,?,?)`, oxs.Digest([]byte(token)), id, a.Revision, link.ExpiresAt, in.Uses, in.PreviewOnly)
		return link, err
	})
}
func previewable(kind string) bool {
	switch kind {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "text/plain", "application/pdf", "video/mp4", "audio/mpeg", "audio/wave", "video/webm", "audio/ogg":
		return true
	}
	return false
}
func (x *oxsStore) public(w http.ResponseWriter, r *http.Request) {
	c := x.newRequest(w, r, Operation{Name: "OxsPublicDownload", Method: "GET", Permission: "public"})
	token := r.PathValue("token")
	if r.Method != "GET" || r.URL.RawQuery != "" || len(token) != 43 || !oxs.Subject(token) {
		writeProblem(w, c.id, missing)
		return
	}
	if err := c.limit("oxs-open:"+c.ip, 60, 60); err != nil {
		writeProblem(w, c.id, err)
		return
	}
	hash := oxs.Digest([]byte(token))
	ctx := r.Context()
	var id, name, digest, kind string
	var preview, published bool
	const q = `SELECT f.id,f.name,f.digest,m.media_type,l.preview_only,l.expires_at=0 FROM kit_oxs_links l JOIN kit_files f ON f.id=l.file_id
  JOIN kit_oxs_media m ON m.file_id=f.id WHERE l.token_hash=? AND l.revision=m.revision AND ((l.expires_at>? AND l.uses_left>0) OR (l.expires_at=0 AND l.uses_left=-1))
  AND m.parent_id='' AND m.trashed_at=0 AND (m.expires_at=0 OR m.expires_at>?)`
	if err := x.db.QueryRowContext(ctx, q, hash, x.now(), x.now()).Scan(&id, &name, &digest, &kind, &preview, &published); err != nil {
		writeProblem(w, c.id, missing)
		return
	}
	loc, err := location(ctx, x.db, id)
	if err != nil {
		writeProblem(w, c.id, missing)
		return
	}
	data, err := x.ReadSmall(ctx, loc)
	if err != nil || oxs.Digest(data) != digest {
		writeProblem(w, c.id, storageOffline)
		return
	}
	err = storage.Write(ctx, x.db, func(tx *sql.Tx) error {
		if e := x.lockSystem(ctx, tx); e != nil {
			return e
		}
		var got string
		if e := tx.QueryRowContext(ctx, q, hash, x.now(), x.now()).Scan(&id, &name, &got, &kind, &preview, &published); e != nil || got != digest {
			return missing
		}
		if !published {
			if e := identity.Updated(tx.ExecContext(ctx, "UPDATE kit_oxs_links SET uses_left=uses_left-1 WHERE token_hash=? AND uses_left>0", hash)); e != nil {
				return missing
			}
		}
		if e := identity.Audit(ctx, tx, "", "OxsPublicDownload", id, c.id, x.now()); e != nil {
			return e
		}
		return x.usage(ctx, tx, loc.Node.Alias, 1, 0, int64(len(data)))
	})
	if err != nil {
		writeProblem(w, c.id, err)
		return
	}
	disposition := "attachment"
	if preview && previewable(kind) {
		disposition = "inline"
	} else {
		kind = "application/octet-stream"
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Referrer-Policy", "no-referrer")
	_, _ = w.Write(data)
}

// space 按实体计量节点空间。相同实体被多个逻辑文件引用时只计一次。
func (x *oxsStore) space(ctx context.Context, tx *sql.Tx, node p.OxsNode, n int64, upload string) error {
	if node.Capacity == 0 {
		return nil
	}
	var used int64
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(bytes_used),0) FROM (
  SELECT MAX(f.size) AS bytes_used FROM kit_files f JOIN kit_oxs_media m ON m.file_id=f.id
  WHERE m.node_alias=? GROUP BY m.object_key
  UNION ALL SELECT size_bytes FROM kit_oxs_uploads WHERE node_alias=? AND upload_id<>? AND reused_id=''
 ) spaces`, node.Alias, node.Alias, upload).Scan(&used)
	if err != nil {
		return err
	}
	if used > node.Capacity-n {
		return oxsFull
	}
	return nil
}

// 包含未完成上传的预留空间，避免并发开多个分片会话绕过配额。
func (x *oxsStore) quota(c *request, tx *sql.Tx, o p.OxsPolicy, node p.OxsNode, n int64, upload string, reused bool) error {
	ctx := c.ctx()
	if !reused {
		if err := x.space(ctx, tx, node, n, upload); err != nil {
			return err
		}
	}
	var pending int64
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE(SUM(size_bytes),0) FROM kit_oxs_uploads WHERE upload_id<>?", upload).Scan(&pending); err != nil {
		return err
	}
	if err := x.checkStorage(ctx, tx, n+pending); err != nil {
		return err
	}
	for _, q := range o.Quotas {
		where := "1=1"
		var args []any
		switch q.Kind {
		case "user":
			if q.Subject != c.session.User.ID {
				continue
			}
			where = "u.id=?"
			args = append(args, q.Subject)
		case "unit":
			if q.Subject != c.session.User.Unit {
				continue
			}
			where = "u.unit=?"
			args = append(args, q.Subject)
		}
		if q.MaxUpload > 0 && n > q.MaxUpload {
			return oxsFull
		}
		var total int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(f.bytes_used),0) FROM (
    SELECT owner AS owner_id,size AS bytes_used FROM kit_files UNION ALL
    SELECT owner_id,size_bytes AS bytes_used FROM kit_oxs_uploads WHERE upload_id<>?
   ) f JOIN kit_accounts u ON u.id=f.owner_id WHERE `+where, append([]any{upload}, args...)...).Scan(&total); err != nil {
			return err
		}
		if total > q.Capacity-n {
			return oxsFull
		}
	}
	return nil
}
