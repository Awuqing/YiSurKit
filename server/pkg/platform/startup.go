package platform

import (
	"database/sql"
	"strings"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func (s *Server) moduleInventory() []p.ModuleInfo {
	items := s.moduleList(false)
	for _, v := range s.cfg.Plugins {
		items = append(items, pluginInfo(v, s.cfg.active[v.Key]))
	}
	for i, m := range items {
		if !m.Plugin {
			for _, spec := range moduleSpecs {
				if spec.Key == m.Key {
					m.Description = spec.Description
					break
				}
			}
		}
		items[i] = s.cfg.moduleInfo(m)
	}
	return items
}

func startupModules(c *request, _ p.Empty) (out p.StartupModules, err error) {
	s := c.s
	out.Items = s.moduleInventory()
	out.Offer = s.cfg.offer
	out.Active = ModuleProfile(s.cfg.Modules)
	if s.dev == nil {
		return
	}
	out.Project = true
	s.dev.mu.Lock()
	defer s.dev.mu.Unlock()
	profile, fingerprint, e := s.cfg.Project.StartupProfile()
	if e != nil {
		return
	}
	keys, _, e := ModulePlanFor(profile, s.cfg.Plugins, s.cfg.ModuleAccess)
	if e == nil {
		out.Defaults = &p.ModuleDefaults{Profile: ModuleProfile(keys), Fingerprint: fingerprint}
	}
	return
}

func setStartupModules(c *request, in p.ModuleDefaults) (out p.ModuleDefaults, err error) {
	s := c.s
	if s.dev == nil || !c.allowed("owner") {
		return out, denied
	}
	keys, _, e := ModulePlanFor(in.Profile, s.cfg.Plugins, s.cfg.ModuleAccess)
	if e != nil || strings.TrimSpace(in.Profile) == "" {
		return out, fail(400, "invalid_modules", "模块或依赖不可用，请检查当前编入的模块和版本")
	}
	profile := ModuleProfile(keys)
	s.dev.mu.Lock()
	defer s.dev.mu.Unlock()
	var finish func(bool) error
	committed := false
	defer func() {
		if finish != nil && finish(committed) != nil {
			err = fail(409, "project_changed", "项目文件有并发改动，请检查模块清单和同目录的备份")
		}
	}()
	out, err = mutate(c, in, "assembly.modules", func(*sql.Tx) (p.ModuleDefaults, error) {
		fingerprint, done, writeErr := s.cfg.Project.SetStartupProfile(profile, in.Fingerprint)
		if writeErr != nil {
			return p.ModuleDefaults{}, fail(409, "startup_changed", "默认模块已变更或不可写，请重新打开并核对项目清单")
		}
		finish = done
		return p.ModuleDefaults{Profile: profile, Fingerprint: fingerprint}, nil
	})
	committed = err == nil
	return
}
