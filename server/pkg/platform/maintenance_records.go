package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 按外键顺序导出列与行，不在备份中保存或执行 SQL 脚本。
// 恢复只接受刚通过空库检查并由本次操作初始化的新实例。
type recordTable struct {
	Name      string
	Columns   []string
	DataTypes []string
	Sequences []string
}

func recordTables(ctx context.Context, db *sql.DB) ([]recordTable, error) {
	return tableLayout(ctx, db, storage.DialectFor(db))
}
func tableLayout(ctx context.Context, db reader, d storage.Dialect) ([]recordTable, error) {
	col := `SELECT c.table_name,c.column_name,c.data_type,c.is_identity='YES'
 FROM information_schema.columns c JOIN information_schema.tables t USING(table_catalog,table_schema,table_name)
 WHERE c.table_schema=current_schema() AND t.table_type='BASE TABLE' AND c.is_generated='NEVER' ORDER BY c.table_name,c.ordinal_position`
	fk := `SELECT t.table_name,u.table_name FROM information_schema.table_constraints t JOIN information_schema.constraint_column_usage u
 ON t.constraint_schema=u.constraint_schema AND t.constraint_name=u.constraint_name
 WHERE t.table_schema=current_schema() AND t.constraint_type='FOREIGN KEY'`
	if d == storage.MySQL {
		col = `SELECT c.table_name,c.column_name,c.data_type,0
 FROM information_schema.columns c JOIN information_schema.tables t USING(table_catalog,table_schema,table_name)
 WHERE c.table_schema=DATABASE() AND t.table_type='BASE TABLE' AND c.generation_expression='' ORDER BY c.table_name,c.ordinal_position`
		fk = `SELECT table_name,referenced_table_name FROM information_schema.key_column_usage WHERE table_schema=DATABASE() AND referenced_table_name IS NOT NULL`
	}
	if d == storage.SQLite {
		col = `SELECT m.name,c.name,c.type,0 FROM sqlite_schema m JOIN pragma_table_xinfo(m.name) c WHERE m.type='table' AND m.name NOT GLOB 'sqlite_*' AND c.hidden=0 ORDER BY m.name,c.cid`
		fk = `SELECT m.name,f."table" FROM sqlite_schema m JOIN pragma_foreign_key_list(m.name) f WHERE m.type='table' AND m.name NOT GLOB 'sqlite_*'`
	}
	rows, err := db.QueryContext(ctx, col)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tables := map[string]*recordTable{}
	var names []string
	for rows.Next() {
		var table, column, typ string
		var seq bool
		if err = rows.Scan(&table, &column, &typ, &seq); err != nil {
			return nil, err
		}
		if _, e := d.Identifier(table); e != nil {
			return nil, e
		}
		if _, e := d.Identifier(column); e != nil {
			return nil, e
		}
		v := tables[table]
		if v == nil {
			v = &recordTable{Name: table}
			// 核心列表以隐式 rowid 排序，演练保留原有顺序和编号间隔。
			if d == storage.SQLite && slices.Contains([]string{"users", "sessions", "audit_logs", "kit_login_log", "kit_files", "kit_runs"}, table) {
				v.Columns = []string{"rowid"}
				v.DataTypes = []string{"INTEGER"}
			}
			tables[table] = v
			names = append(names, table)
		}
		v.Columns = append(v.Columns, column)
		v.DataTypes = append(v.DataTypes, typ)
		if seq {
			v.Sequences = append(v.Sequences, column)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows, err = db.QueryContext(ctx, fk)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	deps := map[string][]string{}
	for rows.Next() {
		var a, b string
		if err = rows.Scan(&a, &b); err != nil {
			return nil, err
		}
		if a != b {
			deps[a] = append(deps[a], b)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	var sorted []recordTable
	for len(tables) > 0 {
		before := len(tables)
		for _, key := range names {
			if tables[key] == nil || slices.ContainsFunc(deps[key], func(n string) bool { return tables[n] != nil }) {
				continue
			}
			sorted = append(sorted, *tables[key])
			delete(tables, key)
		}
		if len(tables) == before {
			return nil, errors.New("数据表存在循环外键")
		}
	}
	return sorted, nil
}
func (t recordTable) columns() string { return `"` + strings.Join(t.Columns, `","`) + `"` }
func (t recordTable) query() string {
	target := `"` + t.Name + `"`
	if (t.Name == "kit_units" || t.Name == "kit_menus") && slices.Contains(t.Columns, "parent") {
		return `WITH RECURSIVE tree AS (SELECT *,0 AS depth FROM ` + target + ` WHERE parent IS NULL UNION ALL SELECT t.*,tree.depth+1 FROM ` + target + ` t JOIN tree ON t.parent=tree."key") SELECT ` + t.columns() + ` FROM tree ORDER BY depth`
	}
	return "SELECT " + t.columns() + " FROM " + target
}

// clearInitialRows 仅用于刚刚在空库中创建的结构，倒序清除本次安装生成的种子数据。
func clearInitialRows(ctx context.Context, tx *sql.Tx, layout []recordTable) error {
	var err error
	for i := len(layout) - 1; i >= 0; i-- {
		t := layout[i]
		if t.Name == "kit_menus" || t.Name == "kit_units" {
			if _, err = tx.ExecContext(ctx, `UPDATE "`+t.Name+`" SET parent=NULL`); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM "`+t.Name+`"`); err != nil {
			return err
		}
	}

	return nil
}
func exportRows(ctx context.Context, tx *sql.Tx, t recordTable, enc *json.Encoder) error {
	var n int64
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM "`+t.Name+`"`).Scan(&n); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, t.query())
	if err != nil {
		return err
	}
	defer rows.Close()
	if err = enc.Encode(n); err != nil {
		return err
	}
	cells := make([]*[]byte, len(t.Columns))
	args := make([]any, len(cells))
	for i := range args {
		args[i] = &cells[i]
	}
	for rows.Next() {
		if err = rows.Scan(args...); err != nil {
			return err
		}
		if err = enc.Encode(cells); err != nil {
			return err
		}
		n--
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if n != 0 {
		return badCopy
	}
	return nil
}
func importRows(ctx context.Context, tx *sql.Tx, t recordTable, dec *json.Decoder, count *int64) error {
	var n int64
	if err := dec.Decode(&n); err != nil || n < 0 {
		return badCopy
	}
	if count != nil {
		*count = n
	}
	for ; n > 0; n-- {
		var cells []*[]byte
		if err := dec.Decode(&cells); err != nil || len(cells) != len(t.Columns) {
			return badCopy
		}
		if tx == nil {
			continue
		}
		args := make([]any, len(cells))
		for i, raw := range cells {
			if raw != nil {
				switch strings.ToLower(t.DataTypes[i]) {
				case "binary", "varbinary", "bytea", "mediumblob", "tinyblob", "longblob", "blob":
					args[i] = *raw
				default:
					args[i] = string(*raw)
				}
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO "`+t.Name+`" (`+t.columns()+") VALUES(?"+strings.Repeat(",?", len(args)-1)+")", args...); err != nil {
			return err
		}
	}
	if tx == nil {
		return nil
	}
	for _, col := range t.Sequences {
		if _, err := tx.ExecContext(ctx, `SELECT setval(pg_get_serial_sequence(?,?),COALESCE(MAX("`+col+`"),1),COUNT(*)>0) FROM "`+t.Name+`"`, t.Name, col); err != nil {
			return err
		}
	}
	return nil
}
