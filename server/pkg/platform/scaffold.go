package platform

import (
	"database/sql"
	"errors"
	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"io/fs"
	"slices"
)

func scaffoldPlugin(c *request, in p.ScaffoldRequest) (out p.ScaffoldFiles, err error) {
	s := c.s
	if s.dev == nil || !c.allowed("owner") || c.isBearer {
		return out, denied
	}
	if in.Key == "tenants" || slices.ContainsFunc(s.moduleInventory(), func(m p.ModuleInfo) bool { return m.Key == in.Key }) {
		return out, fail(409, "plugin_exists", "该标识已被占用")
	}
	preview, e := codegen.PluginPreview(in.Key, in.Title)
	if e != nil {
		return out, fail(400, "invalid_plugin", "请检查插件标识和名称")
	}
	out.Route, out.Permissions = preview.Route, preview.Permissions
	for _, f := range preview.Files {
		out.Files = append(out.Files, f.Path)
	}
	if in.Preview {
		return out, nil
	}
	s.dev.mu.Lock()
	defer s.dev.mu.Unlock()
	var undo func() error
	committed := false
	defer func() {
		if undo != nil && !committed && undo() != nil {
			err = fail(409, "project_changed", "项目已被修改，请检查刚创建的文件")
		}
	}()
	out, err = mutate(c, in, "plugin."+in.Key, func(*sql.Tx) (p.ScaffoldFiles, error) {
		_, undo, e = s.cfg.Project.StagePlugin(in.Key, in.Title)
		if errors.Is(e, fs.ErrExist) {
			return p.ScaffoldFiles{}, fail(409, "plugin_exists", "目标文件已存在，已保留原文件")
		}
		if e != nil {
			return p.ScaffoldFiles{}, fail(409, "project_changed", "无法写入项目，请检查目录和写入权限")
		}
		return out, nil
	})
	committed = err == nil
	return
}
