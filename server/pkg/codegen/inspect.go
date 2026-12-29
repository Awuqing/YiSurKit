package codegen

import (
	"context"
	"database/sql"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

var sqliteText = regexp.MustCompile(`^(?:N?VARCHAR|CHAR|TEXT|CLOB)(?:\s*\(\s*(\d+)\s*\))?$`)

// Inspect 的 allowed 必须来自服务端可信配置。只读主库中指定普通表的元信息，
// 不枚举业务记录、不读取默认表达式，生成结果也不直接写入来源表。
func Inspect(ctx context.Context, db *sql.DB, allowed []string) ([]Spec, error) {
	result := []Spec{}
	if len(allowed) == 0 {
		return result, nil
	}
	if db == nil || len(allowed) > 32 {
		return nil, invalid("invalid_tables", "tables", "元信息来源缺失或允许的表超过 32 张")
	}
	if dialect, err := storage.DialectOf(db); err != nil || dialect != storage.SQLite {
		return nil, invalid("unsupported_dialect", "tables", "当前模板只支持 SQLite")
	}
	names := slices.Clone(allowed)
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		if !validModule(name) || strings.HasPrefix(name, "gen_") {
			return nil, invalid("invalid_table", "tables", "只支持已允许的普通表，系统表和生成表不可选")
		}
		var ok bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_list WHERE schema='main' AND type='table' AND name=?)`, name).Scan(&ok); err != nil {
			return nil, err
		}
		if !ok {
			return nil, invalid("invalid_table", "tables", "指定的元数据表不存在或不是普通表")
		}
		spec, err := inspectTable(ctx, db, name)
		if err != nil {
			return nil, err
		}
		result = append(result, spec)
	}
	return result, nil
}

func inspectTable(ctx context.Context, db *sql.DB, name string) (Spec, error) {
	spec := Spec{Name: name, Title: name}
	// 只采纳单列、无条件的唯一索引。联合索引不能拆成多个独立唯一约束。
	rows, err := db.QueryContext(ctx, `SELECT c.name,c.type,c."notnull",
	EXISTS(SELECT 1 FROM pragma_index_list(?, 'main') idx
	 WHERE idx."unique"=1 AND idx.partial=0
	 AND (SELECT count(*) FROM pragma_index_info(idx.name,'main'))=1
	 AND EXISTS(SELECT 1 FROM pragma_index_info(idx.name,'main') i WHERE i.name=c.name))
	FROM pragma_table_info(?, 'main') c WHERE c.pk=0 ORDER BY c.cid`, name, name)
	if err != nil {
		return spec, err
	}
	defer rows.Close()
	for rows.Next() {
		var f Field
		var typ string
		if err = rows.Scan(&f.Name, &typ, &f.Required, &f.Unique); err != nil {
			return spec, err
		}
		if reservedField(f.Name) {
			continue
		}
		f.Label = f.Name
		typ = strings.ToUpper(strings.TrimSpace(typ))
		switch typ {
		case "INTEGER", "INT", "INT2", "INT8", "BIGINT", "SMALLINT", "TINYINT", "MEDIUMINT":
			f.Kind = "integer"
		case "REAL", "FLOAT", "DOUBLE", "DOUBLE PRECISION", "DECIMAL", "NUMERIC":
			f.Kind = "decimal"
		case "BOOL", "BOOLEAN":
			f.Kind = "boolean"
		case "DATE":
			f.Kind = "date"
		default:
			match := sqliteText.FindStringSubmatch(typ)
			if match == nil {
				return spec, invalid("unsupported_column", "tables", "来源表含不支持的字段类型，请改用手动配置")
			}
			f.Kind = "text"
			f.Searchable = true
			if match[1] != "" {
				f.MaxLength, err = strconv.Atoi(match[1])
				if err != nil || f.MaxLength < 1 || f.MaxLength > maxTextLength {
					return spec, invalid("invalid_length", "tables", "来源表的文本长度超出允许范围")
				}
			}
		}
		spec.Fields = append(spec.Fields, f)
		if len(spec.Fields) > maxFields {
			return spec, invalid("invalid_field_count", "tables", "来源表超过 32 个业务字段")
		}
	}
	if err = rows.Err(); err != nil {
		return spec, err
	}
	return spec, Validate(spec)
}
