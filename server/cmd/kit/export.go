package main

import (
	"errors"
	"flag"

	"github.com/Awuqing/YiSurKit/server/internal/project"
)

func exportProject(args []string) error {
	f := flag.NewFlagSet("export", flag.ContinueOnError)
	root := f.String("source", ".", "YiSurKit 源码根目录")
	out := f.String("out", "", "尚不存在的新项目路径，父目录需要已存在")
	preset := f.String("preset", "system", "项目类型 minimal / service / system")
	profile := f.String("modules", "", profileHelp)
	module := f.String("module", "example.org/app", "新项目 Go 模块名")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("请使用 -source -out -preset -module -modules 指定参数")
	}
	return project.ExportProfile(*root, *out, *preset, *module, *profile)
}
