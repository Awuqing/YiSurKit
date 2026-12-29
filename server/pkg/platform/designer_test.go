package platform

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	"github.com/Awuqing/YiSurKit/server/pkg/exchange"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestDesignerLifecycle(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"designer", "messages"}
	cfg.Definition.User = []string{"designer.build", "files"}
	opts := systemTestOptions(t, "YISURKIT_DESIGNER_TEST")
	if opts.Driver != "" {
		cfg.Database = ""
		cfg.DatabaseOptions = opts
		cfg.RequireEmptyDatabase = true
	}
	model := codegen.Spec{Name: "sales_items", Title: "销售明细", Fields: []codegen.Field{{Name: "title", Kind: "text", Label: "标题"}, {Name: "unit_cost", Kind: "integer", Label: "单价"}, {Name: "internal_note", Kind: "text", Label: "内部信息", Hidden: true}}}
	cfg.Extensions = []Extension{liveExtension(model)}
	now := time.Now().Unix()
	cfg.Clock = func() time.Time { return time.Unix(now, 0) }
	s := must(Open(ctx, cfg))
	defer s.Close()
	admin := oxsLogin(t, s, owner)
	a := oxsLogin(t, s, "19900000002")
	b := oxsLogin(t, s, "19900000003")
	const route = "/v1/designer/docs/request_form"
	form := p.DesignerDocument{
		Key: "request_form", Kind: "form", Title: "领用单", Scope: "role", Viewers: []string{"*"}, Submitters: []string{"user"},
		Fields: []p.DesignerField{
			{Key: "count", Label: "数量", Kind: "number", Min: "1", Max: "10", Required: true},
			{Key: "price", Label: "单价", Kind: "number", Min: "1", Required: true},
			{Key: "amount", Label: "合计", Kind: "formula", Left: "count", Right: "price", Operator: "*"},
			{Key: "purpose", Label: "用途", Kind: "select", Options: []p.DesignerOption{{Label: "工作", Value: "work"}, {Label: "其他", Value: "other"}}, Required: true},
			{Key: "detail", Label: "说明", Kind: "text", Limit: 12, ShowIf: "purpose", ShowValue: "other", RequireIf: "purpose", RequireValue: "other", Pattern: "[a-z]+"},
			{Key: "secret_note", Label: "内部记录", Kind: "text", Readers: []string{"admin"}},
			{Key: "marker", Label: "标记", Kind: "text", Writers: []string{"admin"}, Initial: "default"},
		},
	}
	var preview p.DesignerRendered
	admin.call("POST", "/v1/designer/preview", form, &preview, 200)
	admin.call("PUT", route, p.DesignerSave{Document: form}, &form, 200)
	if form.Version != 0 || form.Revision != 1 {
		t.Fatal("草稿版本异常")
	}
	a.call("GET", route, nil, nil, 403)
	a.call("GET", route+"?draft=true", nil, nil, 403)
	a.call("PUT", route, p.DesignerSave{Document: form}, nil, 403)
	admin.call("PUT", route, p.DesignerSave{Document: form, Publish: true}, &form, 200)
	if form.Version != 1 || form.Revision != 2 {
		t.Fatal("发布版本错误")
	}
	var view p.DesignerDocument
	a.call("GET", route, nil, &view, 200)
	if len(view.Fields) != 6 || !view.Fields[5].ReadOnly || len(view.Submitters) > 0 {
		t.Fatalf("权限未过滤 %+v", view)
	}
	values := []p.DesignerValue{{Key: "count", Value: "3"}, {Key: "price", Value: "2.5"}, {Key: "purpose", Value: "other"}}
	post := func(client *oxsPeer, v []p.DesignerValue, status int) (result p.DesignerEntry) {
		t.Helper()
		client.call("POST", route+"/entries", p.DesignerInput{Version: form.Version, Values: v}, &result, status)
		return
	}
	post(a, values, 422)
	post(a, append(values, p.DesignerValue{Key: "detail", Value: "123"}), 422)
	values = append(values, p.DesignerValue{Key: "detail", Value: "demo"})
	for _, key := range []string{"secret_note", "amount", "marker", "unknown"} {
		post(a, append(slices.Clone(values), p.DesignerValue{Key: key, Value: "tampered"}), 403)
	}
	bad := slices.Clone(values)
	bad[0].Value = "11"
	post(a, bad, 422)
	bad = slices.Clone(values)
	bad[2].Value = "work"
	post(a, bad, 403)
	entry := post(a, values, 200)
	if !slices.Contains(entry.Values, p.DesignerValue{Key: "amount", Value: "7.5"}) || !slices.Contains(entry.Values, p.DesignerValue{Key: "marker", Value: "default"}) {
		t.Fatal("服务端计算和只读默认值不符")
	}
	post(b, values, 200)
	post(admin, append(slices.Clone(values), p.DesignerValue{Key: "secret_note", Value: "作者私密内容"}), 200)
	var data p.DesignerEntries
	a.call("GET", route+"/entries", nil, &data, 200)
	if data.Total != 1 || data.Items[0].ID != entry.ID {
		t.Fatal("数据范围超限")
	}
	admin.call("GET", route+"/entries", nil, &data, 200)
	if data.Total != 3 {
		t.Fatal("管理员汇总缺失")
	}
	a.call("POST", route+"/export", nil, nil, 403)
	var output p.DesignerDownload
	admin.call("POST", route+"/export", nil, &output, 200)
	saved, e := exchange.Read("xlsx", output.Data, nil)
	if e != nil || saved.Rows != 3 {
		t.Fatal("导出未按实际记录填充", e)
	}
	report := p.DesignerDocument{Key: "summary", Kind: "report", Title: "领用分析", Viewers: []string{"*"}, Exporters: []string{"user"}, Charts: []p.DesignerChart{
		{Key: "cost", Title: "总额", Kind: "metric", Aggregate: "sum", Field: "amount", Source: "form:request_form"},
		{Key: "bucket", Title: "用途", Kind: "bar", Aggregate: "count", Group: "purpose", Source: "form:request_form"},
	}}
	const path = "/v1/designer/docs/summary"
	admin.call("PUT", path, p.DesignerSave{Document: report, Publish: true}, &report, 200)
	var stats p.DesignerReport
	a.call("GET", path+"/report", nil, &stats, 200)
	if len(stats.Charts) != 2 || stats.Charts[0].Points[0].Value != 7.5 {
		t.Fatal("未按访问者数据范围聚合")
	}
	a.call("POST", path+"/export", nil, nil, 403)
	admin.call("GET", path+"/report", nil, &stats, 200)
	if stats.Charts[0].Points[0].Value != 22.5 || stats.Charts[1].Points[0].Count != 3 {
		t.Fatal("汇总值错误")
	}
	a.call("PUT", path+"/subscription", p.DesignerSubscription{Minutes: 60}, nil, 200)
	a.call("PUT", "/v1/designer/favorites", p.DesignerFavorites{Keys: []string{"summary"}}, nil, 200)
	var catalog p.DesignerCatalog
	a.call("GET", "/v1/designer", nil, &catalog, 200)
	if !slices.Contains(catalog.Favorites, "summary") {
		t.Fatal("个人收藏未持久化")
	}
	now += 3601
	runDesigner(ctx, s)
	runDesigner(ctx, s)
	var count int
	if e = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_inbox WHERE user_id=? AND kind='designer' AND body LIKE ?", a.session.User.ID, "%7.5%").Scan(&count); e != nil || count != 1 {
		t.Fatal("定时站内送达失败或重复", e, count)
	}
	form.Title = "领用单新版"
	admin.call("PUT", route, p.DesignerSave{Document: form, Publish: true}, &form, 200)
	a.call("POST", route+"/entries", p.DesignerInput{Version: 1, Values: values}, nil, 409)
	var versions p.DesignerVersions
	admin.call("GET", route+"/versions", nil, &versions, 200)
	if versions.Total != 2 {
		t.Fatal("缺少发布历史")
	}
	admin.call("POST", route+"/action", p.DesignerChange{Action: "restore", Version: 1, Revision: form.Revision}, &form, 200)
	if form.Title != "领用单" {
		t.Fatal("草稿恢复失败")
	}
	a.call("GET", route, nil, &view, 200)
	if view.Title != "领用单新版" {
		t.Fatal("恢复草稿影响了已发布版本")
	}
	admin.call("POST", route+"/action", p.DesignerChange{Action: "disable", Revision: form.Revision}, nil, 200)
	a.call("GET", route+"/entries", nil, nil, 403)
	a.call("GET", path+"/report", nil, nil, 403)
	admin.call("POST", "/v1/generated/sales_items", map[string]any{"unitCost": 23, "title": "测试销售", "internalNote": "内部列"}, nil, 200)
	var cols p.DesignerColumns
	admin.call("GET", "/v1/designer/columns?source=generated%3Asales_items", nil, &cols, 200)
	if len(cols.Items) != 3 || strings.Contains(encoded(cols), "internal") {
		t.Fatal("生成模块的可见字段未生效")
	}
	a.call("GET", "/v1/designer/columns?source=generated%3Asales_items", nil, nil, 403)
	report.Charts = []p.DesignerChart{{Key: "price", Source: "generated:sales_items", Title: "当前总价", Kind: "metric", Aggregate: "sum", Field: "unitCost"}}
	admin.call("POST", "/v1/designer/preview", report, &preview, 200)
	if preview.Report.Charts[0].Points[0].Value != 23 {
		t.Fatal("生成模块真实数据未读取")
	}
}
