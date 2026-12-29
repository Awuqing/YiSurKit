package platform

import (
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

type auditFields map[string]string
type auditEntry struct {
	Event     p.AuditEvent
	SourceID  string
	SourceTag string
}

var auditCode = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,127}$`)
var auditRoute = regexp.MustCompile(`^/v1(/[a-zA-Z0-9._-]+|/\{[a-zA-Z0-9_-]+\})*$`)

func auditKey(v string) string {
	if auditCode.MatchString(v) {
		return v
	}
	return ""
}
func (x *auditRuntime) alias(kind, value string) string {
	if value == "" {
		return ""
	}
	return kind + "_" + x.mac(kind, value)[:16]
}
func (x *auditRuntime) words(list []string, people bool) string {
	vals := make([]string, 0, len(list))
	for _, item := range list {
		if people {
			vals = append(vals, x.alias("u", item))
		} else if auditCode.MatchString(item) {
			vals = append(vals, item)
		}
	}
	slices.Sort(vals)
	if len(vals) > 24 {
		return strings.Join(vals[:24], ",") + " … (" + strconv.Itoa(len(vals)) + ", " + x.alias("set", encoded(vals)) + ")"
	}
	return strings.Join(vals, ",")
}
func (x *auditRuntime) auditList(raw string) string {
	var values []string
	if json.Unmarshal([]byte(raw), &values) != nil {
		return ""
	}
	return x.words(values, false)
}
func (c *request) auditBefore(tx *sql.Tx, key string) (auditFields, error) {
	x := c.s.auditor()
	if x == nil {
		return nil, nil
	}
	f := auditFields{}
	var err error
	switch c.op.Name {
	case "ChangeAccess", "CreateUser", "CloseAccount":
		var role, unit string
		var disabled bool
		err = tx.QueryRowContext(c.ctx(), `SELECT "role",COALESCE(unit,''),disabled FROM kit_accounts WHERE id=?`, key).Scan(&role, &unit, &disabled)
		f["role"], f["unit"], f["disabled"] = auditKey(role), auditKey(unit), strconv.FormatBool(disabled)
		if err == nil && c.op.Name == "CloseAccount" {
			var closed bool
			err = tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_account_closures WHERE user_id=?)", key).Scan(&closed)
			f["closed"] = strconv.FormatBool(closed)
		}
	case "ChangeRole", "DeleteRole", "CopyRole":
		var scope, permissions string
		err = tx.QueryRowContext(c.ctx(), `SELECT scope,permissions FROM kit_roles WHERE "key"=?`, key).Scan(&scope, &permissions)
		f["scope"], f["permissions"] = auditKey(scope), x.auditList(permissions)
	case "SaveUnit", "DeleteUnit":
		var parent string
		var position int
		var enabled bool
		err = tx.QueryRowContext(c.ctx(), `SELECT coalesce(parent,''),position,enabled FROM kit_units WHERE "key"=?`, key).Scan(&parent, &position, &enabled)
		f["parent"], f["position"], f["enabled"] = auditKey(parent), strconv.Itoa(position), strconv.FormatBool(enabled)
	case "SaveOrgTeam", "DeleteOrgTeam":
		var kind, unit, leader string
		var enabled bool
		err = tx.QueryRowContext(c.ctx(), `SELECT kind,coalesce(unit_key,''),coalesce(leader_id,''),enabled FROM kit_teams WHERE team_key=?`, key).Scan(&kind, &unit, &leader, &enabled)
		if err == nil {
			members, e := storage.List(c.ctx(), tx, "SELECT user_id FROM kit_team_members WHERE team_key=? ORDER BY user_id", []any{key}, func(r scanner) (v string, e error) { e = r.Scan(&v); return })
			if e != nil {
				return nil, e
			}
			f["teamKind"], f["unit"], f["leader"], f["enabled"], f["members"] = auditKey(kind), auditKey(unit), x.alias("u", leader), strconv.FormatBool(enabled), x.words(members, true)
		}
	case "GrantRole", "WithdrawGrant":
		var kind, subject, role, units string
		var starts, ends int64
		err = tx.QueryRowContext(c.ctx(), `SELECT subject_kind,subject_id,role_key,starts,ends,unit_keys FROM kit_grants WHERE id=?`, key).Scan(&kind, &subject, &role, &starts, &ends, &units)
		if kind == "user" {
			subject = x.alias("u", subject)
		} else {
			subject = auditKey(subject)
		}
		f["subjectKind"], f["subject"], f["role"], f["starts"], f["ends"], f["units"] = auditKey(kind), subject, auditKey(role), strconv.FormatInt(starts, 10), strconv.FormatInt(ends, 10), x.auditList(units)
	case "SaveFieldRules":
		rows, e := tx.QueryContext(c.ctx(), "SELECT field_key,visibility,editable,can_export FROM kit_fields WHERE role_key=?", key)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		for rows.Next() {
			var field, mode string
			var edit, export bool
			if e = rows.Scan(&field, &mode, &edit, &export); e != nil {
				return nil, e
			}
			if !slices.Contains([]string{"email", "name", "phone", "account"}, field) {
				continue
			}
			f[field+".mode"], f[field+".editable"], f[field+".export"] = auditKey(mode), strconv.FormatBool(edit), strconv.FormatBool(export)
		}
		err = rows.Err()
	case "SaveMenu", "DeleteMenu":
		var enabled bool
		var parent, permission string
		err = tx.QueryRowContext(c.ctx(), `SELECT coalesce(parent,''),permission,enabled FROM kit_menus WHERE "key"=?`, key).Scan(&parent, &permission, &enabled)
		f["parent"], f["permission"], f["enabled"] = auditKey(parent), auditKey(permission), strconv.FormatBool(enabled)
	case "SetEndpoint":
		var disabled bool
		var rate, deprecatedAt int64
		var permission, successor string
		err = tx.QueryRowContext(c.ctx(), `SELECT disabled,per_minute,extra_permission,deprecated_at,successor FROM kit_endpoint_rules WHERE operation=?`, key).Scan(&disabled, &rate, &permission, &deprecatedAt, &successor)
		f["deprecated"], f["successor"] = strconv.FormatBool(deprecatedAt > 0), auditKey(successor)
		f["disabled"], f["perMinute"], f["permission"] = strconv.FormatBool(disabled), strconv.FormatInt(rate, 10), auditKey(permission)
	default:
		return nil, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return auditFields{}, nil
	}
	return f, err
}
func differences(before, after auditFields) []p.AuditDifference {
	keys := append(slices.Collect(maps.Keys(before)), slices.Collect(maps.Keys(after))...)
	slices.Sort(keys)
	out := []p.AuditDifference{}
	for _, k := range slices.Compact(keys) {
		if before[k] != after[k] {
			out = append(out, p.AuditDifference{Field: k, Before: before[k], After: after[k]})
		}
	}
	return out
}
func (x *auditRuntime) projection(c *request) p.AuditEvent {
	v := p.AuditEvent{Action: auditKey(c.op.Name), Module: "core", Method: auditKey(c.r.Method), Request: x.alias("r", c.id), Actor: x.alias("u", c.login.UserID), Permission: auditKey(c.op.Permission), Role: auditKey(c.actor.Role.Key), Auth: "anonymous", Changes: []p.AuditDifference{}}
	if v.Action == "" {
		v.Action = "Other"
	}
	if mod := moduleByOp[c.op.Name]; mod != "" {
		v.Module = auditKey(mod)
	}
	if auditRoute.MatchString(c.op.Path) {
		v.Route = c.op.Path
	}
	if c.s.gateway != nil {
		if rules := c.s.gateway.rules.Load(); rules != nil {
			v.Extra = auditKey((*rules)[c.op.Name].Needed)
		}
	}
	if c.credential != "" {
		v.Auth = "api"
	} else if c.isBearer {
		v.Auth = "bearer"
	} else if c.login.UserID != "" {
		v.Auth = "session"
	}
	if c.login.UserID != "" {
		scope := c.actor.EffectiveScope(c.op.Permission)
		v.Scope = auditKey(scope.Scope)
		if c.actor.Owner {
			v.Scope = "all"
		}
		values := scope.Units
		if len(values) == 0 && (v.Scope == "unit" || v.Scope == "tree") {
			values = []string{c.actor.User.Unit}
		}
		v.Units = x.words(values, false)
	}
	v.Client = identity.ClientName(c.r.UserAgent())
	if c.op.Method == "GET" && c.op.Permission != "public" {
		v.Paging = auditPaging(c.r.URL.RawQuery)
	}
	if ip, err := netip.ParseAddr(c.ip); err == nil {
		ip = ip.Unmap()
		n := 48
		if ip.Is4() {
			n = 24
		}
		v.Source = netip.PrefixFrom(ip, n).Masked().String()
	}
	return v
}
func (x *auditRuntime) access(c *request, a p.AccessLog) auditEntry {
	v := x.projection(c)
	v.Kind = "access"
	if slices.Contains([]string{"Login", "AccountLogin", "RegisterAccount", "EmailLogin", "DirectoryLogin", "OAuthConfirm", "OAuthCallback", "TokenLogin"}, c.op.Name) {
		v.Kind = "login"
	}
	v.Status, v.CreatedAt, v.Elapsed = a.Status, a.CreatedAt, a.Elapsed
	switch {
	case a.Status >= 500:
		v.Result, v.Reason = "failed", "server"
	case a.Status == 401:
		v.Result, v.Reason = "denied", "authentication"
	case a.Status == 403:
		v.Result, v.Reason = "denied", "permission"
	case a.Status == 429:
		v.Result, v.Reason = "denied", "rate_limit"
	case a.Status >= 400:
		v.Result, v.Reason = "rejected", "request"
	default:
		v.Result = "success"
	}
	v.Reason = auditReason(v, a.Error)
	if writer, ok := c.w.(*statusWriter); ok {
		v.Stack = writer.fault
	}
	return auditEntry{Event: v, SourceID: a.ID}
}

func (x *auditRuntime) accessTag(a p.AccessLog) string {
	// 异常处理备注由独立操作维护，不写入归档，也不影响原始访问记录校验。
	a.Resolution = ""
	return x.mac("access", encoded(a))
}
func (x *auditRuntime) operationTag(id, actor, action, key, result, req string, when int64) string {
	return x.mac("operation", encoded([]any{id, actor, action, key, result, req, when}))
}
func (c *request) protectOperation(tx *sql.Tx, id, actor, key string, now int64, before auditFields) error {
	x := c.s.auditor()
	if x == nil {
		return nil
	}
	v := x.projection(c)
	v.Kind, v.Result, v.CreatedAt, v.Actor = "operation", "success", now, x.alias("u", actor)
	switch c.op.Name {
	case "SaveMenu", "DeleteMenu", "SaveUnit", "DeleteUnit", "ChangeRole", "CopyRole", "DeleteRole", "SaveOrgTeam", "DeleteOrgTeam", "SaveFieldRules", "SetEndpoint":
		v.Resource = auditKey(key)
	case "ChangeAccess", "CreateUser", "CloseAccount":
		v.Resource = x.alias("u", key)
	case "GrantRole", "WithdrawGrant":
		v.Resource = x.alias("g", key)
	}
	after, err := c.auditBefore(tx, key)
	if err != nil {
		return err
	}
	if after != nil {
		v.Kind = "change"
		v.Changes = differences(before, after)
	}
	return x.append(c.ctx(), tx, []auditEntry{{Event: v, SourceID: id, SourceTag: x.operationTag(id, actor, c.op.Name, key, "success", c.id, now)}})
}
