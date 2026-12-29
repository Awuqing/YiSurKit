package platform

import (
	"context"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/access"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// ListUsers 供宿主与独立后台共用。按编号筛选时仍须保留原数据范围。
func ListUsers(ctx context.Context, db storage.Reader, actor access.Principal, ownerKey string, in p.UsersQuery) (out p.Users, err error) {
	if !actor.Allowed("users.read") {
		return out, identity.ErrForbidden
	}
	where, args := actor.For("users.read").Scope()
	if in.UserID != "" {
		where += " AND u.id=?"
		args = append(args, in.UserID)
	}
	if word := strings.TrimSpace(in.Keyword); word != "" {
		where += " AND (u.id=?"
		args = append(args, word)
		for _, field := range []string{"name", "account"} {
			if actor.Searchable(field) {
				where += " OR replace(lower(u." + field + "),lower(?),'')<>lower(u." + field + ")"
				args = append(args, word)
			}
		}
		where += ")"
	}
	out.Items, out.Total, err = createdPage(ctx, db, in.Offset, in.Limit, in.CreatedFrom, in.CreatedTo,
		userFields, "kit_accounts u WHERE "+where, "u.created_at DESC,u.id", args, func(row scanner) (p.User, error) {
			u, err := scanUser(row, ownerKey)
			if err == nil {
				actor.ProtectUser(&u, false)
			}
			return u, err
		})
	return
}

// 操作记录始终保存原始编号，只为可查看相应资源的用户补充当前名称。
// 下列子查询只读本页涉及的主键。已删除或无访问权限的资源仅返回编号。
func auditTargetName(actor access.Principal) string {
	var cases []string
	if actor.Allowed("users.read") {
		cases = append(cases, "WHEN action IN ('CreateUser','ChangeAccess','CloseAccount','Profile','SetAccount') THEN (SELECT display_name FROM users WHERE id=audit_logs.resource_id)")
	}
	if actor.Allowed("units.read") {
		cases = append(cases, `WHEN action='SaveUnit' THEN (SELECT name FROM kit_units WHERE "key"=audit_logs.resource_id)`)
	}
	if actor.Allowed("owner") {
		cases = append(cases,
			`WHEN action='ChangeRole' THEN (SELECT name FROM kit_roles WHERE "key"=audit_logs.resource_id)`,
			`WHEN action='SaveMenu' THEN (SELECT title FROM kit_menus WHERE "key"=audit_logs.resource_id)`)
	}
	if len(cases) == 0 {
		return "''"
	}
	return "coalesce(CASE " + strings.Join(cases, " ") + " END,'')"
}

// ListAudits 读取全局操作日志，保留原始操作人编号。能查看用户的管理员也可用当前姓名查询。
func ListAudits(ctx context.Context, db storage.Reader, actor access.Principal, in p.AuditQuery) (out p.Audits, err error) {
	return listAudits(ctx, db, actor, in, "", nil)
}

// AuditResourceQuery 只能由宿主代码声明。查询返回一列资源编号，唯一的参数是被查询用户编号。
// 不接受客户端提供的 SQL、表名或列名。
type AuditResourceQuery string

// ListUserAudits 将用户本人操作和归属该用户的资源操作合并为同一页，保留日志权限和姓名可见性检查。
func ListUserAudits(ctx context.Context, db storage.Reader, actor access.Principal, in p.AuditQuery, userID string, resources ...AuditResourceQuery) (p.Audits, error) {
	if strings.TrimSpace(userID) == "" {
		return p.Audits{}, bad("userId")
	}
	return listAudits(ctx, db, actor, in, userID, resources)
}

func listAudits(ctx context.Context, db storage.Reader, actor access.Principal, in p.AuditQuery, userID string, resources []AuditResourceQuery) (out p.Audits, err error) {
	if !actor.Allowed("audit.read") || actor.EffectiveScope("audit.read").Scope != "all" {
		return out, identity.ErrForbidden
	}
	from := "audit_logs WHERE 1=1"
	var args []any
	if userID != "" {
		var targets strings.Builder
		args = append(args, userID, userID)
		for _, query := range resources {
			targets.WriteString(" UNION ALL ")
			targets.WriteString(string(query))
			args = append(args, userID)
		}
		from += " AND (actor_id=? OR resource_id IN (SELECT id FROM users WHERE id=?" + targets.String() + "))"
	}
	actorName := "''"
	if actor.Allowed("users.read") {
		actorName = "coalesce((SELECT display_name FROM users WHERE users.id=audit_logs.actor_id),'')"
	}
	if word := strings.TrimSpace(in.Actor); word != "" {
		if actor.Allowed("users.read") {
			from += " AND (actor_id=? OR actor_id IN (SELECT id FROM users WHERE replace(lower(display_name),lower(?),'')<>lower(display_name)))"
			args = append(args, word, word)
		} else {
			from += " AND actor_id=?"
			args = append(args, word)
		}
	}
	if in.ActorID != "" {
		from += " AND actor_id=?"
		args = append(args, in.ActorID)
	}
	if in.RequestID != "" {
		from += " AND request_id=?"
		args = append(args, in.RequestID)
	}
	out.Items, out.Total, err = createdPage(ctx, db, in.Offset, in.Limit, in.CreatedFrom, in.CreatedTo,
		"id,actor_id,"+actorName+",action,resource_id,"+auditTargetName(actor)+",result,request_id,created_at", from, "created_at DESC,rowid DESC", args, func(row scanner) (v p.Audit, e error) {
			e = row.Scan(&v.ID, &v.ActorID, &v.ActorName, &v.Action, &v.Target, &v.TargetName, &v.Result, &v.RequestID, &v.CreatedAt)
			return
		})
	return
}

func createdPage[T any](ctx context.Context, db storage.Reader, offset, limit int, start, end int64, fields, from, order string, args []any, scan func(scanner) (T, error)) ([]T, int, error) {
	if start < 0 || end < 0 || end != 0 && start >= end {
		return nil, 0, bad("createdFrom/createdTo")
	}
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 200 || offset < 0 {
		return nil, 0, bad("pagination")
	}
	if start != 0 {
		from += " AND created_at>=?"
		args = append(args, start)
	}
	if end != 0 {
		from += " AND created_at<?"
		args = append(args, end)
	}
	return storage.PageApplication(ctx, db, "SELECT count(*) FROM "+from,
		"SELECT "+fields+" FROM "+from+" ORDER BY "+order, args, limit, offset, scan)
}
