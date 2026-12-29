package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

const recordProjection = `SELECT id,object_id,kind,version_no,updated_at,captured_at,expires_at FROM kit_record_archive WHERE purged_at=0 AND (expires_at=0 OR expires_at>?)`
const maxArchiveText = 4 << 20
const archiveChunk = 32768

func scanBusinessRecord(r scanner) (v p.BusinessRecord, e error) {
	e = r.Scan(&v.ID, &v.ObjectID, &v.Kind, &v.Revision, &v.Updated, &v.Captured, &v.Expires)
	return
}
func businessArchives(c *request, in p.BusinessArchiveQuery) (out p.BusinessArchiveList, err error) {
	q := strings.Replace(recordProjection, " FROM kit_record_archive", ",COALESCE((SELECT body FROM kit_record_parts p WHERE p.archive_id=kit_record_archive.id AND p.part_no=-1),'') AS label_box FROM kit_record_archive", 1)
	args := []any{c.now()}
	if in.Kind != "" {
		q += " AND kind=?"
		args = append(args, in.Kind)
	}
	if in.ObjectID != "" {
		q += " AND object_id=?"
		args = append(args, in.ObjectID)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY captured_at DESC,id", args, func(row scanner) (v p.BusinessRecord, e error) {
		var sealed string
		if e = row.Scan(&v.ID, &v.ObjectID, &v.Kind, &v.Revision, &v.Updated, &v.Captured, &v.Expires, &sealed); e != nil {
			return v, e
		}
		if sealed != "" {
			if raw, err := c.s.retention().box.Open(sealed, "title:"+encoded(v)); err == nil {
				v.Title = string(raw)
			}
		}
		return v, nil
	})
	return
}
func (s *Server) captureSnapshot(ctx context.Context, tx *sql.Tx, v p.BusinessRecord, title string) error {
	snapshot := p.BusinessSnapshot{Record: v, Title: title}
	q := `SELECT owner,category,state FROM kit_tickets WHERE id=? AND revision=? AND state='closed'`
	entries := `SELECT revision,actor,COALESCE((SELECT display_name FROM users WHERE id=kit_ticket_entries.actor),''),action,created_at,body,'','','',filename,file_digest FROM kit_ticket_entries WHERE ticket_id=? AND revision<=? ORDER BY revision`
	if v.Kind == "article" {
		q = `SELECT a.author,x.category,a.state FROM kit_articles a JOIN kit_article_versions x ON x.article_id=a.id AND x.version_no=a.revision WHERE a.id=? AND a.revision=? AND a.state='archived' AND a.live_revision=0`
		entries = `SELECT version_no,editor,COALESCE((SELECT display_name FROM users WHERE id=kit_article_versions.editor),''),action,created_at,content,title,category,summary,'','' FROM kit_article_versions WHERE article_id=? AND version_no<=? ORDER BY version_no`
	}
	if err := tx.QueryRowContext(ctx, q+lockRow(s.db), v.ObjectID, v.Revision).Scan(&snapshot.Owner, &snapshot.Category, &snapshot.State); err != nil {
		return err
	}
	// 只存附件引用信息，不复制文件，也不产生新的下载授权。
	rows, err := tx.QueryContext(ctx, entries, v.ObjectID, v.Revision)
	if err != nil {
		return err
	}
	defer rows.Close()
	size := 0
	for rows.Next() {
		var line p.ArchiveEntry
		if err = rows.Scan(&line.Revision, &line.Actor, &line.ActorName, &line.Action, &line.At, &line.Text, &line.Title, &line.Category, &line.Summary, &line.File, &line.FileDigest); err != nil {
			return err
		}
		size += len(line.Text) + len(line.Summary) + len(line.Title) + len(line.File) + len(line.Category) + len(line.Actor) + len(line.ActorName) + 64
		if size > maxArchiveText {
			return fail(413, "archive_size", "该记录超出归档大小限制")
		}
		snapshot.Entries = append(snapshot.Entries, line)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(snapshot.Entries) == 0 || snapshot.Entries[len(snapshot.Entries)-1].Revision != v.Revision {
		return conflict
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	if len(raw) > maxArchiveText {
		return fail(413, "archive_size", "该记录超出归档大小限制")
	}
	data, err := s.retention().box.Seal(raw, encoded(v))
	if err != nil {
		return err
	}
	if err = revisionUpdated(tx.ExecContext(ctx, `INSERT INTO kit_record_archive(id,kind,object_id,version_no,updated_at,captured_at,expires_at,purged_at) VALUES(?,?,?,?,?,?,?,0)`, v.ID, v.Kind, v.ObjectID, v.Revision, v.Updated, v.Captured, v.Expires)); err != nil {
		return err
	}
	// 列表只读取加密标题，不读取整份正文。
	label, err := s.retention().box.Seal([]byte(title), "title:"+encoded(v))
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO kit_record_parts(archive_id,part_no,body) VALUES(?,-1,?)", v.ID, label); err != nil {
		return err
	}
	for index := 0; len(data) > 0; index++ {
		n := min(archiveChunk, len(data))
		if _, err = tx.ExecContext(ctx, "INSERT INTO kit_record_parts(archive_id,part_no,body) VALUES(?,?,?)", v.ID, index, data[:n]); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}
func viewArchive(c *request, _ p.Empty) (p.BusinessSnapshot, error) {
	id := c.path("id")
	return mutate(c, nil, id, func(tx *sql.Tx) (out p.BusinessSnapshot, err error) {
		v, e := scanBusinessRecord(tx.QueryRowContext(c.ctx(), recordProjection+" AND id=?", c.now(), id))
		if e != nil {
			return out, e
		}
		rows, e := tx.QueryContext(c.ctx(), "SELECT part_no,body FROM kit_record_parts WHERE archive_id=? AND part_no>=0 ORDER BY part_no", id)
		if e != nil {
			return out, e
		}
		defer rows.Close()
		invalid := fail(409, "archive_invalid", "归档内容未通过校验")
		var data strings.Builder
		for i := 0; rows.Next(); i++ {
			var n int
			var part string
			if e = rows.Scan(&n, &part); e != nil {
				return out, e
			}
			if n != i || len(part) > archiveChunk || data.Len()+len(part) > maxArchiveText*2 {
				return out, invalid
			}
			data.WriteString(part)
		}
		if e = rows.Err(); e != nil {
			return out, e
		}
		raw, e := c.s.retention().box.Open(data.String(), encoded(v))
		if e != nil || json.Unmarshal(raw, &out) != nil || v != out.Record {
			return p.BusinessSnapshot{}, invalid
		}
		return out, nil
	})
}

// 仅清理到期归档的内容，保留版本索引避免原记录再次自动入档。
func expireCopies(ctx context.Context, tx *sql.Tx, now int64, ids []string) error {
	for _, id := range ids {
		if err := identity.Updated(tx.ExecContext(ctx, "UPDATE kit_record_archive SET purged_at=? WHERE id=? AND expires_at>0 AND expires_at<=? AND purged_at=0", now, id, now)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM kit_record_parts WHERE archive_id=?", id); err != nil {
			return err
		}
	}
	return nil
}
