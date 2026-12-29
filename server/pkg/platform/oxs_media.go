package platform

import (
	"context"
	"database/sql"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/oxs"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const oxsJoin = " FROM kit_files f JOIN kit_accounts u ON u.id=f.owner LEFT JOIN kit_oxs_media m ON m.file_id=f.id WHERE "
const oxsSelect = `SELECT f.id,f.owner,f.name,f.size,f.digest,f.created,coalesce(m.folder_path,''),coalesce(m.category,''),coalesce(m.module_key,'files'),
 coalesce(m.media_type,''),coalesce(m.access_mode,'scope'),coalesce(m.subject_key,''),coalesce(m.ref_text,''),
 coalesce(m.trashed_at,0),coalesce(m.expires_at,0),coalesce(m.revision,0),coalesce(m.parent_id,'')` + oxsJoin

func (c *request) scanOxs(row scanner) (v p.OxsAsset, err error) {
	f := &v.File
	err = row.Scan(&f.ID, &f.OwnerID, &f.Name, &f.Size, &f.Digest, &f.CreatedAt, &v.Folder, &v.Category, &v.Module, &v.Media,
		&v.Access, &v.Subject, &v.Reference, &v.TrashedAt, &v.ExpiresAt, &v.Revision, &v.Parent)
	f.CanDelete = c.canDeleteFile(f.OwnerID)
	return
}
func (c *request) oxsWhere(view, parent string) (string, []any, error) {
	user := c.session.User
	where, args := c.scope()
	// 旧文件继承原范围。显式指定的接收者必须在本站点登录并拥有文件权限。
	if c.session.Role.Key != "admin" {
		where = "(((" + where + ") AND COALESCE(m.access_mode,'scope')='scope') OR f.owner=? OR m.access_mode='tenant' OR (m.access_mode='user' AND m.subject_key=?) OR (m.access_mode='role' AND m.subject_key=?) OR (m.access_mode='unit' AND m.subject_key=? AND EXISTS(SELECT 1 FROM kit_units d WHERE d.\"key\"=m.subject_key AND d.enabled=1)))"
		args = append(args, user.ID, user.ID, c.session.Role.Key, user.Unit)
		if c.s.cfg.active["tickets"] {
			ticket := "t.owner=?"
			if c.allowed("tickets.manage") {
				ticket = "1=1"
			} else {
				args = append(args, user.ID)
			}
			where = "(" + where + " OR (m.access_mode='ticket' AND EXISTS(SELECT 1 FROM kit_ticket_entries e JOIN kit_tickets t ON t.id=e.ticket_id WHERE e.file_id=f.id AND e.ticket_id=m.subject_key AND e.file_digest=f.digest AND e.actor=f.owner AND " + ticket + ")))"
		}
	}
	switch view {
	case "", "active":
		where, args = c.withSharedFiles(where, args, true)
		where += " AND COALESCE(m.parent_id,'')='' AND COALESCE(m.trashed_at,0)=0 AND (COALESCE(m.expires_at,0)=0 OR m.expires_at>?)"
		args = append(args, c.now())
	case "trash", "versions":
		where, args = "1=1", nil
		if c.session.Role.Key != "admin" {
			where = "f.owner=?"
			args = []any{user.ID}
		}
		if view == "trash" {
			where += " AND m.parent_id='' AND (m.trashed_at>0 OR (m.expires_at>0 AND m.expires_at<=?))"
			args = append(args, c.now())
		} else {
			if !oxs.Subject(parent) {
				return "", nil, bad("parent")
			}
			where += " AND m.parent_id=?"
			args = append(args, parent)
		}
	default:
		return "", nil, bad("view")
	}
	return where, args, nil
}

func handleOxsAssets(c *request, in p.OxsSearch) (p.OxsAssets, error) {
	var out p.OxsAssets
	q, args, err := c.oxsWhere(in.View, in.Parent)
	if err != nil {
		return out, err
	}
	if in.Folder != "" {
		q += " AND m.folder_path=?"
		args = append(args, in.Folder)
	}
	if in.Category != "" {
		q += " AND m.category=?"
		args = append(args, in.Category)
	}
	if in.Reference != "" {
		if c.session.Role.Key != "admin" {
			q += " AND f.owner=?"
			args = append(args, c.session.User.ID)
		}
		q += " AND m.ref_text=?"
		args = append(args, in.Reference)
	}
	if in.Name != "" {
		q += " AND replace(lower(f.name),lower(?),'')<>lower(f.name)"
		args = append(args, in.Name)
	}
	out.Items, out.Total, err = page(c, in.Page, oxsSelect+q+" ORDER BY f.rowid DESC", args, c.scanOxs)
	for i, v := range out.Items {
		if !v.File.CanDelete {
			out.Items[i].Subject = ""
			out.Items[i].Reference = ""
		}
	}
	return out, err
}
func validFolder(path string) bool {
	if path == "" {
		return true
	}
	if !textOK(path, 256) || strings.Contains(path, "\\") || strings.Count(path, "/") >= 8 {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if part == "." || part == ".." || !textOK(part, 48) || strings.TrimSpace(part) != part {
			return false
		}
	}
	return true
}
func (c *request) editAsset(tx *sql.Tx, id string, revision int64) (p.OxsAsset, error) {
	a, err := c.scanOxs(tx.QueryRowContext(c.ctx(), oxsSelect+"f.id=?", id))
	if err != nil {
		return a, err
	}
	if !a.File.CanDelete {
		return a, denied
	}
	if a.Revision != revision {
		return a, conflict
	}
	if a.Revision == 0 {
		if err := addLocation(c.ctx(), tx, id, oxs.Base(id)); err != nil {
			return a, err
		}
		a.Revision = 1
	}
	return a, nil
}
func (u oxsUsage) purge(ctx context.Context, tx *sql.Tx, id string) error {
	if err := u.check(ctx, tx, id, true); err != nil {
		return err
	}
	versions, err := storage.List(ctx, tx, "SELECT file_id FROM kit_oxs_media WHERE parent_id=?", []any{id}, scanOxsID)
	if err != nil {
		return err
	}
	for _, version := range versions {
		if err = u.check(ctx, tx, version, true); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM kit_oxs_links WHERE file_id=?", id); err != nil {
		return err
	}
	// 包含之前保存的版本，物理删除由现有清理任务在提交后幂等执行。
	if _, err := tx.ExecContext(ctx, "INSERT INTO kit_removed_files(id) SELECT id FROM kit_files WHERE id=? OR id IN(SELECT file_id FROM kit_oxs_media WHERE parent_id=?)", id, id); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM kit_files WHERE id=? OR id IN(SELECT file_id FROM kit_oxs_media WHERE parent_id=?)", id, id)
	return err
}
func handleOxsChange(c *request, in p.OxsChange) (p.Empty, error) {
	if len(in.Items) < 1 || len(in.Items) > 100 || !validFolder(in.Folder) || in.Category != "" && !textOK(in.Category, 48) || in.Reference != "" && !textOK(in.Reference, 128) {
		return p.Empty{}, bad("items")
	}
	ctx := c.ctx()
	return mutate(c, in, in.Items[0].ID, func(tx *sql.Tx) (p.Empty, error) {
		var refs oxsUsage
		if in.Action == "trash" || in.Action == "purge" || in.Action == "expires" && in.ExpiresAt > 0 {
			var e error
			if refs, e = c.s.oxsUsage(ctx, tx); e != nil {
				return p.Empty{}, e
			}
		}
		for _, item := range in.Items {
			a, err := c.editAsset(tx, item.ID, item.Revision)
			if err != nil {
				return p.Empty{}, err
			}
			if (c.op.Name == "RestoreRecycled" || c.op.Name == "PurgeRecycled") && (a.TrashedAt == 0 || a.Parent != "") {
				return p.Empty{}, conflict
			}
			inactive := a.TrashedAt > 0 || a.ExpiresAt > 0 && a.ExpiresAt <= c.now()
			if a.Parent != "" && in.Action != "recover" && in.Action != "purge" || inactive && in.Action != "restore" && in.Action != "purge" && in.Action != "reference" {
				return p.Empty{}, conflict
			}
			switch in.Action {
			case "move":
				a.Folder = in.Folder
				d, e := folderDefault(ctx, tx, a.File.OwnerID, a.Folder)
				if e != nil {
					return p.Empty{}, e
				}
				if d.Path != "" {
					a.Access, a.Subject = d.Access, d.Subject
				}
			case "category":
				a.Category = in.Category
			case "rename":
				if len(in.Items) != 1 || !oxs.Filename(in.Name) || !strings.EqualFold(oxsSuffix(a.File.Name), oxsSuffix(in.Name)) {
					return p.Empty{}, bad("name")
				}
				if _, err = tx.ExecContext(ctx, "UPDATE kit_files SET name=? WHERE id=?", in.Name, item.ID); err != nil {
					return p.Empty{}, err
				}
			case "reference":
				a.Reference = in.Reference
			case "access":
				if in.Access == "ticket" {
					if !c.s.cfg.active["tickets"] || !oxs.Subject(in.Subject) {
						return p.Empty{}, bad("subject")
					}
					if _, e := currentTicket(c, tx, in.Subject); e != nil {
						return p.Empty{}, e
					}
					var attached bool
					if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_ticket_entries WHERE ticket_id=? AND file_id=? AND file_digest=? AND actor=?)", in.Subject, item.ID, a.File.Digest, a.File.OwnerID).Scan(&attached); err != nil {
						return p.Empty{}, err
					}
					if !attached {
						return p.Empty{}, bad("subject")
					}
				} else if err = validOxsAccess(ctx, tx, in.Access, in.Subject); err != nil {
					return p.Empty{}, err
				}
				a.Access, a.Subject = in.Access, in.Subject
			case "expires":
				if in.ExpiresAt != 0 && (in.ExpiresAt <= c.now() || in.ExpiresAt > c.now()+3650*86400) {
					return p.Empty{}, bad("expiresAt")
				}
				if in.ExpiresAt > 0 {
					if err = refs.check(ctx, tx, item.ID, false); err != nil {
						return p.Empty{}, err
					}
				}
				a.ExpiresAt = in.ExpiresAt
			case "trash":
				if err = refs.check(ctx, tx, item.ID, true); err != nil {
					return p.Empty{}, err
				}
				a.TrashedAt = c.now()
			case "restore":
				if !inactive {
					return p.Empty{}, conflict
				}
				a.TrashedAt, a.ExpiresAt = 0, 0
			case "purge":
				if !inactive && a.Parent == "" {
					return p.Empty{}, conflict
				}
				if err = refs.purge(ctx, tx, item.ID); err != nil {
					return p.Empty{}, err
				}
				continue
			case "recover":
				if a.Parent == "" || len(in.Items) != 1 {
					return p.Empty{}, bad("parent")
				}
				if err = c.swapVersion(tx, a.Parent, item.ID, in.ParentRevision); err != nil {
					return p.Empty{}, err
				}
				continue
			default:
				return p.Empty{}, bad("action")
			}
			_, err = tx.ExecContext(ctx, `UPDATE kit_oxs_media SET folder_path=?,category=?,access_mode=?,subject_key=?,ref_text=?,trashed_at=?,expires_at=?,revision=revision+1 WHERE file_id=?`,
				a.Folder, a.Category, a.Access, a.Subject, a.Reference, a.TrashedAt, a.ExpiresAt, item.ID)
			if err != nil {
				return p.Empty{}, err
			}
			if item.ID != in.Items[0].ID {
				if err = c.audit(tx, c.session.User.ID, item.ID); err != nil {
					return p.Empty{}, err
				}
			}
		}
		return p.Empty{}, nil
	})
}
func oxsSuffix(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[i:]
	}
	return ""
}

// 切换版本时保留文件 ID、所属目录、访问权限和引用。旧内容转成独立历史版本。
func (c *request) swapVersion(tx *sql.Tx, currentID, nextID string, revision int64) error {
	ctx := c.ctx()
	a, err := c.editAsset(tx, currentID, revision)
	if err != nil {
		return err
	}
	if a.Parent != "" || a.TrashedAt != 0 || a.ExpiresAt > 0 && a.ExpiresAt <= c.now() {
		return conflict
	}
	b, err := c.scanOxs(tx.QueryRowContext(ctx, oxsSelect+"f.id=?", nextID))
	if err != nil {
		return err
	}
	if a.File.OwnerID != b.File.OwnerID || !strings.EqualFold(oxsSuffix(a.File.Name), oxsSuffix(b.File.Name)) {
		return denied
	}
	refs, err := c.s.oxsUsage(ctx, tx)
	if err != nil {
		return err
	}
	if err = refs.check(ctx, tx, currentID, false); err != nil {
		return err
	}
	if err = refs.check(ctx, tx, nextID, false); err != nil {
		return err
	}
	old, err := location(ctx, tx, currentID)
	if err != nil {
		return err
	}
	newer, err := location(ctx, tx, nextID)
	if err != nil {
		return err
	}
	save := func(id, parent string, v p.OxsAsset, loc oxs.Location) error {
		if _, e := tx.ExecContext(ctx, "UPDATE kit_files SET size=?,digest=?,created=? WHERE id=?", v.File.Size, v.File.Digest, v.File.CreatedAt, id); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, "UPDATE kit_oxs_media SET loc_json=?,object_key=?,node_alias=?,media_type=?,parent_id=?,revision=revision+1 WHERE file_id=?", encoded(loc), loc.Keys[0], loc.Node.Alias, v.Media, parent, id)
		return e
	}
	if err = save(currentID, "", b, newer); err != nil {
		return err
	}
	return save(nextID, currentID, a, old)
}

func handleOxsRead(c *request, in p.OxsRead) (p.OxsPart, error) {
	var out p.OxsPart
	id := c.path("id")
	q, args, _ := c.oxsWhere("active", "")
	ctx := c.ctx()
	a, err := c.scanOxs(c.s.db.QueryRowContext(ctx, oxsSelect+q+" AND f.id=?", append(args, id)...))
	if err != nil {
		return out, err
	}
	if in.Digest != a.File.Digest || oxs.Size(a.File.Size, in.Index) == 0 {
		return out, conflict
	}
	x := c.s.oxs()
	loc, err := location(ctx, x.db, id)
	if err != nil {
		return out, err
	}
	var data []byte
	if in.Purpose == "document" {
		if in.Index != 0 {
			return out, bad("index")
		}
		raw, e := x.ReadSmall(ctx, loc)
		if e != nil || oxs.Digest(raw) != a.File.Digest {
			return out, storageOffline
		}
		data, err = oxs.OfficeText(a.File.Name, raw)
		if err != nil {
			return out, fail(422, "preview_unavailable", "文档无法预览，请下载后查看")
		}
	} else {
		data, err = x.Part(ctx, loc, a.File.Size, in.Index)
		if err != nil {
			return out, storageOffline
		}
	}
	err = storage.Write(ctx, x.db, func(tx *sql.Tx) error {
		if err := c.authenticate(tx); err != nil {
			return err
		}
		q, args, _ := c.oxsWhere("active", "")
		var match bool
		if e := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1"+oxsJoin+q+" AND f.id=? AND f.digest=?)", append(args, id, in.Digest)...).Scan(&match); e != nil {
			return e
		}
		if !match {
			return conflict
		}
		reads := int64(0)
		if in.Index == 0 {
			reads = 1
			action := "Download"
			if in.Purpose == "preview" || in.Purpose == "document" {
				action = "PreviewFile"
			}
			if e := identity.Audit(ctx, tx, c.session.User.ID, action, id, c.id, c.now()); e != nil {
				return e
			}
		}
		return x.usage(ctx, tx, loc.Node.Alias, reads, 0, int64(len(data)))
	})
	return p.OxsPart{Index: in.Index, Data: data}, err
}

func (x *oxsStore) prune(ctx context.Context) (int, error) {
	n := 0
	err := storage.Write(ctx, x.db, func(tx *sql.Tx) error {
		if err := x.lockSystem(ctx, tx); err != nil {
			return err
		}
		uploads, err := storage.List(ctx, tx, "SELECT upload_id FROM kit_oxs_uploads WHERE expires_at<=? LIMIT 30", []any{x.now()}, scanOxsID)
		if err != nil {
			return err
		}
		for _, id := range uploads {
			if err = x.abort(ctx, tx, id); err != nil {
				return err
			}
			n++
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM kit_oxs_tickets WHERE expires_at<=?", x.now()); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM kit_oxs_links WHERE (expires_at>0 AND expires_at<=?) OR uses_left=0 OR NOT EXISTS(SELECT 1 FROM kit_oxs_media m WHERE m.file_id=kit_oxs_links.file_id AND m.revision=kit_oxs_links.revision)`, x.now()); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE kit_oxs_media SET trashed_at=expires_at,revision=revision+1 WHERE expires_at>0 AND expires_at<=? AND trashed_at=0 AND parent_id=''", x.now()); err != nil {
			return err
		}
		o, err := oxsPolicy(ctx, tx)
		if err != nil {
			return err
		}
		retired, err := x.retire(ctx, tx, o)
		n += retired
		return err
	})
	return n, err
}
func scanOxsID(row scanner) (string, error) { var id string; err := row.Scan(&id); return id, err }
