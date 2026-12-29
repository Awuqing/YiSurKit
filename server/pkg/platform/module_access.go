package platform

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

// ModuleAccess 可由宿主从已核验的授权结果映射，也可由部署环境指定。
// 不接受来自前端的产品、版本或套餐选择。不配置时沿用原有装配和角色权限。
type ModuleAccess struct {
	Product string         `json:"product"`
	Edition string         `json:"edition"`
	Plan    string         `json:"plan"`
	Bundles []ModuleBundle `json:"bundles"`
}
type ModuleBundle struct {
	Product string   `json:"product"`
	Edition string   `json:"edition"`
	Plan    string   `json:"plan"`
	Modules []string `json:"modules"`
	ByRole  []string `json:"byRole,omitempty"`
}

func (cfg *Config) resolveModuleAccess() error {
	a := cfg.ModuleAccess
	if a == nil {
		return nil
	}
	if !textOK(a.Product, 64) || !textOK(a.Edition, 64) || !textOK(a.Plan, 64) {
		return errors.New("请指定产品、版本和套餐")
	}
	var bundle *ModuleBundle
	for i, v := range a.Bundles {
		if v.Product == a.Product && v.Edition == a.Edition && v.Plan == a.Plan {
			if bundle != nil {
				return errors.New("当前产品、版本和套餐匹配了多个模块清单")
			}
			bundle = &a.Bundles[i]
		}
	}
	if bundle == nil || bundle.Modules == nil {
		return errors.New("未找到当前产品、版本和套餐的模块清单")
	}
	catalog := map[string][]string{}
	for _, m := range moduleSpecs {
		if !m.PlatformOnly {
			catalog[m.Key] = m.Dependencies
		}
	}
	for _, pl := range cfg.Plugins {
		catalog[pl.Key] = pluginDependencies(pl)
	}
	cfg.entitled = map[string]bool{}
	cfg.gates = map[string]string{}
	for _, key := range bundle.Modules {
		if _, ok := catalog[key]; !ok || cfg.entitled[key] {
			return fmt.Errorf("套餐中的模块未知或重复 %s", key)
		}
		cfg.entitled[key] = true
	}
	for _, key := range bundle.Modules {
		for _, dep := range catalog[key] {
			if !cfg.entitled[dep] {
				return fmt.Errorf("套餐中的模块 %s 需要授权依赖 %s", key, dep)
			}
		}
	}
	for _, key := range bundle.ByRole {
		// 对具体业务模块追加入口权限，不影响认证、系统防护、回调或后台调度。
		if !cfg.entitled[key] || cfg.gates[key] != "" || !slices.Contains([]string{"articles", "tickets", "payments", "workflow", "exchange", "designer"}, key) && !slices.ContainsFunc(cfg.Plugins, func(pl Plugin) bool { return pl.Key == key }) {
			return fmt.Errorf("此套餐无法为模块 %s 设置额外的角色权限", key)
		}
		cfg.gates[key] = "kit.module." + key
	}
	if cfg.Modules == nil {
		cfg.Modules = append([]string{}, bundle.Modules...)
		slices.Sort(cfg.Modules)
	}
	for _, key := range cfg.Modules {
		if !cfg.entitled[key] {
			return fmt.Errorf("模块未获得当前套餐授权 %s", key)
		}
	}
	cfg.offer = &p.ModuleOffer{Product: a.Product, Edition: a.Edition, Plan: a.Plan}
	return nil
}
func (cfg *Config) moduleInfo(v p.ModuleInfo) p.ModuleInfo {
	v.Restricted = cfg.entitled != nil && !cfg.entitled[v.Key] && v.Key != "tenants"
	v.RoleGate = cfg.gates[v.Key]
	return v
}
func (c *request) canEnterModule(key string) bool {
	gate := c.s.cfg.gates[key]
	return gate == "" || c.actor.Allowed(gate)
}
func (c *request) moduleOperationAllowed() bool {
	if len(c.s.cfg.gates) == 0 {
		return true
	}
	if path, ok := strings.CutPrefix(c.op.Path, "/v1/plugins/"); ok {
		key, _, _ := strings.Cut(path, "/")
		return c.canEnterModule(key)
	}
	if c.op.Name == "DesignerEvents" {
		return c.canEnterModule("designer")
	}
	return c.canEnterModule(moduleByOp[c.op.Name])
}
func (c *request) menuActive(m p.Menu) bool {
	if !c.s.menuActive(m) {
		return false
	}
	if key, ok := strings.CutPrefix(m.Component, "plugin."); ok {
		return c.canEnterModule(key)
	}
	return c.canEnterModule(moduleByComponent[m.Component])
}
