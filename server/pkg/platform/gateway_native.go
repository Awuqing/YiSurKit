package platform

import (
	"net/http"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/openapi"
)

// 外部协议、二进制与长连接保留专用处理方法。仅把本实例实际注册的接口列入运行时目录。
type nativeRoute struct {
	op          Operation
	group, auth string
}

func native(name, method, path, permission, summary, group, auth string) nativeRoute {
	return nativeRoute{Operation{Name: name, Method: method, Path: path, Permission: permission, Summary: summary}, group, auth}
}

var nativeRoutes = map[string]nativeRoute{
	"OpenAPI":           native("OpenAPI", "GET", "/v1/docs/openapi.json", "owner", "下载当前站点的接口说明", "接口与追踪", ""),
	"DesignerEvents":    native("DesignerEvents", "GET", "/v1/designer/events", "session", "报表刷新事件", "表单与报表", ""),
	"JobEvents":         native("JobEvents", "GET", "/v1/jobs/events", "jobs.read", "任务进度订阅", "任务中心", ""),
	"SessionEvents":     native("SessionEvents", "GET", "/v1/session/changes", "session", "菜单与权限变更通知", "账号与会话", ""),
	"InboxEvents":       native("InboxEvents", "GET", "/v1/events", "session", "消息订阅 SSE", "消息中心", ""),
	"InboxSocket":       native("InboxSocket", "GET", "/v1/ws", "session", "消息订阅 WebSocket", "消息中心", ""),
	"Prometheus":        native("Prometheus", "GET", "/v1/observability/metrics", "public", "监控指标采集", "运行监控与告警", "指标令牌"),
	"PaymentNotify":     native("PaymentNotify", "POST", "/v1/payments/notify/{provider}", "public", "支付结果通知", "支付", "商户签名"),
	"OxsPublicDownload": native("OxsPublicDownload", "GET", "/v1/oxs/open/{token}", "public", "访问临时文件链接", "存储", "临时链接"),
	"OAuthCallback":     native("OAuthCallback", "GET", "/v1/auth/providers/{provider}/callback", "public", "第三方登录回调", "统一认证", "登录验证"),
	"OAuthAuthorize":    native("OAuthAuthorize", "GET", "/v1/oauth/authorize", "public", "请求应用授权", "统一认证", "应用验证"),
	"OAuthExchange":     native("OAuthExchange", "POST", "/v1/oauth/token", "public", "凭授权码换取令牌", "统一认证", "应用凭据"),
	"OAuthUserInfo":     native("OAuthUserInfo", "GET", "/v1/oauth/userinfo", "public", "按授权获取用户信息", "统一认证", "应用令牌"),
	"OAuthRevoke":       native("OAuthRevoke", "POST", "/v1/oauth/revoke", "public", "撤销应用令牌", "统一认证", "应用凭据"),
}

func (s *Server) mountNative(name string, h http.HandlerFunc) {
	n, ok := nativeRoutes[name]
	if !ok {
		panic("未声明的协议接口 " + name)
	}
	s.native = append(s.native, n.op)
	s.mux.HandleFunc(n.op.Method+" "+n.op.Path, h)
}
func externalAuth(op Operation) string {
	if op.Name == "ReceiveDeliveryReceipt" {
		return "通知签名"
	}
	return nativeRoutes[op.Name].auth
}
func documentNative(d *openapi.Document, op Operation) error {
	type obj = openapi.Object
	parameters := []obj{}
	for _, segment := range strings.Split(op.Path, "/") {
		if strings.HasPrefix(segment, "{") {
			kind := "string"
			if strings.HasPrefix(op.Name, "generated.") && segment == "{id}" {
				kind = "integer"
			}
			parameters = append(parameters, openapi.Parameter(strings.Trim(segment, "{}"), "path", true, obj{"type": kind}))
		}
	}
	success, media, kind := "200", "application/json", "object"
	rules := []obj{}
	if op.Permission != "public" {
		rules = append(rules, obj{"session": []string{}})
	}
	switch op.Name {
	case "InboxSocket":
		success = "101"
		media = ""
	case "SessionEvents", "InboxEvents", "JobEvents", "DesignerEvents":
		if op.Name == "DesignerEvents" {
			parameters = append(parameters, openapi.Parameter("reports", "query", true, obj{"type": "string", "description": "报表标识，以逗号分隔，最多 6 项"}))
		}
		media = "text/event-stream"
		kind = "string"
	case "OxsPublicDownload":
		media = "application/octet-stream"
		kind = "string"
	case "PaymentNotify", "OAuthRevoke":
		media = ""
	case "OAuthCallback", "OAuthAuthorize":
		success = "303"
		media = ""
	case "Prometheus":
		media = "text/plain"
		kind = "string"
	}
	switch op.Name {
	case "OAuthAuthorize":
		for _, field := range []string{"response_type", "client_id", "redirect_uri", "scope", "state", "code_challenge", "code_challenge_method"} {
			parameters = append(parameters, openapi.Parameter(field, "query", true, obj{"type": "string"}))
		}
	case "OAuthCallback":
		for _, field := range []string{"code", "authCode", "state"} {
			parameters = append(parameters, openapi.Parameter(field, "query", field == "state", obj{"type": "string"}))
		}
	case "OAuthExchange", "OAuthRevoke":
		d.SecuritySchemes["oauthClient"] = obj{"type": "http", "scheme": "basic", "description": "OAuth 应用标识和密钥"}
		rules = []obj{{"oauthClient": []string{}}, {}}
	case "OAuthUserInfo", "Prometheus":
		scheme := "oauthAccess"
		if op.Name == "Prometheus" {
			scheme = "metricsToken"
		}
		d.SecuritySchemes[scheme] = obj{"type": "http", "scheme": "bearer", "description": externalAuth(op)}
		rules = []obj{{scheme: []string{}}}
	}
	response := obj{"description": op.Summary}
	if media != "" {
		schema := obj{"type": kind}
		if media == "application/octet-stream" {
			schema["format"] = "binary"
		}
		response["content"] = obj{media: obj{"schema": schema}}
	}
	body := obj{"operationId": op.Name, "parameters": parameters, "summary": op.Summary, "security": rules, "responses": obj{success: response}}
	if desc := externalAuth(op); desc != "" {
		body["description"] = "验证方式为" + desc + "。"
	}
	if op.Name == "OAuthExchange" || op.Name == "OAuthRevoke" {
		properties := obj{"client_id": obj{"type": "string"}, "client_secret": obj{"type": "string", "format": "password", "writeOnly": true}}
		fields := []string{"token"}
		if op.Name == "OAuthExchange" {
			fields = []string{"grant_type", "code", "redirect_uri", "code_verifier"}
		}
		for _, field := range fields {
			properties[field] = obj{"type": "string"}
		}
		body["requestBody"] = obj{"required": true, "content": obj{"application/x-www-form-urlencoded": obj{"schema": obj{"type": "object", "properties": properties, "required": fields}}}}
	}
	return d.Add(op.Method, op.Path, body)
}

// DocumentProtocols 供构建期导出完整协议目录。运行时仅装载本实例已注册的协议。
func DocumentProtocols(doc *openapi.Document) error {
	for _, entry := range nativeRoutes {
		if err := documentNative(doc, entry.op); err != nil {
			return err
		}
	}
	return nil
}
