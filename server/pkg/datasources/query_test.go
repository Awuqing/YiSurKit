package datasources

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestReadOnlySource(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sample.sqlite")
	env := map[string]string{"SOURCE_SALES_DSN": path, "SOURCE_SALES_DRIVER": "sqlite", "SOURCE_SALES_TABLES": "orders:id,item,amount,owner_id"}
	node := p.SourceNode{Key: "sales", Driver: "sqlite", Enabled: true, MaxOpen: 2, MaxIdle: 1, Lifetime: 60, Timeout: 2}
	pools := NewPools(func(k string) string { return env[k] })
	defer pools.Close()
	if _, e := pools.Get(ctx, node); e == nil {
		t.Fatal("不应创建不存在的文件")
	}
	if _, e := os.Stat(path); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
	db, e := storage.Open(ctx, path)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec(`CREATE TABLE orders(id INTEGER PRIMARY KEY,item TEXT,amount INTEGER,owner_id TEXT COLLATE NOCASE,notes TEXT);
 INSERT INTO orders VALUES(1,'shoe',13,'a','hidden'),(2,'shirt',5,'A','private'),(3,'hat',null,'a','internal');
 CREATE VIEW summary_table AS SELECT item FROM orders;`); e != nil {
		t.Fatal(e)
	}
	c, e := pools.Get(ctx, node)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = c.db.Exec("INSERT INTO orders(item) VALUES('must_fail')"); e == nil {
		t.Fatal("数据源允许写入")
	}
	if _, e = c.Tables(ctx); e != nil {
		t.Fatal(e)
	}
	in := p.SourceRequest{Limit: 2}
	set := p.SourceDataset{Table: "orders", UserField: "owner_id", Columns: []p.SourceColumn{{Key: "item", Filter: true}, {Key: "amount"}}}
	got, e := c.Query(ctx, set, "a", in)
	if e != nil || got.More || len(got.Rows) != 2 || !got.Columns[1].Numeric || len(got.Rows[0].Nulls) != 1 {
		t.Fatalf("读取或范围校验失败 %+v %v", got, e)
	}
	masked := set
	masked.Columns = []p.SourceColumn{{Key: "item", Mask: "hidden"}, {Key: "amount", Mask: "hidden"}}
	hidden, e := c.Query(ctx, masked, "a", in)
	if e != nil || hidden.Rows[0].Values[0] != "***" || hidden.Columns[1].Numeric {
		t.Fatal("原值或数值标记未隐藏", e)
	}
	masked.Columns[0].Filter = true
	if _, e := c.Query(ctx, masked, "a", in); e != ErrInput {
		t.Fatal("脱敏字段不能按原值筛选")
	}
	in.Filters = []p.SourceValue{{Key: "item", Value: "shoe' OR '1'='1"}}
	if rows, e := c.Query(ctx, set, "a", in); e != nil || len(rows.Rows) != 0 {
		t.Fatal("应只按字面值匹配", e)
	}
	in.Filters[0].Key = "amount"
	if _, e := c.Query(ctx, set, "a", in); e != ErrInput {
		t.Fatal(e)
	}
	set.Columns[0].Key = "notes"
	if e := c.Check(ctx, &set); e != ErrSchema {
		t.Fatal(e)
	}
	env["SOURCE_SALES_TABLES"] = "summary_table:item"
	if _, e := Probe(ctx, node, pools.env); e != ErrSchema {
		t.Fatal("不应开放视图", e)
	}
	env["SOURCE_SALES_TABLES"] = "orders:item"
	if _, e = db.Exec("INSERT INTO orders(item) VALUES(?)", strings.Repeat("甲", 4097)); e != nil {
		t.Fatal(e)
	}
	c, e = pools.Get(ctx, node)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := c.Query(ctx, p.SourceDataset{Table: "orders", Columns: []p.SourceColumn{{Key: "item"}}}, "", p.SourceRequest{Limit: 20}); e != ErrSize {
		t.Fatal(e)
	}
	for _, raw := range []string{"orders:*", "schema.orders:code", "kit_roles:title", "orders:api_key", "users:id", "orders:password", "pg_catalog:name", "orders:item,item", "orders:item;orders:id", "orders:note;"} {
		if _, e := parseAllow(raw); e == nil {
			t.Fatalf("错误放行 %q", raw)
		}
	}
}
func TestNumberRule(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "numbers.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(SequenceSchema); err != nil {
		t.Fatal(err)
	}
	next := func(tx *sql.Tx) (string, error) {
		return NextNumber(ctx, tx, storage.SQLite, NumberRule{Key: "shipment", Width: 4, Prefix: "S-", WithDate: true}, time.Unix(0, 0))
	}
	abort := errors.New("业务回滚")
	if err = storage.Write(ctx, db, func(tx *sql.Tx) error {
		if _, e := next(tx); e != nil {
			return e
		}
		return abort
	}); !errors.Is(err, abort) {
		t.Fatal(err)
	}
	for _, want := range []string{"S-197001010001", "S-197001010002"} {
		var got string
		if err = storage.Write(ctx, db, func(tx *sql.Tx) error { var e error; got, e = next(tx); return e }); err != nil || got != want {
			t.Fatalf("编号失败 %s %v", got, err)
		}
	}
}
