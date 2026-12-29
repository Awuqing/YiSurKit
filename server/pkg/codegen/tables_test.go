package codegen

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 默认使用临时 SQLite。外部联调只接受显式传入的独占空库，不删除任何已有表或记录。
func openTableTest(t *testing.T) (*sql.DB, storage.Dialect) {
	t.Helper()
	o := storage.Options{Driver: storage.Dialect(os.Getenv("YISURKIT_TABLES_TEST_DRIVER")), DSN: os.Getenv("YISURKIT_TABLES_TEST_DSN")}
	if o.Driver == "" && o.DSN == "" {
		o.Driver, o.DSN = storage.SQLite, filepath.Join(t.TempDir(), "tables.db")
	} else if (o.Driver != storage.MySQL && o.Driver != storage.PostgreSQL) || o.DSN == "" {
		t.Fatal("须同时指定 mysql 或 postgres 和独占空库的测试连接")
	}
	db, err := storage.OpenApplication(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	check := map[storage.Dialect]string{
		storage.SQLite:     "SELECT count(*) FROM sqlite_schema",
		storage.MySQL:      "SELECT IF(DATABASE() IS NULL,1,count(*)) FROM information_schema.tables WHERE table_schema=DATABASE()",
		storage.PostgreSQL: "SELECT CASE WHEN current_schema() IS NULL THEN 1 ELSE count(*) END FROM pg_catalog.pg_class WHERE relnamespace=current_schema()::regnamespace",
	}
	var count int
	if err := db.QueryRow(check[o.Driver]).Scan(&count); err != nil || count != 0 {
		t.Fatal("只在可读取且独占的空库中运行选表联调")
	}
	return db, o.Driver
}

func TestTablesAndBinding(t *testing.T) {
	ctx := context.Background()
	db, d := openTableTest(t)
	exec := func(query string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	id := map[storage.Dialect]string{
		storage.SQLite:     "id INTEGER PRIMARY KEY",
		storage.MySQL:      "id BIGINT AUTO_INCREMENT PRIMARY KEY",
		storage.PostgreSQL: "id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY",
	}[d]
	blob := "BLOB"
	if d == storage.PostgreSQL {
		blob = "BYTEA"
	}
	exec(`CREATE TABLE products (` + id + `,
		name VARCHAR(32) NOT NULL UNIQUE, quantity INTEGER NOT NULL, due_date DATE, active BOOLEAN, notes TEXT,
		ratio DOUBLE PRECISION, computed INTEGER GENERATED ALWAYS AS (quantity * 2) STORED,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, owner_id VARCHAR(64) NOT NULL DEFAULT 'private_default')`)
	exec("CREATE INDEX private_stock ON products (quantity,due_date)")
	exec("CREATE UNIQUE INDEX private_composite ON products (name,active)")
	exec("CREATE INDEX private_internal ON products (owner_id,name)")
	switch d {
	case storage.MySQL:
		exec("ALTER TABLE products COMMENT='商品目录', MODIFY COLUMN name VARCHAR(32) NOT NULL COMMENT '商品名称', MODIFY COLUMN quantity INTEGER NOT NULL COMMENT 'private_description: long text'")
	case storage.PostgreSQL:
		exec("COMMENT ON TABLE products IS '商品目录'")
		exec("COMMENT ON COLUMN products.name IS '商品名称'")
		exec("COMMENT ON COLUMN products.quantity IS 'private_description: long text'")
	}
	exec("INSERT INTO products(name,quantity) VALUES('private_record',3)")
	exec("CREATE TABLE unsupported (id INTEGER, payload " + blob + ")")
	exec("CREATE TABLE required_system (" + id + ", name TEXT, revision INTEGER NOT NULL)")
	exec("CREATE TABLE share_rates (" + id + ", name TEXT, rate DECIMAL(18,4))")
	exec("CREATE TABLE explicit_id (id BIGINT PRIMARY KEY, name TEXT)")
	exec("CREATE TABLE composite (id INTEGER, other INTEGER, name TEXT, PRIMARY KEY(id,other))")
	exec("CREATE TABLE no_id (item_" + id + ", name TEXT)")
	exec("CREATE TABLE only_id (" + id + ")")
	exec("CREATE TEMPORARY TABLE pending_temp (" + id + ", name TEXT)")
	exec("CREATE VIEW product_view AS SELECT name FROM products")
	exec("CREATE TABLE profiles (" + id + ", name TEXT, password_hash TEXT)")
	for _, name := range []string{"kit_units", "gen_books", "users", "sessions", "audit_logs", "sys_settings", "schema_migrations", "api_tokens", "credentials"} {
		exec("CREATE TABLE " + name + " (" + id + ", name TEXT)")
	}
	available, err := Tables(ctx, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	items := map[string]Table{}
	for _, table := range available {
		names = append(names, table.Name)
		items[table.Name] = table
		if table.Spec.Fields == nil || table.Spec.Table != "" || table.Spec.Parent != "" {
			t.Fatal("导入模板不应预选原表绑定或菜单，字段应为数组", table.Name)
		}
	}
	want := []string{"composite", "explicit_id", "no_id", "only_id", "products", "required_system", "share_rates", "unsupported"}
	if !slices.Equal(names, want) {
		t.Fatalf("发现了错误的表 %v", names)
	}
	if raw, err := json.Marshal(available); err != nil || strings.Contains(string(raw), "private_") {
		t.Fatal("列表不得包含业务数据或默认表达式")
	}
	p := items["products"]
	if !slices.Equal(p.Primary, []string{"id"}) || len(p.Indexes) != 3 || !slices.ContainsFunc(p.Indexes, func(v TableIndex) bool { return !v.Unique && slices.Equal(v.Fields, []string{"quantity", "due_date"}) }) || !slices.ContainsFunc(p.Indexes, func(v TableIndex) bool { return v.Unique && slices.Equal(v.Fields, []string{"name", "active"}) }) {
		t.Fatal("未正确提取可见列索引", p.Indexes)
	}
	for _, name := range []string{"unsupported", "only_id"} {
		if items[name].Issue == "" || len(items[name].Spec.Fields) != 0 {
			t.Fatal("不支持的表应单独禁用并说明原因", name)
		}
	}
	for _, name := range []string{"composite", "explicit_id", "no_id", "required_system", "share_rates"} {
		item := items[name]
		if item.Issue != "" || item.BindIssue == "" || len(item.Spec.Fields) == 0 || CheckBinding(ctx, db, name, item.Spec.Fields) == nil {
			t.Errorf("%s 应只能按结构生成新表，实际 %+v", name, item)
		}
	}
	if err := CheckBinding(ctx, db, "share_rates", items["share_rates"].Spec.Fields[:1]); err != nil {
		t.Fatal("可以省略允许为空的定点列", err)
	}
	list := []string{"unsupported", "products", "missing", "products", "product_view"}
	limited, err := Tables(ctx, db, list)
	if err != nil || len(limited) != 4 || limited[0].Name != "missing" || limited[0].Issue == "" || limited[1].Issue == "" ||
		limited[2].Name != "products" || limited[2].Issue != "" || limited[3].Issue == "" || list[0] != "unsupported" {
		t.Fatal("白名单或单表问题处理错误", limited, err)
	}
	if got, err := Tables(ctx, db, []string{"products", "*"}); err == nil || len(got) > 0 {
		t.Fatal("非法允许清单不能变成自动发现")
	}
	product := items["products"]
	fields := product.Spec.Fields
	if d != storage.SQLite {
		if product.Spec.Title != "商品目录" || len(fields) < 2 || fields[0].Label != "商品名称" || fields[1].Label != "quantity" {
			t.Fatal("未正确筛选本机表名和字段名")
		}
		template, err := Inspect(ctx, db, []string{"products"})
		if err != nil || len(template) != 1 || template[0].Title != "products" || template[0].Fields[0].Label != "name" {
			t.Fatal("常规导入模板不应包含表注释", err)
		}
	}
	if product.Issue != "" || product.BindIssue != "" || len(fields) != 6 || fields[0].Name != "name" || !fields[0].Unique ||
		!fields[0].Required || fields[0].MaxLength != 32 || fields[1].Kind != "integer" || fields[2].Kind != "date" ||
		fields[3].Kind != "boolean" || fields[4].MaxLength != 0 || fields[5].Kind != "decimal" {
		t.Fatalf("可绑定表解析错误 %+v", product)
	}
	if err := CheckBinding(ctx, db, "products", fields); err != nil {
		t.Fatal(err)
	}
	changed := []Field{fields[1], fields[0], fields[4]}
	changed[1].Label, changed[1].Searchable, changed[1].Hidden = "商品名", false, true
	changed[2].Multiline = true
	for _, n := range []int{0, defaultTextLength, maxTextLength} {
		changed[2].MaxLength = n
		if err := CheckBinding(ctx, db, "products", changed); err != nil {
			t.Fatal("可调整字段顺序、展示和省略可空列", err)
		}
	}
	for i, mutate := range []func([]Field){
		func(fs []Field) { fs[0].Name = "computed" },
		func(fs []Field) { fs[0].Required = false },
		func(fs []Field) { fs[0].Unique = false },
		func(fs []Field) { fs[0].MaxLength++ },
		func(fs []Field) { fs[1].Kind = "decimal" },
		func(fs []Field) { fs[4].MaxLength = 64 },
		func(fs []Field) { fs[3] = fs[0] },
	} {
		bad := slices.Clone(fields)
		mutate(bad)
		if err := CheckBinding(ctx, db, "products", bad); err == nil {
			t.Errorf("接受了字段定义篡改 #%d", i)
		}
	}
	if err := CheckBinding(ctx, db, "products", fields[1:]); err == nil {
		t.Fatal("遗漏必填列时不能直接绑定")
	}
	for _, name := range []string{"kit_units", "gen_books", "users", "schema_migrations", "api_tokens", "profiles", "product_view", "pending_temp", "missing", "main.products", "products;SELECT"} {
		if err := CheckBinding(ctx, db, name, []Field{{Name: "name", Label: "名称", Kind: "text"}}); err == nil {
			t.Errorf("不应绑定 %s", name)
		}
	}
	var rows int
	if err := db.QueryRow("SELECT count(*) FROM products WHERE name='private_record' AND quantity=3").Scan(&rows); err != nil || rows != 1 {
		t.Fatal("只读检查改变了原数据", err)
	}
	exec("ALTER TABLE products ADD COLUMN status VARCHAR(12) NOT NULL DEFAULT 'draft'")
	if err := CheckBinding(ctx, db, "products", fields); err == nil {
		t.Fatal("原表结构变化后不应沿用旧模型")
	}
	switch d {
	case storage.SQLite:
		exec("CREATE TABLE no_rowid (id INTEGER PRIMARY KEY, name TEXT) WITHOUT ROWID")
		exec("CREATE TABLE desc_key (id INTEGER PRIMARY KEY DESC, name TEXT)")
		exec("CREATE TABLE null_default (" + id + ", name TEXT, revision INTEGER NOT NULL DEFAULT NULL)")
		for _, name := range []string{"no_rowid", "desc_key", "null_default"} {
			if err := CheckBinding(ctx, db, name, []Field{{Name: "name", Label: "名称", Kind: "text"}}); err == nil {
				t.Fatal("错误的 SQLite 自增或默认值识别", name)
			}
		}
	case storage.PostgreSQL:
		exec("CREATE TABLE books (id BIGSERIAL PRIMARY KEY, name TEXT)")
		book := []Field{{Name: "name", Label: "名称", Kind: "text"}}
		if err := CheckBinding(ctx, db, "books", book); err != nil {
			t.Fatal("BIGSERIAL 应允许绑定", err)
		}
		exec("ALTER TABLE books ALTER COLUMN id SET DEFAULT 1")
		if err := CheckBinding(ctx, db, "books", book); err == nil {
			t.Fatal("只保留序列归属，失去自增默认值后不能绑定")
		}
	case storage.MySQL:
		exec("CREATE TABLE alias_id (id BIGINT AUTO_INCREMENT UNIQUE, sku VARCHAR(32) PRIMARY KEY, name TEXT)")
		if err := CheckBinding(ctx, db, "alias_id", []Field{{Name: "name", Label: "名称", Kind: "text"}}); err == nil {
			t.Fatal("唯一自增列不能代替主键")
		}
	}
	if d != storage.SQLite {
		single := map[storage.Dialect]string{storage.MySQL: "FLOAT", storage.PostgreSQL: "REAL"}
		exec("CREATE TABLE measurements (" + id + ", reading " + single[d] + ")")
		tables, err := Tables(ctx, db, []string{"measurements"})
		if err != nil || len(tables) != 1 || tables[0].Issue != "" || tables[0].BindIssue == "" {
			t.Fatal("单精度浮点数只可按结构导入", err)
		}
	}
}

func TestDiscoveryScopeAndLimit(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "scope.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, `CREATE TEMP TABLE goods (id INTEGER PRIMARY KEY, wrong TEXT);
		CREATE TABLE main.goods (id INTEGER PRIMARY KEY, title TEXT);
		ATTACH DATABASE ':memory:' AS other;
		CREATE TABLE other.extra (id INTEGER PRIMARY KEY, private_name TEXT)`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= maxTables; i++ {
		if _, err := db.ExecContext(ctx, fmt.Sprintf("CREATE TABLE items%02d(id INTEGER PRIMARY KEY, name TEXT)", i)); err != nil {
			t.Fatal(err)
		}
	}
	list, err := Tables(ctx, db, nil)
	if err != nil || len(list) != maxTables || list[0].Name != "goods" || len(list[0].Spec.Fields) != 1 || list[0].Spec.Fields[0].Name != "title" {
		t.Fatal("只能发现当前主库的有限数量业务表", err)
	}
	if found, limited, err := SearchTables(ctx, db, nil, ""); err != nil || !limited || len(found) != maxTables {
		t.Fatal("未提示搜索更多表", err)
	}
	if found, limited, err := SearchTables(ctx, db, nil, "ITEMS32"); err != nil || limited || len(found) != 1 || found[0].Name != "items32" {
		t.Fatal("按表名搜索失败", err)
	}
	if found, _, err := SearchTables(ctx, db, []string{"items01"}, "32"); err != nil || len(found) != 0 {
		t.Fatal("搜索扩大了清单范围", err)
	}
	if _, err := db.ExecContext(ctx, "CREATE TABLE tems(id INTEGER PRIMARY KEY, title TEXT)"); err != nil {
		t.Fatal(err)
	}
	if found, limited, err := SearchTables(ctx, db, nil, "tems"); err != nil || !limited || len(found) != maxTables || found[0].Name != "tems" {
		t.Fatal("相似表名挤掉了精确匹配", err)
	}
	if _, _, err := SearchTables(ctx, db, nil, "%"); err == nil {
		t.Fatal("不应接受模糊查询语法")
	}
	if list, err := Tables(ctx, db, []string{"items32"}); err != nil || len(list) != 1 || list[0].Name != "items32" {
		t.Fatal("允许清单仍可精确选择发现上限后的表", err)
	}
}

func TestCommentLabels(t *testing.T) {
	spec := example()
	first := spec.Fields[0]
	for _, text := range []string{"示例值：42", "https://example.org", "审核\n仅本人", " Secret", "private_key", "label=code", strings.Repeat("数", 81)} {
		before := spec.Title
		useComments(&spec, []sourceColumn{{Field: first, tableLabel: text, columnLabel: text}})
		if spec.Title != before || spec.Fields[0].Label != first.Label {
			t.Fatal("不应使用注释", text)
		}
	}
	useComments(&spec, []sourceColumn{{Field: first, tableLabel: "库存管理", columnLabel: "商品名称（中文）"}})
	if spec.Title != "库存管理" || spec.Fields[0].Label != "商品名称（中文）" {
		t.Fatal("未填入合适的表与列注释")
	}
}
