package platform

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

//go:embed schema.sql
var schema string

// Definition 是受信任的启动期清单。宿主只需声明业务权限、角色和页面。
type Definition struct {
	// Reserved 由宿主根据额外身份提供，不允许直接勾选授权。
	Reserved    []string
	Permissions []p.Permission
	Roles       []p.Role
	// User 为空切片时不给普通用户默认文件权限，nil 采用独立后台的默认权限。
	Admin, User []string
	Menus       []p.Menu
	NativeRoles []string
	generated   map[string]codegen.Spec
	reporters   map[string]codegen.ReportReader
	references  referenceIndex
}

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)

func validKey(key string) bool { return keyPattern.MatchString(key) }
func corePermissions() []p.Permission {
	return []p.Permission{
		{Key: "users.read", Name: "查看用户"},
		{Key: "units.read", Name: "查看部门", Global: true}, {Key: "units.write", Name: "管理部门", Global: true},
		{Key: "settings.read", Name: "查看参数和字典", Global: true}, {Key: "settings.write", Name: "维护参数和字典", Global: true},
		{Key: "audit.read", Name: "查看日志", Global: true}, {Key: "monitor.read", Name: "查看运行状态", Global: true},
		{Key: "tasks", Name: "管理任务", Global: true}, {Key: "files", Name: "使用文件管理"}, {Key: "generator", Name: "生成代码", Global: true},
	}
}

// DefaultMenus 的父目录也占用自己的标识。应用可在整棵树外再加一级入口。
func DefaultMenus() []p.Menu {
	var items []p.Menu
	group := func(key, title, en string, position int, links ...[4]string) {
		items = append(items, p.Menu{Key: key, Title: title, TitleEn: en, Permission: "session", Position: position, Enabled: true, Revision: 1})
		for i, m := range links {
			items = append(items, p.Menu{Key: m[0], Parent: key, Component: m[0], Title: m[1], TitleEn: m[2], Path: "/" + m[0], Permission: m[3], Position: i*10 + 10, Enabled: true, Revision: 1})
		}
	}
	group("kit_access", "组织与权限", "Organization", 10,
		[4]string{"users", "用户管理", "Users", "users.read"}, [4]string{"roles", "角色与权限", "Roles", "owner"},
		[4]string{"units", "部门管理", "Departments", "units.read"}, [4]string{"menus", "菜单管理", "Navigation", "owner"})
	group("kit_resources", "配置与资源", "Resources", 20,
		[4]string{"dictionary", "数据字典", "Dictionaries", "settings.read"}, [4]string{"settings", "参数设置", "Settings", "settings.read"},
		[4]string{"files", "文件管理", "Files", "files"})
	group("kit_ops", "监控与日志", "Monitoring", 30,
		[4]string{"monitor", "运行监控", "Monitor", "monitor.read"}, [4]string{"tasks", "定时任务", "Tasks", "tasks"},
		[4]string{"audit", "操作日志", "Audit", "audit.read"}, [4]string{"logins", "登录日志", "Sign-ins", "audit.read"})
	return append(items, p.Menu{Key: "generator", Component: "generator", Title: "代码生成", TitleEn: "Code generator", Path: "/generator", Permission: "generator", Position: 40, Enabled: true, Revision: 1})
}
func extensionPermissionName(name, key string) string {
	verb := key[strings.LastIndexByte(key, '.')+1:]
	switch verb {
	case "read":
		return "查看" + name
	case "create":
		return "新建" + name
	case "update":
		return "编辑" + name
	case "delete":
		return "删除" + name
	default:
		return name + " · " + verb
	}
}

func (d Definition) withDefaults(extensions []Extension) (Definition, error) {
	d.Admin = append([]string{}, d.Admin...)
	d.Reserved = append([]string{}, d.Reserved...)
	d.Permissions = append(corePermissions(), d.Permissions...)
	d.Menus = slices.Clone(d.Menus)
	if d.Menus == nil {
		d.Menus = DefaultMenus()
	}
	if len(d.NativeRoles) == 0 {
		d.NativeRoles = []string{"admin", "user"}
	}
	d.generated = make(map[string]codegen.Spec, len(extensions))
	d.reporters = make(map[string]codegen.ReportReader)
	d.references = make(referenceIndex)
	for i, e := range extensions {
		if !validKey(e.Key) || len(e.Permissions) == 0 {
			return d, errors.New("扩展需要唯一标识和权限")
		}
		if e.Describe != nil {
			spec, err := e.Describe()
			if err != nil || spec.Name != e.Key || (spec.Table != "") != e.Global || !slices.Equal(spec.Permissions(), e.Permissions) || codegen.Validate(spec) != nil {
				return d, fmt.Errorf("扩展 %s 的接口定义与注册信息不符", e.Key)
			}
			if err = d.references.register(spec); err != nil {
				return d, err
			}
			d.generated[e.Key] = spec
			if e.Report != nil {
				d.reporters[e.Key] = e.Report
			}
		}
		for _, v := range e.Permissions {
			if !strings.HasPrefix(v, "generated."+e.Key+".") {
				return d, errors.New("扩展权限必须以模块标识开头")
			}
			d.Permissions = append(d.Permissions, p.Permission{Key: v, Name: extensionPermissionName(e.Name, v), Global: e.Global})
			d.Admin = append(d.Admin, v)
		}
		// 宿主内置目录可跨环境复用。项目自定义目录按当前数据库保存。
		parent := ""
		if slices.ContainsFunc(d.Menus, func(m p.Menu) bool { return m.Key == e.Parent && m.Component == "" }) {
			parent = e.Parent
		}
		d.Menus = append(d.Menus, p.Menu{Key: "ext_" + e.Key, Parent: parent, Path: e.Path, Title: e.Name, TitleEn: e.Name, Component: e.Component, Permission: e.Permissions[0], Position: 500 + i, Enabled: true})
	}
	perms := map[string]bool{"owner": true, "session": true}
	for _, k := range d.Reserved {
		perms[k] = true
	}
	for _, v := range d.Permissions {
		if perms[v.Key] || v.Key == "" || strings.ContainsAny(v.Key, " \n\x00") {
			return d, fmt.Errorf("权限标识错误或重复 %s", v.Key)
		}
		perms[v.Key] = true
	}
	var admin []string
	for _, k := range corePermissions() {
		admin = append(admin, k.Key)
	}
	if d.User == nil {
		d.User = []string{"files"}
	}
	d.Roles = append([]p.Role{
		{Key: "admin", Name: "管理员", Scope: "all", Permissions: append(admin, d.Admin...)},
		{Key: "operator", Name: "部门管理员", Scope: "tree", Permissions: []string{"users.read", "files"}},
		{Key: "user", Name: "普通用户", Scope: "self", Permissions: slices.Clone(d.User)},
	}, d.Roles...)
	roles := map[string]bool{}
	for i, v := range d.Roles {
		if !validKey(v.Key) || roles[v.Key] || v.Key == "owner" {
			return d, errors.New("角色标识重复或无效")
		}
		roles[v.Key] = true
		for _, k := range v.Permissions {
			if !perms[k] || k == "owner" {
				return d, fmt.Errorf("角色权限无效 %s", k)
			}
		}
		// 权限始终返回数组，且不直接排序宿主传入的切片。
		v.Permissions = append([]string{}, v.Permissions...)
		slices.Sort(v.Permissions)
		d.Roles[i].Permissions = slices.Compact(v.Permissions)
	}
	keys, paths := map[string]bool{}, map[string]bool{}
	folders := map[string]bool{"": true}
	depth := map[string]int{}
	for _, m := range d.Menus {
		if !validKey(m.Key) || keys[m.Key] || !folders[m.Parent] || depth[m.Parent] >= 16 || !perms[m.Permission] || (m.Component == "") != (m.Path == "") || m.Path != "" && (paths[m.Path] || m.Path != "/" && !pathPattern.MatchString(m.Path)) {
			return d, fmt.Errorf("注册菜单无效或重复 %s", m.Key)
		}
		keys[m.Key] = true
		folders[m.Key] = m.Component == ""
		depth[m.Key] = depth[m.Parent] + 1
		paths[m.Path] = true
	}
	return d, nil
}
func (d Definition) builtin(k string) bool {
	return slices.ContainsFunc(d.Roles, func(v p.Role) bool { return v.Key == k })
}

// Install 与宿主迁移处于同一个 SQLite 事务。主表如已存在直接复用，未建第二套身份表。
func Install(ctx context.Context, tx *sql.Tx, mode string, def Definition) error {
	if mode != "production" && mode != "local" {
		return errors.New("无效的运行模式")
	}
	d, err := def.withDefaults(nil)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO kit_environment(mode,owner_key) VALUES(?,'')", mode); err != nil {
		return err
	}
	return d.seed(ctx, tx)
}

func (d Definition) seed(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO kit_tasks("key",interval_seconds,enabled,next_at) VALUES('cleanup',3600,1,0)`); err != nil {
		return err
	}
	return d.sync(ctx, tx)
}

// 初始化或已锁定环境记录时同步。按标识匹配，不能把其他菜单占用的路径当成同一条记录。
func (d Definition) sync(ctx context.Context, tx *sql.Tx) error {
	for _, r := range d.Roles {
		permissions := encoded(r.Permissions)
		var name, scope, current string
		err := tx.QueryRowContext(ctx, `SELECT name,scope,permissions FROM kit_roles WHERE "key"=?`, r.Key).Scan(&name, &scope, &current)
		if errors.Is(err, sql.ErrNoRows) {
			_, err = tx.ExecContext(ctx, "INSERT INTO kit_roles VALUES(?,?,?,?,1)", r.Key, r.Name, r.Scope, permissions)
		} else if err == nil && (name != r.Name || scope != r.Scope || current != permissions) {
			_, err = tx.ExecContext(ctx, `UPDATE kit_roles SET name=?,scope=?,permissions=?,revision=revision+1 WHERE "key"=?`, r.Name, r.Scope, permissions, r.Key)
		}
		if err != nil {
			return err
		}
	}
	// 旧版未声明权限的扩展角色曾保存为 JSON null，按无权限处理。
	if _, err := tx.ExecContext(ctx, "UPDATE kit_roles SET permissions='[]',revision=revision+1 WHERE trim(permissions)='null'"); err != nil {
		return err
	}
	menus, err := allMenus(ctx, tx)
	if err != nil {
		return err
	}
	current := make(map[string]p.Menu, len(menus))
	for _, v := range menus {
		current[v.Key] = v
	}
	for _, m := range d.Menus {
		old, found := current[m.Key]
		if !found {
			_, err = insertMenu(ctx, tx, m)
		} else {
			if old.Revision != 1 {
				m.Parent, m.Title, m.TitleEn, m.Position = old.Parent, old.Title, old.TitleEn, old.Position
			}
			if old.Path == m.Path && old.Component == m.Component && old.Permission == m.Permission &&
				old.Parent == m.Parent && old.Title == m.Title && old.TitleEn == m.TitleEn && old.Position == m.Position {
				continue
			}
			_, err = tx.ExecContext(ctx, `UPDATE kit_menus SET parent=nullif(?,''),title=?,title_en=?,path=?,component=?,permission=?,position=?,revision=revision+1 WHERE "key"=?`,
				m.Parent, m.Title, m.TitleEn, m.Path, m.Component, m.Permission, m.Position, m.Key)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
