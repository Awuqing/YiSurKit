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

var (
	textType   = regexp.MustCompile(`^(?:N?VARCHAR|CHAR|CHARACTER(?: VARYING)?|(?:TINY|MEDIUM|LONG)?TEXT|CLOB)(?:\s*\(\s*(\d+)\s*\))?$`)
	numberType = regexp.MustCompile(`^(?:DECIMAL|NUMERIC)(?:\s*\(\s*\d+\s*(?:,\s*\d+\s*)?\))?$`)
)

// 每个查询只返回列名、类型、非空标志、单列唯一标志、是否由系统维护。
// 显式限定当前主库 / schema 与普通表，避免把视图或其他库的同名表当作来源。
const sqliteColumns = `SELECT c.name,c.type,c."notnull",
	EXISTS(SELECT 1 FROM pragma_index_list(?1, 'main') idx
	 WHERE idx."unique"=1 AND idx.partial=0
	 AND (SELECT count(*) FROM pragma_index_info(idx.name,'main'))=1
	 AND EXISTS(SELECT 1 FROM pragma_index_info(idx.name,'main') i WHERE i.name=c.name)),c.pk<>0
	FROM pragma_table_info(?1, 'main') c
	WHERE EXISTS(SELECT 1 FROM pragma_table_list WHERE schema='main' AND type='table' AND name=?1)
	ORDER BY c.cid`

const mysqlColumns = `SELECT c.column_name,
	CASE WHEN c.data_type IN ('char','varchar') THEN CONCAT(c.data_type,'(',c.character_maximum_length,')')
	     WHEN c.column_type='tinyint(1)' THEN 'boolean' ELSE c.data_type END,
	c.is_nullable='NO',
	EXISTS(SELECT 1 FROM information_schema.statistics s
	  WHERE s.table_schema=c.table_schema AND s.table_name=c.table_name AND s.column_name=c.column_name
	    AND s.non_unique=0 AND s.index_name<>'PRIMARY' AND s.sub_part IS NULL AND s.seq_in_index=1
	    AND NOT EXISTS(SELECT 1 FROM information_schema.statistics more
	                   WHERE more.table_schema=s.table_schema AND more.table_name=s.table_name
	                     AND more.index_name=s.index_name AND more.seq_in_index>1)),
	(c.extra LIKE '%auto_increment%' OR c.extra LIKE '%VIRTUAL GENERATED%' OR c.extra LIKE '%STORED GENERATED%' OR
	 EXISTS(SELECT 1 FROM information_schema.statistics p WHERE p.table_schema=c.table_schema
	        AND p.table_name=c.table_name AND p.column_name=c.column_name AND p.index_name='PRIMARY'))
	FROM information_schema.columns c JOIN information_schema.tables t
	  ON t.table_schema=c.table_schema AND t.table_name=c.table_name
	WHERE c.table_schema=DATABASE() AND CAST(c.table_name AS BINARY)=CAST(? AS BINARY) AND t.table_type='BASE TABLE'
	  AND LOWER(c.table_schema) NOT IN ('information_schema','mysql','performance_schema','sys')
	ORDER BY c.ordinal_position`

const postgresColumns = `SELECT c.column_name,
	CASE WHEN c.data_type IN ('character','character varying') AND c.character_maximum_length IS NOT NULL
	     THEN concat(c.data_type,'(',c.character_maximum_length,')') ELSE c.data_type END,
	c.is_nullable='NO',
	EXISTS(SELECT 1 FROM pg_catalog.pg_index i WHERE i.indrelid=t.oid AND i.indisunique AND i.indisvalid
	       AND i.indpred IS NULL AND i.indexprs IS NULL AND i.indnkeyatts=1 AND i.indkey[0]=c.ordinal_position),
	(c.is_identity='YES' OR c.is_generated<>'NEVER' OR
	 EXISTS(SELECT 1 FROM pg_catalog.pg_index p WHERE p.indrelid=t.oid AND p.indisprimary
	        AND c.ordinal_position=ANY((p.indkey::smallint[])[0:p.indnkeyatts-1])))
	FROM information_schema.columns c JOIN pg_catalog.pg_namespace n ON n.nspname=c.table_schema
	JOIN pg_catalog.pg_class t ON t.relnamespace=n.oid AND t.relname=c.table_name
	WHERE c.table_schema=current_schema() AND c.table_name=$1 AND t.relkind='r'
	  AND left(n.nspname,3)<>'pg_' AND n.nspname<>'information_schema'
	ORDER BY c.ordinal_position`

// ParseInspectTables 解析管理员指定的表名。留空关闭导入，错误配置不会变成全库查询。
func ParseInspectTables(value string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	names := strings.SplitN(value, ",", 33)
	for i := range names {
		names[i] = strings.TrimSpace(names[i])
	}
	return inspectNames(names)
}

func inspectNames(allowed []string) ([]string, error) {
	if len(allowed) > 32 {
		return nil, invalid("invalid_tables", "tables", "最多选择 32 张表")
	}
	names := slices.Clone(allowed)
	slices.Sort(names)
	names = slices.Compact(names)
	for _, name := range names {
		if !validModule(name) || strings.HasPrefix(name, "gen_") ||
			slices.Contains([]string{"users", "sessions", "challenges", "idempotency", "audit_logs"}, name) {
			return nil, invalid("invalid_table", "tables", "只支持已允许的普通表，系统表和生成表不可选")
		}
	}
	return names, nil
}

// Inspect 的 allowed 必须来自服务端可信配置。只读主库中指定普通表的元信息，
// 不枚举业务记录、不读取默认表达式，生成结果也不直接写入来源表。
func Inspect(ctx context.Context, db *sql.DB, allowed []string) ([]Spec, error) {
	result := []Spec{}
	if len(allowed) == 0 {
		return result, nil
	}
	if db == nil {
		return nil, invalid("invalid_tables", "tables", "缺少表结构来源")
	}
	names, err := inspectNames(allowed)
	if err != nil {
		return nil, err
	}
	dialect, err := storage.DialectOf(db)
	if err != nil {
		return nil, invalid("unsupported_dialect", "tables", "只支持 SQLite、MySQL 和 PostgreSQL")
	}
	var query string
	switch dialect {
	case storage.SQLite:
		query = sqliteColumns
	case storage.MySQL:
		query = mysqlColumns
	case storage.PostgreSQL:
		query = postgresColumns
	default:
		return nil, invalid("unsupported_dialect", "tables", "只支持 SQLite、MySQL 和 PostgreSQL")
	}
	for _, name := range names {
		spec, err := inspectTable(ctx, db, query, name)
		if err != nil {
			return nil, err
		}
		result = append(result, spec)
	}
	return result, nil
}

func inspectTable(ctx context.Context, db *sql.DB, query, name string) (Spec, error) {
	spec := Spec{Name: name, Title: name}
	rows, err := db.QueryContext(ctx, query, name)
	if err != nil {
		return spec, err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		found = true
		var f Field
		var typ string
		var system bool
		if err = rows.Scan(&f.Name, &typ, &f.Required, &f.Unique, &system); err != nil {
			return spec, err
		}
		if system || reservedField(f.Name) {
			continue
		}
		f.Label = f.Name
		typ = strings.ToUpper(strings.TrimSpace(typ))
		switch typ {
		case "INTEGER", "INT", "INT2", "INT8", "BIGINT", "SMALLINT", "TINYINT", "MEDIUMINT":
			f.Kind = "integer"
		case "REAL", "FLOAT", "DOUBLE", "DOUBLE PRECISION":
			f.Kind = "decimal"
		case "BOOL", "BOOLEAN":
			f.Kind = "boolean"
		case "DATE":
			f.Kind = "date"
		default:
			if numberType.MatchString(typ) {
				f.Kind = "decimal"
				break
			}
			match := textType.FindStringSubmatch(typ)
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
	if !found {
		return spec, invalid("invalid_table", "tables", "指定的元数据表不存在或不是可读取的普通表")
	}
	return spec, Validate(spec)
}
