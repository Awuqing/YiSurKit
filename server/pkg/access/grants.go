package access

import (
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/secret"
	"slices"
	"strings"
)

// Assignment 的指定部门仅作用于该来源提供的权限，不能扩大其他动作的数据范围。
type Assignment struct {
	Role  p.Role
	Units []string
}

func (e *Engine) Combine(base Principal, extra []Assignment, fields []p.FieldRule) (Principal, error) {
	if base.Owner || len(extra) == 0 && len(fields) == 0 {
		return base, nil
	}
	base.filters = map[string]p.ActionScope{}
	order := []string{"custom", "self", "unit", "tree", "all"}
	list := append([]Assignment{{Role: base.Role}}, extra...)
	for _, source := range list {
		for _, op := range source.Role.Permissions {
			if op == "owner" || op == "session" {
				continue
			}
			entry, seen := base.filters[op]
			if !seen {
				entry = p.ActionScope{Action: op, Scope: "custom", Units: []string{}}
			}
			if len(source.Units) > 0 {
				entry.Units = append(entry.Units, source.Units...)
				slices.Sort(entry.Units)
				entry.Units = slices.Compact(entry.Units)
			} else if slices.Index(order, source.Role.Scope) > slices.Index(order, entry.Scope) {
				entry.Scope = source.Role.Scope
			}
			base.filters[op] = entry
		}
	}
	base.fields = map[string]p.FieldRule{}
	// 多条字段规则取更严格者。展示、导出和修改分别计算。
	for _, rule := range fields {
		if old, ok := base.fields[rule.Field]; ok {
			if old.Mode == "hidden" || old.Mode == "masked" && rule.Mode == "visible" {
				rule.Mode = old.Mode
			}
			rule.Editable = old.Editable && rule.Editable
			rule.Export = old.Export && rule.Export
		}
		base.fields[rule.Field] = rule
	}
	base.Role.Permissions = make([]string, 0, len(base.filters))
	for key := range base.filters {
		base.Role.Permissions = append(base.Role.Permissions, key)
	}
	slices.Sort(base.Role.Permissions)
	rule, err := e.resolve(base.Role.Key, base.Role.Permissions)
	base.rule = rule
	return base, err
}
func (a Principal) For(action string) Principal {
	a.active = action
	if v, ok := a.filters[action]; ok {
		a.Role.Scope = v.Scope
	}
	return a
}
func (a Principal) EffectiveScope(action string) p.ActionScope {
	if v, ok := a.filters[action]; ok {
		return v
	}
	return p.ActionScope{Action: action, Scope: a.Role.Scope, Units: []string{}}
}
func (a Principal) Fields() []p.FieldRule {
	out := []p.FieldRule{}
	for _, f := range a.fields {
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b p.FieldRule) int { return strings.Compare(a.Field, b.Field) })
	return out
}

// Searchable 只允许对原文可见的字段过滤，隐藏或脱敏字段不参与关键词匹配。
func (a Principal) Searchable(field string) bool {
	r, ok := a.fields[field]
	return !ok || r.Mode == "visible"
}

func (a Principal) Editable(field string) bool { r, ok := a.fields[field]; return !ok || r.Editable }
func (a Principal) ProtectUser(u *p.User, export bool) {
	for key, rule := range a.fields {
		var v *string
		switch key {
		case "email":
			v = &u.Email
		case "phone":
			v = &u.Phone
		case "name":
			v = &u.Name
		case "account":
			v = &u.Account
		default:
			continue
		}
		if rule.Mode == "hidden" || export && !rule.Export {
			*v = ""
		} else if rule.Mode == "masked" && *v != "" {
			*v = secret.Mask("name", *v)
		}
	}
}
