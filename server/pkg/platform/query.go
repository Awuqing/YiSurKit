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
	where, args := actor.Scope()
	if in.UserID != "" {
		where += " AND u.id=?"
		args = append(args, in.UserID)
	}
	if word := strings.TrimSpace(in.Keyword); word != "" {
		where += " AND (u.id=? OR instr(lower(u.name),lower(?))>0 OR instr(lower(u.account),lower(?))>0)"
		args = append(args, word, word, word)
	}
	out.Items, out.Total, err = createdPage(ctx, db, in.Offset, in.Limit, in.CreatedFrom, in.CreatedTo,
		userFields, "kit_accounts u WHERE "+where, "u.created_at DESC,u.id", args, func(row scanner) (p.User, error) {
			return scanUser(row, ownerKey)
		})
	return
}

// ListAudits 读取全局操作日志，按原始操作人与请求编号精确匹配。
func ListAudits(ctx context.Context, db storage.Reader, actor access.Principal, in p.AuditQuery) (out p.Audits, err error) {
	if !actor.Allowed("audit.read") || actor.Role.Scope != "all" {
		return out, identity.ErrForbidden
	}
	from := "audit_logs WHERE 1=1"
	var args []any
	if in.ActorID != "" {
		from += " AND actor_id=?"
		args = append(args, in.ActorID)
	}
	if in.RequestID != "" {
		from += " AND request_id=?"
		args = append(args, in.RequestID)
	}
	out.Items, out.Total, err = createdPage(ctx, db, in.Offset, in.Limit, in.CreatedFrom, in.CreatedTo,
		"id,actor_id,action,resource_id,result,request_id,created_at", from, "created_at DESC,rowid DESC", args, func(row scanner) (v p.Audit, e error) {
			e = row.Scan(&v.ID, &v.ActorID, &v.Action, &v.Target, &v.Result, &v.RequestID, &v.CreatedAt)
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
	return storage.Page(ctx, db, storage.SQLite, "SELECT count(*) FROM "+from,
		"SELECT "+fields+" FROM "+from+" ORDER BY "+order, args, limit, offset, scan)
}
