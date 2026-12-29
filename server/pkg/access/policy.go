// Package access 以数据库中当前角色为准，通过 Casbin 对精确的操作权限做决策。
// 只缓存不可变的规则模型，账号状态、角色版本和数据范围在每次请求重新读取。
package access

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/casbin/casbin/v2"
	"github.com/casbin/casbin/v2/model"
)

const modelText = `[request_definition]
r = sub, obj
[policy_definition]
p = sub, obj
[policy_effect]
e = some(where (p.eft == allow))
[matchers]
m = r.sub == p.sub && r.obj == p.obj`

type policy struct {
	key      string
	enforcer *casbin.SyncedEnforcer
}
type Engine struct {
	mu    sync.Mutex
	roles map[string]*policy
}
type Principal struct {
	User    p.User
	Role    p.Role
	Owner   bool
	rule    *policy
	filters map[string]p.ActionScope
	active  string
	fields  map[string]p.FieldRule
}

func (e *Engine) resolve(key string, permissions []string) (*policy, error) {
	stamp := strings.Join(permissions, "\x00")
	cacheKey := key + "\x00" + stamp
	e.mu.Lock()
	defer e.mu.Unlock()
	if old := e.roles[cacheKey]; old != nil && old.key == stamp {
		return old, nil
	}
	m, err := model.NewModelFromString(modelText)
	if err != nil {
		return nil, err
	}
	enforcer, err := casbin.NewSyncedEnforcer(m)
	if err != nil {
		return nil, err
	}
	rules := make([][]string, 0, len(permissions))
	for _, perm := range permissions {
		rules = append(rules, []string{key, perm})
	}
	if len(rules) > 0 {
		ok, err := enforcer.AddPolicies(rules)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, identity.ErrForbidden
		}
	}
	if e.roles == nil || len(e.roles) > 512 {
		e.roles = make(map[string]*policy)
	}
	v := &policy{stamp, enforcer}
	e.roles[cacheKey] = v
	return v, nil
}

func (e *Engine) Load(ctx context.Context, db identity.Reader, v identity.Session) (Principal, error) {
	var actor Principal
	u, r := &actor.User, &actor.Role
	var raw string
	err := db.QueryRowContext(ctx, `SELECT a.id,a.phone,a.name,a.email,a.account,a.unit,a.revision,a.created_at,r."key",r.name,r.scope,r.permissions,r.revision
 FROM kit_accounts a JOIN kit_roles r ON r."key"=CASE WHEN ? THEN 'admin' ELSE a.role END
 WHERE a.id=? AND (a.disabled=0 OR ?)`, v.Owner, v.UserID, v.Owner).Scan(&u.ID, &u.Phone, &u.Name, &u.Email, &u.Account, &u.Unit, &u.Revision, &u.CreatedAt, &r.Key, &r.Name, &r.Scope, &raw, &r.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return actor, identity.ErrExpired
	}
	if err != nil {
		return actor, err
	}
	if err = json.Unmarshal([]byte(raw), &r.Permissions); err != nil {
		return actor, err
	}
	u.Role = r.Key
	actor.Owner = v.Owner
	if v.Owner {
		r.Permissions = append(r.Permissions, "owner")
	}
	actor.rule, err = e.resolve(r.Key+ownerSuffix(v.Owner), r.Permissions)
	return actor, err
}
func ownerSuffix(v bool) string {
	if v {
		return ":owner"
	}
	return ""
}
func (a Principal) Allowed(permission string) bool {
	if a.rule == nil || a.User.ID == "" {
		return false
	}
	if permission == "session" {
		return true
	}
	if permission == "owner" && !a.Owner {
		return false
	}
	ok, err := a.rule.enforcer.Enforce(a.Role.Key+ownerSuffix(a.Owner), permission)
	return err == nil && ok
}
func (a Principal) Scope() (string, []any) {
	scope := a.EffectiveScope(a.active)
	base, args := a.baseScope(scope.Scope)
	if len(scope.Units) == 0 || scope.Scope == "all" {
		return base, args
	}
	expr := `u.unit IN (SELECT "key" FROM kit_units WHERE enabled=1 AND "key" IN (?` + strings.Repeat(",?", len(scope.Units)-1) + "))"
	if scope.Scope == "custom" {
		base = "1=0"
		args = nil
	}
	for _, id := range scope.Units {
		args = append(args, id)
	}
	return "(" + base + " OR " + expr + ")", args
}
func (a Principal) baseScope(scope string) (string, []any) {
	switch scope {
	case "all":
		return "1=1", nil
	case "unit", "tree":
		if a.User.Unit == "" {
			break
		}
		if scope == "tree" {
			return `u.unit IN (WITH RECURSIVE units("key") AS (SELECT "key" FROM kit_units WHERE "key"=? AND enabled=1 UNION SELECT k."key" FROM kit_units k JOIN units p ON k.parent=p."key" WHERE k.enabled=1) SELECT "key" FROM units)`, []any{a.User.Unit}
		}
		return `u.unit=? AND EXISTS(SELECT 1 FROM kit_units k WHERE k."key"=u.unit AND k.enabled=1)`, []any{a.User.Unit}
	}
	return "u.id=?", []any{a.User.ID}
}

// Change 使用原生角色列承载宿主的内置角色，其余扩展角色仅在用户扩展表分配。
// 并发校验和撤销旧会话与角色、部门变更使用同一个事务。
func Change(ctx context.Context, tx *sql.Tx, store *identity.Store, actor, id, role string, unit *string, disabled bool, revision int64, native []string) error {
	if actor == id || actor == "" {
		return identity.ErrForbidden
	}
	var actorKey, actorRole, targetKey, old string
	if err := tx.QueryRowContext(ctx, `SELECT a.phone_key,a.role,b.phone_key,b.role FROM kit_accounts a JOIN kit_accounts b ON b.id=? WHERE a.id=? AND (a.disabled=0 OR a.phone_key=?)`, id, actor, store.OwnerKey()).Scan(&actorKey, &actorRole, &targetKey, &old); err != nil {
		return err
	}
	if targetKey == store.OwnerKey() || actorKey != store.OwnerKey() && (actorRole != "admin" || old != "user" || role != "user" || unit != nil) {
		return identity.ErrForbidden
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kit_roles WHERE "key"=?)`, role).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return identity.ErrForbidden
	}
	if unit != nil && *unit != "" {
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kit_units WHERE "key"=? AND enabled=1)`, *unit).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return identity.ErrForbidden
		}
	}
	base, custom := "user", ""
	if slices.Contains(native, role) {
		base = role
	} else {
		custom = role
	}
	if err := identity.Updated(tx.ExecContext(ctx, "UPDATE users SET role=?,disabled=CASE WHEN ? THEN 1 ELSE 0 END,revision=revision+1 WHERE id=? AND revision=?", base, disabled, id, revision)); err != nil {
		return err
	}
	if err := store.EnsureProfile(ctx, tx, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE kit_profiles SET role_key=nullif(?,'') WHERE user_id=?", custom, id); err != nil {
		return err
	}
	if unit != nil {
		if _, err := tx.ExecContext(ctx, "UPDATE kit_profiles SET unit=nullif(?,'') WHERE user_id=?", *unit, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=?", id); err != nil {
		return err
	}
	if store.AccessChanged != nil && (disabled || old != role) {
		return store.AccessChanged(ctx, tx, actor, id)
	}
	return nil
}
