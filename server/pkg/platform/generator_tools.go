package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerModule(moduleSpec{Key: "generator_tools", Title: "增量生成与模板", Description: "维护生成模板，对照差异更新已有功能", Routes: []route{
		endpoint("GeneratorDialect", "POST", "/generator/dialect", "owner", "预览指定数据库建表脚本", generatorDialect),
		endpoint("GeneratorSource", "GET", "/generator/modules/{key}", "owner", "载入本机模块定义", generatorSource),
		endpoint("GeneratorCompare", "POST", "/generator/compare", "owner", "比较生成文件及手写区冲突", generatorCompare),
		endpoint("GeneratorRevise", "POST", "/generator/revise", "owner", "更新已核对的本机生成文件", generatorRevise),
		endpoint("GeneratorHistory", "GET", "/generator/modules/{key}/history", "owner", "查看模块生成版本", generatorHistory),
		endpoint("GeneratorPatterns", "GET", "/generator/patterns", "owner", "列出本机生成模板", generatorPatterns),
		endpoint("GeneratorPatternVersions", "GET", "/generator/patterns/{key}", "owner", "查看生成模板版本", generatorPatternVersions),
		endpoint("GeneratorPatternSave", "PUT", "/generator/patterns/{key}", "owner", "保存结构化生成模板", generatorPatternSave),
		endpoint("GeneratorCompose", "POST", "/generator/patterns/{key}/compose", "owner", "应用模板版本与文本参数", generatorCompose),
	}, Setup: func(ctx context.Context, s *Server) error {
		if s.dev == nil {
			return nil
		}
		return migrateModule(ctx, s, "generator_tools", generatorTables)
	}})
}

const generatorTables = `CREATE TABLE kit_generation_history(
 module_key VARCHAR(64) NOT NULL,revision BIGINT NOT NULL,actor_id VARCHAR(128) NOT NULL,
 settings TEXT NOT NULL,created_at BIGINT NOT NULL,PRIMARY KEY(module_key,revision)
);
CREATE TABLE kit_generation_templates(
 template_key VARCHAR(64) NOT NULL,revision BIGINT NOT NULL,actor_id VARCHAR(128) NOT NULL,
 settings TEXT NOT NULL,created_at BIGINT NOT NULL,PRIMARY KEY(template_key,revision)
);`

type developmentMount struct {
	current atomic.Pointer[http.ServeMux]
	allow   func(*http.Request, string) bool
	spec    codegen.Spec
}

func editableExtension(spec codegen.Spec) (Extension, *developmentMount) {
	slot := &developmentMount{spec: spec}
	ext := liveExtension(spec)
	ext.Register = func(mux *http.ServeMux, db *sql.DB, allow func(*http.Request, string) bool) error {
		slot.allow = allow
		sub := http.NewServeMux()
		if err := codegen.Register(sub, db, spec, allow, Scope, GeneratedRelated); err != nil {
			return err
		}
		slot.current.Store(sub)
		path := "/v1" + ext.Path
		dispatch := func(w http.ResponseWriter, r *http.Request) { slot.current.Load().ServeHTTP(w, r) }
		mux.HandleFunc(path, dispatch)
		mux.HandleFunc(path+"/", dispatch)
		return nil
	}
	return ext, slot
}

func (c *request) generatorTools() bool {
	return c.s.dev != nil && c.s.cfg.active["generator_tools"] && c.allowed("owner") && c.allowed("generator")
}

var projectChanged = fail(409, "project_changed", "项目文件已变更、被手工修改或缺失，请刷新比较结果并核对受影响的文件")

func (c *request) localSource(key string) (p.GeneratorSource, error) {
	var out p.GeneratorSource
	if !c.generatorTools() {
		return out, denied
	}
	spec, e := c.s.cfg.Project.Model(key)
	if e != nil {
		return out, projectChanged
	}
	if e = c.allowBinding(spec); e != nil {
		return out, e
	}
	slot := c.s.dev.mounts[key]
	if slot != nil && encoded(slot.spec) != encoded(spec) {
		return out, projectChanged
	}
	if !slices.ContainsFunc(c.s.dev.extensions, func(ext Extension) bool {
		return ext.Key == key && ext.Component == "generated."+key && ext.Global == (spec.Table != "")
	}) {
		return out, projectChanged
	}
	return p.GeneratorSource{Spec: spec, Compiled: slot == nil}, nil
}
func generatorSource(c *request, _ p.Empty) (p.GeneratorSource, error) {
	if !c.generatorTools() {
		return p.GeneratorSource{}, denied
	}
	c.s.dev.mu.Lock()
	defer c.s.dev.mu.Unlock()
	return c.localSource(c.path("key"))
}
func (c *request) compareModule(in p.Spec) (p.ModuleDiff, error) {
	if e := c.allowBinding(in); e != nil {
		return p.ModuleDiff{}, e
	}
	diff, e := c.s.cfg.Project.Compare(in)
	if e == nil {
		if check := c.checkRelations(diff.Spec); check != nil {
			return diff, check
		}
	}
	var check *codegen.ValidationError
	if e != nil && !errors.As(e, &check) {
		return diff, projectChanged
	}
	return diff, e
}
func generatorCompare(c *request, in p.Spec) (p.ModuleDiff, error) {
	if !c.generatorTools() {
		return p.ModuleDiff{}, denied
	}
	c.s.dev.mu.Lock()
	defer c.s.dev.mu.Unlock()
	if _, e := c.localSource(in.Name); e != nil {
		return p.ModuleDiff{}, e
	}
	return c.compareModule(in)
}

func recordGeneration(c *request, tx *sql.Tx, spec codegen.Spec, action string, paths []string, grants []p.ModuleGrant) error {
	if c.s.dev == nil || !c.s.cfg.active["generator_tools"] {
		return nil
	}
	var revision int64
	if e := tx.QueryRowContext(c.ctx(), "SELECT COALESCE(MAX(revision),0) FROM kit_generation_history WHERE module_key=?", spec.Name).Scan(&revision); e != nil {
		return e
	}
	event := p.GeneratorEvent{Spec: spec, Action: action, Revision: revision + 1, Paths: paths, Grants: grants, CreatedAt: c.now()}
	raw := encoded(event)
	if len(raw) > 60000 {
		return bad("history")
	}
	_, e := tx.ExecContext(c.ctx(), "INSERT INTO kit_generation_history(module_key,revision,actor_id,settings,created_at) VALUES(?,?,?,?,?)", spec.Name, event.Revision, c.session.User.ID, raw, event.CreatedAt)
	return e
}
func generatorHistory(c *request, in p.Page) (out p.GeneratorHistory, e error) {
	if !c.generatorTools() {
		return out, denied
	}
	key := c.path("key")
	if !validKey(key) {
		return out, bad("key")
	}
	c.s.dev.mu.Lock()
	defer c.s.dev.mu.Unlock()
	if _, e = c.localSource(key); e != nil {
		return out, e
	}
	out.Items, out.Total, e = page(c, in, "SELECT settings FROM kit_generation_history WHERE module_key=? ORDER BY revision DESC", []any{key}, func(row scanner) (v p.GeneratorEvent, e error) {
		var raw string
		if e = row.Scan(&raw); e == nil {
			e = json.Unmarshal([]byte(raw), &v)
			if allowed := c.s.cfg.InspectTables; v.Spec.Table != "" && len(allowed) > 0 && !slices.Contains(allowed, v.Spec.Table) {
				e = denied
			}
		}
		return
	})
	return
}
func applyModuleGrants(c *request, tx *sql.Tx, roles []p.Role) error {
	for _, role := range roles {
		if e := revisionUpdated(tx.ExecContext(c.ctx(), `UPDATE kit_roles SET permissions=?,revision=revision+1 WHERE "key"=? AND revision=?`, encoded(role.Permissions), role.Key, role.Revision)); e != nil {
			return e
		}
		if _, e := tx.ExecContext(c.ctx(), "DELETE FROM sessions WHERE user_id IN(SELECT id FROM kit_accounts WHERE role=?)", role.Key); e != nil {
			return e
		}
	}
	return nil
}

func generatorRevise(c *request, in p.GeneratorRevision) (out p.ModuleReceipt, err error) {
	if !c.generatorTools() {
		return out, denied
	}
	s, dev := c.s, c.s.dev
	dev.mu.Lock()
	defer dev.mu.Unlock()
	if err = c.authenticate(s.db); err != nil {
		return out, err
	}
	prior, e := c.localSource(in.Spec.Name)
	if e != nil {
		return out, e
	}
	diff, e := c.compareModule(in.Spec)
	if e != nil {
		return out, e
	}
	if diff.Fingerprint != in.Fingerprint {
		return out, projectChanged
	}
	spec := diff.Spec
	ext := liveExtension(spec)
	req := p.ModuleRequest{Spec: spec, Grants: in.Grants}
	if _, e = c.moduleTargets(s.db, req, ext, true); e != nil {
		return out, e
	}
	idx := slices.IndexFunc(dev.extensions, func(v Extension) bool { return v.Key == spec.Name })
	if idx < 0 {
		return out, projectChanged
	}
	next := slices.Clone(dev.extensions)
	next[idx] = ext
	definition, e := dev.base.withDefaults(next)
	if e != nil {
		return out, moduleExists
	}
	_, finish, e := s.cfg.Project.Revise(spec, in.Fingerprint, in.Paths)
	if e != nil {
		var check *codegen.ValidationError
		if errors.As(e, &check) {
			return out, e
		}
		return out, projectChanged
	}
	committed := false
	defer func() {
		if finish(committed) != nil {
			err = fail(409, "project_changed", "并发编辑影响了文件恢复或备份回收，请检查模块目录中的 .kit-previous 文件")
		}
	}()
	if e = storage.WithSchemaLock(c.ctx(), s.db, func() error { return ext.Migrate(c.ctx(), s.db) }); e != nil {
		return out, fail(409, "module_schema", "增量迁移失败，请检查字段、迁移记录及表结构")
	}
	slot := dev.mounts[spec.Name]
	sub := http.NewServeMux()
	if slot != nil {
		if e = ext.Register(sub, s.db, slot.allow); e != nil {
			return out, projectChanged
		}
	}
	out, err = mutate(c, nil, spec.Name, func(tx *sql.Tx) (p.ModuleReceipt, error) {
		var receipt p.ModuleReceipt
		roles, e := c.moduleTargets(tx, req, ext, true)
		if e != nil {
			return receipt, e
		}
		old := prior.Spec
		if old.Parent != spec.Parent || old.Title != spec.Title {
			// 不覆盖在菜单管理中独立编辑的标题和归属目录。
			if e = revisionUpdated(tx.ExecContext(c.ctx(), `UPDATE kit_menus SET title=?,title_en=?,parent=nullif(?,''),revision=revision+1 WHERE "key"=? AND title=? AND COALESCE(parent,'')=?`, spec.Title, spec.Title, spec.Parent, "ext_"+spec.Name, old.Title, old.Parent)); e != nil {
				return receipt, fail(409, "folder_changed", "菜单已独立调整，请先核对目录和标题")
			}
		}
		if e = definition.sync(c.ctx(), tx); e != nil {
			return receipt, e
		}
		if e = applyModuleGrants(c, tx, roles); e != nil {
			return receipt, e
		}
		if e = recordGeneration(c, tx, spec, "revise", in.Paths, in.Grants); e != nil {
			return receipt, e
		}
		return p.ModuleReceipt{Path: ext.Path, Route: "/v1" + ext.Path, Permissions: ext.Permissions, Rebuild: prior.Compiled}, nil
	})
	if err != nil {
		return out, err
	}
	committed = true
	if slot != nil {
		slot.spec = spec
		slot.current.Store(sub)
	}
	dev.extensions = next
	dev.active.Store(&definition)
	return out, nil
}

func scanGeneratorPattern(row scanner) (v p.GeneratorPattern, e error) {
	var raw string
	if e = row.Scan(&raw); e == nil {
		e = json.Unmarshal([]byte(raw), &v)
	}
	return
}
func generatorPatterns(c *request, _ p.Empty) (out p.GeneratorPatterns, e error) {
	if !c.generatorTools() {
		return out, denied
	}
	out.Items, e = storage.List(c.ctx(), c.s.db, `SELECT t.settings FROM kit_generation_templates t JOIN (SELECT template_key,MAX(revision) AS revision FROM kit_generation_templates GROUP BY template_key) v ON t.template_key=v.template_key AND t.revision=v.revision ORDER BY t.template_key`, nil, scanGeneratorPattern)
	return
}
func generatorPatternVersions(c *request, _ p.Empty) (out p.GeneratorPatterns, e error) {
	if !c.generatorTools() {
		return out, denied
	}
	out.Items, e = storage.List(c.ctx(), c.s.db, `SELECT settings FROM kit_generation_templates WHERE template_key=? ORDER BY revision DESC LIMIT 50`, []any{c.path("key")}, scanGeneratorPattern)
	return
}

// 模板只输出已验证的字段、常量和纯文本说明。绝不从请求编译 Go 模板或可执行源码。
func composePattern(pattern p.GeneratorPattern, in p.GeneratorCompose) (p.Spec, error) {
	model := pattern.Spec
	model.Name, model.Title = in.Name, in.Title
	model.Note = ""
	model.Constants = nil
	if e := codegen.Validate(model); e != nil {
		return model, e
	}
	if len(pattern.Arguments) > 12 || len(in.Arguments) > 12 || len(pattern.Body) > 3072 {
		return model, bad("arguments")
	}
	params := map[string]string{"module": in.Name, "title": in.Title, "route": "/v1/generated/" + in.Name}
	for _, arg := range pattern.Arguments {
		if !validKey(arg.Key) || params[arg.Key] != "" || !textOK(arg.Value, 120) {
			return model, bad("arguments")
		}
		params[arg.Key] = arg.Value
	}
	seen := map[string]bool{}
	for _, arg := range in.Arguments {
		if seen[arg.Key] || arg.Key == "module" || arg.Key == "title" || arg.Key == "route" || params[arg.Key] == "" || !textOK(arg.Value, 120) {
			return model, bad("arguments")
		}
		seen[arg.Key] = true
		params[arg.Key] = arg.Value
	}
	// 是否生成公开常量由已保存的版本决定，调用方只能替换值。
	for _, arg := range pattern.Arguments {
		if arg.Constant {
			model.Constants = append(model.Constants, codegen.TemplateConstant{Key: arg.Key, Value: params[arg.Key]})
		}
	}
	rest := pattern.Body
	var note strings.Builder
	for {
		text, tail, ok := strings.Cut(rest, "{{")
		if strings.Contains(text, "}}") {
			return model, bad("body")
		}
		note.WriteString(text)
		if !ok {
			break
		}
		k, next, found := strings.Cut(tail, "}}")
		if !found || params[k] == "" {
			return model, bad("body")
		}
		note.WriteString(params[k])
		if note.Len() > 4096 {
			return model, bad("body")
		}
		rest = next
	}
	model.Note = note.String()
	return model, codegen.Validate(model)
}

func generatorPatternSave(c *request, in p.GeneratorPattern) (p.GeneratorPattern, error) {
	if !c.generatorTools() {
		return in, denied
	}
	if !validKey(in.Key) || in.Key != c.path("key") || !textOK(in.Title, 60) || !textOK(in.Category, 40) || in.Revision < 0 {
		return in, bad("template")
	}
	in.Spec.BaseFields, in.Spec.Table, in.Spec.Parent, in.Spec.Note = 0, "", "", ""
	in.Spec.Relations = nil
	in.Spec.Constants = nil
	if _, e := composePattern(in, p.GeneratorCompose{Name: in.Spec.Name, Title: in.Spec.Title}); e != nil {
		return in, e
	}
	return mutate(c, nil, in.Key, func(tx *sql.Tx) (p.GeneratorPattern, error) {
		var revision int64
		if e := tx.QueryRowContext(c.ctx(), "SELECT COALESCE(MAX(revision),0) FROM kit_generation_templates WHERE template_key=?", in.Key).Scan(&revision); e != nil {
			return in, e
		}
		if in.Revision != revision {
			return in, conflict
		}
		if revision == 0 {
			var count int
			if e := tx.QueryRowContext(c.ctx(), "SELECT COUNT(*) FROM kit_generation_templates WHERE revision=1").Scan(&count); e != nil {
				return in, e
			}
			if count >= 64 {
				return in, limited
			}
		}
		in.Revision++
		raw := encoded(in)
		if len(raw) > 48000 {
			return in, bad("template")
		}
		_, e := tx.ExecContext(c.ctx(), "INSERT INTO kit_generation_templates(template_key,revision,actor_id,settings,created_at) VALUES(?,?,?,?,?)", in.Key, in.Revision, c.session.User.ID, raw, c.now())
		return in, e
	})
}
func generatorCompose(c *request, in p.GeneratorCompose) (p.Spec, error) {
	if !c.generatorTools() {
		return p.Spec{}, denied
	}
	pattern, e := scanGeneratorPattern(c.s.db.QueryRowContext(c.ctx(), "SELECT settings FROM kit_generation_templates WHERE template_key=? AND revision=?", c.path("key"), in.Revision))
	if e != nil {
		return p.Spec{}, e
	}
	return composePattern(pattern, in)
}

func generatorDialect(c *request, in p.GeneratorDialectRequest) (p.SourceFile, error) {
	if !c.generatorTools() {
		return p.SourceFile{}, denied
	}
	return codegen.DialectSQL(in.Spec, in.Driver)
}
