package platform

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// moduleSpec 将模块的界面、操作权限、文档与服务挂到同一清单。
// 仅在程序初始化时注册。宿主通过 Attach 声明自己的模块边界。
type moduleSpec struct {
	Stop                             func(*Server)
	Worker                           func(context.Context, *Server)
	Next                             func(context.Context, *Server, int64) int64
	Key, Title, Version, Description string
	Dependencies                     []string
	PlatformOnly                     bool
	Permissions                      []p.Permission
	Menus                            []p.Menu
	Routes                           []route
	Setup                            func(context.Context, *Server) error
}

var moduleSpecs []moduleSpec
var moduleByComponent = map[string]string{}
var moduleByOp = map[string]string{}
var moduleByPermission = map[string]string{}
var tenantPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{1,39}$`)

func registerModule(m moduleSpec) {
	if !validKey(m.Key) || m.Title == "" || slices.ContainsFunc(moduleSpecs, func(v moduleSpec) bool { return m.Key == v.Key }) {
		panic("模块标识重复或无效 " + m.Key)
	}
	if m.Version == "" {
		m.Version = "1.0.0"
	}
	for _, r := range m.Routes {
		if moduleByOp[r.Name] != "" || slices.ContainsFunc(baseRoutes(), func(v route) bool { return v.Name == r.Name }) {
			panic("接口名称重复 " + r.Name)
		}
		moduleByOp[r.Name] = m.Key
	}
	for _, menu := range m.Menus {
		if menu.Component != "" {
			moduleByComponent[menu.Component] = m.Key
		}
	}
	for _, v := range m.Permissions {
		moduleByPermission[v.Key] = m.Key
	}
	moduleSpecs = append(moduleSpecs, m)
	slices.SortFunc(moduleSpecs, func(a, b moduleSpec) int { return strings.Compare(a.Key, b.Key) })
}
func routes() []route {
	out := baseRoutes()
	for _, m := range moduleSpecs {
		out = append(out, m.Routes...)
	}
	return out
}
func (cfg *Config) enableModules() error {
	if cfg.TenantKey != "" && (!tenantPattern.MatchString(cfg.TenantKey) || cfg.BasePath != "/t/"+cfg.TenantKey) || cfg.TenantKey == "" && cfg.BasePath != "" {
		return errors.New("租户地址不正确")
	}
	if err := cfg.resolveModuleAccess(); err != nil {
		return err
	}
	d := &cfg.Definition
	builtin := d.Menus == nil
	if builtin {
		d.Menus = DefaultMenus()
		for _, v := range []p.Menu{
			{Key: "kit_business", Title: "业务管理", TitleEn: "Business", Position: 22},
			{Key: "kit_security", Title: "安全与接入", TitleEn: "Security", Position: 25},
		} {
			v.Permission, v.Enabled, v.Revision = "session", true, 1
			d.Menus = append(d.Menus, v)
		}
	}
	d.Permissions = slices.Clone(d.Permissions)
	d.Admin = slices.Clone(d.Admin)
	cfg.active = make(map[string]bool)
	for _, m := range moduleSpecs {
		if m.PlatformOnly && cfg.Mode != Platform {
			continue
		}
		if !m.PlatformOnly && cfg.Modules != nil && !slices.Contains(cfg.Modules, m.Key) {
			continue
		}
		cfg.active[m.Key] = true
		d.Permissions = append(d.Permissions, m.Permissions...)
		for _, p := range m.Permissions {
			d.Admin = append(d.Admin, p.Key)
		}
		if builtin {
			d.Menus = append(d.Menus, m.Menus...)
		}
	}
	if err := cfg.planPlugins(); err != nil {
		return err
	}
	for _, k := range cfg.Modules {
		if perm := cfg.gates[k]; perm != "" {
			var title string
			for _, m := range moduleSpecs {
				if m.Key == k {
					title = m.Title
				}
			}
			for _, v := range cfg.pluginOrder {
				if v.Key == k {
					title = v.Title
				}
			}
			d.Permissions = append(d.Permissions, p.Permission{Key: perm, Name: "进入" + title})
			d.Admin = append(d.Admin, perm)
		}
	}
	for _, k := range cfg.Modules {
		if !cfg.active[k] {
			return errors.New("未找到可用的模块 " + k)
		}
	}
	for _, m := range moduleSpecs {
		if cfg.active[m.Key] {
			for _, k := range m.Dependencies {
				if !cfg.active[k] {
					return errors.New("请同时启用模块 " + k)
				}
			}
		}
	}
	return nil
}
func (s *Server) setupModules(ctx context.Context) error {
	if s.embedded {
		return nil
	}
	if err := s.prepareModules(ctx); err != nil {
		return err
	}
	if err := migrateModule(ctx, s, "account_status", accountStatusSchema, avatarSchema, policySchema); err != nil {
		return err
	}
	for _, m := range moduleSpecs {
		if !s.cfg.active[m.Key] || m.Setup == nil {
			continue
		}
		if err := m.Setup(ctx, s); err != nil {
			return err
		}
		if m.Stop != nil {
			s.stoppers = append(s.stoppers, m.Stop)
		}
	}
	if slices.ContainsFunc(s.cfg.pluginOrder, hasDefaults) {
		if err := migrateModule(ctx, s, "plugin_resources", pluginResourceSchema); err != nil {
			return err
		}
	}
	if s.streamEndpoint() {
		s.setupLive()
	}
	return s.attachFileStore(ctx)
}
func (s *Server) env(key string) string {
	if s.cfg.TenantKey != "" {
		key = "TENANT_" + strings.ToUpper(s.cfg.TenantKey) + "_" + key
	}
	return os.Getenv("YISURKIT_" + key)
}

type Limits = p.TenantLimits

func (s *Server) checkStorage(ctx context.Context, tx *sql.Tx, bytes int64) error {
	if bytes < 0 {
		return bad("file")
	}
	if s.cfg.Limits.Storage == 0 {
		return nil
	}
	var total int64
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE(SUM(size),0) FROM kit_files").Scan(&total); err != nil {
		return err
	}
	if bytes > s.cfg.Limits.Storage-total {
		return fail(409, "storage_quota", "文件空间不足，请联系管理员")
	}
	return nil
}
func (s *Server) checkUser(ctx context.Context, tx *sql.Tx) error {
	if s.cfg.Limits.Users == 0 {
		return nil
	}
	// 为初始管理员预留一个名额。
	var count int64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE phone_key<>?", s.auth.OwnerKey()).Scan(&count); err != nil {
		return err
	}
	if count >= s.cfg.Limits.Users-1 {
		return fail(409, "user_quota", "账号数量已达上限")
	}
	return nil
}
func migrateModule(ctx context.Context, s *Server, key string, scripts ...string) error {
	steps := make([]storage.Migration, len(scripts))
	for i, script := range scripts {
		if storage.DialectFor(s.db) == storage.MySQL {
			// 仅替换建表尾行。索引和初始数据使用独立语句。
			script = moduleTables.ReplaceAllString(script, "$1 ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;")
		}
		steps[i] = storage.Migration{Version: i + 1, SQL: script}
	}
	return storage.Migrate(ctx, s.db, "kit."+key, steps...)
}

var moduleTables = regexp.MustCompile(`(?is)(CREATE TABLE [^;]+?\));`)

func moduleMenu(key, group, title, en, permission string, position int) p.Menu {
	return p.Menu{Key: key, Parent: group, Path: "/" + key, Title: title, TitleEn: en, Permission: permission, Component: key, Position: position, Enabled: true, Revision: 1}
}
func (s *Server) runPlugins(ctx context.Context) {
	for _, p := range s.cfg.pluginOrder {
		if p.Tick != nil && ctx.Err() == nil {
			p.Tick(ctx, s.services())
		}
	}
	for _, m := range moduleSpecs {
		if s.cfg.active[m.Key] && m.Worker != nil && ctx.Err() == nil {
			m.Worker(ctx, s)
		}
	}
}
func (s *Server) nextPlugin(ctx context.Context, next int64) int64 {
	for _, m := range moduleSpecs {
		if s.cfg.active[m.Key] && m.Next != nil {
			next = m.Next(ctx, s, next)
		}
	}
	return next
}
func (s *Server) stopModules() {
	for i := len(s.stoppers) - 1; i >= 0; i-- {
		s.stoppers[i](s)
	}
	s.stoppers = nil
}

// Wake 在提交事务后通知后台执行器。多个并发提交合并为一次检查。
func (s *Server) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
