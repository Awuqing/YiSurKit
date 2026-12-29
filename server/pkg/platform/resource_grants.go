package platform

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const resourceGrantSchema = `CREATE TABLE kit_resource_grants(
 id VARCHAR(64) PRIMARY KEY, resource_kind VARCHAR(64) NOT NULL,resource_id VARCHAR(128) NOT NULL,
 label_text VARCHAR(255) NOT NULL,binding VARCHAR(64) NOT NULL, action_key VARCHAR(64) NOT NULL,
 subject_kind VARCHAR(16) NOT NULL,subject_id VARCHAR(128) NOT NULL, starts BIGINT NOT NULL,
 ends BIGINT NOT NULL,reason VARCHAR(255) NOT NULL,
 UNIQUE(resource_kind,resource_id,action_key,subject_kind,subject_id)
);
CREATE INDEX kit_resource_subject ON kit_resource_grants(subject_id,subject_kind);
CREATE INDEX kit_resource_starts ON kit_resource_grants(starts);
CREATE INDEX kit_resource_ends ON kit_resource_grants(ends);`

// Resource 让插件显式注册可以独立授权的对象。Lookup 在业务库中确认对象存在，
// 返回可展示名称与不可复用的对象标识。删除后复用编号也不会继承前一个对象的授权。
type Resource struct {
	Kind   p.ResourceKind
	Lookup func(context.Context, storage.Reader, string) (name, binding string, err error)
	plugin string
}

var fileKind = p.ResourceKind{Key: "file", Name: "文件", Actions: []p.ResourceAction{{Key: "read", Name: "查看和下载"}}}

func (cfg *Config) registerResources(pl Plugin) error {
	if len(pl.Resources) == 0 {
		return nil
	}
	if cfg.resources == nil {
		cfg.resources = make(map[string]Resource)
	}
	for _, v := range pl.Resources {
		k := v.Kind
		if !validKey(k.Key) || !strings.HasPrefix(k.Key, pl.Key+"_") || !textOK(k.Name, 64) || len(k.Actions) == 0 || v.Lookup == nil || cfg.resources[k.Key].plugin != "" {
			return fmt.Errorf("插件 %s 的资源定义无效或重复", pl.Key)
		}
		actions := map[string]bool{}
		for _, a := range k.Actions {
			if !validKey(a.Key) || !textOK(a.Name, 64) || actions[a.Key] {
				return fmt.Errorf("资源 %s 的操作定义无效或重复", k.Key)
			}
			actions[a.Key] = true
		}
		v.plugin = pl.Key
		v.Kind.Actions = slices.Clone(v.Kind.Actions)
		cfg.resources[k.Key] = v
	}
	return nil
}
func supportsResource(k p.ResourceKind, key string) bool {
	return slices.ContainsFunc(k.Actions, func(a p.ResourceAction) bool { return key == a.Key })
}

func (r Resource) lookup(ctx context.Context, db reader, id string) (string, string, error) {
	name, bind, err := r.Lookup(ctx, db, id)
	if err != nil {
		return "", "", err
	}
	if !textOK(name, 255) || !textOK(bind, 512) {
		return "", "", missing
	}
	return name, fmt.Sprintf("%x", digest(r.plugin+"\x00"+id+"\x00"+bind)), nil
}

const eligibleResource = `g.starts<=? AND (g.ends=0 OR g.ends>?) AND ((g.subject_kind='user' AND g.subject_id=?) OR (g.subject_kind='role' AND g.subject_id=?))`

func (c *request) resourceArgs() []any {
	now := c.now()
	return []any{now, now, c.session.User.ID, c.session.User.Role}
}

// RequireResource 对当前插件的单个资源检查授权。GET 时传 nil，写操作必须在 Write 的事务内调用。
// 操作权限仍由路由检查，资源授权只适用于指定账号或主角色。
func (c Call) RequireResource(tx *sql.Tx, kind, id, action string) error {
	req := c.request
	if req == nil || req.op.Permission == "public" || req.session.User.ID == "" || !textOK(id, 128) {
		return denied
	}
	r, ok := req.s.cfg.resources[kind]
	if !ok || !strings.HasPrefix(req.op.Path, "/v1/plugins/"+r.plugin+"/") || !supportsResource(r.Kind, action) {
		return denied
	}
	var db reader = req.s.db
	if tx != nil {
		db = tx
	} else if req.op.Method != "GET" {
		return denied
	}
	var expected string
	err := db.QueryRowContext(req.ctx(), `SELECT g.binding FROM kit_resource_grants g WHERE g.resource_kind=? AND g.resource_id=? AND g.action_key=? AND `+eligibleResource, append([]any{kind, id, action}, req.resourceArgs()...)...).Scan(&expected)
	if errors.Is(err, sql.ErrNoRows) {
		return denied
	}
	if err != nil {
		return err
	}
	_, binding, err := r.lookup(req.ctx(), db, id)
	if err != nil {
		return err
	}
	if binding != expected {
		return denied
	}
	return nil
}

// 只扩展普通文件读范围。原有的过期、删除、版本、工单和显式私有范围限制均保留。
func (c *request) withSharedFiles(where string, args []any, media bool) (string, []any) {
	if !c.s.cfg.active["organization"] || c.session.Owner {
		return where, args
	}
	extra := "EXISTS(SELECT 1 FROM kit_resource_grants g WHERE g.resource_kind='file' AND g.resource_id=f.id AND g.binding=f.digest AND g.action_key='read' AND " + eligibleResource + ")"
	if media {
		extra = "(COALESCE(m.access_mode,'scope')='scope' AND " + extra + ")"
	}
	return "((" + where + ") OR " + extra + ")", append(args, c.resourceArgs()...)
}

func (c *request) grantable() (string, []any) {
	q, args := c.fileView()
	if c.s.oxs() != nil {
		q += " AND COALESCE(m.access_mode,'scope')='scope'"
	}
	return q, args
}
func grantableFiles(c *request, in p.FileQuery) (out p.Files, err error) {
	q, args := c.grantable()
	if in.OwnerID != "" {
		q += " AND f.owner=?"
		args = append(args, in.OwnerID)
	}
	if in.Name != "" {
		q += " AND replace(f.name,?,'')<>f.name"
		args = append(args, in.Name)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY f.created DESC,f.id", args, c.scanFile)
	return
}

const resourceList = `SELECT g.id,g.resource_kind,g.resource_id,g.label_text,g.action_key,g.subject_kind,g.subject_id,COALESCE(u.name,r.name,g.subject_id),g.starts,g.ends,g.reason
 FROM kit_resource_grants g LEFT JOIN kit_accounts u ON g.subject_kind='user' AND g.subject_id=u.id
 LEFT JOIN kit_roles r ON g.subject_kind='role' AND g.subject_id=r."key" WHERE 1=1`

func scanResource(row scanner) (v p.ResourceGrant, err error) {
	err = row.Scan(&v.ID, &v.Kind, &v.ResourceID, &v.Name, &v.Action, &v.Subject, &v.SubjectID, &v.Recipient, &v.Starts, &v.Ends, &v.Reason)
	return
}
func resourceGrants(c *request, in p.ResourceGrantQuery) (out p.ResourceGrants, err error) {
	out.Kinds = []p.ResourceKind{fileKind}
	for _, r := range c.s.cfg.resources {
		out.Kinds = append(out.Kinds, r.Kind)
	}
	sort.Slice(out.Kinds, func(i, j int) bool { return out.Kinds[i].Key < out.Kinds[j].Key })
	q := resourceList
	var args []any
	if in.Kind != "" {
		q += " AND g.resource_kind=?"
		args = append(args, in.Kind)
	}
	if in.ResourceID != "" {
		q += " AND g.resource_id=?"
		args = append(args, in.ResourceID)
	}
	if in.SubjectID != "" {
		q += " AND g.subject_id=?"
		args = append(args, in.SubjectID)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY g.starts DESC,g.id", args, scanResource)
	return
}

func grantResource(c *request, in p.ResourceGrantInput) (p.ResourceGrant, error) {
	var out p.ResourceGrant
	in.Reason = strings.TrimSpace(in.Reason)
	in.ResourceID = strings.TrimSpace(in.ResourceID)
	if in.Starts == 0 {
		in.Starts = c.now()
	}
	if in.Starts < 0 || in.Ends < 0 || in.Ends != 0 && (in.Ends <= c.now() || in.Ends <= in.Starts) || !textOK(in.Reason, 240) || !textOK(in.ResourceID, 128) || !textOK(in.SubjectID, 128) {
		return out, bad("grant")
	}
	subQ := "SELECT id FROM users WHERE id=? AND disabled=0"
	if in.Subject == "role" {
		subQ = `SELECT "key" FROM kit_roles WHERE "key"=?`
	} else if in.Subject != "user" {
		return out, bad("subject")
	}
	id := identity.ID()
	return mutate(c, in, id, func(tx *sql.Tx) (p.ResourceGrant, error) {
		var ref, name, binding string
		if err := tx.QueryRowContext(c.ctx(), subQ, in.SubjectID).Scan(&ref); err != nil || ref != in.SubjectID {
			return out, bad("subject")
		}
		if in.Kind == "file" && in.Action == "read" {
			q, args := c.grantable()
			f, err := c.scanFile(tx.QueryRowContext(c.ctx(), q+" AND f.id=?", append(args, in.ResourceID)...))
			if err != nil {
				return out, err
			}
			if f.ID != in.ResourceID {
				return out, missing
			}
			name, binding = f.Name, f.Digest
		} else {
			r, ok := c.s.cfg.resources[in.Kind]
			if !ok || !supportsResource(r.Kind, in.Action) {
				return out, bad("resource")
			}
			var err error
			name, binding, err = r.lookup(c.ctx(), tx, in.ResourceID)
			if err != nil {
				return out, err
			}
		}
		if _, err := tx.ExecContext(c.ctx(), `DELETE FROM kit_resource_grants WHERE resource_kind=? AND resource_id=? AND action_key=? AND subject_kind=? AND subject_id=? AND ends>0 AND ends<=?`, in.Kind, in.ResourceID, in.Action, in.Subject, in.SubjectID, c.now()); err != nil {
			return out, err
		}
		if err := revisionUpdated(tx.ExecContext(c.ctx(), `INSERT INTO kit_resource_grants(id,resource_kind,resource_id,label_text,binding,action_key,subject_kind,subject_id,starts,ends,reason) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, id, in.Kind, in.ResourceID, name, binding, in.Action, in.Subject, in.SubjectID, in.Starts, in.Ends, in.Reason)); err != nil {
			return out, err
		}
		return scanResource(tx.QueryRowContext(c.ctx(), resourceList+" AND g.id=?", id))
	})
}
func revokeResource(c *request, _ p.Empty) (p.Empty, error) {
	id := c.path("id")
	return mutate(c, nil, id, func(tx *sql.Tx) (p.Empty, error) {
		return p.Empty{}, identity.Updated(tx.ExecContext(c.ctx(), "DELETE FROM kit_resource_grants WHERE id=?", id))
	})
}
