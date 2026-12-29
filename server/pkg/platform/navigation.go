package platform

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func unitRow(row scanner) (v p.Unit, err error) {
	err = row.Scan(&v.Key, &v.Parent, &v.Name, &v.Position, &v.Enabled, &v.Revision)
	return
}
func menuRow(row scanner) (v p.Menu, err error) {
	err = row.Scan(&v.Key, &v.Parent, &v.Title, &v.TitleEn, &v.Path, &v.Component, &v.Permission, &v.Position, &v.Enabled, &v.Revision)
	return
}

const unitFields = `"key",coalesce(parent,''),name,position,enabled,revision`
const menuFields = `"key",coalesce(parent,''),title,title_en,path,component,permission,position,enabled,revision`

func handleUnits(c *request, _ p.Empty) (out p.Units, err error) {
	out.Items, err = storage.List(c.ctx(), c.s.db, "SELECT "+unitFields+` FROM kit_units ORDER BY position,"key"`, nil, unitRow)
	return
}
func checkParent(c *request, tx *sql.Tx, table, key, parent string, active bool) error {
	if parent == "" {
		return nil
	}
	if !validKey(parent) || key == parent {
		return bad("parent")
	}
	var current sql.NullString
	current.String = parent
	current.Valid = true
	depth := 0
	for ; current.Valid; depth++ {
		if current.String == key || depth >= 15 {
			return bad("parent")
		}
		var enabled bool
		err := tx.QueryRowContext(c.ctx(), "SELECT parent,enabled FROM "+table+` WHERE "key"=?`, current.String).Scan(&current, &enabled)
		if errors.Is(err, sql.ErrNoRows) || err == nil && active && !enabled {
			return bad("parent")
		}
		if err != nil {
			return err
		}
	}
	// 调整已有分支时也要计入整个子树，避免后代超过导航和数据范围共同的层级限制。
	var tooDeep bool
	if err := tx.QueryRowContext(c.ctx(), `WITH RECURSIVE branch(k,level) AS (
     SELECT "key",?+0 FROM `+table+` WHERE "key"=?
     UNION ALL SELECT child."key",b.level+1 FROM `+table+` child JOIN branch b ON child.parent=b.k WHERE b.level<=16
   ) SELECT EXISTS(SELECT 1 FROM branch WHERE level>16)`, depth+1, key).Scan(&tooDeep); err != nil {
		return err
	}
	if tooDeep {
		return bad("parent")
	}
	return nil
}
func handleSaveUnit(c *request, in p.Unit) (p.Unit, error) {
	key := c.path("key")
	if !validKey(key) || key != in.Key || !textOK(in.Name, 80) || in.Position < 0 || in.Position > 99999 || in.Revision < 0 || key == "root" && (in.Parent != "" || !in.Enabled) || key != "root" && in.Parent == "" {
		return p.Unit{}, bad("unit")
	}
	return mutate(c, in, key, func(tx *sql.Tx) (p.Unit, error) {
		if e := checkParent(c, tx, "kit_units", key, in.Parent, in.Enabled); e != nil {
			return p.Unit{}, e
		}
		if !in.Enabled {
			var used bool
			if e := tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_profiles WHERE unit=?) OR EXISTS(SELECT 1 FROM kit_units WHERE parent=? AND enabled=1)", key, key).Scan(&used); e != nil {
				return p.Unit{}, e
			}
			if used {
				return p.Unit{}, fail(409, "unit_in_use", "请先调整成员和子部门")
			}
		}
		var res sql.Result
		var e error
		if in.Revision == 0 {
			res, e = tx.ExecContext(c.ctx(), `INSERT INTO kit_units("key",parent,name,position,enabled) VALUES(?,nullif(?,''),?,?,CASE WHEN ? THEN 1 ELSE 0 END)`, key, in.Parent, in.Name, in.Position, in.Enabled)
		} else {
			res, e = tx.ExecContext(c.ctx(), `UPDATE kit_units SET parent=nullif(?,''),name=?,position=?,enabled=CASE WHEN ? THEN 1 ELSE 0 END,revision=revision+1 WHERE "key"=? AND revision=?`, in.Parent, in.Name, in.Position, in.Enabled, key, in.Revision)
		}
		if err := revisionUpdated(res, e); err != nil {
			return p.Unit{}, err
		}
		return unitRow(tx.QueryRowContext(c.ctx(), "SELECT "+unitFields+` FROM kit_units WHERE "key"=?`, key))
	})
}
func handleDeleteUnit(c *request, in p.Revision) (p.Empty, error) {
	key := c.path("key")
	if key == "root" {
		return p.Empty{}, denied
	}
	return mutate(c, in, key, func(tx *sql.Tx) (p.Empty, error) {
		var used bool
		if c.s.cfg.active["organization"] {
			var n int
			if err := tx.QueryRowContext(c.ctx(), `SELECT COUNT(*) FROM kit_teams WHERE unit_key=?`, key).Scan(&n); err != nil {
				return p.Empty{}, err
			}
			var grants int
			if err := tx.QueryRowContext(c.ctx(), `SELECT COUNT(*) FROM kit_grants WHERE (subject_kind='unit' AND subject_id=?) OR unit_keys LIKE ?`, key, `%"`+key+`"%`).Scan(&grants); err != nil {
				return p.Empty{}, err
			}
			if n > 0 || grants > 0 {
				return p.Empty{}, fail(409, "unit_in_use", "请先移除部门岗位和关联授权")
			}
		}
		if err := tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_units WHERE parent=?) OR EXISTS(SELECT 1 FROM kit_profiles WHERE unit=?)", key, key).Scan(&used); err != nil {
			return p.Empty{}, err
		}
		if used {
			return p.Empty{}, fail(409, "unit_in_use", "部门已变更或仍有成员及子部门")
		}
		e := identity.Updated(tx.ExecContext(c.ctx(), `DELETE FROM kit_units WHERE "key"=? AND revision=?`, key, in.Revision))
		if e == identity.ErrRevision {
			return p.Empty{}, fail(409, "unit_in_use", "部门已变更或仍有成员及子部门")
		}
		return p.Empty{}, e
	})
}

func allMenus(ctx context.Context, db reader) ([]p.Menu, error) {
	return storage.List(ctx, db, "SELECT "+menuFields+` FROM kit_menus ORDER BY position,"key"`, nil, menuRow)
}

// Visible 返回按父子关系排列的可访问菜单，不返回空目录或禁用上级的后代。
func Visible(ctx context.Context, db storage.Reader, allowed func(string) bool) ([]p.Menu, error) {
	return visibleMenus(ctx, db, allowed, nil)
}
func visibleMenus(ctx context.Context, db storage.Reader, allowed func(string) bool, active func(p.Menu) bool) ([]p.Menu, error) {
	all, err := allMenus(ctx, db)
	if err != nil {
		return nil, err
	}
	children := map[string][]p.Menu{}
	for _, v := range all {
		if v.Enabled && allowed(v.Permission) && (active == nil || active(v)) {
			children[v.Parent] = append(children[v.Parent], v)
		}
	}
	out := make([]p.Menu, 0, len(all))
	var add func(string)
	add = func(parent string) {
		for _, v := range children[parent] {
			index := len(out)
			out = append(out, v)
			add(v.Key)
			if v.Component == "" && len(out) == index+1 {
				out = out[:index]
			}
		}
	}
	add("")
	return out, nil
}

// 不允许在后台停用或移走菜单编辑器及其上级，避免锁住管理入口。
func (d Definition) protectedMenus() map[string]bool {
	locked := map[string]bool{}
	for i := len(d.Menus) - 1; i >= 0; i-- {
		m := d.Menus[i]
		if m.Component == "menus" || locked[m.Key] {
			locked[m.Key] = true
			if m.Parent != "" {
				locked[m.Parent] = true
			}
		}
	}
	return locked
}
func handleMenus(c *request, _ p.Empty) (out p.Menus, err error) {
	out.Protected = []string{}
	out.Builtins = []string{}
	out.Components = []p.Component{}
	locked := c.s.definition().protectedMenus()
	for _, v := range c.s.definition().Menus {
		out.Builtins = append(out.Builtins, v.Key)
		if locked[v.Key] {
			out.Protected = append(out.Protected, v.Key)
		}
		if v.Component != "" {
			out.Components = append(out.Components, p.Component{Key: v.Component, Permission: v.Permission, Path: v.Path})
		}
	}
	out.Items, err = allMenus(c.ctx(), c.s.db)
	out.Items = slices.DeleteFunc(out.Items, func(v p.Menu) bool { return !c.s.menuActive(v) })
	return
}

var pathPattern = regexp.MustCompile(`^/[a-z][a-z0-9_-]*(/[a-z][a-z0-9_-]*)*$`)

func insertMenu(ctx context.Context, tx *sql.Tx, m p.Menu) (sql.Result, error) {
	return tx.ExecContext(ctx, `INSERT INTO kit_menus("key",parent,title,title_en,path,component,permission,position,enabled) VALUES(?,nullif(?,''),?,?,?,?,?,?,CASE WHEN ? THEN 1 ELSE 0 END)`, m.Key, m.Parent, m.Title, m.TitleEn, m.Path, m.Component, m.Permission, m.Position, m.Enabled)
}

func handleSaveMenu(c *request, in p.Menu) (p.Menu, error) {
	key := c.path("key")
	if !validKey(key) || in.Key != key || !textOK(in.Title, 64) || (in.TitleEn != "" && !textOK(in.TitleEn, 96)) || in.Position < 0 || in.Position > 99999 || in.Revision < 0 {
		return p.Menu{}, bad("menu")
	}
	registered := c.s.definition().Menus
	spec, component := slices.IndexFunc(registered, func(m p.Menu) bool { return m.Key == key }), slices.IndexFunc(registered, func(m p.Menu) bool { return m.Component == in.Component })
	// 绑定的页面组件和权限来自应用注册表。不能把任意 URL、脚本或更低权限写成菜单。
	if spec >= 0 {
		m := registered[spec]
		if m.Path != in.Path || m.Component != in.Component || (!in.Enabled || in.Parent != m.Parent) && c.s.definition().protectedMenus()[key] {
			return p.Menu{}, bad("protected_route")
		}
		in.Permission = m.Permission
	} else if in.Component == "" {
		if in.Path != "" {
			return p.Menu{}, bad("path")
		}
		in.Permission = "session"
	} else {
		if component < 0 || len(in.Path) > 144 || !pathPattern.MatchString(in.Path) || !strings.HasPrefix(in.Path, "/pages/") {
			return p.Menu{}, bad("route")
		}
		in.Permission = registered[component].Permission
	}
	return mutate(c, in, key, func(tx *sql.Tx) (p.Menu, error) {
		if e := checkParent(c, tx, "kit_menus", key, in.Parent, in.Enabled); e != nil {
			return p.Menu{}, e
		}
		// 页面和目录分开，避免把子页面挂到没有子导航的页面上。
		if in.Parent != "" || in.Component != "" {
			var blocked bool
			if e := tx.QueryRowContext(c.ctx(), `SELECT EXISTS(SELECT 1 FROM kit_menus WHERE "key"=? AND component<>'') OR (?<>'' AND EXISTS(SELECT 1 FROM kit_menus WHERE parent=?))`, in.Parent, in.Component, key).Scan(&blocked); e != nil {
				return p.Menu{}, e
			}
			if blocked {
				return p.Menu{}, bad("parent/component")
			}
		}
		if in.Path != "" {
			var used bool
			if e := tx.QueryRowContext(c.ctx(), `SELECT EXISTS(SELECT 1 FROM kit_menus WHERE path=? AND "key"<>?)`, in.Path, key).Scan(&used); e != nil {
				return p.Menu{}, e
			}
			if used {
				return p.Menu{}, fail(409, "duplicate_path", "此页面地址已被使用，请换一个地址")
			}
		}
		var res sql.Result
		var e error
		if in.Revision == 0 {
			res, e = insertMenu(c.ctx(), tx, in)
		} else {
			res, e = tx.ExecContext(c.ctx(), `UPDATE kit_menus SET parent=nullif(?,''),title=?,title_en=?,path=?,component=?,permission=?,position=?,enabled=CASE WHEN ? THEN 1 ELSE 0 END,revision=revision+1 WHERE "key"=? AND revision=?`, in.Parent, in.Title, in.TitleEn, in.Path, in.Component, in.Permission, in.Position, in.Enabled, key, in.Revision)
		}
		if err := revisionUpdated(res, e); err != nil {
			return p.Menu{}, err
		}
		return menuRow(tx.QueryRowContext(c.ctx(), "SELECT "+menuFields+` FROM kit_menus WHERE "key"=?`, key))
	})
}
func handleDeleteMenu(c *request, in p.Revision) (p.Empty, error) {
	key := c.path("key")
	if slices.ContainsFunc(c.s.definition().Menus, func(v p.Menu) bool { return v.Key == key }) {
		return p.Empty{}, denied
	}
	return mutate(c, in, key, func(tx *sql.Tx) (p.Empty, error) {
		var used bool
		if err := tx.QueryRowContext(c.ctx(), "SELECT EXISTS(SELECT 1 FROM kit_menus WHERE parent=?)", key).Scan(&used); err != nil {
			return p.Empty{}, err
		}
		if used {
			return p.Empty{}, identity.ErrRevision
		}
		return p.Empty{}, identity.Updated(tx.ExecContext(c.ctx(), `DELETE FROM kit_menus WHERE "key"=? AND revision=?`, key, in.Revision))
	})
}
func (s *Server) menuActive(m p.Menu) bool {
	key := moduleByComponent[m.Component]
	if plugin, ok := strings.CutPrefix(m.Component, "plugin."); ok && !s.embedded {
		return s.cfg.active[plugin]
	}
	return s.embedded || key == "" || s.cfg.active[key]
}
