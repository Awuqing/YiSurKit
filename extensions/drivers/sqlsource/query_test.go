package sqlsource

import (
	"context"
	"database/sql"
	"os"
	"slices"
	"strings"
	"testing"

	ds "github.com/Awuqing/YiSurKit/server/pkg/datasources"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	_ "github.com/lib/pq"
	_ "github.com/microsoft/go-mssqldb"
	_ "github.com/sijms/go-ora/v2"
)

func TestInstalled(t *testing.T) {
	got := Installed()
	for _, k := range []string{"sqlserver", "oracle"} {
		if !slices.ContainsFunc(got, func(p ds.Provider) bool { return p.Key == k }) {
			t.Fatal("缺少驱动", k)
		}
	}
}
func TestQueries(t *testing.T) {
	for _, d := range engines {
		t.Run(d.key, func(t *testing.T) {
			projection := ds.Selection{Table: "sales", Columns: []string{"item", "owner_id"}, Where: []p.SourceValue{{Key: "owner_id", Value: "checked-owner"}, {Key: "item", Value: "sample item"}}, Offset: 4, Limit: 11}
			s, params, err := d.query(projection, projection.Columns)
			if err != nil || len(params) != 4 || params[0] != "checked-owner" || params[1] != "sample item" || strings.Contains(s, "checked-owner") || strings.Contains(s, "sample item") {
				t.Fatal("精确筛选值未按顺序绑定", err)
			}
			table := map[string]string{"sqlserver": "[dbo].[sales]", "oracle": `"SALES"`, "dm": `"SALES"`, "kingbase": `"sales"`}
			paging := map[string]string{"sqlserver": "OFFSET @p3 ROWS FETCH NEXT @p4 ROWS ONLY", "oracle": "OFFSET :3 ROWS FETCH NEXT :4 ROWS ONLY", "dm": "LIMIT ? OFFSET ?", "kingbase": "LIMIT $3 OFFSET $4"}
			if !strings.Contains(s, " FROM "+table[d.key]+" t ") || !strings.HasSuffix(s, paging[d.key]) || !strings.Contains(s, " ORDER BY ") {
				t.Fatal(s)
			}
			if (d.key == "sqlserver" || d.key == "oracle") != (params[2] == 4 && params[3] == 11) {
				t.Fatal("分页顺序错误")
			}
			if _, _, err = d.query(projection, []string{"item"}); err != ds.ErrSchema {
				t.Fatal("未限制字段")
			}
			projection.Table = "hidden.columns"
			if _, _, err = d.query(projection, projection.Columns); err != ds.ErrInput {
				t.Fatal("未限制表名")
			}
		})
	}
}

// 仅在显式指定的独立空 PostgreSQL 库内校验 PostgreSQL 兼容查询分支，不将结果视为金仓实库验证。
func TestPostgresCompatibleQuery(t *testing.T) {
	dsn := os.Getenv("YISURKIT_SQLSOURCE_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("未提供独立 PostgreSQL 测试库")
	}
	ctx := context.Background()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal("无法打开测试库")
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal("无法建立测试连接")
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "BEGIN"); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(ctx, "ROLLBACK")
	if _, err = conn.ExecContext(ctx, "CREATE TABLE sales(item VARCHAR(32),amount INTEGER,owner_id VARCHAR(32))"); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.ExecContext(ctx, "INSERT INTO sales VALUES('a',12,'u1'),('b',4,'U1')"); err != nil {
		t.Fatal(err)
	}

	r := reader{engine: engines[slices.IndexFunc(engines, func(d dialect) bool { return d.key == "kingbase" })], conn: conn}
	fields := []string{"item", "amount", "owner_id"}
	types, err := r.Describe(ctx, "sales", fields)
	if err != nil || !slices.Equal(types, []bool{false, true, false}) {
		t.Fatal("数据类型错误", err)
	}
	var result []string
	err = r.Select(ctx, ds.Selection{Table: "sales", Columns: fields, Where: []p.SourceValue{{Key: "owner_id", Value: "u1"}}, Limit: 3}, func(cols []sql.NullString) error {
		for _, v := range cols {
			result = append(result, v.String)
		}
		return nil
	})
	if err != nil || !slices.Equal(result, []string{"a", "12", "u1"}) {
		t.Fatal("筛选结果错误", err)
	}
}
