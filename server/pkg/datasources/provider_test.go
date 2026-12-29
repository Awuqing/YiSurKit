package datasources

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

type sampleBackend struct {
	opened, closed int
	mode           string
	selection      Selection
}

func (b *sampleBackend) Ping(context.Context) error {
	if b.mode == "offline" {
		return fmt.Errorf("private endpoint")
	}
	return nil
}
func (b *sampleBackend) Stats() sql.DBStats                                  { return sql.DBStats{OpenConnections: 1} }
func (b *sampleBackend) Close() error                                        { b.closed++; return nil }
func (b *sampleBackend) Read(_ context.Context, fn func(Reader) error) error { return fn(b) }
func (b *sampleBackend) Describe(_ context.Context, table string, cols []string) ([]bool, error) {
	if table != "orders" || !slices.Equal(cols, []string{"item", "owner_id"}) {
		return nil, ErrSchema
	}
	return []bool{false, false}, nil
}
func (b *sampleBackend) Select(_ context.Context, in Selection, yield func([]sql.NullString) error) error {
	b.selection = in
	makeRow := func(item, id string) []sql.NullString {
		return []sql.NullString{{String: item, Valid: true}, {String: id, Valid: true}}
	}
	if err := yield(makeRow("book", "u1")); err != nil {
		return err
	}
	switch b.mode {
	case "scope":
		_ = yield(makeRow("book", "U1"))
	case "filter":
		_ = yield(makeRow("other", "u1"))
	case "shape":
		_ = yield(makeRow("book", "u1")[:1])
	case "limit":
		_ = yield(makeRow("book", "u1"))
		_ = yield(makeRow("book", "u1"))
	case "size":
		_ = yield(makeRow(strings.Repeat("a", 4097), "u1"))
	case "error":
		return fmt.Errorf("private endpoint")
	default:
		return yield(makeRow("book", "u1"))
	}
	return nil
}

func TestProviderBoundary(t *testing.T) {
	ctx := context.Background()
	env := map[string]string{"SOURCE_SALES_DRIVER": "sample", "SOURCE_SALES_DSN": "private endpoint", "SOURCE_SALES_TABLES": "orders:item,owner_id"}
	b := &sampleBackend{}
	driver := Provider{Key: "sample", Title: "Sample", Open: func(_ context.Context, in storage.Options) (Backend, error) {
		b.opened++
		if in.DSN != env["SOURCE_SALES_DSN"] || in.MaxOpenConns != 3 || in.MaxIdleConns != 1 {
			t.Fatal("未传递连接池设置")
		}
		return b, nil
	}}
	get := func(k string) string { return env[k] }
	if _, err := NewPoolsWithProviders(get, driver, driver); err != ErrConfig {
		t.Fatal("重复注册")
	}
	override := driver
	override.Key = "mysql"
	if _, err := NewPoolsWithProviders(get, override); err != ErrConfig {
		t.Fatal("覆盖内置驱动")
	}
	pools, err := NewPoolsWithProviders(get, driver)
	if err != nil {
		t.Fatal(err)
	}
	defer pools.Close()
	node := p.SourceNode{Key: "sales", Driver: "sample", Enabled: true, MaxOpen: 3, MaxIdle: 1, Lifetime: 60, Timeout: 1}
	if err := CheckNode(node); err != ErrConfig {
		t.Fatal("自定义驱动泄漏到其他应用")
	}
	if probe, err := pools.Probe(ctx, node); err != nil || len(probe.Tables) != 1 || b.closed != 1 {
		t.Fatalf("测试连接: %v", err)
	}
	c, err := pools.Get(ctx, node)
	if err != nil || c.Stats().OpenConnections != 1 {
		t.Fatal("驱动安装失败", err)
	}
	if another, err := pools.Get(ctx, node); err != nil || another != c || b.opened != 2 {
		t.Fatal("池未复用")
	}
	set := p.SourceDataset{Table: "orders", Columns: []p.SourceColumn{{Key: "item", Filter: true}}, UserField: "owner_id"}
	query := p.SourceRequest{Filters: []p.SourceValue{{Key: "item", Value: "book"}}, Limit: 1, Offset: 4}
	page, err := c.Query(ctx, set, "u1", query)
	if err != nil || !page.More || len(page.Rows) != 1 || !slices.Equal(page.Rows[0].Values, []string{"book"}) || len(page.Columns) != 1 {
		t.Fatal("隐藏列未过滤或分页错误", err)
	}
	if b.selection.Limit != 2 || b.selection.Offset != 4 || len(b.selection.Where) != 2 || !slices.Equal(b.selection.Columns, []string{"item", "owner_id"}) {
		t.Fatal("投影错误")
	}
	for mode, want := range map[string]error{"scope": ErrSchema, "filter": ErrSchema, "shape": ErrSchema, "limit": ErrSchema, "error": ErrOffline, "size": ErrSize} {
		b.mode = mode
		req := query
		if mode == "size" {
			req.Limit = 2
			req.Filters = nil
		}
		out, err := c.Query(ctx, set, "u1", req)
		if err != want || len(out.Rows) != 0 {
			t.Fatalf("%s: 未拦截或泄漏了部分数据 %v", mode, err)
		}
	}
	b.mode = "offline"
	if c.Ping(ctx) != ErrOffline {
		t.Fatal("未隐藏错误")
	}
	pools.Drop(node.Key)
	if b.closed != 2 {
		t.Fatal("未关闭连接")
	}
	if _, err := pools.Get(ctx, node); err != ErrOffline || b.closed != 3 {
		t.Fatal("失败后未关闭连接")
	}
}
