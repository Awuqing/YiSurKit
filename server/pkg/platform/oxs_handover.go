package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/oxs"
	"github.com/Awuqing/YiSurKit/server/pkg/secret"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerHandover("files", "oxs", oxsHandoverItems, oxsHandoverMove)
}

// 仅移交明确设为私有、独占实体的根目录普通文件。无 OXS 信息的存量文件
// 继承账号范围，不能默认视作私有。未完成的替换、复用和临时链接也占用文件。
const handoverFiles = `SELECT f.id,m.revision,f.size
 FROM kit_files f JOIN kit_oxs_media m ON m.file_id=f.id
 WHERE f.owner=? AND m.access_mode='private' AND m.subject_key='' AND m.folder_path=''
 AND m.module_key IN ('media','files') AND m.ref_text='' AND m.trashed_at=0 AND m.expires_at=0
 AND m.parent_id='' AND m.revision>0 AND m.object_key<>'' AND m.media_type<>'' AND f.size>0 AND f.size<=?
 AND NOT EXISTS(SELECT 1 FROM kit_oxs_media v WHERE v.parent_id=f.id)
 AND NOT EXISTS(SELECT 1 FROM kit_oxs_media v WHERE v.object_key=m.object_key AND v.file_id<>f.id)
 AND NOT EXISTS(SELECT 1 FROM kit_oxs_links l WHERE l.file_id=f.id)
 AND NOT EXISTS(SELECT 1 FROM kit_resource_grants g WHERE g.resource_kind='file' AND g.resource_id=f.id AND (g.ends=0 OR g.ends>?))
 AND NOT EXISTS(SELECT 1 FROM kit_oxs_uploads p WHERE p.reused_id=f.id OR (p.owner_id=f.owner AND REPLACE(p.payload,f.id,'')<>p.payload))
 AND NOT EXISTS(SELECT 1 FROM kit_files g WHERE g.owner IN (f.owner,?) AND g.id<>f.id AND LOWER(g.name)=LOWER(f.name))
 AND NOT EXISTS(SELECT 1 FROM kit_oxs_folders d WHERE d.owner_id=? AND LOWER(d.folder_path)=LOWER(f.name))`

// 停用可选模块不等于删除历史附件。按已执行的迁移选择需要检查的表，
// 避免在从未启用相应模块的精简安装中访问不存在的表。
func oxsHandoverItems(c *request, db reader, source, target string) ([]handoverItem, string, error) {
	if !c.s.cfg.active["oxs"] || !c.s.cfg.active["organization"] || c.s.oxs() == nil {
		return nil, "", nil
	}
	ctx := c.ctx()
	installed, err := oxsInstalled(ctx, db)
	if err != nil {
		return nil, "", err
	}
	query := handoverFiles + oxsUnusedWhere(installed)
	// 私有状态会暂时屏蔽已有资源授权。排除未到期和待生效的授权，
	// 避免接收人切换为按角色范围可见时无意恢复旧授权。
	now := c.now()
	type candidate struct {
		handoverItem
		size int64
	}
	page := func(after string) ([]candidate, error) {
		return storage.List(ctx, db, query+" AND f.id>? ORDER BY f.id LIMIT 101", []any{source, oxs.MaxSize, now, target, target, after}, func(row scanner) (v candidate, e error) {
			e = row.Scan(&v.ID, &v.Revision, &v.size)
			return
		})
	}
	batch, err := page("")
	if err != nil || len(batch) == 0 {
		return nil, "", err
	}
	var refs map[string][]oxsFormRef
	var items []handoverItem
	if slices.Contains(installed, "kit.designer") {
		var blocked bool
		refs, blocked, err = c.s.oxsFormReferences(ctx, db, slices.Contains(installed, "kit.designer.files"))
		if err != nil {
			return nil, "", err
		}
		if blocked {
			for _, v := range batch {
				items = append(items, v.handoverItem)
			}
			return items, "暂时无法完整核对表单附件，请检查历史数据或由管理员单独处理文件", nil
		}
	}
	var size, largest int64
	for {
		for _, v := range batch {
			if len(refs[v.ID]) > 0 {
				continue
			}
			items = append(items, v.handoverItem)
			if len(items) > handoverSize {
				break
			}
			size += v.size
			largest = max(largest, v.size)
		}
		if len(items) > handoverSize || len(batch) <= handoverSize {
			break
		}
		if batch, err = page(batch[len(batch)-1].ID); err != nil {
			return nil, "", err
		}
	}
	if len(items) == 0 {
		return nil, "", nil
	}
	if err = c.s.checkAssignee(ctx, db, target, "files"); err != nil {
		var problem *failure
		if errors.Is(err, sql.ErrNoRows) || errors.As(err, &problem) && problem.code == "assignee_forbidden" {
			return items, "接收人必须已启用并拥有文件权限", nil
		}
		return nil, "", err
	}
	blocked, err := oxsHandoverQuota(c, db, source, target, size, largest)
	return items, blocked, err
}

// 设计器附件可能由有权查看的第三人提交，需按提交时的版本核对所有者以外的记录。
// 仅在服务端短暂解封含文件字段的提交，不记录或返回表单值。超限或损坏时阻止本批。
func (s *Server) oxsFormReferences(ctx context.Context, db reader, indexed bool) (map[string][]oxsFormRef, bool, error) {
	box, err := secret.New(s.auth.Secret, "designer")
	if err != nil {
		return nil, false, err
	}
	q := `SELECT e.id,e.doc_key,e.sealed_data,e.owner_id FROM kit_designer_entries e
	 JOIN kit_designer_versions v ON v.doc_key=e.doc_key AND v.version_id=e.version_id
	 WHERE (v.body LIKE '%"file"%' OR v.body LIKE '%"files"%')`
	if indexed {
		// 旧数据、缺失索引或长度不符的密文仍经过历史解封检查。
		q += " AND NOT EXISTS(SELECT 1 FROM kit_designer_attachments r WHERE r.entry_id=e.id AND r.sealed_size=LENGTH(e.sealed_data))"
	}
	rows, err := db.QueryContext(ctx, q+" LIMIT 2001")
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	refs := map[string][]oxsFormRef{}
	count, bytes := 0, 0
	for rows.Next() {
		var id, key, sealed, uid string
		if err = rows.Scan(&id, &key, &sealed, &uid); err != nil {
			return nil, false, err
		}
		count++
		bytes += len(sealed)
		if count > 2000 || bytes > 16<<20 {
			return nil, true, nil
		}
		raw, e := box.Open(sealed, "entry/"+key+"/"+id)
		var values map[string]string
		if e != nil || json.Unmarshal(raw, &values) != nil || len(values) == 0 {
			return nil, true, nil
		}
		for _, v := range values {
			if oxs.Subject(v) && (len(refs[v]) == 0 || refs[v][len(refs[v])-1].entry != id) {
				refs[v] = append(refs[v], oxsFormRef{entry: id, key: key, owner: uid})
			}
		}
	}
	return refs, false, rows.Err()
}

// 文件及上传预留都计入逻辑空间。站点和同部门交接只校验现有用量，不重复加总。
func oxsHandoverQuota(c *request, db reader, source, target string, size, largest int64) (string, error) {
	ctx := c.ctx()
	policy, err := oxsPolicy(ctx, db)
	if err != nil {
		return "", err
	}
	site := c.s.cfg.Limits.Storage
	if len(policy.Quotas) == 0 && site == 0 {
		return "", nil
	}
	var src, dst string
	err = db.QueryRowContext(ctx, `SELECT a.unit,b.unit FROM kit_accounts a JOIN kit_accounts b ON b.id=? WHERE a.id=?`, target, source).Scan(&src, &dst)
	if err != nil {
		return "", err
	}
	var all, unit, user int64
	err = db.QueryRowContext(ctx, `SELECT COALESCE(SUM(f.n),0),
	 COALESCE(SUM(CASE WHEN u.unit=? THEN f.n ELSE 0 END),0),
	 COALESCE(SUM(CASE WHEN f.uid=? THEN f.n ELSE 0 END),0)
	 FROM (SELECT owner AS uid,size AS n FROM kit_files UNION ALL SELECT owner_id,size_bytes FROM kit_oxs_uploads) f
	 JOIN kit_accounts u ON u.id=f.uid`, dst, target).Scan(&all, &unit, &user)
	if err != nil {
		return "", err
	}
	if site > 0 && all > site {
		return "站点文件空间不足，请先核对存储配额", nil
	}
	for _, q := range policy.Quotas {
		total, delta := all, int64(0)
		switch q.Kind {
		case "user":
			if q.Subject != target {
				continue
			}
			total, delta = user, size
		case "unit":
			if q.Subject != dst {
				continue
			}
			total = unit
			if src != dst {
				delta = size
			}
		case "tenant":
		default:
			return "请先核对存储策略中的配额配置", nil
		}
		if q.MaxUpload > 0 && largest > q.MaxUpload || total > q.Capacity-delta {
			return "接收人的存储配额或单文件上限不足，请先核对文件和上传预留", nil
		}
	}
	return "", nil
}

// applyHandover 在同一系统写锁下重建清单并核对预览签名，随后才会执行此函数。
// 只改逻辑归属和修订号，沿用文件 ID、实体位置和原审计记录。
func oxsHandoverMove(c *request, tx *sql.Tx, source, target string, items []handoverItem) error {
	if !c.s.cfg.active["oxs"] || c.s.oxs() == nil || source == target || len(items) == 0 || len(items) > handoverSize {
		return conflict
	}
	for _, v := range items {
		if err := identity.Updated(tx.ExecContext(c.ctx(), `UPDATE kit_oxs_media SET revision=revision+1
		 WHERE file_id=? AND revision=? AND access_mode='private' AND ref_text='' AND parent_id='' AND folder_path=''
		 AND expires_at=0 AND trashed_at=0`, v.ID, v.Revision)); err != nil {
			return err
		}
		if err := identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_files SET owner=? WHERE id=? AND owner=?", target, v.ID, source)); err != nil {
			return err
		}
	}
	return nil
}
