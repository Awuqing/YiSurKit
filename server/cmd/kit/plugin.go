package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"slices"

	"github.com/Awuqing/YiSurKit/server/internal/assembly"
	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	"github.com/Awuqing/YiSurKit/server/pkg/platform"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func newPlugin(args []string) error {
	f := flag.NewFlagSet("plugin", flag.ContinueOnError)
	root := f.String("project", ".", "当前系统的源码根目录")
	key := f.String("key", "", "模块标识，例如 work_notes")
	title := f.String("title", "", "显示名称")
	detach := f.Bool("detach", false, "卸载插件注册，保留源码和数据")
	attach := f.Bool("attach", false, "重新接入已卸载的插件")
	preview := f.Bool("preview", false, "只显示文件、接口和权限")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || *key == "" || *detach && *attach || (*detach || *attach) && (*title != "" || *preview) {
		return errors.New("请使用 -key 指定插件，卸载或重新接入时只选择 -detach 或 -attach")
	}
	if !*detach && !*attach && *title == "" {
		return errors.New("请提供 -key 和 -title")
	}
	_, catalog, err := platform.ModulePlan("core", assembly.Plugins)
	if err != nil {
		return err
	}
	if *detach || *attach {
		if *detach {
			if !slices.ContainsFunc(catalog, func(v p.ModuleInfo) bool { return v.Key == *key && v.Plugin }) {
				return errors.New("请使用已编入该插件的项目命令进行卸载")
			}
			for _, v := range catalog {
				if slices.Contains(v.Dependencies, *key) {
					return fmt.Errorf("模块 %s 仍依赖该插件", v.Key)
				}
			}
		}
		project, e := codegen.OpenProject(*root)
		if e != nil {
			return e
		}
		if e = project.LinkPlugin(*key, *attach); e != nil {
			return e
		}
		fmt.Println("注册已更新，保留前后端源码和数据。重新构建并启动后生效。")
		return nil
	}
	if slices.ContainsFunc(catalog, func(v p.ModuleInfo) bool { return v.Key == *key }) || *key == "tenants" {
		return errors.New("此模块标识已被占用")
	}
	var result codegen.Result
	if *preview {
		result, err = codegen.PluginPreview(*key, *title)
	} else {
		project, e := codegen.OpenProject(*root)
		if e != nil {
			return e
		}
		result, err = project.InstallPlugin(*key, *title)
	}
	if errors.Is(err, fs.ErrExist) {
		return errors.New("目标文件或目录已存在，未覆盖已有模块")
	}
	if err != nil {
		return err
	}
	for _, file := range result.Files {
		fmt.Println(file.Path)
	}
	fmt.Println("GET / PUT", result.Route)
	fmt.Println("权限", result.Permissions)
	if !*preview {
		fmt.Println("重新构建前后端后生效。已指定模块列表时，请加入", *key)
	}
	return nil
}
