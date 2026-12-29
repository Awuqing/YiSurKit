package platform

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

type oxsFormRef struct{ entry, key, owner string }
type oxsUsage struct {
	installed  []string
	forms      map[string][]oxsFormRef
	incomplete bool
}

// 已停用模块的历史记录仍引用原文件。表名和表达式仅来自服务端登记。
func oxsInstalled(ctx context.Context, db reader) ([]string, error) {
	return storage.List(ctx, db, `SELECT CASE WHEN module='kit.designer' AND version=3 THEN 'kit.designer.files' ELSE module END FROM kit_migrations WHERE
	 (version=1 AND module IN ('kit.tickets','kit.designer','kit.jobs')) OR (version=2 AND module='kit.messages') OR (version=3 AND module='kit.designer')`, nil, scanOxsID)
}

var oxsRefSources = []struct{ module, kind, key, table, condition string }{
	{"kit.designer.files", "form", "entry_id", "kit_designer_attachments", "r.file_id=f.id"},
	{"kit.tickets", "ticket", "ticket_id", "kit_ticket_entries", "r.file_id=f.id"},
	{"kit.messages", "message", "id", "kit_announcements", "r.sender_id=f.owner AND REPLACE(r.payload,f.id,'')<>r.payload"},
	{"kit.jobs", "job", "id", "kit_job_queue", "REPLACE(r.payload,f.id,'')<>r.payload"},
	{"kit.jobs", "schedule", "schedule_key", "kit_job_schedules", "REPLACE(r.payload,f.id,'')<>r.payload"},
}

func oxsUnusedWhere(installed []string) string {
	var q string
	for _, v := range oxsRefSources {
		if slices.Contains(installed, v.module) {
			q += " AND NOT EXISTS(SELECT 1 FROM " + v.table + " r WHERE " + v.condition + ")"
		}
	}
	return q
}

func (s *Server) oxsUsage(ctx context.Context, db reader) (oxsUsage, error) {
	var u oxsUsage
	var err error
	u.installed, err = oxsInstalled(ctx, db)
	if err == nil && slices.Contains(u.installed, "kit.designer") {
		u.forms, u.incomplete, err = s.oxsFormReferences(ctx, db, slices.Contains(u.installed, "kit.designer.files"))
	}
	return u, err
}

var fileInUse = fail(409, "file_referenced", "该文件存在业务引用，请先核对引用记录")
var referencesUnknown = fail(409, "references_unavailable", "无法完整核对历史附件，已保留原文件")

func (u oxsUsage) check(ctx context.Context, db reader, id string, manual bool) error {
	if u.incomplete {
		return referencesUnknown
	}
	if len(u.forms[id]) > 0 {
		return fileInUse
	}
	var ok bool
	q := "SELECT EXISTS(SELECT 1 FROM kit_files f WHERE f.id=?" + oxsUnusedWhere(u.installed)
	if manual {
		q += " AND NOT EXISTS(SELECT 1 FROM kit_oxs_media m WHERE m.file_id=f.id AND m.ref_text<>'')"
	}
	if err := db.QueryRowContext(ctx, q+")", id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return fileInUse
	}
	return nil
}

func handleOxsReferences(c *request, _ p.Empty) (p.OxsReferences, error) {
	out := p.OxsReferences{Items: []p.OxsReference{}}
	ctx, db := c.ctx(), c.s.db
	id := c.path("id")
	a, err := c.scanOxs(db.QueryRowContext(ctx, oxsSelect+"f.id=?", id))
	if err != nil {
		return out, err
	}
	if !a.File.CanDelete {
		return out, denied
	}
	out.CanPublish = c.session.Owner && a.File.Size <= blob.MaxBytes && a.Parent == "" && a.Module != "temporary" && a.TrashedAt == 0 && a.ExpiresAt == 0
	if err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kit_oxs_links WHERE file_id=? AND revision=? AND expires_at=0 AND uses_left=-1)`, id, a.Revision).Scan(&out.Published); err != nil {
		return out, err
	}
	u, err := c.s.oxsUsage(ctx, db)
	if err != nil {
		return out, err
	}
	out.Incomplete = u.incomplete
	add := func(kind, key string) {
		if len(out.Items) >= 100 {
			out.More = true
			return
		}
		out.Items = append(out.Items, p.OxsReference{Kind: kind, Key: key})
	}
	if a.Reference != "" {
		add("manual", a.Reference)
	}
	for _, ref := range u.forms[id] {
		key := ""
		if c.session.User.ID == ref.owner {
			key = ref.key + "/" + ref.entry
		}
		add("form", key)
	}
	for _, v := range oxsRefSources {
		if !slices.Contains(u.installed, v.module) {
			continue
		}
		// 在每个固定查询中约束文件 ID，不从请求拼接表、列或筛选条件。
		q := "SELECT DISTINCT r." + v.key + " FROM kit_files f JOIN " + v.table + " r ON " + v.condition + " WHERE f.id=?"
		args := []any{id}
		if v.kind == "form" {
			q = "SELECT DISTINCT CASE WHEN e.owner_id=? THEN e.doc_key || '/' || e.id ELSE '' END FROM kit_designer_attachments r JOIN kit_designer_entries e ON e.id=r.entry_id WHERE r.file_id=?"
			args = []any{c.session.User.ID, id}
		}
		keys, e := storage.List(ctx, db, q+" ORDER BY 1 LIMIT 101", args, scanOxsID)
		if e != nil {
			return out, e
		}
		for _, key := range keys {
			visible := c.session.User.ID == a.File.OwnerID
			switch v.kind {
			case "form":
				visible = key != ""
			case "ticket":
				visible = visible || c.allowed("tickets.manage")
			case "job", "schedule":
				visible = c.allowed("jobs.read")
			}
			if !visible {
				key = ""
			}
			add(v.kind, key)
		}
	}
	return out, nil
}

func (s *Server) oxsPurge(ctx context.Context, tx *sql.Tx, id string) error {
	u, err := s.oxsUsage(ctx, tx)
	if err != nil {
		return err
	}
	return u.purge(ctx, tx, id)
}

// 只清理上传者明确标为临时的文件。保留有业务引用、有效分享、版本和在途上传的文件。
func (x *oxsStore) retire(ctx context.Context, tx *sql.Tx, o p.OxsPolicy) (int, error) {
	if o.TemporaryDays == 0 && o.TrashDays == 0 {
		return 0, nil
	}
	now := x.now()
	q := `SELECT f.id,m.trashed_at FROM kit_files f JOIN kit_oxs_media m ON f.id=m.file_id
	 WHERE m.parent_id='' AND m.ref_text='' AND (
	  (m.trashed_at>0 AND m.trashed_at<=?) OR
	  (m.trashed_at=0 AND m.module_key='temporary' AND f.created<=?
	   AND NOT EXISTS(SELECT 1 FROM kit_oxs_links l WHERE l.file_id=f.id)
	   AND NOT EXISTS(SELECT 1 FROM kit_oxs_media v WHERE v.parent_id=f.id)
	   AND NOT EXISTS(SELECT 1 FROM kit_oxs_uploads p WHERE p.reused_id=f.id OR (p.owner_id=f.owner AND REPLACE(p.payload,f.id,'')<>p.payload))))`
	cutoff := func(days int) int64 {
		if days == 0 {
			return -1
		}
		return now - int64(days)*86400
	}
	installed, err := oxsInstalled(ctx, tx)
	if err != nil {
		return 0, err
	}
	type row struct {
		id    string
		trash int64
	}
	// 表单引用在密文中，先按 SQL 排除普通业务引用。每轮最多处理 30 份。
	const size = 128
	var u oxsUsage
	n := 0
	after := ""
	for {
		candidates, err := storage.List(ctx, tx, q+oxsUnusedWhere(installed)+" AND f.id>? ORDER BY f.id LIMIT 128", []any{cutoff(o.TrashDays), cutoff(o.TemporaryDays), after}, func(s scanner) (v row, e error) { e = s.Scan(&v.id, &v.trash); return })
		if err != nil || len(candidates) == 0 {
			return n, err
		}
		if after == "" {
			u, err = x.oxsUsage(ctx, tx)
			if err != nil || u.incomplete {
				return 0, err
			}
		}
		for _, v := range candidates {
			if len(u.forms[v.id]) != 0 {
				continue
			}
			action := "OxsExpireTemporary"
			if v.trash > 0 {
				action = "OxsPurgeExpired"
				if err = u.purge(ctx, tx, v.id); errors.Is(err, fileInUse) {
					continue
				}
			} else {
				err = identity.Updated(tx.ExecContext(ctx, "UPDATE kit_oxs_media SET trashed_at=?,revision=revision+1 WHERE file_id=? AND trashed_at=0", now, v.id))
			}
			if err != nil {
				return 0, err
			}
			if err = identity.Audit(ctx, tx, "", action, v.id, identity.ID(), now); err != nil {
				return 0, err
			}
			n++
			if n == 30 {
				return n, nil
			}
		}
		if len(candidates) < size {
			return n, nil
		}
		after = candidates[len(candidates)-1].id
	}
}
