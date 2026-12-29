package codegen

import (
	"errors"
	"strings"
)

// PluginPreview 是一个可直接编译的业务模块，前后端共同使用经过校验的标识。
// 插件和表驱动的生成模块有独立目录，不会被表结构更新覆盖。
func PluginPreview(key, title string) (Result, error) {
	if !validModule(key) || key == "core" || key == "all" {
		return Result{}, invalid("invalid_name", "key", "请输入 1 到 40 位小写字母和数字，单词之间用下划线分隔")
	}
	if !validLabel(title, 32) {
		return Result{}, invalid("invalid_title", "title", "请输入 1 到 32 个字符的模块名称")
	}
	id := camel(key)
	m := model{Spec: Spec{Name: key, Title: title}, Package: strings.ToUpper(id[:1]) + id[1:], Table: "plugin_" + key + "_notes", Path: "/plugins/" + key, Route: "/v1/plugins/" + key + "/note"}
	out := Result{Route: m.Route, Permissions: []string{key + ".read", key + ".write"}}
	for _, v := range []struct{ template, path string }{
		{"plugin.go", "server/internal/plugins/" + key + "/plugin.go"},
		{"plugin.tsx", "web/src/plugins/" + key + "/index.tsx"},
		{"plugin_register.go", "server/internal/assembly/plugin_" + key + ".go"},
	} {
		body, err := render(v.template, m)
		if err != nil {
			return Result{}, err
		}
		out.Files = append(out.Files, SourceFile{Path: v.path, Content: body})
	}
	return out, nil
}

func (p *Project) InstallPlugin(key, title string) (Result, error) {
	out, _, err := p.StagePlugin(key, title)
	return out, err
}

// StagePlugin 在与安装操作共用的事务失败时允许调用方撤回原样生成的文件。
func (p *Project) StagePlugin(key, title string) (Result, func() error, error) {
	out, err := PluginPreview(key, title)
	if err != nil {
		return Result{}, nil, err
	}
	if _, err = p.read("server/internal/assembly/assembly.go"); err != nil {
		return Result{}, nil, errProject
	}
	undo, err := p.installFiles(key, out.Files[len(out.Files)-1].Path, []string{"server/internal/plugins", "web/src/plugins"}, out.Files)
	if err != nil {
		return Result{}, nil, err
	}
	return out, undo, nil
}

// LinkPlugin 只允许切换生成器原样输出的注册文件。业务源码和数据均保留。
func (p *Project) LinkPlugin(key string, enable bool) error {
	spec, err := PluginPreview(key, "插件")
	if err != nil {
		return err
	}
	projectMu.Lock()
	if p.check() != nil {
		projectMu.Unlock()
		return errProject
	}
	entry := spec.Files[len(spec.Files)-1]
	prior, next := entry.Content, "package assembly\n\n// kit plugin -attach -key "+key+"\n"
	if enable {
		prior, next = next, prior
	}
	finish, err := func() (func(bool) error, error) {
		defer projectMu.Unlock()
		if _, e := p.read("server/internal/assembly/assembly.go"); e != nil {
			return nil, errProject
		}
		for _, f := range spec.Files[:2] {
			if info, e := p.stat(f.Path); e != nil || !info.Mode().IsRegular() {
				return nil, errProject
			}
		}
		if !enable {
			raw, e := p.read(startupPath)
			if e != nil {
				return nil, e
			}
			for _, v := range strings.Split(string(raw), ",") {
				if strings.TrimSpace(v) == key {
					return nil, errors.New("请先从项目默认启动清单中移除此插件")
				}
			}
		}
		info, e := p.stat(entry.Path)
		if e != nil {
			return nil, errProject
		}
		raw, e := p.read(entry.Path)
		if e != nil || string(raw) != prior {
			return nil, errChanged
		}
		return p.publishEdits([]sourceEdit{{FileDelta: FileDelta{Path: entry.Path}, info: info, prior: prior, merged: next}})
	}()
	if err != nil {
		return err
	}
	return finish(true)
}
