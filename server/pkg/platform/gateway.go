package platform

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/monitor"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerModule(moduleSpec{Key: "gateway", Title: "接口与追踪", Description: "管理接口、调用限额、变更和访问记录",
		Menus: []p.Menu{moduleMenu("gateway", "kit_security", "接口管理", "API management", "owner", 10), moduleMenu("traces", "kit_ops", "访问日志", "Access logs", "audit.read", 50)},
		Routes: []route{
			endpoint("ModuleHistory", "GET", "/gateway/modules/history", "owner", "查看模块安装和变更记录", moduleHistory),
			endpoint("CallLimits", "GET", "/gateway/limits", "owner", "查看调用限额和用量", listCallLimits),
			endpoint("CallTargets", "GET", "/gateway/targets", "owner", "查找调用方", callTargets),
			endpoint("SetCallLimit", "POST", "/gateway/limits", "owner", "设置调用限额", setCallLimit),
			endpoint("RemoveCallLimit", "DELETE", "/gateway/limits/{id}", "owner", "取消调用限额", removeCallLimit),
			endpoint("AccessUsage", "GET", "/gateway/usage", "owner", "按调用方统计接口用量", accessUsage),
			endpoint("Endpoints", "GET", "/gateway/endpoints", "owner", "已挂载的接口和模块", allEndpoints),
			endpoint("SetEndpoint", "PUT", "/gateway/endpoints/{key}", "owner", "调整接口分组、限流和附加权限", setEndpoint),
			endpoint("AccessLogs", "GET", "/gateway/requests", "audit.read", "访问与异常日志", accessLogs),
			endpoint("ResolveError", "PUT", "/gateway/requests/{id}", "owner", "标记异常处理结果", resolveError),
		}, Setup: setupGateway,
		Worker: func(ctx context.Context, s *Server) { s.gateway.flush(ctx, 1024) },
		Stop: func(s *Server) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			s.gateway.flush(ctx, cap(s.gateway.pending))
		},
	})
}

const gatewaySchema = `CREATE TABLE kit_endpoint_rules(
 operation VARCHAR(128) PRIMARY KEY,display_name VARCHAR(160) NOT NULL,section VARCHAR(80) NOT NULL,
 disabled INTEGER NOT NULL,per_minute INTEGER NOT NULL,extra_permission VARCHAR(128) NOT NULL,revision BIGINT NOT NULL
);
CREATE TABLE kit_access_log(
 id VARCHAR(64) PRIMARY KEY,request_id VARCHAR(128) NOT NULL,trace_id VARCHAR(64) NOT NULL,
 operation VARCHAR(128) NOT NULL,method VARCHAR(16) NOT NULL,pattern VARCHAR(512) NOT NULL,
 actor_id VARCHAR(128) NOT NULL,source_addr VARCHAR(128) NOT NULL,status_code INTEGER NOT NULL,
 elapsed_ms BIGINT NOT NULL,bytes_sent BIGINT NOT NULL,created_at BIGINT NOT NULL,
 error_code VARCHAR(128) NOT NULL,resolution VARCHAR(255) NOT NULL
);
CREATE INDEX kit_access_created ON kit_access_log(created_at);
CREATE INDEX kit_access_request ON kit_access_log(request_id);
CREATE INDEX kit_access_trace ON kit_access_log(trace_id);
CREATE INDEX kit_access_operation ON kit_access_log(operation,created_at);
`

const gatewayLifecycle = `ALTER TABLE kit_endpoint_rules ADD COLUMN deprecated_at BIGINT NOT NULL DEFAULT 0;
ALTER TABLE kit_endpoint_rules ADD COLUMN successor VARCHAR(128) NOT NULL DEFAULT '';
`

type gateway struct {
	s        *Server
	traffic  monitor.Traffic
	pending  chan accessQueueItem
	dropped  atomic.Int64
	writer   sync.Mutex
	limits   atomic.Pointer[callIndex]
	rules    atomic.Pointer[map[string]p.EndpointRule]
	loadedAt atomic.Int64
	loading  sync.Mutex
}

func setupGateway(ctx context.Context, s *Server) error {
	if err := migrateModule(ctx, s, "gateway", gatewaySchema, gatewayLifecycle, gatewayLimitSchema); err != nil {
		return err
	}
	g := &gateway{s: s, pending: make(chan accessQueueItem, 4096)}
	s.gateway = g
	if err := g.reload(ctx, true); err != nil {
		return err
	}
	s.mountNative("OpenAPI", s.document)
	return nil
}
func groups(op Operation) string {
	if v, ok := nativeRoutes[op.Name]; ok {
		return v.group
	}
	if mod := moduleByOp[op.Name]; mod != "" {
		for _, m := range moduleSpecs {
			if m.Key == mod {
				return m.Title
			}
		}
	}
	path := strings.TrimPrefix(op.Path, "/v1/")
	if strings.HasPrefix(path, "plugins/") || strings.HasPrefix(path, "generated/") {
		return strings.Split(path, "/")[1]
	}
	switch strings.Split(path, "/")[0] {
	case "auth", "session":
		return "登录与账号"
	case "roles", "users", "permissions", "menus", "units":
		return "组织与权限"
	case "configs", "files":
		return "配置与资源"
	case "tasks", "runs":
		return "定时任务"
	case "generator":
		return "代码生成"
	default:
		return "系统"
	}
}
func protected(op Operation) bool {
	return op.Permission == "owner" || op.Permission == "public" || op.Permission == "session" || moduleByOp[op.Name] == "gateway"
}
func (g *gateway) reload(ctx context.Context, force bool) error {
	if !force && g.loadedAt.Load() == g.s.now() {
		return nil
	}
	g.loading.Lock()
	defer g.loading.Unlock()
	if !force && g.loadedAt.Load() == g.s.now() {
		return nil
	}
	rules, err := storage.List(ctx, g.s.db, "SELECT operation,display_name,section,disabled,per_minute,extra_permission,revision,deprecated_at,successor FROM kit_endpoint_rules", nil, func(r scanner) (v p.EndpointRule, e error) {
		e = r.Scan(&v.Name, &v.Title, &v.Group, &v.Disabled, &v.PerMinute, &v.Needed, &v.Revision, &v.DeprecatedAt, &v.Successor)
		v.Deprecated = v.DeprecatedAt > 0
		return
	})
	if err != nil {
		return err
	}
	data := map[string]p.EndpointRule{}
	for _, v := range rules {
		data[v.Name] = v
	}
	index, err := g.loadLimits(ctx)
	if err != nil {
		return err
	}
	g.limits.Store(&index)
	g.rules.Store(&data)
	g.loadedAt.Store(g.s.now())
	return nil
}

// 复核运行中的订阅，不重复计入请求限额，也不改写已经发送的响应头。
func (c *request) streamAllowed() bool {
	g := c.s.gateway
	if g == nil || protected(c.op) {
		return true
	}
	if g.reload(c.ctx(), false) != nil {
		return false
	}
	v := (*g.rules.Load())[c.op.Name]
	return !v.Disabled && (v.Needed == "" || c.allowed(v.Needed))
}

func (g *gateway) check(c *request) error {
	if protected(c.op) {
		if programmatic(c.op) {
			return g.reload(c.ctx(), false)
		}
		return nil
	}
	if err := g.reload(c.ctx(), false); err != nil {
		return fail(503, "policy_unavailable", "无法确认接口访问规则")
	}
	v, ok := (*g.rules.Load())[c.op.Name]
	if !ok {
		return nil
	}
	if v.Deprecated {
		c.w.Header().Set("Deprecation", "@"+strconv.FormatInt(v.DeprecatedAt, 10))
		if v.Successor != "" {
			c.w.Header().Set("X-API-Successor", v.Successor)
		}
	}
	if v.Disabled {
		return fail(403, "endpoint_disabled", "该操作已暂停")
	}
	if v.Needed != "" && !c.allowed(v.Needed) {
		return denied
	}
	if v.PerMinute > 0 {
		return c.limit("gateway/"+c.op.Name+"/"+c.login.UserID, int64(v.PerMinute), 60)
	}
	return nil
}

const relatedPattern = "/{id}/related/{relation}"

func (s *Server) catalog() []Operation { return s.catalogFor(s.definition()) }

func (s *Server) catalogFor(d Definition) []Operation {
	list := append(s.operations(), s.native...)
	for _, m := range d.Menus {
		if !strings.HasPrefix(m.Component, "generated.") {
			continue
		}
		name := strings.TrimPrefix(m.Component, "generated.")
		for _, a := range []struct{ method, suffix, action, summary string }{
			{"GET", "", "read", "列表"}, {"GET", "/schema", "read", "表单"}, {"GET", "/{id}", "read", "详情"},
			{"POST", "", "create", "新建"}, {"PUT", "/{id}", "update", "修改"}, {"DELETE", "/{id}", "delete", "删除"},
		} {
			list = append(list, Operation{Name: generatedOperation(name, a.method, a.suffix), Method: a.method, Path: "/v1" + m.Path + a.suffix, Permission: m.Component + "." + a.action, Summary: m.Title + " · " + a.summary})
		}
		if len(d.generated[name].Relations) > 0 {
			list = append(list, Operation{Name: generatedOperation(name, "GET", relatedPattern), Method: "GET", Path: "/v1" + m.Path + relatedPattern, Permission: m.Component + ".read", Summary: m.Title + " · 关联记录"})
		}
	}
	return list
}

func generatedOperation(key, method, suffix string) string {
	verb := method
	if method == "GET" && suffix != "" {
		verb = "DETAIL"
		switch suffix {
		case "/schema":
			verb = "SCHEMA"
		case relatedPattern:
			verb = "RELATED"
		}
	}
	return "generated." + key + "." + verb
}
func allEndpoints(c *request, _ p.Empty) (out p.Endpoints, err error) {
	g := c.s.gateway
	if err = g.reload(c.ctx(), false); err != nil {
		return
	}
	rules := *g.rules.Load()
	out.APIOrigins = slices.Clone(c.s.cfg.APIOrigins)
	out.Modules = c.s.moduleInventory()
	out.Offer = c.s.cfg.offer
	out.Dropped = g.dropped.Load()
	for _, op := range c.s.catalog() {
		v := rules[op.Name]
		v.Name = op.Name
		out.Items = append(out.Items, p.EndpointInfo{Name: op.Name, Method: op.Method, Path: op.Path, Permission: op.Permission, Summary: op.Summary, Group: groups(op), Authentication: externalAuth(op), Limitable: limitable(op), Credential: programmatic(op), Protected: protected(op), Rule: v, Metrics: g.traffic.Read(op.Name, c.now())})
	}
	return
}
func setEndpoint(c *request, in p.EndpointRule) (p.EndpointRule, error) {
	op := c.s.catalog()
	i := slices.IndexFunc(op, func(x Operation) bool { return x.Name == c.path("key") })
	if i < 0 || c.path("key") != in.Name || in.Title != "" && !textOK(in.Title, 120) || in.Group != "" && !textOK(in.Group, 64) || in.PerMinute < 0 || in.PerMinute > 1000000 || in.Revision < 0 {
		return in, bad("endpoint")
	}
	if protected(op[i]) && (in.Deprecated || in.Disabled || in.PerMinute > 0 || in.Needed != "") {
		return in, denied
	}
	if in.Successor != "" && (!in.Deprecated || in.Successor == in.Name || len(in.Successor) > 128 || !slices.ContainsFunc(op, func(x Operation) bool { return x.Name == in.Successor })) {
		return in, bad("successor")
	}
	if in.Needed != "" && !slices.ContainsFunc(c.s.definition().Permissions, func(v p.Permission) bool { return v.Key == in.Needed }) {
		return in, bad("permission")
	}
	v, err := mutate(c, in, in.Name, func(tx *sql.Tx) (p.EndpointRule, error) {
		// 入口的废弃时间由服务端记录。历史提示不会触发跳转或替代调用。
		in.DeprecatedAt = 0
		if in.Deprecated || in.Disabled {
			var refs int
			if err := tx.QueryRowContext(c.ctx(), "SELECT COUNT(*) FROM kit_endpoint_rules WHERE successor=?", in.Name).Scan(&refs); err != nil {
				return in, err
			}
			if refs > 0 {
				return in, fail(409, "endpoint_referenced", "请先调整其他接口对该入口的替代引用")
			}
		}
		if in.Deprecated {
			if in.Successor != "" {
				var invalid int
				if err := tx.QueryRowContext(c.ctx(), "SELECT COUNT(*) FROM kit_endpoint_rules WHERE operation=? AND (disabled<>0 OR deprecated_at>0)", in.Successor).Scan(&invalid); err != nil {
					return in, err
				}
				if invalid > 0 {
					return in, bad("successor")
				}
			}
			if err := tx.QueryRowContext(c.ctx(), "SELECT COALESCE(MAX(deprecated_at),0) FROM kit_endpoint_rules WHERE operation=?", in.Name).Scan(&in.DeprecatedAt); err != nil {
				return in, err
			}
			if in.DeprecatedAt == 0 {
				in.DeprecatedAt = c.now()
			}
		}
		var e error
		if in.Revision == 0 {
			e = revisionUpdated(tx.ExecContext(c.ctx(), "INSERT INTO kit_endpoint_rules(operation,display_name,section,disabled,per_minute,extra_permission,revision,deprecated_at,successor) VALUES(?,?,?,?,?,?,1,?,?)", in.Name, in.Title, in.Group, in.Disabled, in.PerMinute, in.Needed, in.DeprecatedAt, in.Successor))
		} else {
			e = revisionUpdated(tx.ExecContext(c.ctx(), "UPDATE kit_endpoint_rules SET display_name=?,section=?,disabled=?,per_minute=?,extra_permission=?,deprecated_at=?,successor=?,revision=revision+1 WHERE operation=? AND revision=?", in.Title, in.Group, in.Disabled, in.PerMinute, in.Needed, in.DeprecatedAt, in.Successor, in.Name, in.Revision))
		}
		in.Revision++
		return in, e
	})
	if err == nil {
		err = c.s.gateway.reload(c.ctx(), true)
	}
	return v, err
}
