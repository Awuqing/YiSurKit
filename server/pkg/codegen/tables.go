package codegen

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// Table 区分无法导入结构和仅能复制结构两种情况。Spec 不预设原表绑定。
type Table struct {
	Indexes     []TableIndex `json:"indexes,omitempty"`
	Primary     []string     `json:"primary,omitempty"`
	ForeignKeys []ForeignKey `json:"foreignKeys,omitempty"`
	Name        string       `json:"name"`
	Spec        Spec         `json:"spec"`
	Issue       string       `json:"issue,omitempty"`
	BindIssue   string       `json:"bindIssue,omitempty"`
}

// 自动发现和直接绑定均排除系统、迁移和明显包含凭据的表。
// 主机仍需只在可信本机开发环境开启，并在绑定时复核允许清单。
var (
	internalTable = regexp.MustCompile(`^(pg|sys|system|mysql|admin|auth|oauth|sso|rbac|audit|generated|flyway|alembic|goose|django|schema)(_|$)|(^|_)(migrations?|sessions?|challenges?|accounts?|keys?)(_|$)`)
	secretColumn  = regexp.MustCompile(`(?i)password|passwd|secret|credential|private_?key|api_?key|access_?key|token|(^|_)(pwd|salt|otp|pin|recovery_code|verification_code|id_card)(_|$)`)
)

// 只将简短的标题型注释带入本机编辑器。长说明、示例值、链接等不进入预览和源码。
var displayComment = regexp.MustCompile(`^[\p{L}][\p{L}\p{N} _()（）·-]*$`)

func useComments(spec *Spec, cols []sourceColumn) {
	valid := func(label string, max int) bool {
		return validLabel(label, max) && displayComment.MatchString(label) && !secretColumn.MatchString(label)
	}
	if len(cols) > 0 && valid(cols[0].tableLabel, 80) {
		spec.Title = cols[0].tableLabel
	}
	for i, f := range spec.Fields {
		for _, c := range cols {
			if c.Name == f.Name && valid(c.columnLabel, 60) {
				spec.Fields[i].Label = c.columnLabel
				break
			}
		}
	}
}

func businessTable(name string) bool {
	return inspectableName(name) && !internalTable.MatchString(name) && !secretColumn.MatchString(name) &&
		!slices.Contains([]string{"user", "roles", "permissions", "atlas_schema_revisions", "databasechangelog", "databasechangeloglock"}, name)
}

func hasSecrets(cols []sourceColumn) bool {
	return slices.ContainsFunc(cols, func(c sourceColumn) bool { return secretColumn.MatchString(c.Name) })
}

func discoverTables(ctx context.Context, db *sql.DB, d storage.Dialect, keyword string) ([]string, error) {
	var query string
	switch d {
	case storage.SQLite:
		query = "SELECT name FROM pragma_table_list WHERE schema='main' AND type='table'"
	case storage.MySQL:
		query = `SELECT table_name AS name FROM information_schema.tables
			WHERE table_schema=DATABASE() AND table_type='BASE TABLE'
			AND lower(table_schema) NOT IN ('information_schema','mysql','performance_schema','sys')`
	case storage.PostgreSQL:
		query = `SELECT t.relname AS name FROM pg_catalog.pg_class t JOIN pg_catalog.pg_namespace n ON n.oid=t.relnamespace
			WHERE n.nspname=current_schema() AND t.relkind='r' AND t.relpersistence<>'t'
			AND left(n.nspname,3)<>'pg_' AND n.nspname<>'information_schema'`
	}
	// 先在库内排除可大量出现的系统表和生成表，再限制候选数。关闭结果集后才逐表读取列。
	query = `SELECT name FROM (` + query + `) candidates WHERE substr(name,1,4) NOT IN ('kit_','gen_')
		AND length(name)<=` + d.Placeholder(1) + " AND name LIKE " + d.Placeholder(2) + " ESCAPE '!' ORDER BY CASE WHEN name=" + d.Placeholder(3) + " THEN 0 ELSE 1 END,name LIMIT " + d.Placeholder(4)
	pattern := "%" + strings.ReplaceAll(keyword, "_", "!_") + "%"
	rows, err := db.QueryContext(ctx, query, maxName, pattern, keyword, 4*maxTables)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	// 完整表名排在相似名称之前，后续截取首批结果时仍可精确命中。
	return names, rows.Err()
}

// Tables 仅供宿主已校验的本机开发入口使用。空清单在此表示自动发现，
// 原 Inspect 仍默认不读任何表。单张表的结构问题不影响其他表。
func Tables(ctx context.Context, db *sql.DB, allowed []string) ([]Table, error) {
	items, _, err := SearchTables(ctx, db, allowed, "")
	return items, err
}

// SearchTables 在限制结果数量前按表名筛选，允许大库按名称找到首批之外的表。
// limited 表示本次扫描达到上限，可输入更具体的名称继续查找。
func SearchTables(ctx context.Context, db *sql.DB, allowed []string, keyword string) ([]Table, bool, error) {
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	if len(keyword) > maxName || strings.Trim(keyword, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" {
		return nil, false, invalid("invalid_table", "search", "请输入表名中的字母、数字或下划线")
	}
	d, err := inspectDialect(db)
	if err != nil {
		return nil, false, err
	}
	names, err := inspectNames(allowed)
	if err != nil {
		return nil, false, err
	}
	if len(allowed) == 0 {
		names, err = discoverTables(ctx, db, d, keyword)
		if err != nil {
			return nil, false, err
		}
	}
	result := make([]Table, 0, min(len(names), maxTables))
	limited := len(names) >= 4*maxTables
	for i, name := range names {
		if !businessTable(name) || !strings.Contains(name, keyword) {
			continue
		}
		cols, err := readColumns(ctx, db, d, name)
		if err != nil {
			return nil, false, err
		}
		if hasSecrets(cols) {
			continue
		}
		spec, err := columnSpec(name, cols)
		table := Table{Name: name, Spec: spec}
		if err != nil {
			var issue *ValidationError
			if !errors.As(err, &issue) {
				return nil, false, err
			}
			table.Spec.Fields = []Field{}
			table.Issue = issue.Message
			if issue.Code == "invalid_field_count" && len(spec.Fields) == 0 {
				table.Issue = "表中没有可用于生成模块的业务字段"
			}
		} else {
			useComments(&table.Spec, cols)
			for _, c := range cols {
				if c.primary && validName(c.Name) {
					table.Primary = append(table.Primary, c.Name)
				}
			}
			table.Indexes, err = tableIndexes(ctx, db, d, table)
			if err != nil {
				return nil, false, err
			}
			table.BindIssue = bindingIssue(d, cols, spec.Fields, spec.Fields)
		}
		result = append(result, table)
		if len(result) == maxTables {
			limited = limited || i+1 < len(names)
			break
		}
	}
	if err = references(ctx, db, d, result); err != nil {
		return nil, false, err
	}
	return result, limited, nil
}

// CheckBinding 在应用或加载模块时重新读取当前库结构，不信任预览时的字段或绑定标志。
// 调用方另行检查表清单和操作者权限。这里不执行 DDL，也不读取、复制或修改业务记录。
func CheckBinding(ctx context.Context, db *sql.DB, name string, fields []Field) error {
	if !businessTable(name) {
		return invalid("invalid_table", "table", "只可绑定当前库的普通业务表")
	}
	if err := Validate(Spec{Name: name, Title: name, Fields: fields}); err != nil {
		return err
	}
	d, err := inspectDialect(db)
	if err != nil {
		return err
	}
	cols, err := readColumns(ctx, db, d, name)
	if err != nil {
		return err
	}
	if hasSecrets(cols) {
		return invalid("invalid_table", "table", "含敏感字段的表不可直接绑定")
	}
	spec, err := columnSpec(name, cols)
	if err != nil {
		return err
	}
	if issue := bindingIssue(d, cols, spec.Fields, fields); issue != "" {
		return invalid("invalid_binding", "table", issue)
	}
	return nil
}

func bindingIssue(d storage.Dialect, cols []sourceColumn, source, fields []Field) string {
	keys := 0
	autoID := false
	types := make(map[string]string, len(cols))
	for _, c := range cols {
		types[c.Name] = c.typ
		if c.primary {
			keys++
			autoID = c.Name == "id" && c.automatic
		}
	}
	if keys != 1 || !autoID {
		return "直接绑定需要名为 id 的单列自增整数主键"
	}
	for _, c := range cols {
		if !c.primary && !c.generated && reservedField(c.Name) && c.Required && !c.hasDefault {
			return "系统字段 " + c.Name + " 必填且无默认值，新增记录时无法自动填写"
		}
	}
	expected := make(map[string]Field, len(source))
	for _, f := range source {
		expected[f.Name] = f
	}
	for _, f := range fields {
		src, ok := expected[f.Name]
		if !ok {
			return "字段 " + f.Name + " 不在原表的可写字段中"
		}
		lengthOK := src.MaxLength == f.MaxLength || src.Kind == "text" && src.MaxLength == 0 &&
			(f.MaxLength == defaultTextLength || f.MaxLength == maxTextLength)
		if f.Kind != src.Kind || f.Required != src.Required || f.Unique != src.Unique || !lengthOK {
			return "字段 " + f.Name + " 的类型、长度、必填或唯一约束与原表不一致"
		}
		typ := types[f.Name]
		switch {
		case numberType.MatchString(typ), d == storage.MySQL && typ == "FLOAT", d == storage.PostgreSQL && typ == "REAL":
			return "字段 " + f.Name + " 直接写入可能损失数值精度"
		case d != storage.SQLite && (strings.HasPrefix(typ, "CHAR(") || strings.HasPrefix(typ, "CHARACTER(") || typ == "TINYTEXT"):
			return "字段 " + f.Name + " 的定长或字节限制无法保证文本原样读写"
		}
		delete(expected, f.Name)
	}
	for _, f := range source {
		if _, missing := expected[f.Name]; missing && f.Required {
			return "不能省略原表的必填字段 " + f.Name
		}
	}
	return ""
}
