package platform

import (
	"database/sql"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	"github.com/Awuqing/YiSurKit/server/pkg/exchange"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/secret"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestDesignerParentKey(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"designer"}
	cfg.Extensions = []Extension{liveExtension(codegen.Spec{Name: "parts", Title: "配件", Fields: []codegen.Field{
		{Name: "title", Label: "名称", Kind: "text"},
		{Name: "category_id", Label: "所属分类", Kind: "integer"},
		{Name: "family_id", Label: "上级配件", Kind: "integer"},
		{Name: "parent", Label: "原上级", Kind: "integer"},
		{Name: "unit", Label: "原部门", Kind: "integer"},
		{Name: "internal_key", Label: "内部编码", Kind: "integer", Hidden: true},
	}})}
	s := must(Open(ctx, cfg))
	defer s.Close()
	admin := oxsLogin(t, s, owner)
	other := oxsLogin(t, s, "19900000091")
	const source = "generated:parts"
	const path = "/v1/designer/docs/requisition"
	// 刻意令自定义关联列与旧版 parent、unit 取不同值。
	admin.call("POST", "/v1/generated/parts", map[string]any{"title": "设备", "categoryId": 1, "unit": 2}, nil, 200)
	admin.call("POST", "/v1/generated/parts", map[string]any{"title": "屏幕", "categoryId": 2, "familyId": 1, "parent": 1, "unit": 2}, nil, 200)
	form := p.DesignerDocument{
		Key: "requisition", Title: "领料", Kind: "form", Viewers: []string{"*"}, Submitters: []string{"*"},
		Fields: []p.DesignerField{
			{Key: "category", Label: "分类", Kind: "select", Required: true, Options: []p.DesignerOption{{Value: "1", Label: "整机"}, {Value: "2", Label: "零件"}}},
			{Key: "part", Label: "配件", Kind: "select", Required: true, Source: source, LabelKey: "title", Parent: "category", ParentKey: "categoryId"},
			{Key: "lineage", Label: "配件树", Kind: "tree", Source: source, LabelKey: "title", ParentKey: "familyId"},
			{Key: "legacy", Label: "历史分类", Kind: "select", Source: source, LabelKey: "title", Parent: "category"},
		},
	}
	for _, invalid := range []string{"id", "internalKey", "noSuchColumn"} {
		bad := form
		bad.Fields = slices.Clone(form.Fields)
		bad.Fields[1].ParentKey = invalid
		admin.call("PUT", path, p.DesignerSave{Document: bad, Publish: true}, nil, 422)
	}
	assertOptions := func(doc p.DesignerDocument) {
		t.Helper()
		if len(doc.Fields) != 4 {
			t.Fatalf("级联字段不完整，共 %d 个", len(doc.Fields))
		}
		for i, parents := range [][]string{{"1", "2"}, {"", "1"}, {"2", "1"}} {
			f := doc.Fields[i+1]
			if f.ParentKey != form.Fields[i+1].ParentKey || len(f.Options) != 2 {
				t.Fatalf("关联列或选项数量异常 %s，%s，%d", f.Key, f.ParentKey, len(f.Options))
			}
			for j, parent := range parents {
				want := p.DesignerOption{Label: []string{"设备", "屏幕"}[j], Value: strconv.Itoa(j + 1), Parent: parent}
				if !slices.Contains(f.Options, want) {
					t.Fatalf("字段 %s 缺少选项 %+v，实际为 %+v", f.Key, want, f.Options)
				}
			}
		}
	}
	var preview p.DesignerRendered
	admin.call("POST", "/v1/designer/preview", form, &preview, 200)
	assertOptions(preview.Document)
	var saved, view p.DesignerDocument
	admin.call("PUT", path, p.DesignerSave{Document: form, Publish: true}, &saved, 200)
	admin.call("GET", path, nil, &view, 200)
	assertOptions(view)
	other.call("GET", path, nil, nil, 403)
	submit := func(category string, status int) {
		t.Helper()
		admin.call("POST", path+"/entries", p.DesignerInput{Version: saved.Version, Values: []p.DesignerValue{
			{Key: "category", Value: category}, {Key: "part", Value: "2"}, {Key: "lineage", Value: "2"},
		}}, nil, status)
	}
	submit("1", 422)
	submit("2", 200)
	// 用户打开表单后，来源记录的分类已改变。提交时必须重新读取，不能采用旧页面的关系。
	admin.call("PUT", "/v1/generated/parts/2?revision=1", map[string]any{"title": "屏幕", "categoryId": 1, "familyId": 1, "parent": 1}, nil, 200)
	submit("2", 422)
	submit("1", 200)
	// 明确选择 categoryId 后，即使 parent 有值，也不能用它代替已经清空的分类。
	admin.call("PUT", "/v1/generated/parts/2?revision=2", map[string]any{"title": "屏幕", "familyId": 1, "parent": 1}, nil, 200)
	submit("1", 422)
}

func TestDesignerReportFilters(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"designer", "messages"}
	now := time.Now()
	cfg.Clock = func() time.Time { return now }
	var scans atomic.Int32
	extension := liveExtension(codegen.Spec{Name: "stock_rows", Title: "库存记录", Fields: []codegen.Field{{Name: "amount", Kind: "integer", Label: "数量"}}})
	register := extension.Register
	// 通过真实生成接口计数，只观察列表第一页，不改变原有权限判定。
	extension.Register = func(m *http.ServeMux, db *sql.DB, allow func(*http.Request, string) bool) error {
		return register(m, db, func(r *http.Request, permission string) bool {
			if r.Method == "GET" && r.URL.Path == "/v1/generated/stock_rows" {
				if offset := r.URL.Query().Get("offset"); offset == "" || offset == "0" {
					scans.Add(1)
				}
			}
			return allow(r, permission)
		})
	}
	cfg.Extensions = []Extension{extension}
	s := must(Open(ctx, cfg))
	defer s.Close()
	admin := oxsLogin(t, s, owner)
	user := oxsLogin(t, s, "19900000092")
	const docs = "/v1/designer/docs/"
	form := p.DesignerDocument{Key: "stock_in", Title: "入库", Kind: "form", Scope: "role", Viewers: []string{"*"},
		Fields: []p.DesignerField{{Key: "amount", Label: "数量", Kind: "number"}}}
	admin.call("PUT", docs+form.Key, p.DesignerSave{Document: form, Publish: true}, &form, 200)

	// 两种来源都按最新记录倒序。唯一匹配的最早记录位于第 2001 行，并属于普通账号。
	err := storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		entries, err := tx.PrepareContext(ctx, "INSERT INTO kit_designer_entries(id,doc_key,version_id,owner_id,sealed_data,created_at) VALUES(?,?,?,?,?,?)")
		if err != nil {
			return err
		}
		defer entries.Close()
		box := s.modules["designer"].(*secret.Box)
		for i := 1; i <= 2001; i++ {
			id := fmt.Sprintf("entry%05d", i)
			uid := admin.session.User.ID
			if i == 1 {
				uid = user.session.User.ID
			}
			body, err := box.Seal([]byte(encoded(map[string]string{"amount": strconv.Itoa(i)})), "entry/"+form.Key+"/"+id)
			if err != nil {
				return err
			}
			if _, err = entries.ExecContext(ctx, id, form.Key, form.Version, uid, body, now.Unix()-2001+int64(i)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	addRows := func(from, to int) {
		t.Helper()
		// 本用例只使用 newConfig 的隔离 SQLite 站点。
		must(s.db.ExecContext(ctx, `WITH RECURSIVE numbers(n) AS (SELECT ? UNION ALL SELECT n+1 FROM numbers WHERE n<?)
		 INSERT INTO gen_stock_rows(id,owner_id,unit_key,f_amount) SELECT n,?,'root',n FROM numbers`, from, to, admin.session.User.ID))
	}
	addRows(1, 2001)
	for _, set := range []struct{ key, source string }{{"intake", "form:stock_in"}, {"balance", "generated:stock_rows"}} {
		path := docs + set.key
		doc := p.DesignerDocument{Key: set.key, Title: "库存统计", Kind: "report", Viewers: []string{"*"}, Charts: []p.DesignerChart{
			{Key: "oldest", Title: "首条", Kind: "metric", Aggregate: "count", Source: set.source, Filter: "amount", Compare: "eq", Equals: "1"},
			{Key: "remaining", Title: "其余合计", Kind: "metric", Aggregate: "sum", Field: "amount", Source: set.source, Filter: "amount", Compare: "gt", Equals: "1"},
		}}
		admin.call("PUT", path, p.DesignerSave{Document: doc, Publish: true}, &doc, 200)
		scans.Store(0)
		var stats p.DesignerReport
		admin.call("GET", path+"/report", nil, &stats, 200)
		if len(stats.Charts) != 2 || len(stats.Charts[0].Points) != 1 || len(stats.Charts[1].Points) != 1 ||
			stats.Charts[0].Points[0].Value != 1 || stats.Charts[1].Points[0].Count != 2000 || stats.Charts[1].Points[0].Value != 2001*2002/2-1 {
			t.Fatalf("%s 分页后过滤或聚合异常 %+v", set.source, stats.Charts)
		}
		if set.key == "balance" && scans.Load() != 1 {
			t.Fatalf("共享来源重复开始扫描，共 %d 次", scans.Load())
		}
		var output p.DesignerDownload
		admin.call("POST", path+"/export", nil, &output, 200)
		var sums []string
		_, err = exchange.Read("xlsx", output.Data, func(row exchange.Row) error {
			if len(row.Values) != 4 {
				return fmt.Errorf("统计导出实际列数 %d", len(row.Values))
			}
			sums = append(sums, row.Values[2])
			return nil
		})
		if err != nil || !slices.Equal(sums, []string{"1", "2003000"}) {
			t.Fatalf("%s 报表和导出统计不一致 %v %v", set.source, sums, err)
		}
		if set.key == "intake" {
			var mine p.DesignerReport
			user.call("GET", path+"/report", nil, &mine, 200)
			if len(mine.Charts) != 2 || mine.Charts[0].Total != 1 || mine.Charts[1].Total != 0 {
				t.Fatal("跨页筛选超出了访问者的数据范围", mine.Charts)
			}
		} else {
			user.call("GET", path+"/report", nil, nil, 403)
			user.call("PUT", path+"/subscription", p.DesignerSubscription{Minutes: 60}, nil, 403)
			var catalog p.DesignerCatalog
			user.call("GET", "/v1/designer", nil, &catalog, 200)
			i := slices.IndexFunc(catalog.Items, func(v p.DesignerItem) bool { return v.Key == set.key })
			if i < 0 || catalog.Items[i].CanSubscribe || catalog.Items[i].Minutes != 0 {
				t.Fatal("报表已分享，但缺少生成模块读取权限的用户不能订阅")
			}
		}
		admin.call("PUT", path+"/subscription", p.DesignerSubscription{Minutes: 60}, nil, 200)
		if set.key == "balance" {
			// 退出登录后后台仍须按订阅人的权限直接读取生成模块，不再经过浏览器列表接口。
			admin.call("DELETE", "/v1/session", nil, nil, 200)
			scans.Store(0)
		}
		now = now.Add(time.Hour + time.Second)
		runDesigner(ctx, s)
		var delivered int
		if e := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_inbox WHERE user_id=? AND kind='designer' AND target=? AND body LIKE ?", admin.session.User.ID, "/designer?id="+set.key, "%2003000%").Scan(&delivered); e != nil || delivered != 1 {
			t.Fatalf("%s 定时报表未送达筛选结果，收到 %d 份，错误 %v", set.source, delivered, e)
		}
		if set.key == "balance" {
			if scans.Load() != 0 {
				t.Fatal("生成模块定时报表不应依赖浏览器会话")
			}
			admin = oxsLogin(t, s, owner)
		}
		// 过滤后有 2001 条，必须明确报错，不能只返回前 2000 条的统计值。
		doc.Charts[1].Compare = "gte"
		admin.call("POST", "/v1/designer/preview", doc, nil, 422)
	}
	addRows(2002, 20000)
	sparse := p.DesignerDocument{Key: "sparse", Title: "稀疏匹配", Kind: "report", Charts: []p.DesignerChart{
		{Key: "first", Title: "最早记录", Kind: "metric", Aggregate: "count", Source: "generated:stock_rows", Filter: "amount", Compare: "eq", Equals: "1"},
	}}
	var preview p.DesignerRendered
	admin.call("POST", "/v1/designer/preview", sparse, &preview, 200)
	if len(preview.Report.Charts) != 1 || preview.Report.Charts[0].Total != 1 {
		t.Fatal("未扫描至允许范围内的最后一行")
	}
	addRows(20001, 20001)
	admin.call("POST", "/v1/designer/preview", sparse, nil, 422)
}
