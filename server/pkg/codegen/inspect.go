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

// 只返回字段结构和约束标志，不向应用返回默认表达式或业务数据。
type sourceColumn struct {
	Field
	typ, tableLabel, columnLabel              string
	primary, generated, automatic, hasDefault bool
}

// SQLite 的 INTEGER PRIMARY KEY DESC 有单独的主键索引，并不是 rowid 别名。
const sqliteColumns = `SELECT c.name,c.type,c."notnull",
	EXISTS(SELECT 1 FROM pragma_index_list(?1, 'main') idx
	 WHERE idx."unique"=1 AND idx.partial=0
	 AND (SELECT count(*) FROM pragma_index_info(idx.name,'main'))=1
	 AND EXISTS(SELECT 1 FROM pragma_index_info(idx.name,'main') i WHERE i.name=c.name)),
	c.pk<>0,c.hidden<>0,
	(c.pk=1 AND upper(c.type)='INTEGER' AND t.wr=0 AND NOT EXISTS(
		SELECT 1 FROM pragma_index_list(?1,'main') idx WHERE idx.origin='pk')),
	(c.dflt_value IS NOT NULL AND upper(trim(c.dflt_value,' ()'))<>'NULL'),'',''
	FROM pragma_table_xinfo(?1, 'main') c JOIN pragma_table_list t ON t.schema='main' AND t.type='table' AND t.name=?1
	ORDER BY c.cid`

const mysqlColumns = `SELECT c.column_name,
	CASE WHEN c.data_type IN ('char','varchar') THEN CONCAT(c.data_type,'(',c.character_maximum_length,')')
	     WHEN c.data_type IN ('float','double') AND c.numeric_scale IS NOT NULL THEN 'decimal'
	     WHEN c.column_type='tinyint(1)' AND c.extra NOT LIKE '%auto_increment%' THEN 'boolean' ELSE c.data_type END,
	c.is_nullable='NO',
	EXISTS(SELECT 1 FROM information_schema.statistics s
	  WHERE s.table_schema=c.table_schema AND s.table_name=c.table_name AND s.column_name=c.column_name
	    AND s.non_unique=0 AND s.index_name<>'PRIMARY' AND s.sub_part IS NULL AND s.seq_in_index=1
	    AND NOT EXISTS(SELECT 1 FROM information_schema.statistics more
	                   WHERE more.table_schema=s.table_schema AND more.table_name=s.table_name
	                     AND more.index_name=s.index_name AND more.seq_in_index>1)),
	EXISTS(SELECT 1 FROM information_schema.statistics p WHERE p.table_schema=c.table_schema
	        AND p.table_name=c.table_name AND p.column_name=c.column_name AND p.index_name='PRIMARY'),
	(c.extra LIKE '%auto_increment%' OR c.extra LIKE '%VIRTUAL GENERATED%' OR c.extra LIKE '%STORED GENERATED%'),
	(c.extra LIKE '%auto_increment%' AND c.data_type IN ('tinyint','smallint','mediumint','int','bigint')),c.column_default IS NOT NULL,
	LEFT(COALESCE(t.table_comment,''),81),LEFT(COALESCE(c.column_comment,''),61)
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
	EXISTS(SELECT 1 FROM pg_catalog.pg_index p WHERE p.indrelid=t.oid AND p.indisprimary
	        AND c.ordinal_position=ANY((p.indkey::smallint[])[0:p.indnkeyatts-1])),
	(c.is_identity='YES' OR c.is_generated<>'NEVER'),
	CASE WHEN c.is_identity='YES' THEN true
	     WHEN c.column_name='id' AND c.column_default LIKE 'nextval(%' THEN
	       c.column_default=pg_catalog.format('nextval(%L::regclass)',
	         pg_catalog.pg_get_serial_sequence(pg_catalog.format('%I.%I',n.nspname,t.relname),c.column_name)::regclass::text)
	     ELSE false END,
	(c.column_default IS NOT NULL AND c.column_default NOT LIKE 'NULL::%'),
	left(coalesce(pg_catalog.obj_description(t.oid,'pg_class'),''),81),
	left(coalesce(pg_catalog.col_description(t.oid,c.ordinal_position),''),61)
	FROM information_schema.columns c JOIN pg_catalog.pg_namespace n ON n.nspname=c.table_schema
	JOIN pg_catalog.pg_class t ON t.relnamespace=n.oid AND t.relname=c.table_name
	WHERE c.table_schema=current_schema() AND c.table_name=$1 AND t.relkind='r' AND t.relpersistence<>'t'
	  AND left(n.nspname,3)<>'pg_' AND n.nspname<>'information_schema'
	ORDER BY c.ordinal_position`

const maxTables = 32

// ParseInspectTables 只解析管理员的显式清单。留空不授权常规导入，错误配置不会变成全库查询。
func ParseInspectTables(value string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	names := strings.SplitN(value, ",", maxTables+1)
	for i := range names {
		names[i] = strings.TrimSpace(names[i])
	}
	return inspectNames(names)
}

func inspectableName(name string) bool {
	return validModule(name) && !strings.HasPrefix(name, "gen_") &&
		!slices.Contains([]string{"users", "sessions", "challenges", "idempotency", "audit_logs"}, name)
}

func inspectNames(allowed []string) ([]string, error) {
	if len(allowed) > maxTables {
		return nil, invalid("invalid_tables", "tables", "最多选择 32 张表")
	}
	names := slices.Clone(allowed)
	slices.Sort(names)
	names = slices.Compact(names)
	for _, name := range names {
		if !inspectableName(name) {
			return nil, invalid("invalid_table", "tables", "只支持已允许的普通表，系统表和生成表不可选")
		}
	}
	return names, nil
}

// Inspect 的 allowed 必须来自服务端可信配置。只读主库中指定普通表的元信息，
// 不枚举业务记录、不返回默认表达式，生成结果也不直接写入来源表。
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
	dialect, err := inspectDialect(db)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		cols, err := readColumns(ctx, db, dialect, name)
		if err != nil {
			return nil, err
		}
		spec, err := columnSpec(name, cols)
		if err != nil {
			return nil, err
		}
		result = append(result, spec)
	}
	return result, nil
}

func inspectDialect(db *sql.DB) (storage.Dialect, error) {
	d, err := storage.DialectOf(db)
	if err != nil {
		return "", invalid("unsupported_dialect", "tables", "只支持 SQLite、MySQL 和 PostgreSQL")
	}
	return d, nil
}

func readColumns(ctx context.Context, db *sql.DB, dialect storage.Dialect, name string) ([]sourceColumn, error) {
	var query string
	switch dialect {
	case storage.SQLite:
		query = sqliteColumns
	case storage.MySQL:
		query = mysqlColumns
	case storage.PostgreSQL:
		query = postgresColumns
	}
	rows, err := db.QueryContext(ctx, query, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cols []sourceColumn
	for rows.Next() {
		var c sourceColumn
		if err = rows.Scan(&c.Name, &c.typ, &c.Required, &c.Unique, &c.primary, &c.generated, &c.automatic, &c.hasDefault, &c.tableLabel, &c.columnLabel); err != nil {
			return nil, err
		}
		c.typ = strings.ToUpper(strings.TrimSpace(c.typ))
		cols = append(cols, c)
	}
	return cols, rows.Err()
}

func columnSpec(name string, cols []sourceColumn) (Spec, error) {
	spec := Spec{Name: name, Title: name, Fields: []Field{}}
	if len(cols) == 0 {
		return spec, invalid("invalid_table", "tables", "指定的元数据表不存在或不是可读取的普通表")
	}
	for _, c := range cols {
		if c.primary || c.generated || reservedField(c.Name) {
			continue
		}
		f, typ := c.Field, c.typ
		f.Label = f.Name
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
				length, err := strconv.Atoi(match[1])
				if err != nil || length < 1 || length > maxTextLength {
					return spec, invalid("invalid_length", "tables", "来源表的文本长度超出允许范围")
				}
				f.MaxLength = length
			}
		}
		spec.Fields = append(spec.Fields, f)
		if len(spec.Fields) > maxFields {
			return spec, invalid("invalid_field_count", "tables", "来源表超过 32 个业务字段")
		}
	}
	return spec, Validate(spec)
}
