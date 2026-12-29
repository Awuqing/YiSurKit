package codegen

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// Relation 按模块的整数 ID 联查。one 和 parent 使用本表字段，many 使用子表字段，
// bridge 使用中间表中分别指向本表、目标表的两列。
type Relation struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Kind   string `json:"kind"`
	Target string `json:"target"`
	Field  string `json:"field"`
	Bridge string `json:"bridge,omitempty"`
	Peer   string `json:"peer,omitempty"`
	// Editable 允许从表单选取目标或从详情创建关联。宿主在普通写入入口复核引用。
	Editable bool `json:"editable,omitempty"`
}

// Reference 对应一个可编辑关联的实际写入列。主表定义的一对多关系由子表检查。
type Reference struct {
	Field, Target string
}

type referenceKey struct{}
type referenceChecks struct {
	fields  []Reference
	visible func(string, int64) bool
}

// WithReferences 仅由受信任的宿主根据已注册的模块设置，不能从请求参数声明校验范围。
func WithReferences(ctx context.Context, fields []Reference, visible func(string, int64) bool) context.Context {
	return context.WithValue(ctx, referenceKey{}, referenceChecks{fields: fields, visible: visible})
}

func (h *resource) checkReferences(ctx context.Context, values []any) error {
	checks, ok := ctx.Value(referenceKey{}).(referenceChecks)
	if !ok {
		return nil
	}
	for _, ref := range checks.fields {
		i := slices.IndexFunc(h.columns, func(c column) bool { return c.Name == ref.Field && !c.Hidden && c.Kind == "integer" })
		if i < 0 || checks.visible == nil {
			return failure{422, "invalid_relation"}
		}
		if values[i] == nil {
			continue
		}
		id, valid := values[i].(int64)
		if !valid || id < 1 || !checks.visible(ref.Target, id) {
			// 已删除、不在读取范围和不存在的记录统一反馈。
			return failure{422, "reference_unavailable"}
		}
	}
	return nil
}

type RelatedColumn struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}
type RelatedRow struct {
	Values []string `json:"values"`
}
type RelatedRecords struct {
	Columns []RelatedColumn `json:"columns"`
	Rows    []RelatedRow    `json:"rows"`
}
type ResolveRelated func(*http.Request, Relation, int64) (RelatedRecords, error)

var ErrRelationLimit = errors.New("关联数据超出可查询范围")

func validateRelations(spec Spec) error {
	if len(spec.Relations) > 6 {
		return invalid("bad_relation", "relations", "最多配置 6 个关联")
	}
	seen := map[string]bool{}
	for _, r := range spec.Relations {
		if !validName(r.Key) || seen[r.Key] || !validLabel(r.Label, 60) || !validModule(r.Target) || !validName(r.Field) || reservedField(r.Field) || r.Kind != "bridge" && (r.Bridge != "" || r.Peer != "") {
			return invalid("bad_relation", "relations", "请检查关联标识、名称、来源模块和字段")
		}
		seen[r.Key] = true
		switch r.Kind {
		case "parent", "one":
			if !HasReference(spec, r.Field, r.Kind == "one") {
				return invalid("bad_relation", "relations", "请选择本模块的可见整数列，一对一还要求唯一")
			}
		case "many":
		case "bridge":
			if !validModule(r.Bridge) || r.Bridge == spec.Name || r.Bridge == r.Target || !validName(r.Peer) || reservedField(r.Peer) || r.Peer == r.Field {
				return invalid("bad_relation", "relations", "多对多需要独立的中间模块和两个不同的外键字段")
			}
		default:
			return invalid("bad_relation", "relations", "关联类型无效")
		}
	}
	return nil
}

func HasReference(spec Spec, key string, unique bool) bool {
	return slices.ContainsFunc(spec.Fields, func(f Field) bool { return f.Name == key && f.Kind == "integer" && !f.Hidden && (!unique || f.Unique) })
}

func (r Relation) FieldAPI() string { return camel(r.Field) }
func (r Relation) PeerAPI() string  { return camel(r.Peer) }

func (h *resource) related(req *http.Request, a access, spec Spec, load ResolveRelated) (any, error) {
	i := slices.IndexFunc(spec.Relations, func(v Relation) bool { return v.Key == req.PathValue("relation") })
	if i < 0 {
		return nil, sql.ErrNoRows
	}
	if load == nil {
		return nil, forbidden
	}
	id, e := number(req.PathValue("id"), 0, 1, maxNumber)
	if e != nil {
		return nil, e
	}
	row, e := h.read(req.Context(), h.db, id, a, false)
	if e != nil {
		return nil, e
	}
	r := spec.Relations[i]
	if r.Kind == "one" || r.Kind == "parent" {
		value := row[r.FieldAPI()]
		if value == nil {
			id = 0
		} else {
			n, ok := value.(int64)
			if !ok || n < 1 {
				return nil, incompatible
			}
			id = n
		}
	}
	out, e := load(req, r, id)
	if errors.Is(e, ErrRelationLimit) {
		return nil, failure{422, "relation_limit"}
	}
	if e != nil {
		return nil, forbidden
	}
	return out, nil
}

// ForeignKey 仅描述已通过可见表检查的单列外键，绝不返回跨库或被隐藏的表名。
type ForeignKey struct {
	Field  string `json:"field"`
	Table  string `json:"table"`
	Column string `json:"column"`
}

func references(ctx context.Context, db *sql.DB, d storage.Dialect, tables []Table) error {
	q := map[storage.Dialect]string{
		storage.SQLite: `SELECT MIN(x."from"), MIN(x."table"),COALESCE(MIN(x."to"),'') FROM pragma_foreign_key_list(?,'main') x GROUP BY x.id HAVING COUNT(*)=1 ORDER BY 1`,
		storage.MySQL: `SELECT MIN(COLUMN_NAME),MIN(REFERENCED_TABLE_NAME),MIN(REFERENCED_COLUMN_NAME)
 FROM information_schema.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA=DATABASE() AND REFERENCED_TABLE_SCHEMA=DATABASE() AND TABLE_NAME=?
 GROUP BY CONSTRAINT_NAME HAVING COUNT(*)=1 ORDER BY 1`,
		storage.PostgreSQL: `SELECT a.attname,t.relname,b.attname FROM pg_catalog.pg_constraint c
 JOIN pg_catalog.pg_class s ON s.oid=c.conrelid JOIN pg_catalog.pg_class t ON t.oid=c.confrelid
 JOIN pg_catalog.pg_attribute a ON a.attrelid=s.oid AND a.attnum=c.conkey[1]
 JOIN pg_catalog.pg_attribute b ON b.attrelid=t.oid AND b.attnum=c.confkey[1]
 WHERE s.relnamespace=current_schema()::regnamespace AND t.relnamespace=s.relnamespace AND s.relname=$1
 AND c.contype='f' AND cardinality(c.conkey)=1 AND cardinality(c.confkey)=1 ORDER BY a.attname`,
	}[d]
	visible := map[string]Spec{}
	for _, t := range tables {
		if t.Issue == "" {
			visible[t.Name] = t.Spec
		}
	}
	for i, t := range tables {
		if t.Issue != "" {
			continue
		}
		keys, e := storage.List(ctx, db, q, []any{t.Name}, func(row storage.Scanner) (v ForeignKey, e error) { e = row.Scan(&v.Field, &v.Table, &v.Column); return })
		if e != nil {
			return e
		}
		for _, v := range keys {
			target, ok := visible[v.Table]
			if !ok || !slices.ContainsFunc(t.Spec.Fields, func(f Field) bool { return f.Name == v.Field }) {
				continue
			}
			if v.Column != "id" && !slices.ContainsFunc(target.Fields, func(f Field) bool { return f.Name == v.Column }) {
				continue
			}
			tables[i].ForeignKeys = append(tables[i].ForeignKeys, v)
		}
	}
	return nil
}

// MatchReferences 只经服务内部上下文传递；外部查询参数不能注入字段名或筛选逻辑。
// 数据权限和记录归属仍由目标模块的正常列表入口执行。
type referenceMatch struct {
	field  string
	values []int64
}
type referenceContext struct{}

func MatchReferences(ctx context.Context, field string, values []int64) context.Context {
	return context.WithValue(ctx, referenceContext{}, referenceMatch{field: field, values: slices.Clone(values)})
}
func (h *resource) referenceFilter(ctx context.Context) (string, []any, error) {
	m, ok := ctx.Value(referenceContext{}).(referenceMatch)
	if !ok {
		return "", nil, nil
	}
	if len(m.values) < 1 || len(m.values) > 100 {
		return "", nil, badInput
	}
	physical := "id"
	if m.field != "id" {
		i := slices.IndexFunc(h.columns, func(c column) bool { return c.API == m.field && c.Kind == "integer" && !c.Hidden })
		if i < 0 {
			return "", nil, forbidden
		}
		physical = h.columns[i].Name
		if !h.bound {
			physical = "f_" + physical
		}
	}
	quoted, e := h.dialect.Identifier(physical)
	if e != nil {
		return "", nil, forbidden
	}
	args := make([]any, len(m.values))
	for i, n := range m.values {
		if n < 1 || n > maxNumber {
			return "", nil, badInput
		}
		args[i] = n
	}
	return " AND " + quoted + " IN (?" + strings.Repeat(",?", len(m.values)-1) + ")", args, nil
}
