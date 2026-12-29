package platform

import (
	"database/sql"
	"slices"
	"strconv"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerModule(moduleSpec{Key: "recycle", Title: "回收站", Description: "恢复删除的记录，保存业务历史并管理到期清理",
		Menus: []p.Menu{moduleMenu("recycle", "kit_resources", "回收站", "Recycle bin", "owner", 77)},
		Routes: []route{
			endpoint("RetentionRules", "GET", "/retention/rules", "owner", "业务数据保留规则与执行状态", retentionRules),
			endpoint("SetRetention", "PUT", "/retention/rules/{kind}", "owner", "保存业务归档规则", setRetention),
			endpoint("PreviewArchive", "POST", "/retention/preview", "owner", "按状态和时间预览本批业务归档", previewBusinessArchive),
			endpoint("ArchiveRecords", "POST", "/retention/archive", "owner", "归档已核对的业务记录", archiveRecords),
			endpoint("BusinessArchives", "GET", "/retention/records", "owner", "可查看的业务归档", businessArchives),
			endpoint("ViewArchive", "POST", "/retention/records/{id}/view", "owner", "核验并读取归档历史", viewArchive),
			endpoint("RecycleList", "GET", "/recycle", "owner", "查看回收中的业务记录、文章和文件", recycleList),
			endpoint("RecycleArticle", "POST", "/recycle/articles/{id}", "owner", "将未发布的文章移到回收站", recycleArticle),
			endpoint("RestoreRecycled", "POST", "/recycle/{kind}/{id}/restore", "owner", "恢复一条回收记录", restoreRecycled),
			endpoint("PurgeRecycled", "POST", "/recycle/{kind}/{id}/purge", "owner", "确认后永久删除一条回收记录", purgeRecycled),
		}, Setup: setupRetention, Worker: retentionWorker})
}

// 索引只存定位信息。原记录和历史留在所属模块，文件直接沿用媒体库。
const recycleSchema = `CREATE TABLE kit_recycle(
 id VARCHAR(64) PRIMARY KEY,kind VARCHAR(32) NOT NULL,module_key VARCHAR(128) NOT NULL,
 object_key VARCHAR(128) NOT NULL,revision BIGINT NOT NULL,title VARCHAR(255) NOT NULL,
 removed_by VARCHAR(128) NOT NULL,removed_at BIGINT NOT NULL,
 UNIQUE(kind,module_key,object_key)
);
CREATE INDEX kit_recycle_time ON kit_recycle(removed_at,id);`

func (c *request) recycle(tx *sql.Tx, kind, module, target, title string, rev int64) error {
	_, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_recycle(id,kind,module_key,object_key,revision,title,removed_by,removed_at) VALUES(?,?,?,?,?,?,?,?)",
		identity.ID(), kind, module, target, rev, title, c.login.UserID, c.now())
	return err
}

func (c *request) recordRecycling(ext Extension) codegen.Recycle {
	return func(tx *sql.Tx, id, rev int64) error {
		before := c.session
		if err := c.authenticate(tx); err != nil {
			return sql.ErrNoRows
		}
		if before.User.ID != c.session.User.ID || before.User.Unit != c.session.User.Unit || before.Role.Scope != c.session.Role.Scope {
			return sql.ErrNoRows
		}
		key := strconv.FormatInt(id, 10)
		if err := c.recycle(tx, "record", ext.Key, key, ext.Name+" · #"+key, rev); err != nil {
			return err
		}
		return c.audit(tx, c.login.UserID, ext.Key+"/"+key)
	}
}

func recycleList(c *request, in p.RecycleQuery) (out p.RecycleList, err error) {
	out.Kinds = []string{"record"}
	if c.s.cfg.active["articles"] {
		out.Kinds = append(out.Kinds, "article")
	}
	if c.s.oxs() != nil {
		out.Kinds = append(out.Kinds, "file")
	}
	if in.Kind != "" && !slices.Contains(out.Kinds, in.Kind) {
		return out, bad("kind")
	}
	q := "SELECT id,kind,title,removed_at,revision FROM kit_recycle WHERE kind='record'"
	if c.s.cfg.active["articles"] {
		q += " OR kind='article'"
	}
	if c.s.oxs() != nil {
		q += " UNION ALL SELECT f.id,'file',f.name,m.trashed_at,m.revision FROM kit_files f JOIN kit_oxs_media m ON m.file_id=f.id WHERE m.trashed_at>0 AND m.parent_id=''"
	}
	q = "SELECT id,kind,title,removed_at,revision FROM (" + q + ") AS bin_items"
	var args []any
	if in.Kind != "" {
		q += " WHERE kind=?"
		args = append(args, in.Kind)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY removed_at DESC,id DESC", args, func(row scanner) (v p.Recycled, e error) {
		e = row.Scan(&v.ID, &v.Kind, &v.Title, &v.DeletedAt, &v.Revision)
		return
	})
	return
}

func recycleArticle(c *request, in p.Revision) (p.Empty, error) {
	id := c.path("id")
	if !c.s.cfg.active["articles"] {
		return p.Empty{}, missing
	}
	return mutate(c, in, id, func(tx *sql.Tx) (out p.Empty, err error) {
		v, err := currentArticle(c, tx, id, true)
		if err != nil {
			return out, err
		}
		if v.Revision != in.Revision || v.Published != 0 || v.State == "pending" {
			return out, conflict
		}
		err = identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_articles SET state='recycled',updated_at=? WHERE id=? AND revision=? AND live_revision=0", c.now(), id, in.Revision))
		if err != nil {
			return out, err
		}
		return out, c.recycle(tx, "article", "articles", id, v.Title, v.Revision)
	})
}

func restoreRecycled(c *request, in p.RecycleChange) (p.Empty, error) {
	return recycleChange(c, in, false)
}
func purgeRecycled(c *request, in p.RecycleChange) (p.Empty, error) {
	if in.Confirm != c.path("id") {
		return p.Empty{}, bad("confirm")
	}
	return recycleChange(c, in, true)
}
func recycleChange(c *request, in p.RecycleChange, purge bool) (p.Empty, error) {
	id, kind := c.path("id"), c.path("kind")
	if in.Revision < 1 || id == "" {
		return p.Empty{}, bad("revision")
	}
	if kind == "file" {
		if c.s.oxs() == nil {
			return p.Empty{}, missing
		}
		action := "restore"
		if purge {
			action = "purge"
		}
		return handleOxsChange(c, p.OxsChange{Action: action, Items: []p.OxsEdit{{ID: id, Revision: in.Revision}}})
	}
	return mutate(c, in, id, func(tx *sql.Tx) (out p.Empty, err error) {
		var key, module string
		if err = tx.QueryRowContext(c.ctx(), "SELECT module_key,object_key FROM kit_recycle WHERE id=? AND kind=? AND revision=?", id, kind, in.Revision).Scan(&module, &key); err != nil {
			return
		}
		switch kind {
		case "record":
			n, e := strconv.ParseInt(key, 10, 64)
			if e != nil || !validKey(module) || !slices.ContainsFunc(c.s.definition().Menus, func(m p.Menu) bool {
				return m.Component == "generated."+module && strings.HasPrefix(m.Path, "/generated/")
			}) {
				return out, fail(409, "missing_module", "请先启用对应业务模块")
			}
			err = codegen.Recover(c.ctx(), tx, storage.DialectFor(c.s.db), module, n, in.Revision, purge)
		case "article":
			if !c.s.cfg.active["articles"] {
				return out, missing
			}
			err = c.recoverArticle(tx, key, in.Revision, purge)
		default:
			return out, bad("kind")
		}
		if err != nil {
			return out, err
		}
		return out, identity.Updated(tx.ExecContext(c.ctx(), "DELETE FROM kit_recycle WHERE id=? AND revision=?", id, in.Revision))
	})
}

func (c *request) recoverArticle(tx *sql.Tx, id string, rev int64, purge bool) error {
	ctx := c.ctx()
	if purge {
		return identity.Updated(tx.ExecContext(ctx, "DELETE FROM kit_articles WHERE id=? AND revision=? AND state='recycled' AND live_revision=0", id, rev))
	}
	// 回收期间原作者可能已离职。恢复成草稿时由操作人接手，历史版本保留原编辑者。
	if err := identity.Updated(tx.ExecContext(ctx, `UPDATE kit_articles SET
        author=CASE WHEN EXISTS(SELECT 1 FROM users u WHERE u.id=kit_articles.author AND u.disabled<>0) THEN ? ELSE author END,
        revision=revision+1,state='draft',starts=0,ends=0,pinned=0,updated_at=?
        WHERE id=? AND revision=? AND state='recycled' AND live_revision=0`, c.login.UserID, c.now(), id, rev)); err != nil {
		return err
	}
	return identity.Updated(tx.ExecContext(ctx, `INSERT INTO kit_article_versions(article_id,version_no,action,editor,title,category,summary,content,created_at)
	SELECT article_id,version_no+1,'restore',?,title,category,summary,content,? FROM kit_article_versions WHERE article_id=? AND version_no=?`, c.login.UserID, c.now(), id, rev))
}
