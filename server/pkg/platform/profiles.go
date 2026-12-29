package platform

import (
	"fmt"
	"slices"
	"strings"

	"golang.org/x/mod/semver"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func pluginDependencies(pl Plugin) []string {
	keys := append([]string{}, pl.Requires...)
	if len(pl.Resources) > 0 {
		keys = append(keys, "organization")
	}
	if len(pl.Events) > 0 || len(pl.Listeners) > 0 {
		keys = append(keys, "events")
	}
	if len(pl.Templates) > 0 {
		keys = append(keys, "messages")
	}
	for k := range pl.Compatible {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}
func compatibleVersion(have, want string) bool {
	h, w := "v"+strings.TrimPrefix(have, "v"), "v"+strings.TrimPrefix(want, "v")
	if !semver.IsValid(h) || !semver.IsValid(w) || semver.Compare(h, w) < 0 {
		return false
	}
	if semver.Major(w) == "v0" {
		return semver.MajorMinor(h) == semver.MajorMinor(w)
	}
	return semver.Major(h) == semver.Major(w)
}
func pluginInfo(v Plugin, enabled bool) p.ModuleInfo {
	return p.ModuleInfo{Plugin: true, Description: v.Description, Key: v.Key, Name: v.Title, Version: v.Version, Dependencies: pluginDependencies(v), Enabled: enabled, Routes: len(v.APIs)}
}

// ModulePlan 在打开数据库之前解析单系统的模块配置。命令行自动补齐依赖，
// 代码直接传 Config.Modules 时保持严格校验，避免静默放开宿主没有授权的能力。
func ModulePlan(profile string, plugins []Plugin) ([]string, []p.ModuleInfo, error) {
	return ModulePlanFor(profile, plugins, nil)
}

// ModulePlanFor 先计算依赖，再按部署授权校验。显式选择未授权模块时返回错误。
func ModulePlanFor(profile string, plugins []Plugin, access *ModuleAccess) ([]string, []p.ModuleInfo, error) {
	index := map[string][]string{}
	var list []p.ModuleInfo
	for _, m := range moduleSpecs {
		if m.PlatformOnly {
			continue
		}
		list = append(list, p.ModuleInfo{Description: m.Description, Key: m.Key, Name: m.Title, Version: m.Version, Dependencies: append([]string{}, m.Dependencies...), Routes: len(m.Routes)})
		index[m.Key] = m.Dependencies
	}
	for _, pl := range plugins {
		v := pluginInfo(pl, false)
		list = append(list, v)
		index[pl.Key] = v.Dependencies
	}
	cfg := Config{Mode: Single, Plugins: plugins, ModuleAccess: access}
	switch strings.TrimSpace(profile) {
	case "", "all":
	case "core":
		cfg.Modules = []string{}
	default:
		seen := map[string]bool{}
		queue := strings.Split(profile, ",")
		for len(queue) > 0 {
			k := strings.TrimSpace(queue[0])
			queue = queue[1:]
			if seen[k] {
				continue
			}
			deps, ok := index[k]
			if k == "" || !ok {
				return nil, nil, fmt.Errorf("模块标识无效 %q，请用 kit modules 查看可用项", k)
			}
			seen[k] = true
			cfg.Modules = append(cfg.Modules, k)
			queue = append(queue, deps...)
		}
		slices.Sort(cfg.Modules)
	}
	if err := cfg.enableModules(); err != nil {
		return nil, nil, err
	}
	for i, v := range list {
		list[i] = cfg.moduleInfo(v)
		list[i].Enabled = cfg.active[v.Key]
	}
	return cfg.Modules, list, nil
}

// ModuleProfile 将解析后的模块列表写回可直接启动的配置，保留 nil 和空切片的区别。
func ModuleProfile(keys []string) string {
	if keys == nil {
		return "all"
	}
	if len(keys) == 0 {
		return "core"
	}
	return strings.Join(keys, ",")
}
