// Package sqlsource 通过进程已注册的 database/sql 驱动扩展只读数据集。
// 业务项目按需导入驱动包，不自动启用未安装的数据库。
package sqlsource

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	ds "github.com/Awuqing/YiSurKit/server/pkg/datasources"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

type dialect struct{ key, title, metadata string }

var engines = []dialect{
	{"sqlserver", "SQL Server", `SELECT c.name,ty.name FROM sys.tables t
 JOIN sys.columns c ON c.object_id=t.object_id JOIN sys.types ty ON ty.user_type_id=c.user_type_id
 WHERE t.schema_id=SCHEMA_ID('dbo') AND t.name=@p1 AND t.is_ms_shipped=0 AND c.is_computed=0 AND c.is_hidden=0 AND c.generated_always_type=0`},
	{"oracle", "Oracle", `SELECT c.column_name,c.data_type FROM user_tab_cols c JOIN user_tables t ON t.table_name=c.table_name
 WHERE t.table_name=:1 AND c.hidden_column='NO' AND c.virtual_column='NO' AND t.temporary='N'`},
	{"dm", "达梦 DM", `SELECT c.column_name,c.data_type FROM user_tab_columns c JOIN user_tables t ON t.table_name=c.table_name
 WHERE t.table_name=? AND c.virtual_column='NO'`},
	{"kingbase", "KingbaseES", `SELECT c.column_name,c.data_type FROM information_schema.columns c JOIN information_schema.tables t
 ON t.table_schema=c.table_schema AND t.table_name=c.table_name WHERE t.table_schema=current_schema() AND t.table_name=$1 AND t.table_type='BASE TABLE' AND c.is_generated='NEVER'`},
}

func Installed() []ds.Provider {
	drivers := sql.Drivers()
	var out []ds.Provider
	for _, d := range engines {
		if slices.Contains(drivers, d.key) {
			out = append(out, ds.Provider{Key: d.key, Title: d.title, Open: d.open})
		}
	}
	return out
}

type backend struct {
	db     *sql.DB
	engine dialect
}

func (d dialect) open(_ context.Context, o storage.Options) (ds.Backend, error) {
	db, err := sql.Open(d.key, o.DSN)
	if err != nil {
		return nil, ds.ErrConfig
	}
	db.SetMaxOpenConns(o.MaxOpenConns)
	db.SetMaxIdleConns(o.MaxIdleConns)
	db.SetConnMaxLifetime(o.ConnMaxLifetime)
	return &backend{db: db, engine: d}, nil
}
func (b *backend) Ping(ctx context.Context) error { return b.db.PingContext(ctx) }
func (b *backend) Close() error                   { return b.db.Close() }
func (b *backend) Stats() sql.DBStats             { return b.db.Stats() }
func (b *backend) Read(ctx context.Context, fn func(ds.Reader) error) error {
	// 复用同一物理连接完成元数据查询和数据读取。数据库账号需要限制为只读。
	conn, err := b.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return fn(&reader{engine: b.engine, conn: conn})
}

type reader struct {
	engine dialect
	conn   *sql.Conn
	name   string
	fields []string
}

func (d dialect) physical(name string) string {
	if d.key == "oracle" || d.key == "dm" {
		return strings.ToUpper(name)
	}
	return name
}
func (d dialect) quote(name string) string {
	if d.key == "sqlserver" {
		return "[" + name + "]"
	}
	return `"` + d.physical(name) + `"`
}
func (r *reader) Describe(ctx context.Context, table string, keys []string) ([]bool, error) {
	if !namePattern.MatchString(table) || len(keys) == 0 {
		return nil, ds.ErrSchema
	}
	rows, err := r.conn.QueryContext(ctx, r.engine.metadata, r.engine.physical(table))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	types := map[string]string{}
	for rows.Next() {
		var name, kind string
		if err = rows.Scan(&name, &kind); err != nil {
			return nil, err
		}
		types[name] = kind
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	numeric := make([]bool, len(keys))
	for i, key := range keys {
		if !namePattern.MatchString(key) {
			return nil, ds.ErrSchema
		}
		kind, _, _ := strings.Cut(strings.ToLower(types[r.engine.physical(key)]), "(")
		switch strings.TrimSpace(kind) {
		case "number", "binary_double", "binary_float", "decimal", "numeric", "int", "integer", "bigint", "smallint", "tinyint", "double", "double precision", "float", "real", "int2", "int4", "int8", "float4", "float8", "money", "smallmoney":
			numeric[i] = true
		case "char", "nchar", "varchar", "nvarchar", "varchar2", "nvarchar2", "character", "character varying", "text", "date", "datetime", "datetime2", "time", "timestamp", "timestamp with time zone", "timestamp without time zone", "bool", "boolean", "bit", "uuid", "uniqueidentifier":
			// SQL Server 的 timestamp 是二进制行版本号。
			if kind == "timestamp" && r.engine.key == "sqlserver" {
				return nil, ds.ErrSchema
			}
		default:
			return nil, ds.ErrSchema
		}
	}
	r.name, r.fields = table, slices.Clone(keys)
	return numeric, nil
}

func (r *reader) Select(ctx context.Context, in ds.Selection, yield func([]sql.NullString) error) error {
	if r.name != in.Table || r.name == "" {
		return ds.ErrSchema
	}
	statement, args, err := r.engine.query(in, r.fields)
	if err != nil {
		return err
	}
	rows, err := r.conn.QueryContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	return ds.YieldRows(rows, len(in.Columns), yield)
}
