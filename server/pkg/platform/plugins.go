package platform

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/Awuqing/YiSurKit/server/pkg/access"
	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	"github.com/Awuqing/YiSurKit/server/pkg/cache"
	"github.com/Awuqing/YiSurKit/server/pkg/events"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// Plugin 是应用显式装配的受信任模块。清单、依赖和处理方法属于当前服务实例。
// 仅启用的插件才安装数据库表、权限和路由。停用不会删除数据。
type Plugin struct {
	Key, Title, Version, Description string
	Requires                         []string
	// Compatible 同时声明依赖和最低版本。主版本必须相同，0.x 还需次版本一致。
	Compatible  map[string]string
	Permissions []p.Permission
	Menus       []p.Menu
	// Defaults 和 Templates 的标识须以插件名及下划线开头，首次安装后交由管理员维护。
	Defaults  []p.Config
	Templates []p.NoticeTemplate
	APIs      []API
	Resources []Resource
	Events    []events.Definition
	Listeners []events.Listener
	// 每个插件有独立的迁移历史。用传入的方言选择相应建表语句。
	Schema func(storage.Dialect) []storage.Migration
	Start  func(context.Context, Services) error
	Tick   func(context.Context, Services)
	Stop   func(Services)
}
type Services struct {
	Environment string
	ReadConfig  func(context.Context, string, string) (p.Config, error)
	NextNumber  func(context.Context, *sql.Tx, string) (string, error)
	DB          *sql.DB
	Cache       *cache.Client
	Files       blob.Store
	Wake        func()
}

func (s *Server) services() Services {
	return Services{Environment: s.cfg.Environment, ReadConfig: s.ReadConfig, NextNumber: s.nextNumber, DB: s.db, Cache: s.cfg.Cache, Files: s.cfg.Files, Wake: s.Wake}
}

// API 由 Handle 构造，传入相对路径（例如 /v1/plugins/catalog/books 中的 /books）。
type API struct{ handler route }
type Call struct {
	context.Context
	Services
	RequestID string
	Actor     access.Principal
	Path      func(string) string
	request   *request
}

func Handle[I, O any](name, method, path, permission, summary string, fn func(Call, I) (O, error)) API {
	if fn == nil {
		return API{}
	}
	r := endpoint(name, method, path, permission, summary, func(c *request, input I) (O, error) {
		return fn(Call{Context: c.ctx(), Services: c.s.services(), RequestID: c.id, Actor: c.actor, Path: c.path, request: c}, input)
	})
	r.Path = path
	return API{handler: r}
}

// Emit 在 Write 的业务事务中发布插件注册的事件。资源引用只用不含敏感数据的业务 ID。
func (c Call) Emit(tx *sql.Tx, name, ref string) error {
	if tx == nil || c.request == nil || c.request.s.publisher == nil {
		return errors.New("未启用事件服务")
	}
	runtime := c.request.s.events()
	if runtime.owners[name] == "" || !strings.HasPrefix(c.request.op.Path, "/v1/plugins/"+runtime.owners[name]+"/") {
		return denied
	}
	return c.request.emit(tx, name, ref)
}

// Write 在业务写入事务内再次核对账号、会话和权限，提交变更与审计记录。
func (c Call) Write(resource string, fn func(*sql.Tx) error) error {
	if c.request == nil || c.request.op.Method == "GET" || c.request.op.Permission == "public" || fn == nil || !textOK(resource, 191) {
		return denied
	}
	_, err := mutate(c.request, nil, resource, func(tx *sql.Tx) (p.Empty, error) { return p.Empty{}, fn(tx) })
	return err
}

// WriteContext 允许多个服务方法复用同一事务，提交后钩子通过 storage.AfterCommit 注册。
func (c Call) WriteContext(resource string, fn func(context.Context, *sql.Tx) error) error {
	if fn == nil {
		return denied
	}
	return c.Write(resource, func(tx *sql.Tx) error { return fn(c.request.ctx(), tx) })
}

// Invalid、NotFound 和 Forbidden 仅返回稳定的公开错误，不泄露驱动或内部错误详情。
func Invalid(field string) error { return bad(field) }
func NotFound() error            { return missing }
func Conflict() error            { return conflict }
func Forbidden() error           { return denied }

var opName = regexp.MustCompile(`^[A-Z][A-Za-z0-9]{0,95}$`)

func validatePluginRoute(mux *http.ServeMux, r route) (err error) {
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("插件路由无效或冲突 %s", r.Name)
		}
	}()
	mux.Handle(r.Method+" "+r.Path, http.NotFoundHandler())
	return nil
}
func (cfg *Config) planPlugins() error {
	named := map[string]Plugin{}
	known := map[string]bool{}
	reserved := map[string]bool{"all": true, "core": true}
	versions := map[string]string{}
	names := map[string]bool{}
	for name := range nativeRoutes {
		names[name] = true
	}
	for _, r := range routes() {
		names[r.Name] = true
	}
	for _, m := range moduleSpecs {
		reserved[m.Key] = true
		versions[m.Key] = m.Version
	}
	for _, pl := range cfg.Plugins {
		if !validKey(pl.Key) || reserved[pl.Key] || !textOK(pl.Title, 64) || !textOK(pl.Version, 64) || !semver.IsValid(moduleVersion(pl.Version)) || pl.Description != "" && !textOK(pl.Description, 180) {
			return errors.New("插件标识、名称、版本无效或重复")
		}
		reserved[pl.Key] = true
		versions[pl.Key] = pl.Version
		named[pl.Key] = pl
		if cfg.Modules == nil || slices.Contains(cfg.Modules, pl.Key) {
			cfg.active[pl.Key] = true
		}
	}
	mux := http.NewServeMux()
	visiting := map[string]bool{}
	var visit func(string) error
	visit = func(k string) error {
		if !cfg.active[k] {
			return fmt.Errorf("缺少启用的依赖模块 %s", k)
		}
		pl, external := named[k]
		if !external || known[k] {
			return nil
		}
		if visiting[k] {
			return fmt.Errorf("插件存在循环依赖 %s", k)
		}
		visiting[k] = true
		for _, dep := range pluginDependencies(pl) {
			if want, ok := pl.Compatible[dep]; ok && !compatibleVersion(versions[dep], want) {
				return fmt.Errorf("插件 %s 需要兼容 %s %s 的版本，当前为 %q", k, dep, want, versions[dep])
			}
			if err := visit(dep); err != nil {
				return err
			}
		}
		visiting[k] = false
		known[k] = true
		if err := cfg.registerResources(pl); err != nil {
			return err
		}
		if err := validateDefaults(pl); err != nil {
			return err
		}
		perms := map[string]bool{"session": true, "owner": true}
		for _, v := range pl.Permissions {
			if !strings.HasPrefix(v.Key, k+".") || !textOK(v.Name, 96) || perms[v.Key] {
				return fmt.Errorf("无效的插件权限 %s", v.Key)
			}
			perms[v.Key] = true
			cfg.Definition.Permissions = append(cfg.Definition.Permissions, v)
			cfg.Definition.Admin = append(cfg.Definition.Admin, v.Key)
		}
		for _, v := range pl.Menus {
			if !perms[v.Permission] || v.Component != "" && v.Component != "plugin."+k {
				return fmt.Errorf("插件页面或权限不匹配 %s", v.Key)
			}
			cfg.Definition.Menus = append(cfg.Definition.Menus, v)
		}
		for _, a := range pl.APIs {
			r := a.handler
			if r.call == nil || !opName.MatchString(r.Name) || names[r.Name] || !perms[r.Permission] || !textOK(r.Summary, 128) || !slices.Contains([]string{"GET", "POST", "PUT", "DELETE", "PATCH"}, r.Method) || !strings.HasPrefix(r.Path, "/") || strings.ContainsAny(r.Path, " ?#%") || strings.Contains(r.Path, "..") {
				return fmt.Errorf("插件接口名称、路径或权限无效 %s", r.Name)
			}
			names[r.Name] = true
			r.Path = "/v1/plugins/" + k + r.Path
			if err := validatePluginRoute(mux, r); err != nil {
				return err
			}
			cfg.pluginRoutes = append(cfg.pluginRoutes, r)
		}
		cfg.pluginOrder = append(cfg.pluginOrder, pl)
		return nil
	}
	for _, pl := range cfg.Plugins {
		if cfg.active[pl.Key] {
			if err := visit(pl.Key); err != nil {
				return err
			}
		}
	}
	return nil
}
func (s *Server) startPlugins(ctx context.Context) error {
	for _, pl := range s.cfg.pluginOrder {
		if pl.Schema != nil {
			steps := pl.Schema(storage.DialectFor(s.db))
			if err := storage.Migrate(ctx, s.db, "plugin."+pl.Key, steps...); err != nil {
				return fmt.Errorf("插件 %s 迁移失败 %w", pl.Key, err)
			}
		}
		if err := s.seedPlugin(ctx, pl); err != nil {
			return fmt.Errorf("插件 %s 默认资源初始化失败 %w", pl.Key, err)
		}
		if pl.Start != nil {
			if err := pl.Start(ctx, s.services()); err != nil {
				return fmt.Errorf("插件 %s 启动失败 %w", pl.Key, err)
			}
		}
		if pl.Stop != nil {
			s.stoppers = append(s.stoppers, func(s *Server) { pl.Stop(s.services()) })
		}
	}
	return nil
}
func (s *Server) operations() []Operation {
	ops := make([]Operation, 0, 64)
	for _, r := range routes() {
		if !s.mounted(r.Operation) {
			continue
		}
		ops = append(ops, r.Operation)
	}
	for _, r := range s.cfg.pluginRoutes {
		ops = append(ops, r.Operation)
	}
	return ops
}
