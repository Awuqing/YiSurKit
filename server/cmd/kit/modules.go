package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/Awuqing/YiSurKit/server/internal/assembly"
	"github.com/Awuqing/YiSurKit/server/pkg/platform"
)

const profileHelp = "core 基础后台，all 全部可选模块，或逗号分隔的标识，自动补齐依赖"

func moduleAccess() (*platform.ModuleAccess, error) {
	raw := env("MODULE_ACCESS")
	if raw == "" {
		return nil, nil
	}
	var access platform.ModuleAccess
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&access) != nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("请检查 YISURKIT_MODULE_ACCESS 中的产品、版本、套餐与模块清单")
	}
	return &access, nil
}
func listModules(args []string) error {
	f := flag.NewFlagSet("modules", flag.ContinueOnError)
	profile := f.String("modules", assembly.Default(), profileHelp)
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("请使用 -modules 指定模块")
	}
	access, err := moduleAccess()
	if err != nil {
		return err
	}
	keys, items, err := platform.ModulePlanFor(*profile, assembly.Plugins, access)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "状态\t标识\t版本\t名称\t依赖")
	for _, v := range items {
		state := "关闭"
		if v.Restricted {
			state = "未授权"
		} else if v.Enabled {
			state = "启用"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", state, v.Key, v.Version, v.Name, strings.Join(v.Dependencies, ","))
	}
	if err = w.Flush(); err != nil {
		return err
	}
	fmt.Println("YISURKIT_MODULES=" + platform.ModuleProfile(keys))
	return nil
}
