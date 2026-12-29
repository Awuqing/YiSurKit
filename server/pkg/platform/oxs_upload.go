package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/Awuqing/YiSurKit/server/pkg/oxs"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

type oxsSession struct {
	Input           p.OxsBegin
	Location        oxs.Location
	Media, Source   string
	Expires, Policy int64
}

func loadSession(c *request, db reader, id string) (v oxsSession, err error) {
	var body, loc string
	err = db.QueryRowContext(c.ctx(), `SELECT payload,loc_json,media_type,reused_id,expires_at,policy_rev FROM kit_oxs_uploads
  WHERE upload_id=? AND owner_id=? AND expires_at>?`, id, c.session.User.ID, c.now()).Scan(&body, &loc, &v.Media, &v.Source, &v.Expires, &v.Policy)
	if err != nil {
		return
	}
	if json.Unmarshal([]byte(body), &v.Input) != nil || json.Unmarshal([]byte(loc), &v.Location) != nil {
		err = oxs.ErrCorrupt
	}
	return
}
func uploadKeys(ctx context.Context, db reader, id string) ([]string, error) {
	return storage.List(ctx, db, "SELECT object_key FROM kit_oxs_parts WHERE upload_id=? ORDER BY part_idx", []any{id}, scanOxsID)
}
func (x *oxsStore) abort(ctx context.Context, tx *sql.Tx, id string) error {
	var raw string
	if err := tx.QueryRowContext(ctx, "SELECT loc_json FROM kit_oxs_uploads WHERE upload_id=?", id).Scan(&raw); err != nil {
		return err
	}
	var loc oxs.Location
	if err := json.Unmarshal([]byte(raw), &loc); err != nil {
		return err
	}
	keys, err := uploadKeys(ctx, tx, id)
	if err != nil {
		return err
	}
	loc.Keys = keys
	if err = queueLocation(ctx, tx, loc); err != nil {
		return err
	}
	return closeUpload(ctx, tx, id)
}
func closeUpload(ctx context.Context, tx *sql.Tx, id string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM kit_oxs_parts WHERE upload_id=?", id); err != nil {
		return err
	}
	return revisionUpdated(tx.ExecContext(ctx, "DELETE FROM kit_oxs_uploads WHERE upload_id=?", id))
}
func handleOxsAbort(c *request, _ p.Empty) (p.Empty, error) {
	id := c.path("id")
	return mutate(c, nil, id, func(tx *sql.Tx) (p.Empty, error) {
		if _, err := loadSession(c, tx, id); err != nil {
			return p.Empty{}, err
		}
		return p.Empty{}, c.s.oxs().abort(c.ctx(), tx, id)
	})
}

func handleOxsBegin(c *request, in p.OxsBegin) (p.OxsUpload, error) {
	var out p.OxsUpload
	if in.Module == "" {
		in.Module = "media"
	}
	if in.Size <= 0 || in.Size > oxs.MaxSize || len(in.Sample) != min(int(in.Size), 512) || !oxs.DigestOK(in.Digest) || !validFolder(in.Folder) ||
		!oxs.Key(in.Module) || in.Category != "" && !textOK(in.Category, 48) || in.Replace != "" && !oxs.Subject(in.Replace) {
		return out, mediaInvalid
	}
	media, err := oxs.Media(in.Name, in.Sample)
	if err != nil {
		return out, mediaInvalid
	}
	if err := c.limit("files:"+c.session.User.ID, 60, 3600); err != nil {
		return out, err
	}
	in.Sample = nil // 样本只用于预选节点，不写数据库；首片和合并时复核。
	ctx := c.ctx()
	x := c.s.oxs()
	uid := c.session.User.ID
	out.ID, out.PartSize, out.Parts, out.ExpiresAt = random(20), oxs.PartSize, []int{}, c.now()+86400
	return mutate(c, in, out.ID, func(tx *sql.Tx) (p.OxsUpload, error) {
		if in.Ticket != "" {
			if in.Replace != "" || len(in.Ticket) > 128 {
				return out, bad("ticket")
			}
			in.Ticket = oxs.Digest([]byte(in.Ticket))
			ticket, e := c.oxsTicket(tx, in.Ticket)
			if e != nil {
				return out, e
			}
			in.Module, in.Folder = "media", ticket.Folder
			out.ExpiresAt = ticket.ExpiresAt
		}
		o, err := oxsPolicy(ctx, tx)
		if err != nil {
			return out, err
		}
		node, err := oxs.Select(o, x.Tenant, in.Module, media, in.Size)
		if err != nil {
			return out, storageOffline
		}
		if in.Replace != "" {
			a, e := c.scanOxs(tx.QueryRowContext(ctx, oxsSelect+"f.id=?", in.Replace))
			if e != nil {
				return out, e
			}
			if a.File.OwnerID != uid || a.Parent != "" || a.TrashedAt != 0 {
				return out, denied
			}
			if a.Revision != in.Revision {
				return out, conflict
			}
		}
		sig := oxs.Digest([]byte(encoded(in) + "|" + media))
		var id string
		err = tx.QueryRowContext(ctx, "SELECT upload_id,expires_at,reused_id<>'' FROM kit_oxs_uploads WHERE signature=? AND owner_id=? AND expires_at>? AND policy_rev=? LIMIT 1", sig, uid, c.now(), o.Revision).Scan(&id, &out.ExpiresAt, &out.Reused)
		if err == nil {
			out.ID = id
			out.Parts, err = storage.List(ctx, tx, "SELECT part_idx FROM kit_oxs_parts WHERE upload_id=? ORDER BY part_idx", []any{id}, func(row scanner) (i int, e error) { e = row.Scan(&i); return })
			return out, err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		var count int
		if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_oxs_uploads WHERE owner_id=?", uid).Scan(&count); err != nil {
			return out, err
		}
		if count >= 12 {
			return out, limited
		}
		var original string
		err = tx.QueryRowContext(ctx, `SELECT f.id FROM kit_files f JOIN kit_oxs_media m ON m.file_id=f.id WHERE
   f.owner=? AND f.digest=? AND f.size=? AND m.media_type=? AND m.node_alias=? AND m.parent_id='' AND m.trashed_at=0
   AND (m.expires_at=0 OR m.expires_at>?) LIMIT 1`, uid, in.Digest, in.Size, media, node.Alias, c.now()).Scan(&original)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		out.Reused = original != ""
		if err = x.quota(c, tx, o, node, in.Size, "", out.Reused); err != nil {
			return out, err
		}
		loc, _, err := x.Open(node)
		if err != nil {
			return out, storageOffline
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO kit_oxs_uploads(upload_id,owner_id,signature,payload,node_alias,loc_json,media_type,size_bytes,expires_at,reused_id,policy_rev)
   VALUES(?,?,?,?,?,?,?,?,?,?,?)`, out.ID, uid, sig, encoded(in), node.Alias, encoded(loc), media, in.Size, out.ExpiresAt, original, o.Revision)
		return out, err
	})
}
func handleOxsPart(c *request, in p.OxsPart) (p.Empty, error) {
	id := c.path("id")
	x := c.s.oxs()
	ctx := c.ctx()
	u, err := loadSession(c, x.db, id)
	if err != nil {
		return p.Empty{}, err
	}
	if u.Source != "" || len(in.Data) == 0 || len(in.Data) != oxs.Size(u.Input.Size, in.Index) {
		return p.Empty{}, mediaInvalid
	}
	if in.Index == 0 {
		if kind, e := oxs.Media(u.Input.Name, in.Data); e != nil || kind != u.Media {
			return p.Empty{}, mediaInvalid
		}
	}
	checksum := oxs.Digest(in.Data)
	check := func(db reader) (bool, error) {
		var prior string
		e := db.QueryRowContext(ctx, "SELECT checksum FROM kit_oxs_parts WHERE upload_id=? AND part_idx=?", id, in.Index).Scan(&prior)
		if errors.Is(e, sql.ErrNoRows) {
			return false, nil
		}
		if e != nil {
			return false, e
		}
		if checksum != prior {
			return true, conflict
		}
		return true, nil
	}
	if done, e := check(x.db); done || e != nil {
		return p.Empty{}, e
	}
	s, err := x.Store(u.Location)
	if err != nil {
		return p.Empty{}, storageOffline
	}
	key := random(24)
	if err = s.Put(ctx, key, in.Data); err != nil {
		return p.Empty{}, storageOffline
	}
	published := false
	_, err = mutate(c, nil, id, func(tx *sql.Tx) (p.Empty, error) {
		if _, e := loadSession(c, tx, id); e != nil {
			return p.Empty{}, e
		}
		if done, e := check(tx); done || e != nil {
			return p.Empty{}, e
		}
		_, e := tx.ExecContext(ctx, "INSERT INTO kit_oxs_parts(upload_id,part_idx,object_key,checksum) VALUES(?,?,?,?)", id, in.Index, key, checksum)
		published = e == nil
		return p.Empty{}, e
	})
	if err != nil || !published {
		loc := u.Location
		loc.Keys = []string{key}
		x.Rollback(ctx, loc)
	}
	return p.Empty{}, err
}

func handleOxsFinish(c *request, _ p.Empty) (p.File, error) {
	id := c.path("id")
	ctx := c.ctx()
	x := c.s.oxs()
	u, err := loadSession(c, x.db, id)
	if err != nil {
		return p.File{}, err
	}
	v := p.File{ID: random(20), CanDelete: true, OwnerID: c.session.User.ID, Name: u.Input.Name, Size: u.Input.Size, Digest: u.Input.Digest, CreatedAt: c.now()}
	loc := u.Location
	if u.Source != "" {
		loc, err = location(ctx, x.db, u.Source)
		if err != nil {
			return p.File{}, err
		}
	} else {
		loc.Keys, err = uploadKeys(ctx, x.db, id)
		if err != nil {
			return p.File{}, err
		}
		if len(loc.Keys) != oxs.Count(v.Size) {
			return p.File{}, fail(409, "missing_parts", "分片尚未全部上传")
		}
	}
	err = oxs.Scan(ctx, x.env("OXS_CLAMD_SOCKET"), func(scan func([]byte) error) error {
		return x.Walk(ctx, loc, v, func(i int, b []byte) error {
			if i == 0 {
				kind, e := oxs.Media(v.Name, b)
				if e != nil || kind != u.Media {
					return oxs.ErrCorrupt
				}
			}
			return scan(b)
		})
	})
	if errors.Is(err, oxs.ErrScanner) || errors.Is(err, oxs.ErrMalware) {
		if errors.Is(err, oxs.ErrMalware) {
			// 未发布的片段继续沿用清理队列。去重上传只解除会话，不触碰原文件。
			_ = storage.Write(ctx, x.db, func(tx *sql.Tx) error {
				if e := x.lockSystem(ctx, tx); e != nil {
					return e
				}
				if _, e := loadSession(c, tx, id); e != nil {
					return e
				}
				return x.abort(ctx, tx, id)
			})
		}
		return p.File{}, scanProblem(err)
	}
	if errors.Is(err, oxs.ErrCorrupt) {
		return p.File{}, mediaInvalid
	}
	if err != nil {
		return p.File{}, storageOffline
	}
	return mutate(c, nil, v.ID, func(tx *sql.Tx) (p.File, error) {
		if _, err := loadSession(c, tx, id); err != nil {
			return v, err
		}
		o, err := oxsPolicy(ctx, tx)
		if err != nil {
			return v, err
		}
		if o.Revision != u.Policy {
			return v, fail(409, "policy_changed", "存储配置已更改，请取消后重新上传")
		}
		if u.Source != "" {
			a, e := c.scanOxs(tx.QueryRowContext(ctx, oxsSelect+"f.id=? AND f.owner=?", u.Source, v.OwnerID))
			if e != nil {
				return v, e
			}
			if a.File.Digest != v.Digest || a.Parent != "" || a.TrashedAt != 0 || a.ExpiresAt > 0 && a.ExpiresAt <= c.now() {
				return v, conflict
			}
			live, e := location(ctx, tx, u.Source)
			if e != nil {
				return v, e
			}
			if live.Node.Alias != u.Location.Node.Alias || !slices.Equal(live.Keys, loc.Keys) {
				return v, conflict
			}
		}
		if err = x.quota(c, tx, o, loc.Node, v.Size, id, u.Source != ""); err != nil {
			return v, err
		}
		if err = x.publish(ctx, tx, v, loc, u.Input, u.Media, u.Source != ""); err != nil {
			return v, err
		}
		if u.Input.Ticket != "" {
			ticket, e := c.oxsTicket(tx, u.Input.Ticket)
			if e != nil {
				return v, e
			}
			if _, e = tx.ExecContext(ctx, "UPDATE kit_oxs_media SET ref_text=? WHERE file_id=?", ticket.Reference, v.ID); e != nil {
				return v, e
			}
			if e = revisionUpdated(tx.ExecContext(ctx, "DELETE FROM kit_oxs_tickets WHERE ticket_hash=?", u.Input.Ticket)); e != nil {
				return v, e
			}
		}
		if err = closeUpload(ctx, tx, id); err != nil {
			return v, err
		}
		if u.Input.Replace != "" {
			if err = c.swapVersion(tx, u.Input.Replace, v.ID, u.Input.Revision); err != nil {
				return v, err
			}
			v.ID = u.Input.Replace
			return c.scanFile(tx.QueryRowContext(ctx, fileQuery+"f.id=?", v.ID))
		}
		return v, nil
	})
}

func (x *oxsStore) publish(ctx context.Context, tx *sql.Tx, f p.File, loc oxs.Location, in p.OxsBegin, media string, reused bool) error {
	if _, err := tx.ExecContext(ctx, "INSERT INTO kit_files(id,owner,name,size,digest,created) VALUES(?,?,?,?,?,?)", f.ID, f.OwnerID, f.Name, f.Size, f.Digest, f.CreatedAt); err != nil {
		return err
	}
	if err := addLocation(ctx, tx, f.ID, loc); err != nil {
		return err
	}
	folder, err := folderDefault(ctx, tx, f.OwnerID, in.Folder)
	if err != nil {
		return err
	}
	if folder.Path == "" {
		folder.Access = "scope"
	}
	if _, err := tx.ExecContext(ctx, "UPDATE kit_oxs_media SET media_type=?,module_key=?,folder_path=?,category=?,access_mode=?,subject_key=? WHERE file_id=?", media, in.Module, in.Folder, in.Category, folder.Access, folder.Subject, f.ID); err != nil {
		return err
	}
	if reused {
		return nil
	}
	return x.usage(ctx, tx, loc.Node.Alias, 0, f.Size, 0)
}

// 单次上传仍使用原有协议和大小上限；与媒体库共用策略、配额及文件定位。
func (x *oxsStore) upload(c *request, v p.File, data []byte) (p.File, error) {
	media, err := oxs.Media(v.Name, data)
	if err != nil {
		return p.File{}, mediaInvalid
	}
	ctx := c.ctx()
	o, err := oxsPolicy(ctx, x.db)
	if err != nil {
		return p.File{}, err
	}
	n, err := oxs.Select(o, x.Tenant, "files", media, v.Size)
	if err != nil {
		return p.File{}, storageOffline
	}
	// 先拒绝明显超额的请求，发布时在锁内复核，避免竞争或策略变更。
	if err = storage.Write(ctx, x.db, func(tx *sql.Tx) error {
		return x.quota(c, tx, o, n, v.Size, "", false)
	}); err != nil {
		return p.File{}, err
	}
	if err = x.scanUpload(ctx, data); err != nil {
		return p.File{}, err
	}
	loc, s, err := x.Open(n)
	if err != nil {
		return p.File{}, storageOffline
	}
	loc.Keys = []string{v.ID}
	if err = s.Put(ctx, v.ID, data); err != nil {
		return p.File{}, storageOffline
	}
	result, err := mutate(c, nil, v.ID, func(tx *sql.Tx) (p.File, error) {
		live, e := oxsPolicy(ctx, tx)
		if e != nil {
			return v, e
		}
		if live.Revision != o.Revision {
			return v, conflict
		}
		if e = x.quota(c, tx, live, n, v.Size, "", false); e != nil {
			return v, e
		}
		return v, x.publish(ctx, tx, v, loc, p.OxsBegin{Module: "files"}, media, false)
	})
	if err != nil {
		x.Rollback(ctx, loc)
	}
	return result, err
}

func scanProblem(err error) error {
	if errors.Is(err, oxs.ErrMalware) {
		return fail(422, "file_rejected", "文件未通过恶意内容检查")
	}
	return fail(503, "scanner_unavailable", "文件检查服务不可用，请稍后重试")
}

func (s *Server) scanUpload(ctx context.Context, data []byte) error {
	if err := oxs.Scan(ctx, s.env("OXS_CLAMD_SOCKET"), func(send func([]byte) error) error { return send(data) }); err != nil {
		return scanProblem(err)
	}
	return nil
}
