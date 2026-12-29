package codegen

import "strings"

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
	out, err := PluginPreview(key, title)
	if err != nil {
		return Result{}, err
	}
	if _, err = p.read("server/internal/assembly/assembly.go"); err != nil {
		return Result{}, errProject
	}
	if _, err = p.installFiles(key, out.Files[len(out.Files)-1].Path, []string{"server/internal/plugins", "web/src/plugins"}, out.Files); err != nil {
		return Result{}, err
	}
	return out, nil
}
