package platform

import (
	"bytes"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	ds "github.com/Awuqing/YiSurKit/server/pkg/datasources"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 只接受空测试库。把同一隔离数据库里的示例表通过独立连接池按普通外部表访问。
func TestSourceLifecycle(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"datasources", "designer"}
	cfg.Definition.User = []string{"datasources.read", "designer.build"}
	driver, dsn := "sqlite", cfg.Database
	opts := systemTestOptions(t, "YISURKIT_SOURCE_TEST")
	if opts.Driver != "" {
		cfg.Database = ""
		cfg.DatabaseOptions = opts
		cfg.RequireEmptyDatabase = true
		driver, dsn = string(opts.Driver), opts.DSN
	}
	t.Setenv("YISURKIT_SOURCE_TRIAL_DRIVER", driver)
	t.Setenv("YISURKIT_SOURCE_TRIAL_DSN", dsn)
	t.Setenv("YISURKIT_SOURCE_TRIAL_TABLES", "stock_items:id,item,price,owner_id,notes")
	s := must(Open(ctx, cfg))
	defer s.Close()
	admin := oxsLogin(t, s, owner)
	a := oxsLogin(t, s, "19900000002")
	b := oxsLogin(t, s, "19900000003")
	if _, e := s.db.ExecContext(ctx, "CREATE TABLE stock_items(id INTEGER PRIMARY KEY,item VARCHAR(64),price INTEGER,owner_id VARCHAR(128),notes VARCHAR(64),other VARCHAR(64))"); e != nil {
		t.Fatal(e)
	}
	for i, u := range []*oxsPeer{admin, a, b} {
		if _, e := s.db.ExecContext(ctx, "INSERT INTO stock_items(id,item,price,owner_id,notes,other) VALUES(?,?,?,?,?,?)", i+1, fmt.Sprintf("stock-%d", i), i+2, u.session.User.ID, "owner only", "unlisted"); e != nil {
			t.Fatal(e)
		}
	}
	const base = "/v1/datasources"
	const nodePath = base + "/nodes/trial"
	const setPath = base + "/sets/products"
	const preview = setPath + "/preview"
	node := p.SourceNode{Key: "trial", Title: "验证数据", Driver: driver, Enabled: true, Roles: []string{"user"}, MaxOpen: 3, MaxIdle: 1, Lifetime: 60, Timeout: 4}
	a.call("POST", base+"/probe", node, nil, 403)
	var probe p.SourceProbe
	raw := admin.call("POST", base+"/probe", node, &probe, 200)
	if bytes.Contains(raw, []byte(dsn)) || len(probe.Tables) != 1 || len(probe.Tables[0].Columns) != 5 {
		t.Fatal("凭据或投影边界异常")
	}
	admin.call("PUT", nodePath, node, &node, 200)
	stale := node
	stale.Revision = 0
	admin.call("PUT", nodePath, stale, nil, 409)
	set := p.SourceDataset{Key: "products", Title: "库存", Node: "trial", Table: "stock_items", Enabled: true, Designer: true, CacheSeconds: 60, Roles: []string{"user"}, UserField: "owner_id", Columns: []p.SourceColumn{
		{Key: "id", Title: "编号"}, {Key: "item", Title: "品名", Filter: true}, {Key: "price", Title: "单价"}, {Key: "notes", Title: "内部备注", Roles: []string{"admin"}},
	}}
	invalid := set
	invalid.Table = "kit_roles"
	admin.call("PUT", setPath, invalid, nil, 422)
	invalid = set
	invalid.Columns = []p.SourceColumn{{Key: "other", Title: "未授权"}}
	admin.call("PUT", setPath, invalid, nil, 422)
	admin.call("PUT", setPath, set, &set, 200)
	if !set.Columns[2].Numeric || set.Revision != 1 {
		t.Fatal("数值类型或版本错误")
	}
	var catalog p.SourceCatalog
	raw = a.call("GET", base, nil, &catalog, 200)
	if len(catalog.Nodes) > 0 || len(catalog.Datasets) != 1 || len(catalog.Datasets[0].Columns) != 3 || bytes.Contains(raw, []byte("stock_items")) || bytes.Contains(raw, []byte("notes")) {
		t.Fatal("角色可见范围异常")
	}
	a.call("GET", base+"/usage", nil, nil, 403)
	read := func(c *oxsPeer, cached bool, want string) {
		t.Helper()
		var page p.SourcePage
		c.call("POST", preview, p.SourceRequest{}, &page, 200)
		if page.Cached != cached || len(page.Rows) != 1 || page.Rows[0].Values[1] != want || len(page.Columns) != 3 {
			t.Fatalf("授权预览 %s %#v", want, page)
		}
	}
	read(a, false, "stock-1")
	read(a, true, "stock-1")
	read(b, false, "stock-2")
	a.call("POST", preview, p.SourceRequest{Filters: []p.SourceValue{{Key: "notes", Value: "owner only"}}}, nil, 422)
	var filtered p.SourcePage
	a.call("POST", preview, p.SourceRequest{Filters: []p.SourceValue{{Key: "item", Value: "stock-2"}}}, &filtered, 200)
	if len(filtered.Rows) != 0 {
		t.Fatal("筛选绕开了记录限制")
	}
	if _, e := s.db.ExecContext(ctx, "UPDATE stock_items SET item='updated' WHERE id=2"); e != nil {
		t.Fatal(e)
	}
	read(a, true, "stock-1")
	var usage p.SourceUsage
	admin.call("GET", base+"/usage", nil, &usage, 200)
	if len(usage.Nodes) != 1 || !usage.Nodes[0].Healthy || len(usage.Groups) != 1 || usage.Groups[0].Hits != 2 || usage.Groups[0].Keys != 2 || len(usage.Runs) < 6 {
		t.Fatalf("使用量异常 %+v", usage)
	}
	group := p.SourcePurge{Prefix: usage.Groups[0].Prefix}
	a.call("POST", base+"/cache", group, nil, 403)
	for _, prefix := range []string{"*", "dataset:", "kit:", "dataset:products:*"} {
		admin.call("POST", base+"/cache", p.SourcePurge{Prefix: prefix}, nil, 400)
	}
	if e := s.cfg.Cache.Set(ctx, "other:unrelated", []byte("safe"), time.Minute); e != nil {
		t.Fatal(e)
	}
	var purged p.SourceInvalidation
	admin.call("POST", base+"/cache", group, &purged, 200)
	if purged.Removed != 2 || purged.Pending {
		t.Fatalf("缓存清理失败 %+v", purged)
	}
	if data, found, e := s.cfg.Cache.Get(ctx, "other:unrelated"); e != nil || !found || string(data) != "safe" {
		t.Fatal("其他缓存受到影响")
	}
	read(a, false, "updated")
	var catalogs p.DesignerCatalog
	a.call("GET", "/v1/designer", nil, &catalogs, 200)
	if !strings.Contains(encoded(catalogs.Sources), "dataset:products") {
		t.Fatal("设计器缺少数据集")
	}
	report := p.DesignerDocument{Kind: "report", Key: "stock_sum", Title: "库存汇总", Charts: []p.DesignerChart{{Kind: "metric", Key: "total", Title: "总额", Source: "dataset:products", Field: "price", Aggregate: "sum"}}}
	const reportPath = "/v1/designer/docs/stock_sum"
	a.call("PUT", reportPath, p.DesignerSave{Document: report, Publish: true}, &report, 200)
	var result p.DesignerReport
	a.call("GET", reportPath+"/report", nil, &result, 200)
	if len(result.Charts) != 1 || len(result.Charts[0].Points) != 1 || result.Charts[0].Points[0].Value != 3 {
		t.Fatal("报表没有使用当前用户的授权记录")
	}
	a.call("POST", reportPath+"/export", nil, nil, 403)
	set.Export = true
	admin.call("PUT", setPath, set, &set, 200)
	a.call("POST", reportPath+"/export", nil, nil, 200)
	set.Columns[2].Roles = []string{"admin"}
	admin.call("PUT", setPath, set, &set, 200)
	var narrowed p.SourcePage
	a.call("POST", preview, p.SourceRequest{}, &narrowed, 200)
	if narrowed.Cached || len(narrowed.Columns) != 2 {
		t.Fatal("字段授权变更后命中旧值")
	}
	node.Enabled = false
	admin.call("PUT", nodePath, node, &node, 200)
	a.call("POST", preview, p.SourceRequest{}, nil, 403)
	a.call("GET", reportPath+"/report", nil, nil, 403)
	var wg sync.WaitGroup
	seq := make(chan string, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var number string
			e := storage.Write(ctx, s.db, func(tx *sql.Tx) error {
				var e error
				number, e = ds.NextNumber(ctx, tx, storage.DialectFor(s.db), ds.NumberRule{Key: "products", Width: 4, Prefix: "P-"}, time.Now())
				return e
			})
			if e != nil {
				t.Error(e)
				return
			}
			seq <- number
		}()
	}
	wg.Wait()
	close(seq)
	got := map[string]bool{}
	for n := range seq {
		got[n] = true
	}
	if len(got) != 5 || !got["P-0001"] || !got["P-0005"] {
		t.Fatal("并发流水号不连续", got)
	}
}
