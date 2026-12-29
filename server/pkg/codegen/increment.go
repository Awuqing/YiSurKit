package codegen

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 初始迁移的字节必须保持不变。后加的可空列分别记录，旧程序可继续读写
// 原投影，菜单提交失败时也不必删除已加的字段或重写已有的迁移摘要。
const additionMarker = "-- kit:add-column\n"

func migrationText(file string, m model) (string, error) {
	if m.BaseFields == 0 {
		return render(file, m)
	}
	base := m
	base.Columns = m.Columns[:m.BaseFields]
	ddl, e := render(file, base)
	if e != nil {
		return "", e
	}
	var result strings.Builder
	result.WriteString(ddl)
	for _, col := range m.Columns[m.BaseFields:] {
		typ, chars := col.SQL, "length"
		switch file {
		case "migration.mysql.sql":
			typ, chars = col.MySQL, "CHAR_LENGTH"
		case "migration.postgres.sql":
			typ = col.Postgres
		}
		name := "f_" + col.Name
		result.WriteString(additionMarker)
		fmt.Fprintf(&result, "ALTER TABLE %s ADD COLUMN %s %s", m.Table, name, typ)
		if file != "migration.postgres.sql" {
			switch col.Kind {
			case "text":
				fmt.Fprintf(&result, " CHECK (%s(%s) <= %d)", chars, name, col.MaxLength)
			case "boolean":
				fmt.Fprintf(&result, " CHECK (%s IN (0,1))", name)
			}
		}
		result.WriteString(";\n")
	}
	return result.String(), nil
}

func migrateColumns(ctx context.Context, db *sql.DB, m model, ddl string) error {
	parts := strings.Split(ddl, additionMarker)
	extra := 0
	if m.BaseFields > 0 {
		extra = len(m.Columns) - m.BaseFields
	}
	if len(parts) != 1+extra {
		return invalid("migration_invalid", "fields", "增量迁移与当前字段不一致")
	}
	for i, part := range parts {
		component := m.Component
		if i > 0 {
			component += ".column." + m.Columns[m.BaseFields+i-1].Name
		}
		if e := storage.Migrate(ctx, db, component, storage.Migration{Version: 1, SQL: part}); e != nil {
			return e
		}
	}
	return nil
}

// Align 保留既有字段的存储定义。原表投影由接入服务另行对照实时元数据校验。
func Align(old, next Spec) (Spec, error) {
	if old.Name != next.Name || old.Table != next.Table {
		return Spec{}, invalid("module_mismatch", "name", "增量更新不能修改模块标识或切换源表")
	}
	next.BaseFields = old.BaseFields
	if old.Table == "" {
		if len(next.Fields) < len(old.Fields) {
			return Spec{}, invalid("schema_change", "fields", "不能删除已接入字段，可改为在列表中隐藏")
		}
		for i, col := range old.Fields {
			field := next.Fields[i]
			if col.Name != field.Name || col.Kind != field.Kind || col.Required != field.Required || col.Unique != field.Unique || col.MaxLength != field.MaxLength {
				return Spec{}, invalid("schema_change", fmt.Sprintf("fields[%d]", i), "请保留原字段及其顺序、类型和约束，新字段追加到末尾")
			}
		}
		if len(old.Fields) < len(next.Fields) && next.BaseFields == 0 {
			next.BaseFields = len(old.Fields)
		}
	}
	return next, Validate(next)
}

const (
	keepStart = "\n// kit:keep begin\n"
	keepEnd   = "// kit:keep end\n"
	keepBlock = keepStart + keepEnd
)

func optionalSource(file string) bool { return strings.HasSuffix(file, "/permissions_test.go") }
