package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/secret"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func init() {
	registerModule(moduleSpec{Key: "designer", Title: "表单与报表", Description: "设计表单和报表，按权限发布并查看结果", Permissions: []p.Permission{{Key: "designer.build", Name: "创建和发布自己的表单与报表"}}, Menus: []p.Menu{
		moduleMenu("designer", "kit_business", "表单与报表", "Forms & reports", "session", 65),
		moduleMenu("workbench", "kit_business", "我的工作台", "Workbench", "session", 5),
	}, Routes: []route{
		endpoint("DesignerCatalog", "GET", "/designer", "session", "我的设计、已开放内容及数据源", designerCatalog),
		endpoint("DesignerPreview", "POST", "/designer/preview", "designer.build", "预览表单与当前范围的实时统计", designerPreview),
		endpoint("DesignerColumns", "GET", "/designer/columns", "designer.build", "读取授权数据源字段", designerColumns),
		endpoint("DesignerGet", "GET", "/designer/docs/{key}", "session", "读取可见字段、草稿或历史版本", designerGet),
		endpoint("DesignerSave", "PUT", "/designer/docs/{key}", "designer.build", "保存草稿或发布新版本", designerSave),
		endpoint("DesignerChange", "POST", "/designer/docs/{key}/action", "designer.build", "停用应用或恢复草稿", designerChange),
		endpoint("DesignerVersions", "GET", "/designer/docs/{key}/versions", "designer.build", "查看本人的发布历史", designerVersions),
		endpoint("DesignerSubmit", "POST", "/designer/docs/{key}/entries", "session", "校验并提交表单", designerSubmit),
		endpoint("DesignerEntries", "GET", "/designer/docs/{key}/entries", "session", "查看权限范围内的提交", designerEntries),
		endpoint("DesignerReport", "GET", "/designer/docs/{key}/report", "session", "按访问者数据范围汇总报表", designerReport),
		endpoint("DesignerExport", "POST", "/designer/docs/{key}/export", "session", "导出当前权限范围内的数据", designerExport),
		endpoint("DesignerSubscribe", "PUT", "/designer/docs/{key}/subscription", "session", "订阅或取消个人定时报表", designerSubscribe),
		endpoint("DesignerFavorites", "PUT", "/designer/favorites", "session", "设置个人常用表单和报表", designerFavorites),
		endpoint("DesignerHome", "GET", "/designer/home", "session", "查看个人或角色的工作台布局", designerHome),
		endpoint("DesignerHomeSave", "PUT", "/designer/home", "session", "维护个人布局或管理角色默认工作台", designerHomeSave),
	}, Setup: setupDesigner, Worker: runDesigner})
}

const designerTables = `CREATE TABLE kit_designer_docs(
 doc_key VARCHAR(64) PRIMARY KEY,author_id VARCHAR(128) NOT NULL,draft_body TEXT NOT NULL,
 revision BIGINT NOT NULL,version_id BIGINT NOT NULL,enabled INTEGER NOT NULL,modified_at BIGINT NOT NULL
);
CREATE INDEX kit_designer_author ON kit_designer_docs(author_id);
CREATE TABLE kit_designer_versions(
 doc_key VARCHAR(64) NOT NULL,version_id BIGINT NOT NULL,title VARCHAR(128) NOT NULL,body TEXT NOT NULL,
 created_at BIGINT NOT NULL,PRIMARY KEY(doc_key,version_id),FOREIGN KEY(doc_key) REFERENCES kit_designer_docs(doc_key)
);
CREATE TABLE kit_designer_entries(
 id VARCHAR(64) PRIMARY KEY,doc_key VARCHAR(64) NOT NULL,version_id BIGINT NOT NULL,owner_id VARCHAR(128) NOT NULL,
 sealed_data TEXT NOT NULL,created_at BIGINT NOT NULL,
 FOREIGN KEY(doc_key,version_id) REFERENCES kit_designer_versions(doc_key,version_id)
);
CREATE INDEX kit_designer_history ON kit_designer_entries(doc_key,owner_id,created_at);
CREATE TABLE kit_designer_subscriptions(
 doc_key VARCHAR(64) NOT NULL,user_id VARCHAR(128) NOT NULL,minutes_n INTEGER NOT NULL,next_at BIGINT NOT NULL,
 PRIMARY KEY(doc_key,user_id),FOREIGN KEY(doc_key) REFERENCES kit_designer_docs(doc_key)
);
CREATE INDEX kit_designer_due ON kit_designer_subscriptions(next_at);
CREATE TABLE kit_designer_favorites(user_id VARCHAR(128) PRIMARY KEY,shortcuts TEXT NOT NULL);`

// 只索引文件引用，不复制表单值。空的 file_id 标识本次未选附件，也已完成核对。
const designerAttachmentSchema = `CREATE TABLE kit_designer_attachments(
 entry_id VARCHAR(64) NOT NULL, field_key VARCHAR(64) NOT NULL, file_id VARCHAR(128), sealed_size INTEGER NOT NULL,
 PRIMARY KEY(entry_id,field_key), FOREIGN KEY(entry_id) REFERENCES kit_designer_entries(id),
 FOREIGN KEY(file_id) REFERENCES kit_files(id)
);
CREATE INDEX kit_designer_asset ON kit_designer_attachments(file_id,entry_id);`

func setupDesigner(ctx context.Context, s *Server) error {
	box, e := secret.New(s.auth.Secret, "designer")
	if e != nil {
		return e
	}
	schema := designerTables
	if storage.DialectFor(s.db) == storage.MySQL {
		for _, field := range []string{"draft_body", "body", "sealed_data"} {
			schema = strings.ReplaceAll(schema, field+" TEXT", field+" MEDIUMTEXT")
		}
	}
	if e = migrateModule(ctx, s, "designer", schema, designerHomeSchema, designerAttachmentSchema, designerScheduleSchema); e != nil {
		return e
	}
	s.modules["designer"] = box
	registerDesignFeed(s)
	return nil
}

type design struct {
	author      string
	enabled     bool
	draft, live p.DesignerDocument
	modified    int64
}

const designerSelect = `SELECT d.author_id,d.enabled,d.draft_body,COALESCE(v.body,''),d.modified_at FROM kit_designer_docs d
 LEFT JOIN kit_designer_versions v ON v.doc_key=d.doc_key AND v.version_id=d.version_id`

func scanDesign(row scanner) (v design, e error) {
	var draft, live string
	if e = row.Scan(&v.author, &v.enabled, &draft, &live, &v.modified); e != nil {
		return
	}
	e = json.Unmarshal([]byte(draft), &v.draft)
	if e == nil && live != "" {
		e = json.Unmarshal([]byte(live), &v.live)
	}
	return
}
func readDesign(ctx context.Context, db reader, key string) (design, error) {
	return scanDesign(db.QueryRowContext(ctx, designerSelect+" WHERE d.doc_key=?", key))
}
func (c *request) editsDesign(d design) bool {
	return d.author == c.session.User.ID && c.allowed("designer.build")
}
func (c *request) designRole(roles []string) bool {
	return slices.Contains(roles, "*") || slices.Contains(roles, c.session.Role.Key)
}
func (c *request) canViewDesign(d design) bool {
	return d.enabled && d.live.Version > 0 && (c.editsDesign(d) || c.designRole(d.live.Viewers))
}
func (c *request) canSubmitDesign(d design) bool {
	return c.canViewDesign(d) && d.live.Kind == "form" && (c.editsDesign(d) || c.designRole(d.live.Submitters))
}
func (c *request) canExportDesign(d design) bool {
	return c.canViewDesign(d) && (c.editsDesign(d) || c.designRole(d.live.Exporters))
}
func (c *request) canSubscribeDesign(d design) bool {
	if !c.s.cfg.active["messages"] || !c.canEnterModule("messages") || !c.canEnterModule("designer") || !c.canViewDesign(d) || d.live.Kind != "report" {
		return false
	}
	data := false
	for _, chart := range d.live.Charts {
		if chart.Kind == "note" {
			continue
		}
		data = true
		if key, ok := strings.CutPrefix(chart.Source, "generated:"); ok {
			if _, _, _, err := c.designReporter(key); err != nil {
				return false
			}
		}
	}
	return data
}

func designerCatalog(c *request, _ p.Empty) (out p.DesignerCatalog, err error) {
	out.Items = []p.DesignerItem{}
	out.Roles = []p.DesignerOption{}
	out.Favorites = []string{}
	out.Sources = []p.DesignerSource{}
	ctx := c.ctx()
	docs, e := storage.List(ctx, c.s.db, designerSelect+" WHERE d.enabled=1 OR d.author_id=? ORDER BY d.modified_at DESC,d.doc_key", []any{c.session.User.ID}, scanDesign)
	if e != nil {
		return out, e
	}
	var saved string
	err = c.s.db.QueryRowContext(ctx, "SELECT shortcuts FROM kit_designer_favorites WHERE user_id=?", c.session.User.ID).Scan(&saved)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	var fav []string
	if saved != "" {
		if err = json.Unmarshal([]byte(saved), &fav); err != nil {
			return out, err
		}
	}
	subscriptions, err := designSubscriptions(ctx, c.s.db, c.session.User.ID)
	if err != nil {
		return out, err
	}
	if c.s.cfg.active["messages"] && c.canEnterModule("messages") {
		options, err := c.s.designerReminders(ctx, c.s.db, c.session.User.ID)
		if err != nil {
			return out, err
		}
		out.Reminders, out.Timezone = options.channels, options.preferences.Timezone
	}
	visible := map[string]bool{}
	for _, d := range docs {
		edit := c.editsDesign(d)
		if !edit && !c.canViewDesign(d) {
			continue
		}
		v, state := d.live, "published"
		if edit {
			v = d.draft
			switch {
			case v.Version == 0:
				state = "draft"
			case !d.enabled:
				state = "disabled"
			case d.live.Revision != d.draft.Revision:
				state = "changed"
			}
		}
		item := p.DesignerItem{Key: v.Key, Title: v.Title, Kind: v.Kind, State: state, Revision: v.Revision, Version: v.Version, Modified: d.modified, CanEdit: edit, CanSubmit: c.canSubmitDesign(d), CanExport: c.canExportDesign(d), CanSubscribe: c.canSubscribeDesign(d)}
		if schedule, ok := subscriptions[item.Key]; ok {
			item.Subscription, item.NextAt, item.Minutes = &schedule.settings, schedule.next, schedule.settings.Minutes
			item.Retrying = schedule.retrying
		}
		out.Items = append(out.Items, item)
		visible[v.Key] = true
		if c.allowed("designer.build") && d.enabled && d.live.Kind == "form" {
			out.Sources = append(out.Sources, p.DesignerSource{Key: "form:" + d.live.Key, Title: d.live.Title})
		}
	}
	for _, k := range fav {
		if visible[k] {
			out.Favorites = append(out.Favorites, k)
		}
	}
	if !c.allowed("designer.build") {
		return out, nil
	}
	out.Roles, err = storage.List(ctx, c.s.db, `SELECT "key",name FROM kit_roles ORDER BY "key"`, nil, scanDesignOption)
	if err != nil {
		return out, err
	}
	for _, r := range []struct{ permission, key, title string }{{"users.read", "users", "用户资料"}, {"units.read", "units", "部门树"}, {"files", "files", "文件清单"}} {
		if c.allowed(r.permission) {
			out.Sources = append(out.Sources, p.DesignerSource{Key: r.key, Title: r.title})
		}
	}
	if c.allowed("settings.read") {
		keys, e := storage.List(ctx, c.s.db, `SELECT "key" FROM kit_config WHERE kind='dictionary' ORDER BY "key"`, nil, scanOxsID)
		if e != nil {
			return out, e
		}
		for _, key := range keys {
			out.Sources = append(out.Sources, p.DesignerSource{Key: "dictionary:" + key, Title: key})
		}
	}
	if c.s.sourceStore() != nil && c.allowed("datasources.read") {
		sets, e := storage.List(ctx, c.s.db, selectSources+" ORDER BY d.set_key", nil, scanSource)
		if e != nil {
			return out, e
		}
		for _, v := range sets {
			if spec, ok := c.sourceAccess(v, "designer"); ok {
				out.Sources = append(out.Sources, p.DesignerSource{Key: "dataset:" + spec.set.Key, Title: spec.set.Title})
			}
		}
	}
	for _, m := range c.s.definition().Menus {
		if strings.HasPrefix(m.Component, "generated.") && c.allowed(m.Component+".read") {
			out.Sources = append(out.Sources, p.DesignerSource{Key: "generated:" + strings.TrimPrefix(m.Component, "generated."), Title: m.Title})
		}
	}
	return out, nil
}
func scanDesignOption(r scanner) (v p.DesignerOption, e error) {
	e = r.Scan(&v.Value, &v.Label)
	return
}
func historicalDesign(ctx context.Context, db reader, key string, version int64) (out p.DesignerDocument, err error) {
	var raw string
	err = db.QueryRowContext(ctx, "SELECT body FROM kit_designer_versions WHERE doc_key=? AND version_id=?", key, version).Scan(&raw)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &out)
	}
	return
}
func designerGet(c *request, in p.DesignerQuery) (p.DesignerDocument, error) {
	d, e := readDesign(c.ctx(), c.s.db, c.path("key"))
	if e != nil {
		return p.DesignerDocument{}, e
	}
	if in.Draft || in.Version > 0 {
		if !c.editsDesign(d) {
			return p.DesignerDocument{}, denied
		}
		if in.Version > 0 {
			return historicalDesign(c.ctx(), c.s.db, d.draft.Key, in.Version)
		}
		return d.draft, nil
	}
	if !c.canViewDesign(d) {
		return p.DesignerDocument{}, denied
	}
	return c.runtimeDesign(d, true)
}
func designerSave(c *request, in p.DesignerSave) (p.DesignerDocument, error) {
	doc := in.Document
	if doc.Key != c.path("key") {
		return p.DesignerDocument{}, bad("key")
	}
	if e := c.validateDesign(doc, in.Publish); e != nil {
		return p.DesignerDocument{}, e
	}
	result, err := mutate(c, nil, doc.Key, func(tx *sql.Tx) (p.DesignerDocument, error) {
		ctx := c.ctx()
		current, e := readDesign(ctx, tx, doc.Key)
		fresh := errors.Is(e, sql.ErrNoRows)
		if e != nil && !fresh {
			return doc, e
		}
		if !fresh && (!c.editsDesign(current) || current.draft.Kind != doc.Kind) {
			return doc, denied
		}
		if current.draft.Revision != doc.Revision || current.draft.Version != doc.Version {
			return doc, conflict
		}
		if fresh {
			var total int
			if e = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM kit_designer_docs").Scan(&total); e != nil {
				return doc, e
			}
			if total >= 256 {
				return doc, limited
			}
		}
		doc.Revision++
		enabled := current.enabled
		if in.Publish {
			doc.Version++
			enabled = true
		}
		body := encoded(doc)
		if fresh {
			_, e = tx.ExecContext(ctx, `INSERT INTO kit_designer_docs(doc_key,author_id,draft_body,revision,version_id,enabled,modified_at) VALUES(?,?,?,?,?,CASE WHEN ? THEN 1 ELSE 0 END,?)`, doc.Key, c.session.User.ID, body, doc.Revision, doc.Version, enabled, c.now())
		} else {
			e = revisionUpdated(tx.ExecContext(ctx, "UPDATE kit_designer_docs SET draft_body=?,revision=?,version_id=?,enabled=CASE WHEN ? THEN 1 ELSE 0 END,modified_at=? WHERE doc_key=? AND revision=?", body, doc.Revision, doc.Version, enabled, c.now(), doc.Key, current.draft.Revision))
		}
		if e != nil {
			return doc, e
		}
		if in.Publish {
			_, e = tx.ExecContext(ctx, "INSERT INTO kit_designer_versions(doc_key,version_id,title,body,created_at) VALUES(?,?,?,?,?)", doc.Key, doc.Version, doc.Title, body, c.now())
			if e == nil {
				e = identity.Audit(ctx, tx, c.session.User.ID, "DesignerPublish", doc.Key, c.id, c.now())
			}
		}
		return doc, e
	})
	if err == nil && in.Publish {
		c.s.signalDesign(doc.Key)
	}
	return result, err
}
func designerChange(c *request, in p.DesignerChange) (p.DesignerDocument, error) {
	key := c.path("key")
	result, err := mutate(c, nil, key, func(tx *sql.Tx) (p.DesignerDocument, error) {
		ctx := c.ctx()
		d, err := readDesign(ctx, tx, key)
		if err != nil {
			return d.draft, err
		}
		if !c.editsDesign(d) {
			return d.draft, denied
		}
		if d.draft.Revision != in.Revision {
			return d.draft, conflict
		}
		doc := d.draft
		switch in.Action {
		case "disable":
			if !d.enabled {
				return doc, conflict
			}
			d.enabled = false
			if err = c.s.cancelDesignReminders(ctx, tx, key, ""); err != nil {
				return doc, err
			}
			if _, err = tx.ExecContext(ctx, "DELETE FROM kit_designer_subscriptions WHERE doc_key=?", key); err != nil {
				return doc, err
			}
		case "restore":
			doc, err = historicalDesign(ctx, tx, key, in.Version)
			if err != nil {
				return doc, err
			}
			doc.Version = d.draft.Version
		default:
			return doc, bad("action")
		}
		doc.Revision = d.draft.Revision + 1
		err = revisionUpdated(tx.ExecContext(ctx, "UPDATE kit_designer_docs SET enabled=CASE WHEN ? THEN 1 ELSE 0 END,draft_body=?,revision=?,modified_at=? WHERE doc_key=? AND revision=?", d.enabled, encoded(doc), doc.Revision, c.now(), key, in.Revision))
		return doc, err
	})
	if err == nil && in.Action == "disable" {
		c.s.signalDesign(key)
	}
	return result, err
}
func designerVersions(c *request, in p.Page) (out p.DesignerVersions, err error) {
	d, e := readDesign(c.ctx(), c.s.db, c.path("key"))
	if e != nil {
		return out, e
	}
	if !c.editsDesign(d) {
		return out, denied
	}
	out.Items, out.Total, err = page(c, in, "SELECT version_id,title,created_at FROM kit_designer_versions WHERE doc_key=? ORDER BY version_id DESC", []any{d.draft.Key}, func(row scanner) (v p.DesignerVersion, e error) {
		e = row.Scan(&v.Version, &v.Title, &v.CreatedAt)
		return
	})
	return
}
func designerFavorites(c *request, in p.DesignerFavorites) (p.Empty, error) {
	if len(in.Keys) > 30 {
		return p.Empty{}, bad("keys")
	}
	return mutate(c, nil, c.session.User.ID, func(tx *sql.Tx) (p.Empty, error) {
		seen := map[string]bool{}
		for _, key := range in.Keys {
			d, e := readDesign(c.ctx(), tx, key)
			if e != nil {
				return p.Empty{}, e
			}
			if seen[key] || !c.canViewDesign(d) && !c.editsDesign(d) {
				return p.Empty{}, denied
			}
			seen[key] = true
		}
		if _, e := tx.ExecContext(c.ctx(), "DELETE FROM kit_designer_favorites WHERE user_id=?", c.session.User.ID); e != nil {
			return p.Empty{}, e
		}
		_, e := tx.ExecContext(c.ctx(), "INSERT INTO kit_designer_favorites(user_id,shortcuts) VALUES(?,?)", c.session.User.ID, encoded(in.Keys))
		return p.Empty{}, e
	})
}

func designerPreview(c *request, in p.DesignerDocument) (out p.DesignerRendered, err error) {
	if err = c.validateDesign(in, true); err != nil {
		return out, err
	}
	d := design{author: c.session.User.ID, enabled: true, draft: in, live: in}
	out.Document, err = c.runtimeDesign(d, true)
	if err == nil && in.Kind == "report" {
		out.Report, err = c.designReport(in, false)
	}
	return
}
