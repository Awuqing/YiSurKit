package access

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// PrimaryRecipients 用于宿主按主角色发送待办。仅返回启用账号的编号，不读取联系方式。
// 复用 Load 的角色策略。临时授权和业务数据范围由宿主另行处理，读取目标时仍须正常鉴权。
func (e *Engine) PrimaryRecipients(ctx context.Context, db storage.Reader, permission, ownerKey string) ([]string, error) {
	if permission == "" || permission == "session" {
		return nil, identity.ErrForbidden
	}
	var roles []any
	if permission != "owner" {
		rows, err := db.QueryContext(ctx, `SELECT "key",permissions FROM kit_roles`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var role, raw string
			var permissions []string
			if err = rows.Scan(&role, &raw); err != nil {
				return nil, err
			}
			if err = json.Unmarshal([]byte(raw), &permissions); err != nil {
				return nil, err
			}
			policy, err := e.resolve(role, permissions)
			if err != nil {
				return nil, err
			}
			allowed, err := policy.enforcer.Enforce(role, permission)
			if err != nil {
				return nil, err
			}
			if allowed {
				roles = append(roles, role)
			}
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
		if err = rows.Close(); err != nil {
			return nil, err
		}
	}
	query := "SELECT id FROM kit_accounts WHERE disabled=0 AND ((?<>'' AND phone_key=?)"
	args := []any{ownerKey, ownerKey}
	if len(roles) > 0 {
		query += " OR role IN (?" + strings.Repeat(",?", len(roles)-1) + ")"
		args = append(args, roles...)
	}
	return storage.List(ctx, db, query+") ORDER BY id", args, func(row storage.Scanner) (string, error) {
		var id string
		err := row.Scan(&id)
		return id, err
	})
}
