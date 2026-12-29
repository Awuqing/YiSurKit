package platform

import (
	"database/sql"
	"fmt"
	"slices"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func TestFieldHint(t *testing.T) {
	err := bad("permissions/scope").(*failure)
	if err.field != "permissions/scope" || err.message != "请检查所选权限和数据范围是否匹配" {
		t.Fatal("需将用户提示和接口字段分开")
	}
}

func TestMenuBranches(t *testing.T) {
	f := start(t)
	c := f.admin
	all := must(c.Menus(ctx))
	if !slices.Contains(all.Protected, "kit_access") || !slices.Contains(all.Protected, "menus") {
		t.Fatal("菜单配置入口的父目录未受保护")
	}
	for _, item := range all.Items {
		if item.Key == "kit_access" {
			item.Enabled = false
			if _, err := c.SaveMenu(ctx, item.Key, item); err == nil {
				t.Fatal("不能停用菜单编辑入口的父目录")
			}
		}
	}
	var parent string
	for n := 1; n <= 16; n++ {
		key := fmt.Sprintf("node%d", n)
		must(c.SaveMenu(ctx, key, p.Menu{Key: key, Parent: parent, Title: key, Enabled: true}))
		parent = key
	}
	if _, e := c.SaveMenu(ctx, "level17", p.Menu{Key: "level17", Parent: parent, Title: "过深", Enabled: true}); e == nil {
		t.Fatal("最大深度应为 16 层")
	}
	group := must(c.SaveMenu(ctx, "branch", p.Menu{Key: "branch", Title: "工具", Enabled: true}))
	must(c.SaveMenu(ctx, "records", p.Menu{Key: "records", Parent: group.Key, Component: "audit", Path: "/pages/work/audit", Title: "记录", Enabled: true}))
	group.Parent = "node15"
	if _, e := c.SaveMenu(ctx, group.Key, group); e == nil {
		t.Fatal("移动分支时遗漏后代深度")
	}
	group.Parent = "node14"
	must(c.SaveMenu(ctx, group.Key, group))
	view := must(c.Session(ctx)).Menus
	if !slices.ContainsFunc(view, func(m p.Menu) bool { return m.Key == "records" }) {
		t.Fatal("第 16 层未显示")
	}
	member, _ := f.login("19900000007")
	for _, m := range must(member.Session(ctx)).Menus {
		if m.Key == "node1" || m.Key == "branch" || m.Key == "records" {
			t.Fatal("向无权用户显示了空分组或受限页面")
		}
	}
}
func TestSyncMenuPreferences(t *testing.T) {
	f := start(t)
	db := f.app.db
	// 旧版平铺的默认菜单，管理员只改过其中一个。
	if _, err := db.ExecContext(ctx, "UPDATE kit_menus SET parent=NULL WHERE key IN ('users','files')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE kit_menus SET title='共享文件',enabled=0,revision=2,position=81 WHERE key='files'"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := storage.Write(ctx, db, func(tx *sql.Tx) error { return f.app.cfg.Definition.sync(ctx, tx) }); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range must(f.admin.Menus(ctx)).Items {
		switch m.Key {
		case "users":
			if m.Parent != "kit_access" || m.Revision != 2 {
				t.Fatal("未自定义的条目应只迁移一次")
			}
		case "files":
			if m.Parent != "" || m.Title != "共享文件" || m.Position != 81 || m.Enabled || m.Revision != 2 {
				t.Fatal("重启覆盖自定义菜单")
			}
		}
	}
}
