package platform

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
)

func TestGatewayPolicyAndTrace(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_GATEWAY_TEST")
	f := start(t, func(cfg *Config) {
		if opts.Driver != "" {
			cfg.Database = ""
			cfg.DatabaseOptions = opts
			cfg.RequireEmptyDatabase = true
		}
	})
	a := f.admin
	list := must(a.Endpoints(ctx))
	if !slices.ContainsFunc(list.Items, func(v p.EndpointInfo) bool {
		return v.Name == "Users" && v.Path == "/v1/users" && v.Permission == "users.read"
	}) {
		t.Fatal("当前路由未同步")
	}
	guest := must(a.CreateUser(ctx, p.NewUser{Name: "值班", Phone: "19900000044", Role: "operator", Unit: "root"}, sdk.NewKey()))
	b, _ := f.login("19900000044")
	_, err := b.Endpoints(ctx)
	wantCode(t, err, "forbidden")
	_, err = a.SetEndpoint(ctx, "Login", p.EndpointRule{Name: "Login", Disabled: true})
	wantCode(t, err, "forbidden")
	update := must(a.SetEndpoint(ctx, "Users", p.EndpointRule{Name: "Users", PerMinute: 1}))
	must(b.Users(ctx, p.UsersQuery{}))
	_, err = b.Users(ctx, p.UsersQuery{})
	wantCode(t, err, "rate_limited")
	update.PerMinute = 0
	update.Needed = "units.write"
	update = must(a.SetEndpoint(ctx, "Users", update))
	_, err = b.Users(ctx, p.UsersQuery{})
	wantCode(t, err, "forbidden")
	must(a.Users(ctx, p.UsersQuery{}))
	_, err = a.SetEndpoint(ctx, "Users", p.EndpointRule{Name: "Users", Deprecated: true, Successor: "Users", Revision: update.Revision})
	wantCode(t, err, "invalid_input")
	update.Deprecated = true
	update.Successor = "Units"
	update.DeprecatedAt = 1
	update = must(a.SetEndpoint(ctx, "Users", update))
	if update.DeprecatedAt <= 1 {
		t.Fatal("接受了客户端指定的废弃时间")
	}
	_, err = a.SetEndpoint(ctx, "Units", p.EndpointRule{Name: "Units", Disabled: true})
	wantCode(t, err, "endpoint_referenced")
	_, err = a.SetEndpoint(ctx, "Units", p.EndpointRule{Name: "Units", Deprecated: true, Successor: "Users"})
	wantCode(t, err, "endpoint_referenced")
	update.Disabled = true
	must(a.SetEndpoint(ctx, "Users", update))
	_, err = a.Users(ctx, p.UsersQuery{})
	wantCode(t, err, "endpoint_disabled")
	entries := must(a.AccessLogs(ctx, p.AccessLogQuery{Category: "security", Actor: guest.ID, Operation: "Users"}))
	if entries.Total != 2 {
		t.Fatalf("访问拒绝日志 %d", entries.Total)
	}
	for _, entry := range entries.Items {
		if entry.Path != "/v1/users" || entry.Error == "" || entry.Source == "" {
			t.Fatal("记录不完整")
		}
	}
	must(a.ResolveError(ctx, entries.Items[0].ID, p.ResolveError{Note: "已核对授权"}))
	again := must(a.AccessLogs(ctx, p.AccessLogQuery{RequestID: entries.Items[0].RequestID}))
	if again.Total != 1 || again.Items[0].Resolution == "" {
		t.Fatal("没有保存处理记录")
	}
	if !slices.ContainsFunc(must(a.Endpoints(ctx)).Items, func(v p.EndpointInfo) bool {
		return v.Name == "Users" && v.Metrics.Rejections == 3 && v.Metrics.Requests == 5
	}) {
		t.Fatal("请求指标不完整")
	}
}

func TestRunningOpenAPI(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"gateway"}
	app := must(Open(ctx, cfg))
	defer app.Close()
	b := federationBrowser{t: t, app: app}
	b.send("GET", "/v1/docs/openapi.json", nil, 401, nil)
	b.sms(owner, "", 200)
	var spec struct {
		Paths map[string]any `json:"paths"`
	}
	b.send("GET", "/v1/docs/openapi.json", nil, 200, &spec)
	if spec.Paths["/v1/users"] == nil || spec.Paths["/v1/auth/apps"] != nil || spec.Paths["/v1/teams"] != nil || spec.Paths["/v1/payments/orders"] != nil || spec.Paths["/v1/tenants"] != nil {
		t.Fatal("文档包含未安装的接口或缺少核心接口")
	}
}

func TestGatewayLifecycle(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"gateway"}
	app := must(Open(ctx, cfg))
	defer app.Close()
	b := federationBrowser{t: t, app: app}
	b.sms(owner, "", 200)
	in := p.EndpointRule{Name: "Users", Deprecated: true, Successor: "Units", Title: "原用户列表", Group: "账号", PerMinute: 60}
	var out p.EndpointRule
	b.send("PUT", "/v1/gateway/endpoints/Users", in, 200, &out)
	res := b.send("GET", "/v1/users", nil, 200, nil)
	if out.DeprecatedAt <= 0 || res.Header.Get("Deprecation") != "@"+strconv.FormatInt(out.DeprecatedAt, 10) || res.Header.Get("X-API-Successor") != "Units" {
		t.Fatal("缺少兼容期提示")
	}
	var doc struct {
		Paths map[string]map[string]map[string]any `json:"paths"`
	}
	b.send("GET", "/v1/docs/openapi.json", nil, 200, &doc)
	op := doc.Paths["/v1/users"]["get"]
	if op["summary"] != in.Title || op["deprecated"] != true || op["x-replaced-by"] != "Units" || op["x-per-minute"] != float64(60) {
		t.Fatal("接口设置未同步到文档")
	}
	out.Deprecated = false
	out.Successor = ""
	var restored p.EndpointRule
	b.send("PUT", "/v1/gateway/endpoints/Users", out, 200, &restored)
	res = b.send("GET", "/v1/users", nil, 200, nil)
	if restored.DeprecatedAt != 0 || restored.Successor != "" || res.Header.Get("Deprecation") != "" || res.Header.Get("X-API-Successor") != "" {
		t.Fatal("取消废弃后仍有提示")
	}
}

func TestProtocolRouteCatalog(t *testing.T) {
	t.Setenv("YISURKIT_METRICS_TOKEN", "example-metrics-key-for-testing-only")
	cfg := newConfig(t)
	server := must(Open(ctx, cfg))
	defer server.Close()
	b := federationBrowser{t: t, app: server}
	b.sms(owner, "", 200)
	var spec struct {
		Paths map[string]map[string]struct {
			ID        string         `json:"operationId"`
			Responses map[string]any `json:"responses"`
		} `json:"paths"`
	}
	b.send("GET", "/v1/docs/openapi.json", nil, 200, &spec)
	var dir p.Endpoints
	b.send("GET", "/v1/gateway/endpoints", nil, 200, &dir)
	for _, op := range server.native {
		item := spec.Paths[op.Path][strings.ToLower(op.Method)]
		if item.ID != op.Name || !slices.ContainsFunc(dir.Items, func(v p.EndpointInfo) bool { return v.Path == op.Path && v.Name == op.Name }) {
			t.Error("缺少协议接口", op.Name)
		}
	}
	if len(server.native) != len(nativeRoutes) || spec.Paths["/v1/ws"]["get"].Responses["101"] == nil {
		t.Fatal("协议目录不完整")
	}
	b.send("GET", "/v1/oxs/open/invalid", nil, 404, nil)
	var log p.AccessLogs
	b.send("GET", "/v1/gateway/requests?operation=OxsPublicDownload", nil, 200, &log)
	if len(log.Items) != 1 || log.Items[0].Path != "/v1/oxs/open/{token}" {
		t.Fatal("临时文件访问日志应只记录路由模板")
	}
}

func TestGeneratedContract(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"gateway"}
	cfg.Extensions = []Extension{
		liveExtension(codegen.Spec{Name: "products", Title: "商品", Fields: []codegen.Field{{Name: "title", Label: "名称", Kind: "text", Required: true}}, Relations: []codegen.Relation{{Key: "lines", Label: "明细", Kind: "many", Target: "inventory", Field: "product_id"}}}),
		liveExtension(codegen.Spec{Name: "inventory", Title: "明细", Fields: []codegen.Field{{Name: "product_id", Label: "商品编号", Kind: "integer"}}}),
	}
	app := must(Open(ctx, cfg))
	defer app.Close()
	b := federationBrowser{t: t, app: app}
	b.sms(owner, "", 200)
	const base = "/v1/generated/products"
	const related = base + "/{id}/related/{relation}"
	const op = "generated.products.RELATED"
	var doc struct {
		Paths      map[string]map[string]map[string]any `json:"paths"`
		Components struct {
			Schemas map[string]struct {
				Properties map[string]any `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	b.send("GET", "/v1/docs/openapi.json", nil, 200, &doc)
	product := doc.Components.Schemas["generated.products.Input"].Properties
	inventory := doc.Components.Schemas["generated.inventory.Input"].Properties
	if product["title"] == nil || inventory["productId"] == nil || product["productId"] != nil || doc.Paths[base]["post"]["requestBody"] == nil {
		t.Fatal("生成的表单接口缺少字段或不同模块的定义相互覆盖")
	}
	read := doc.Paths[related]["get"]
	if read["operationId"] != op || read["x-permission"] != "generated.products.read" || doc.Paths["/v1/generated/inventory/{id}/related/{relation}"] != nil {
		t.Fatal("关联查询与生成的模块定义不匹配")
	}
	b.send("POST", base, map[string]string{"title": "示例"}, 200, nil)
	b.send("PUT", "/v1/gateway/endpoints/"+op, p.EndpointRule{Name: op, Disabled: true}, 200, nil)
	b.send("GET", base+"/1/related/lines", nil, 403, nil)
	b.send("GET", base+"/1", nil, 200, nil)
	var log p.AccessLogs
	b.send("GET", "/v1/gateway/requests?operation="+op, nil, 200, &log)
	if len(log.Items) != 1 || log.Items[0].Path != related {
		t.Fatal("关联查询日志未单独归类")
	}
}
