package datasources

import (
	"context"
	"database/sql"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/secret"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 所有驱动先在同一次读取中核对部署清单与真实字段，再执行有界查询。
func (c *Connection) read(ctx context.Context, fn func(Reader) error) error {
	if c.backend != nil {
		return maskError(c.backend.Read(ctx, fn))
	}
	return maskError(storage.Transaction(ctx, c.db, &sql.TxOptions{ReadOnly: true}, func(tx *sql.Tx) error {
		return fn(&sqlReader{c: c, tx: tx})
	}))
}

type sqlReader struct {
	c           *Connection
	tx          *sql.Tx
	name, table string
}

func columnType(name string) (numeric, accepted bool) {
	typ, _, _ := strings.Cut(strings.ToLower(name), "(")
	switch strings.TrimSpace(typ) {
	case "tinyint", "smallint", "mediumint", "int", "integer", "bigint", "decimal", "numeric", "float", "double", "double precision", "real", "int2", "int4", "int8", "float4", "float8":
		return true, true
	case "boolean", "bool", "char", "character", "character varying", "varchar", "nvarchar", "nchar", "tinytext", "mediumtext", "longtext", "text", "date", "time", "timestamp", "datetime", "year", "time with time zone", "time without time zone", "timestamp with time zone", "timestamp without time zone", "uuid":
		return false, true
	}
	return false, false
}

func (r *sqlReader) Describe(ctx context.Context, table string, columns []string) ([]bool, error) {
	t, name, err := r.c.sqlTable(ctx, r.tx, table)
	if err != nil {
		return nil, err
	}
	r.table, r.name = table, name
	numeric := make([]bool, len(columns))
	for i, v := range t.Columns {
		numeric[i] = v.Numeric
	}
	return numeric, nil
}
func (c *Connection) sqlTable(ctx context.Context, tx *sql.Tx, table string) (p.SourceTable, string, error) {
	allowed := c.allowed[table]
	if len(allowed) == 0 {
		return p.SourceTable{}, "", ErrSchema
	}
	name, e := c.d.Identifier(table)
	if e != nil {
		return p.SourceTable{}, "", ErrSchema
	}
	var query string
	switch c.d {
	case storage.SQLite:
		name = "main." + name
		query = `SELECT x.name,x.type FROM pragma_table_xinfo(?, 'main') x JOIN pragma_table_list t ON t.schema='main' AND t.name=? AND t.type='table' WHERE x.hidden=0`
	case storage.MySQL:
		query = `SELECT c.COLUMN_NAME,c.DATA_TYPE FROM information_schema.COLUMNS c JOIN information_schema.TABLES t
 ON t.TABLE_SCHEMA=c.TABLE_SCHEMA AND t.TABLE_NAME=c.TABLE_NAME WHERE t.TABLE_SCHEMA=DATABASE() AND t.TABLE_NAME=? AND t.TABLE_TYPE='BASE TABLE' AND c.GENERATION_EXPRESSION=''`
	case storage.PostgreSQL:
		var schema string
		if e = tx.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); e != nil {
			return p.SourceTable{}, "", e
		}
		ns, e := c.d.Identifier(schema)
		if e != nil || strings.HasPrefix(schema, "pg_") || schema == "information_schema" {
			return p.SourceTable{}, "", ErrSchema
		}
		name = ns + "." + name
		query = `SELECT c.column_name,c.data_type FROM information_schema.columns c JOIN information_schema.tables t
 ON t.table_schema=c.table_schema AND t.table_name=c.table_name WHERE t.table_schema=current_schema() AND t.table_name=$1 AND t.table_type='BASE TABLE' AND c.is_generated='NEVER'`
	default:
		return p.SourceTable{}, "", ErrSchema
	}
	args := []any{table}
	if c.d == storage.SQLite {
		args = append(args, table)
	}
	cols, e := storage.List(ctx, tx, query, args, func(r storage.Scanner) (v [2]string, e error) { e = r.Scan(&v[0], &v[1]); return })
	if e != nil {
		return p.SourceTable{}, "", e
	}
	result := p.SourceTable{Key: table}
	for _, k := range allowed {
		idx := slices.IndexFunc(cols, func(row [2]string) bool { return row[0] == k })
		if idx < 0 {
			return p.SourceTable{}, "", ErrSchema
		}
		numeric, ok := columnType(cols[idx][1])
		if !ok {
			return p.SourceTable{}, "", ErrSchema
		}
		result.Columns = append(result.Columns, p.SourceColumn{Key: k, Title: k, Numeric: numeric})
	}
	return result, name, nil
}

func (r *sqlReader) Select(ctx context.Context, in Selection, yield func([]sql.NullString) error) error {
	if in.Table != r.table || r.name == "" {
		return ErrSchema
	}
	var projection, conditions []string
	var args []any
	text := func(key string) string {
		ident, _ := r.c.d.Identifier(key)
		if r.c.d == storage.MySQL {
			return "CAST(t." + ident + " AS CHAR CHARACTER SET utf8mb4)"
		}
		return "CAST(t." + ident + " AS TEXT)"
	}
	exact := func(key, value string) {
		args = append(args, value)
		expr := text(key)
		rhs := r.c.d.Placeholder(len(args))
		switch r.c.d {
		case storage.SQLite:
			expr += " COLLATE BINARY"
		case storage.PostgreSQL:
			expr += ` COLLATE "C"`
		case storage.MySQL:
			expr = "CAST(" + expr + " AS BINARY)"
		}
		conditions = append(conditions, expr+"="+rhs)
	}

	for _, v := range in.Where {
		exact(v.Key, v.Value)
	}
	for _, key := range in.Columns {
		projection = append(projection, "SUBSTR("+text(key)+",1,4097)")
	}
	q := "SELECT " + strings.Join(projection, ",") + " FROM " + r.name + " t"
	if len(conditions) > 0 {
		q += " WHERE " + strings.Join(conditions, " AND ")
	}
	q += " ORDER BY " + strings.Join(projection, ",") + " LIMIT " + r.c.d.Placeholder(len(args)+1) + " OFFSET " + r.c.d.Placeholder(len(args)+2)
	args = append(args, in.Limit, in.Offset)
	rows, e := r.tx.QueryContext(ctx, q, args...)
	if e != nil {
		return e
	}
	return YieldRows(rows, len(in.Columns), yield)
}

// YieldRows 负责关闭结果集。每次回调结束后复用扫描缓冲区。
func YieldRows(rows *sql.Rows, n int, yield func([]sql.NullString) error) error {
	defer rows.Close()
	data := make([]sql.NullString, n)
	dest := make([]any, n)
	for i := range data {
		dest[i] = &data[i]
	}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		if err := yield(data); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (c *Connection) table(ctx context.Context, r Reader, name string) (p.SourceTable, error) {
	allowed := c.allowed[name]
	if len(allowed) == 0 {
		return p.SourceTable{}, ErrSchema
	}
	cols, err := r.Describe(ctx, name, slices.Clone(allowed))
	if err != nil {
		return p.SourceTable{}, err
	}
	if len(cols) != len(allowed) {
		return p.SourceTable{}, ErrSchema
	}
	out := p.SourceTable{Key: name}
	for i, key := range allowed {
		out.Columns = append(out.Columns, p.SourceColumn{Key: key, Title: key, Numeric: cols[i]})
	}
	return out, nil
}
func (c *Connection) Tables(ctx context.Context) ([]p.SourceTable, error) {
	tables := []p.SourceTable{}
	err := c.read(ctx, func(r Reader) error {
		for name := range c.allowed {
			table, e := c.table(ctx, r, name)
			if e != nil {
				return e
			}
			tables = append(tables, table)
		}
		return nil
	})
	sort.Slice(tables, func(i, j int) bool { return tables[i].Key < tables[j].Key })
	return tables, err
}

func checkFields(table p.SourceTable, set *p.SourceDataset) error {
	if len(set.Columns) == 0 || len(set.Columns) > 24 {
		return ErrInput
	}
	known := map[string]p.SourceColumn{}
	for _, col := range table.Columns {
		known[col.Key] = col
	}
	if set.UserField != "" && known[set.UserField].Key == "" {
		return ErrSchema
	}
	seen := map[string]bool{}
	for i, col := range set.Columns {
		if seen[col.Key] || known[col.Key].Key == "" {
			return ErrSchema
		}
		seen[col.Key] = true
		if !secret.ValidMask(col.Mask) || col.Mask != "" && col.Filter {
			return ErrInput
		}
		set.Columns[i].Numeric = known[col.Key].Numeric && col.Mask == ""
	}
	return nil
}

func (c *Connection) Check(ctx context.Context, set *p.SourceDataset) error {
	return c.read(ctx, func(r Reader) error {
		table, err := c.table(ctx, r, set.Table)
		if err != nil {
			return err
		}
		return checkFields(table, set)
	})
}

// Query 的表、列和筛选键只能来自本次已核对的清单。调用方负责角色交集与用途校验。
func (c *Connection) Query(ctx context.Context, set p.SourceDataset, user string, in p.SourceRequest) (p.SourcePage, error) {
	out := p.SourcePage{Rows: []p.SourceRow{}}
	if in.Limit < 1 || in.Limit > 2000 || in.Offset < 0 || in.Offset > 10000 || len(in.Filters) > 24 || set.UserField != "" && user == "" {
		return out, ErrInput
	}
	set.Columns = slices.Clone(set.Columns)
	err := c.read(ctx, func(r Reader) error {
		table, err := c.table(ctx, r, set.Table)
		if err != nil {
			return err
		}
		if err = checkFields(table, &set); err != nil {
			return err
		}
		selection := Selection{Table: set.Table, Limit: in.Limit + 1, Offset: in.Offset}
		filters := map[string]bool{}
		for _, v := range set.Columns {
			selection.Columns = append(selection.Columns, v.Key)
			filters[v.Key] = v.Filter
			v.Roles = nil
			out.Columns = append(out.Columns, v)
		}
		where := map[string]string{}
		if set.UserField != "" {
			where[set.UserField] = user
			selection.Where = append(selection.Where, p.SourceValue{Key: set.UserField, Value: user})
			if !slices.Contains(selection.Columns, set.UserField) {
				selection.Columns = append(selection.Columns, set.UserField)
			}
		}
		for _, v := range in.Filters {
			if !filters[v.Key] || len(v.Value) > 256 || strings.ContainsRune(v.Value, 0) || !utf8.ValidString(v.Value) {
				return ErrInput
			}
			filters[v.Key] = false
			if v.Key == set.UserField {
				if v.Value != user {
					return nil
				}
				continue
			}
			where[v.Key] = v.Value
			selection.Where = append(selection.Where, v)
		}
		// 再核对返回值，避免驱动忽略筛选或默认排序规则不区分大小写。
		order := slices.Clone(selection.Columns)
		size := 0
		var invalid error
		err = r.Select(ctx, selection, func(data []sql.NullString) error {
			if invalid != nil {
				return invalid
			}
			if len(data) != len(order) || out.More {
				invalid = ErrSchema
				return invalid
			}
			for i, k := range order {
				if v, ok := where[k]; ok && (!data[i].Valid || data[i].String != v) {
					invalid = ErrSchema
					return invalid
				}
			}
			if len(out.Rows) == in.Limit {
				out.More = true
				return nil
			}
			row := p.SourceRow{Values: make([]string, len(out.Columns))}
			for i, v := range data[:len(out.Columns)] {
				if !v.Valid {
					row.Nulls = append(row.Nulls, i)
					continue
				}
				size += len(v.String) + 3
				if !utf8.ValidString(v.String) || strings.ContainsRune(v.String, 0) || utf8.RuneCountInString(v.String) > 4096 || size > 2<<20 {
					invalid = ErrSize
					return invalid
				}
				row.Values[i] = secret.Mask(out.Columns[i].Mask, v.String)
			}
			out.Rows = append(out.Rows, row)
			return nil
		})
		if invalid != nil {
			return invalid
		}
		return err
	})
	if err != nil {
		return p.SourcePage{}, err
	}
	return out, nil
}
