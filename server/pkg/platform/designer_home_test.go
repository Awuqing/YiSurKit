package platform

import (
	"slices"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestDesignerWorkbench(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"designer", "messages"}
	if opts := systemTestOptions(t, "YISURKIT_DESIGNER_HOME_TEST"); opts.Driver != "" {
		cfg.Database = ""
		cfg.DatabaseOptions = opts
		cfg.RequireEmptyDatabase = true
	}
	s := must(Open(ctx, cfg))
	defer s.Close()
	admin := oxsLogin(t, s, owner)
	user := oxsLogin(t, s, "19900000002")
	other := oxsLogin(t, s, "19900000003")
	const home = "/v1/designer/home"
	const docs = "/v1/designer/docs/"
	form := p.DesignerDocument{Key: "warehouse", Title: "入库", Kind: "form", Viewers: []string{"*"}, Submitters: []string{"user"}, Scope: "self", Fields: []p.DesignerField{{Key: "amount", Kind: "number", Label: "件数"}}}
	admin.call("PUT", docs+form.Key, p.DesignerSave{Document: form, Publish: true}, &form, 200)
	for _, amount := range []string{"10", "15", "20", "25"} {
		user.call("POST", docs+form.Key+"/entries", p.DesignerInput{Version: form.Version, Values: []p.DesignerValue{{Key: "amount", Value: amount}}}, nil, 200)
	}
	report := p.DesignerDocument{Key: "counts", Title: "入库统计", Kind: "report", Viewers: []string{"*"}, Charts: []p.DesignerChart{
		{Key: "hint", Kind: "note", Title: "范围说明", Body: "本指标统计 10 至 20 件的记录。\n含上下限。"},
		{Key: "daily", Kind: "metric", Title: "入库合计", Source: "form:warehouse", Field: "amount", Aggregate: "sum", Filter: "amount", Compare: "between", Equals: "10", Second: "20"},
	}}
	path := docs + report.Key
	admin.call("PUT", path, p.DesignerSave{Document: report, Publish: true}, &report, 200)
	var stats p.DesignerReport
	user.call("GET", path+"/report", nil, &stats, 200)
	if len(stats.Charts) != 2 || stats.Charts[0].Key != "hint" || len(stats.Charts[1].Points) != 1 || stats.Charts[1].Points[0].Value != 45 {
		t.Fatal("范围筛选未生效")
	}
	other.call("GET", path+"/report", nil, &stats, 200)
	if len(stats.Charts[1].Points) != 0 {
		t.Fatal("个人数据越界")
	}
	hidden := p.DesignerDocument{Key: "lead_only", Kind: "report", Title: "内部报表", Charts: report.Charts}
	admin.call("PUT", docs+hidden.Key, p.DesignerSave{Document: hidden, Publish: true}, &hidden, 200)
	layouts := p.DesignerHomeChange{Role: "user", Widgets: []p.DesignerWidget{
		{Kind: "note", Width: 3, Note: "入库申请"},
		{Kind: "menu", Key: "designer", Width: 1},
		{Kind: "form", Key: form.Key, Width: 1},
		{Kind: "chart", Key: report.Key, Chart: "daily", Width: 1},
		{Kind: "report", Key: hidden.Key, Width: 1},
	}}
	user.call("GET", home+"?role=user", nil, nil, 403)
	user.call("PUT", home, layouts, nil, 403)
	admin.call("PUT", home, layouts, nil, 200)
	admin.call("PUT", home, layouts, nil, 409)
	var def p.DesignerHome
	admin.call("GET", home+"?role=user", nil, &def, 200)
	if def.Revision != 1 || !slices.Equal(def.Widgets, layouts.Widgets) {
		t.Fatal("角色默认布局错误", def.Widgets)
	}
	read := func(who *oxsPeer) (result p.DesignerHome) {
		t.Helper()
		who.call("GET", home, nil, &result, 200)
		return
	}
	my := read(user)
	if !my.Inherited || my.Revision != 0 || !slices.Equal(my.Widgets, layouts.Widgets[:4]) || len(my.Roles) != 0 {
		t.Fatal("继承应按当前权限过滤", my.Widgets)
	}
	layouts.Role = ""
	user.call("PUT", home, layouts, nil, 403)
	layouts.Widgets = []p.DesignerWidget{{Kind: "menu", Key: "https://example.invalid", Width: 1}}
	user.call("PUT", home, layouts, nil, 403)
	layouts.Widgets = []p.DesignerWidget{my.Widgets[3], my.Widgets[0]}
	user.call("PUT", home, layouts, nil, 200)
	if v := read(user); v.Inherited || v.Revision != 1 || !slices.Equal(v.Widgets, layouts.Widgets) {
		t.Fatal("个人排序未保存")
	}
	if v := read(other); !v.Inherited || len(v.Widgets) != 4 {
		t.Fatal("个人配置覆盖角色")
	}
	user.call("PUT", home, p.DesignerHomeChange{Revision: 1, Reset: true}, nil, 200)
	if v := read(user); !v.Inherited || v.Revision != 2 {
		t.Fatal("恢复角色布局异常")
	}
	user.call("PUT", home, layouts, nil, 409)
	admin.call("POST", path+"/action", p.DesignerChange{Action: "disable", Revision: report.Revision}, nil, 200)
	if v := read(user); len(v.Widgets) != 3 {
		t.Fatal("已停用报表仍可访问")
	}
}

func TestDesignerFilter(t *testing.T) {
	var d designerDataset
	d.add("cost", "成本", true)
	d.add("memo", "备注", false)
	for _, tc := range []struct {
		op, field, a, b, s string
		want               bool
	}{
		{"gt", "cost", "5", "", "6", true}, {"gt", "cost", "5", "", "5", false}, {"gte", "cost", "5", "", "5", true}, {"lt", "cost", "5", "", "4", true}, {"lte", "cost", "5", "", "6", false},
		{"between", "cost", "-1", "10", "", false}, {"between", "cost", "-1", "10", "10", true}, {"between", "cost", "-1", "10", "10.1", false},
		{"empty", "memo", "", "", "", true}, {"not_empty", "memo", "", "", "", false}, {"neq", "memo", "x", "", "y", true}, {"contains", "memo", "a", "", "ab", true},
	} {
		fn, e := designFilter(p.DesignerChart{Filter: tc.field, Compare: tc.op, Equals: tc.a, Second: tc.b}, d)
		if e != nil || fn(tc.s) != tc.want {
			t.Errorf("筛选规则 %s %q 异常", tc.op, tc.s)
		}
	}
	for _, f := range []p.DesignerChart{
		{Filter: "missing"}, {Filter: "cost", Compare: "gt", Equals: "NaN"}, {Filter: "cost", Compare: "between", Equals: "5", Second: "4"}, {Filter: "memo", Compare: "gt", Equals: "5"}, {Filter: "cost", Compare: "invalid"},
	} {
		if _, e := designFilter(f, d); e == nil {
			t.Errorf("无效筛选获通过 %+v", f)
		}
	}
}
