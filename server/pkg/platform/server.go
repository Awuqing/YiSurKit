// Package platform 组装系统服务，可独立启动或复用宿主的数据库和登录会话。
package platform

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"mime"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/access"
	"github.com/Awuqing/YiSurKit/server/pkg/app"
	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/cache"
	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	"github.com/Awuqing/YiSurKit/server/pkg/httpkit"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	"github.com/Awuqing/YiSurKit/server/pkg/monitor"
	"github.com/Awuqing/YiSurKit/server/pkg/notify"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

type Config struct {
	Database      string
	AdminPhone    string
	Local         bool
	Secret        []byte
	Files         blob.Store
	FileDriver    string
	Senders       map[string]notify.Sender
	Cache         *cache.Client
	Clock         func() time.Time
	Tasks         map[string]TaskHandler
	Definition    Definition
	Extensions    []Extension
	InspectTables []string
}

type Host struct {
	Identity           *identity.Store
	Policy             *access.Engine
	Metrics            *monitor.Metrics
	CookieName, Origin string
}
type Server struct {
	db                 *sql.DB
	cfg                Config
	mux                *http.ServeMux
	auth               *identity.Store
	policy             *access.Engine
	metrics            *monitor.Metrics
	started            int64
	embedded           bool
	cookieName, origin string
}

func Open(ctx context.Context, cfg Config) (*Server, error) {
	if !identity.ValidPhone(cfg.AdminPhone) || cfg.Files == nil {
		return nil, errors.New("需要初始管理员手机号和文件存储")
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	if !cfg.Local && (len(cfg.Secret) < 32 || cfg.Senders["sms"] == nil) {
		return nil, errors.New("正式模式需要至少 32 字节密钥和短信渠道")
	}
	db, err := storage.Open(ctx, cfg.Database)
	if err != nil {
		return nil, err
	}
	mode := "production"
	if cfg.Local {
		mode = "local"
	}
	store := &identity.Store{DB: db, Secret: cfg.Secret, AdminPhone: cfg.AdminPhone, Local: cfg.Local, Clock: cfg.Clock}
	err = storage.Write(ctx, db, func(tx *sql.Tx) error {
		var owned, others bool
		if e := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='kit_environment'),EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%')`).Scan(&owned, &others); e != nil {
			return e
		}
		if !owned {
			if others {
				return errors.New("请指定独立的空数据库")
			}
			if e := Install(ctx, tx, mode, cfg.Definition); e != nil {
				return e
			}
			var local []byte
			if cfg.Local {
				local = []byte(identity.Random(32))
				store.Secret = local
			}
			if _, e := tx.ExecContext(ctx, "UPDATE kit_environment SET local_secret=?,owner_key=?", local, store.OwnerKey()); e != nil {
				return e
			}
			id := identity.ID()
			if _, e := tx.ExecContext(ctx, "INSERT INTO users(id,phone_key,masked_phone,display_name,role,created_at) VALUES(?,?,?,'初始管理员','admin',?)", id, store.OwnerKey(), identity.Mask(cfg.AdminPhone), cfg.Clock().Unix()); e != nil {
				return e
			}
			_, e := tx.ExecContext(ctx, "INSERT INTO kit_profiles(user_id,unit) VALUES(?,'root')", id)
			return e
		}
		var saved, key string
		var local []byte
		if e := tx.QueryRowContext(ctx, "SELECT mode,local_secret,owner_key FROM kit_environment").Scan(&saved, &local, &key); e != nil {
			return errors.New("不兼容的数据库，请使用当前系统版本的独立数据库")
		}
		if mode != saved || key == "" {
			return errors.New("数据库环境或宿主不匹配")
		}
		if cfg.Local {
			store.Secret = local
		}
		if len(store.Secret) < 32 || key != store.OwnerKey() {
			return errors.New("初始管理员或站点密钥不匹配")
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	app, err := attach(ctx, db, cfg, Host{Identity: store, CookieName: "kit_session"}, false)
	if err != nil {
		db.Close()
	}
	return app, err
}

// Attach 绑定现有身份和事务。宿主负责调用 Install、提供登录入口、启动 RunWorker 并关闭共享资源。
func Attach(ctx context.Context, db *sql.DB, cfg Config, h Host) (*Server, error) {
	if h.Identity == nil || h.Identity.DB != db || h.Identity.Local != cfg.Local || h.CookieName == "" || (!cfg.Local && h.Origin == "") {
		return nil, errors.New("宿主身份、会话或来源配置不完整")
	}
	return attach(ctx, db, cfg, h, true)
}
func attach(ctx context.Context, db *sql.DB, cfg Config, h Host, embedded bool) (*Server, error) {
	d, err := cfg.Definition.withDefaults(cfg.Extensions)
	if err != nil {
		return nil, err
	}
	cfg.Definition = d
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	if cfg.Files == nil {
		return nil, errors.New("文件存储未配置")
	}
	if cfg.FileDriver == "" {
		cfg.FileDriver = "local"
	}
	if cfg.Cache == nil {
		cfg.Cache = cache.NewLocal()
	}
	if h.Policy == nil {
		h.Policy = &access.Engine{}
	}
	if h.Metrics == nil {
		h.Metrics = &monitor.Metrics{}
	}
	s := &Server{db: db, cfg: cfg, mux: http.NewServeMux(), auth: h.Identity, policy: h.Policy, metrics: h.Metrics, started: cfg.Clock().Unix(), embedded: embedded, cookieName: h.CookieName, origin: h.Origin}
	if err = storage.Write(ctx, db, func(tx *sql.Tx) error {
		var mode, key string
		if e := tx.QueryRowContext(ctx, "SELECT mode,owner_key FROM kit_environment").Scan(&mode, &key); e != nil {
			return e
		}
		if embedded != (key == "") || cfg.Local != (mode == "local") {
			return errors.New("数据库与系统模块运行模式不一致")
		}
		return d.sync(ctx, tx)
	}); err != nil {
		return nil, err
	}
	if err = s.registerTasks(ctx); err != nil {
		return nil, err
	}
	for _, r := range routes() {
		if embedded && !Embedded(r.Operation) {
			continue
		}
		s.mux.HandleFunc(r.Method+" "+r.Path, func(w http.ResponseWriter, req *http.Request) { s.dispatch(w, req, r) })
	}
	if err = s.extensions(ctx); err != nil {
		return nil, err
	}
	return s, nil
}
func Embedded(op Operation) bool {
	switch op.Name {
	case "Session", "Health", "Challenge", "Login", "AccountLogin", "SetAccount", "Logout", "Profile":
		return false
	}
	return true
}

// Ready 检查数据库及配置的缓存，不向探针返回部署信息。
func (s *Server) Ready(ctx context.Context) error {
	if err := s.db.PingContext(ctx); err != nil {
		return err
	}
	return s.cfg.Cache.Ping(ctx)
}
func (s *Server) Close() error {
	if s.embedded {
		return nil
	}
	return errors.Join(s.cfg.Cache.Close(), s.db.Close())
}
func (s *Server) now() int64 { return s.cfg.Clock().Unix() }
func random(n int) string    { return identity.Random(n) }
func digest(v string) []byte { d := sha256.Sum256([]byte(v)); return d[:] }
func encoded(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic("JSON 编码异常")
	}
	return string(b)
}

type request struct {
	s             *Server
	w             http.ResponseWriter
	r             *http.Request
	op            Operation
	id, ip, token string
	session       p.Session
	actor         access.Principal
	login         identity.Session
}

func (c *request) ctx() context.Context   { return c.r.Context() }
func (c *request) now() int64             { return c.s.now() }
func (c *request) path(key string) string { return c.r.PathValue(key) }
func (c *request) read(v any) error {
	if c.op.Method == http.MethodGet {
		if raw, err := httpkit.ReadBody(c.r, 1); err != nil || len(raw) != 0 {
			return bad("body")
		}
		input, err := (httpkit.Operation{Input: c.op.Input}).Decode(c.r, nil)
		if err != nil {
			return bad("query")
		}
		reflect.ValueOf(v).Elem().Set(reflect.ValueOf(input).Elem())
		return nil
	}
	if c.r.URL.RawQuery != "" {
		return bad("query")
	}
	if _, ok := v.(*p.Empty); ok && c.r.ContentLength == 0 {
		return nil
	}
	size := int64(1 << 20)
	if c.op.Name == "Upload" {
		size = 6 << 20
	}
	body, e := httpkit.ReadBody(c.r, size)
	media, _, mimeErr := mime.ParseMediaType(c.r.Header.Get("Content-Type"))
	body = bytes.TrimSpace(body)
	if e != nil || mimeErr != nil || media != "application/json" || len(body) == 0 || body[0] != '{' || httpkit.StrictJSON(body, v) != nil {
		return bad("body")
	}
	return nil
}

type failure struct {
	status               int
	code, message, field string
}

func (e *failure) Error() string { return e.code }
func fail(status int, code, message string) *failure {
	return &failure{status: status, code: code, message: message}
}

// 面向使用者的说明与供客户端定位输入项的字段名分开返回。
var fieldHints = map[string]string{
	"account/password":      "请检查账号和密码格式",
	"challenge":             "请检查手机号和六位验证码",
	"config":                "请检查名称和内容",
	"createdFrom/createdTo": "结束时间应晚于开始时间",
	"dictionary":            "请检查字典选项，值不能重复",
	"file":                  "请检查文件名和大小",
	"intervalSeconds":       "请检查执行间隔",
	"menu":                  "请检查菜单名称和排序",
	"parent":                "请选择可用的上级，层级最多 16 层",
	"parent/component":      "请将页面放在目录下",
	"path":                  "目录不需要页面地址",
	"permissions/scope":     "请检查所选权限和数据范围是否匹配",
	"profile":               "请检查姓名和邮箱",
	"protected_route":       "此菜单不能移动或停用",
	"role":                  "请检查角色名称和数据范围",
	"role/unit":             "请选择有效的角色和部门",
	"route":                 "请检查打开的页面和地址",
	"unit":                  "请检查部门名称和上级部门",
	"user":                  "请检查姓名、手机号和邮箱",
	"phone":                 "请输入有效手机号",
	"query":                 "请检查查询条件",
	"parameter":             "请检查参数值",
	"pagination":            "请刷新后重新查询",
}

func bad(field string) error {
	hint := fieldHints[field]
	if hint == "" {
		hint = "请检查填写的内容后重试"
	}
	return &failure{status: 400, code: "invalid_input", message: hint, field: field}
}

var (
	denied       = fail(403, "forbidden", "没有操作权限")
	missing      = fail(404, "not_found", "记录不存在")
	conflict     = fail(409, "revision_conflict", "内容已变更，请刷新后重试")
	unauthorized = fail(401, "unauthorized", "请重新登录")
	limited      = fail(429, "rate_limited", "操作频繁，请稍后再试")
)

func writeProblem(w http.ResponseWriter, id string, err error) {
	var f *failure
	var val *codegen.ValidationError
	status := 500
	problem := p.Problem{RequestID: id, Code: "internal", Message: "服务暂时不可用"}
	switch {
	case errors.Is(err, identity.ErrExpired), errors.Is(err, identity.ErrCode):
		status = 401
		problem.Code = unauthorized.code
		problem.Message = unauthorized.message
	case errors.Is(err, identity.ErrForbidden), errors.Is(err, identity.ErrClosed):
		status = 403
		problem.Code = denied.code
		problem.Message = denied.message
	case errors.Is(err, identity.ErrRevision), errors.Is(err, identity.ErrConflict):
		status = 409
		problem.Code = conflict.code
		problem.Message = err.Error()
	case errors.Is(err, identity.ErrPhone), errors.Is(err, identity.ErrKey):
		status = 400
		problem.Code = "invalid_input"
		problem.Message = "请刷新后重试"
		if errors.Is(err, identity.ErrPhone) {
			problem.Field = "phone"
			problem.Message = fieldHints["phone"]
		}
	case errors.Is(err, identity.ErrLimited):
		status = 429
		problem.Code = limited.code
		problem.Message = limited.message
	case errors.As(err, &f):
		status = f.status
		problem.Code = f.code
		problem.Message = f.message
		problem.Field = f.field
	case errors.As(err, &val):
		status = 422
		problem.Code = val.Code
		problem.Field = val.Field
		problem.Message = val.Error()
	case errors.Is(err, sql.ErrNoRows):
		status = missing.status
		problem.Code = missing.code
		problem.Message = missing.message
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(problem)
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := &statusWriter{ResponseWriter: w, status: 200}
	w = rec
	defer func() { s.metrics.Record(s.now(), rec.status, time.Since(start)) }()
	id := app.RequestID(r.Context())
	if id == "" {
		id = random(16)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Request-ID", id)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	defer func() {
		if recover() != nil {
			writeProblem(w, id, errors.New("内部异常"))
		}
	}()
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	site, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		site = r.Host
	}
	if (s.cfg.Local && (!net.ParseIP(host).IsLoopback() || !(net.ParseIP(site).IsLoopback() || site == "localhost"))) || (!s.cfg.Local && r.TLS == nil && !(s.embedded && net.ParseIP(host).IsLoopback())) {
		writeProblem(w, id, denied)
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != s.origin {
		u, err := url.Parse(origin)
		if (s.embedded && !s.cfg.Local) || err != nil || u.Host != r.Host || r.TLS != nil && u.Scheme != "https" || r.TLS == nil && u.Scheme != "http" {
			writeProblem(w, id, denied)
			return
		}
	}
	if _, pattern := s.mux.Handler(r); pattern == "" {
		writeProblem(w, id, missing)
		return
	}
	s.mux.ServeHTTP(w, r)
}
func (s *Server) dispatch(w http.ResponseWriter, r *http.Request, route route) {
	c := s.newRequest(w, r, route.Operation)
	respond := func(err error) { writeProblem(w, c.id, err) }
	if err := c.authorize(); err != nil {
		respond(err)
		return
	}
	out, err := route.call(c)
	if err != nil {
		respond(err)
		return
	}
	_ = json.NewEncoder(w).Encode(out)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) { w.status = code; w.ResponseWriter.WriteHeader(code) }
func (s *Server) newRequest(w http.ResponseWriter, r *http.Request, op Operation) *request {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if s.embedded && !s.cfg.Local && net.ParseIP(ip).IsLoopback() && len(r.Header.Values("X-Real-IP")) == 1 {
		if v := net.ParseIP(r.Header.Get("X-Real-IP")); v != nil {
			ip = v.String()
		}
	}
	return &request{s: s, w: w, r: r, ip: ip, id: w.Header().Get("X-Request-ID"), op: op}
}
func (c *request) authorize() error {
	r := c.r
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return denied
	}
	if c.op.Name != "Health" {
		if err := c.limit("ip:"+c.ip, 600, 60); err != nil {
			return err
		}
	}
	if c.op.Permission != "public" {
		cookie, err := r.Cookie(c.s.cookieName)
		if err != nil {
			return unauthorized
		}
		c.token = cookie.Value
		if err = c.authenticate(c.s.db); err != nil {
			return err
		}
		if r.Method != http.MethodGet && (len(r.Header.Values("X-CSRF-Token")) != 1 || !hmac.Equal([]byte(c.session.CSRFToken), []byte(r.Header.Get("X-CSRF-Token")))) {
			return denied
		}
	}
	if c.op.Idempotent {
		key := r.Header.Get("Idempotency-Key")
		if len(r.Header.Values("Idempotency-Key")) != 1 || len(key) < 16 || len(key) > 128 || strings.TrimSpace(key) != key {
			return bad("Idempotency-Key")
		}
	}
	return nil
}
func (c *request) limit(bucket string, max, seconds int64) error {
	ok, err := c.s.cfg.Cache.Allow(c.ctx(), identity.MAC(c.s.auth.Secret, bucket), int(max), time.Duration(seconds)*time.Second)
	if err != nil {
		return fail(503, "cache_unavailable", "限流服务暂不可用")
	}
	if !ok {
		return limited
	}
	return nil
}
func handleHealth(c *request, _ p.Empty) (p.Health, error) {
	return p.Health{Status: "ok", Local: c.s.cfg.Local}, c.s.db.PingContext(c.ctx())
}
func (c *request) allowed(perm string) bool { return c.actor.Allowed(perm) }
