package platform

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// development 只存在于显式传入源码目录的独立本机服务。请求读不可变的
// 权限、菜单快照。生成过程串行，不阻塞已有模块处理请求。
type development struct {
	mu         sync.Mutex
	base       Definition
	extensions []Extension
	mounts     map[string]*developmentMount
	active     atomic.Pointer[Definition]
}

func (s *Server) definition() Definition {
	if s.dev != nil {
		if d := s.dev.active.Load(); d != nil {
			return *d
		}
	}
	return s.cfg.Definition
}

func openDevelopment(cfg *Config, embedded bool) (*development, error) {
	if cfg.Project == nil {
		return nil, nil
	}
	if !cfg.Local || embedded {
		return nil, errors.New("只有独立的本机开发服务可以写入项目")
	}
	specs, err := cfg.Project.Modules()
	if err != nil {
		return nil, err
	}
	cfg.Extensions = slices.Clone(cfg.Extensions)
	mounts := map[string]*developmentMount{}
	for _, spec := range specs {
		// 重启旧二进制时按模型恢复。下一次构建后优先使用项目内真正的 Go 包。
		if slices.ContainsFunc(cfg.Extensions, func(e Extension) bool { return e.Key == spec.Name }) {
			continue
		}
		if spec.Table != "" && len(cfg.InspectTables) > 0 && !slices.Contains(cfg.InspectTables, spec.Table) {
			return nil, errors.New("已接入模块使用的表不在当前允许清单中")
		}
		ext, slot := editableExtension(spec)
		mounts[spec.Name] = slot
		cfg.Extensions = append(cfg.Extensions, ext)
	}
	return &development{base: cfg.Definition, extensions: cfg.Extensions, mounts: mounts}, nil
}

func liveExtension(spec codegen.Spec) Extension {
	return Extension{
		Key: spec.Name, Name: spec.Title, Parent: spec.Parent, Global: spec.Table != "",
		Path: "/generated/" + spec.Name, Component: "generated." + spec.Name, Permissions: spec.Permissions(),
		Describe: func() (codegen.Spec, error) { return spec, nil },
		Report:   codegen.ScanReport,
		Migrate: func(ctx context.Context, db *sql.DB) error {
			return codegen.Prepare(ctx, db, spec, codegen.Migrations{})
		},
		Register: func(m *http.ServeMux, db *sql.DB, allow func(*http.Request, string) bool) error {
			return codegen.Register(m, db, spec, allow, Scope, GeneratedRelated)
		},
	}
}

// 只允许挂在所有已登录用户均可见的启用目录下。保留目录顺序和空目录，
// 为最后一级页面预留一层，角色实际能否看到入口仍由 read 权限决定。
func moduleFolders(menus []p.Menu) []p.Menu {
	children := make(map[string][]p.Menu)
	for _, m := range menus {
		if m.Component == "" && m.Enabled && m.Permission == "session" {
			children[m.Parent] = append(children[m.Parent], m)
		}
	}
	out := []p.Menu{}
	var walk func(string, int)
	walk = func(parent string, depth int) {
		if depth >= 15 {
			return
		}
		for _, m := range children[parent] {
			out = append(out, m)
			walk(m.Key, depth+1)
		}
	}
	walk("", 0)
	return out
}

func handleGeneratorWorkspace(c *request, in p.WorkspaceQuery) (p.GeneratorWorkspace, error) {
	out := p.GeneratorWorkspace{Tables: []codegen.Table{}, Folders: []p.Menu{}, Roles: []p.Role{}, Modules: []string{}}
	if c.s.dev == nil {
		return out, nil
	}
	if !c.allowed("generator") {
		return out, denied
	}
	out.Enabled = true
	out.Tools = c.generatorTools()
	var err error
	out.Tables, out.Limited, err = codegen.SearchTables(c.ctx(), c.s.db, c.s.cfg.InspectTables, in.Search)
	if err != nil {
		return out, err
	}
	menus, err := allMenus(c.ctx(), c.s.db)
	if err != nil {
		return out, err
	}
	out.Folders = moduleFolders(menus)
	d := c.s.definition()
	for _, m := range d.Menus {
		if name, ok := strings.CutPrefix(m.Component, "generated."); ok {
			out.Modules = append(out.Modules, name)
		}
	}
	roles, err := storage.List(c.ctx(), c.s.db, `SELECT * FROM kit_roles ORDER BY name,"key"`, nil, scanRole)
	if err != nil {
		return out, err
	}
	for _, role := range roles {
		if !d.builtin(role.Key) {
			out.Roles = append(out.Roles, role)
		}
	}
	return out, nil
}

func (c *request) allowBinding(spec codegen.Spec) error {
	if spec.Table == "" {
		return nil
	}
	if c.s.dev == nil || !c.allowed("owner") || !c.allowed("generator") {
		return denied
	}
	allowed := c.s.cfg.InspectTables
	if len(allowed) > 0 && !slices.Contains(allowed, spec.Table) {
		return denied
	}
	return codegen.CheckBinding(c.ctx(), c.s.db, spec.Table, spec.Fields)
}

var moduleExists = fail(409, "module_exists", "同名模块、目录或菜单已存在，请更换模块名")

// 写入前后都检查目录与角色版本，避免并发修改导致权限发给错误的角色。
func (c *request) moduleTargets(db reader, in p.ModuleRequest, ext Extension, replacing bool) ([]p.Role, error) {
	menus, err := allMenus(c.ctx(), db)
	if err != nil {
		return nil, err
	}
	found := false
	for _, m := range menus {
		if replacing && m.Key == "ext_"+ext.Key && m.Component == ext.Component && m.Path == ext.Path && m.Permission == ext.Permissions[0] {
			found = true
			continue
		}
		if m.Key == "ext_"+ext.Key || m.Component == ext.Component || m.Path == ext.Path {
			return nil, moduleExists
		}
	}
	if replacing && !found {
		return nil, projectChanged
	}
	if ext.Parent != "" && !slices.ContainsFunc(moduleFolders(menus), func(m p.Menu) bool { return m.Key == ext.Parent }) {
		return nil, fail(409, "folder_changed", "菜单目录已变更，请重新选择")
	}
	if len(in.Grants) > 64 {
		return nil, bad("grants")
	}
	d := c.s.definition()
	seen := make(map[string]bool)
	var roles []p.Role
	for _, g := range in.Grants {
		if !validKey(g.Role) || d.builtin(g.Role) || seen[g.Role] || len(g.Actions) == 0 || len(g.Actions) > len(ext.Permissions) {
			return nil, bad("grants")
		}
		seen[g.Role] = true
		role, err := scanRole(db.QueryRowContext(c.ctx(), `SELECT * FROM kit_roles WHERE "key"=?`, g.Role))
		if errors.Is(err, sql.ErrNoRows) || err == nil && role.Revision != g.Revision {
			return nil, fail(409, "role_changed", "角色已变更，请刷新后重选")
		}
		if err != nil {
			return nil, err
		}
		if ext.Global && role.Scope != "all" {
			return nil, fail(422, "role_scope", "使用原表的角色需要全部数据范围")
		}
		role.Permissions = append(role.Permissions, ext.Permissions[0])
		for _, action := range g.Actions {
			key := ext.Component + "." + action
			if !slices.Contains(ext.Permissions, key) {
				return nil, bad("grants")
			}
			role.Permissions = append(role.Permissions, key)
		}
		slices.Sort(role.Permissions)
		role.Permissions = slices.Compact(role.Permissions)
		roles = append(roles, role)
	}
	return roles, nil
}

// 预先排除未受迁移管理的同名表，尤其不能在 MySQL 写入失败迁移标记。
func (s *Server) checkModuleTable(ctx context.Context, ext Extension) error {
	if ext.Global {
		return nil
	}
	query := map[storage.Dialect]string{
		storage.SQLite:     "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name=? COLLATE NOCASE)",
		storage.MySQL:      "SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name=?)",
		storage.PostgreSQL: "SELECT EXISTS(SELECT 1 FROM pg_catalog.pg_class WHERE relnamespace=current_schema()::regnamespace AND relname=?)",
	}[storage.DialectFor(s.db)]
	var exists bool
	if err := s.db.QueryRowContext(ctx, query, "gen_"+ext.Key).Scan(&exists); err != nil || !exists {
		return err
	}
	// 若上次建表后写入菜单失败，允许同一迁移通过摘要复核后重试。
	var managed bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_migrations WHERE module=? AND version=1)", ext.Component).Scan(&managed); err != nil || !managed {
		return moduleExists
	}
	return nil
}

func handleApplyModule(c *request, in p.ModuleRequest) (out p.ModuleReceipt, err error) {
	s := c.s
	if s.dev == nil || !c.allowed("generator") {
		return out, denied
	}
	if err = codegen.Validate(in.Spec); err != nil {
		return out, err
	}
	dev := s.dev
	dev.mu.Lock()
	defer dev.mu.Unlock()
	if err = c.authenticate(s.db); err != nil {
		return out, err
	}
	if err = c.allowBinding(in.Spec); err != nil {
		return out, err
	}
	if err = c.checkRelations(in.Spec); err != nil {
		return out, err
	}
	ext, slot := editableExtension(in.Spec)
	if _, err = c.moduleTargets(s.db, in, ext, false); err != nil {
		return out, err
	}
	next := append(slices.Clone(dev.extensions), ext)
	d, err := dev.base.withDefaults(next)
	if err != nil {
		return out, moduleExists
	}
	if err = s.checkModuleTable(c.ctx(), ext); err != nil {
		return out, err
	}
	undo, err := s.cfg.Project.Install(in.Spec)
	if errors.Is(err, fs.ErrExist) {
		return out, moduleExists
	}
	if err != nil {
		return out, fail(409, "project_write", "项目目录不可写或结构不完整，请检查后重试")
	}
	committed := false
	defer func() {
		if !committed {
			if e := undo(); e != nil {
				err = fail(409, "project_changed", "接入中断，生成文件已有变更，请检查项目目录")
			}
		}
	}()
	mount, err := s.prepareExtension(c.ctx(), ext)
	if err != nil {
		return out, fail(409, "module_schema", "无法准备数据表，请检查表结构和迁移记录")
	}
	out, err = mutate(c, in, ext.Key, func(tx *sql.Tx) (p.ModuleReceipt, error) {
		var receipt p.ModuleReceipt
		roles, e := c.moduleTargets(tx, in, ext, false)
		if e != nil {
			return receipt, e
		}
		if e = d.sync(c.ctx(), tx); e != nil {
			return receipt, e
		}
		if ext.Parent != "" {
			// 自定义目录只属于当前站点。提高菜单修订号，重启时保留管理员的选择。
			if _, e = tx.ExecContext(c.ctx(), `UPDATE kit_menus SET parent=?,revision=revision+1 WHERE "key"=? AND coalesce(parent,'')<>?`, ext.Parent, "ext_"+ext.Key, ext.Parent); e != nil {
				return receipt, e
			}
		}
		if e = applyModuleGrants(c, tx, roles); e != nil {
			return receipt, e
		}
		if c.generatorTools() {
			view, err := codegen.Preview(in.Spec)
			if err != nil {
				return receipt, err
			}
			paths := []string{}
			for _, f := range view.Files {
				paths = append(paths, f.Path)
			}
			if e = recordGeneration(c, tx, in.Spec, "install", paths, in.Grants); e != nil {
				return receipt, e
			}
		}
		return p.ModuleReceipt{Path: ext.Path, Route: "/v1" + ext.Path, Permissions: ext.Permissions}, nil
	})
	if err != nil {
		return out, err
	}
	committed = true
	mount()
	dev.mounts[ext.Key] = slot
	dev.extensions = next
	dev.active.Store(&d)
	return out, nil
}
