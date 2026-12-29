package platform

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const designerHomeSchema = `CREATE TABLE kit_designer_home(
 audience VARCHAR(16) NOT NULL, subject_key VARCHAR(128) NOT NULL, revision BIGINT NOT NULL,
 widgets TEXT NOT NULL, PRIMARY KEY(audience,subject_key)
);`

// 布局只保存已登记的对象标识和纯文本。打开时按当前账号重建可见清单，
// 不从角色模板或创建者会话沿用地址、查询权限或统计结果。
func (c *request) homeOptions(db reader, role string) (p.DesignerHome, error) {
	out := p.DesignerHome{Roles: []p.DesignerOption{}, Widgets: []p.DesignerWidget{}, Choices: []p.DesignerHomeChoice{}}
	ctx := c.ctx()
	if role != "" && (!c.session.Owner || !validKey(role)) {
		return out, denied
	}
	if c.session.Owner {
		var err error
		out.Roles, err = storage.List(ctx, db, `SELECT "key",name FROM kit_roles ORDER BY "key"`, nil, scanDesignOption)
		if err != nil {
			return out, err
		}
		if role != "" && !slices.ContainsFunc(out.Roles, func(v p.DesignerOption) bool { return v.Value == role }) {
			return out, bad("role")
		}
	}
	menus, err := visibleMenus(ctx, db, c.allowed, c.menuActive)
	if err != nil {
		return out, err
	}
	designer := false
	for _, m := range menus {
		if m.Component == "designer" {
			designer = true
		}
		if m.Component != "" && m.Component != "workbench" {
			out.Choices = append(out.Choices, p.DesignerHomeChoice{Kind: "menu", Key: m.Key, Title: m.Title})
		}
	}
	if !designer {
		return out, nil
	}
	docs, err := storage.List(ctx, db, designerSelect+" WHERE d.enabled=1 ORDER BY d.doc_key", nil, scanDesign)
	if err != nil {
		return out, err
	}
	for _, d := range docs {
		if !c.canViewDesign(d) {
			continue
		}
		doc := d.live
		out.Choices = append(out.Choices, p.DesignerHomeChoice{Kind: doc.Kind, Key: doc.Key, Title: doc.Title})
		for _, chart := range doc.Charts {
			out.Choices = append(out.Choices, p.DesignerHomeChoice{Kind: "chart", Key: doc.Key, Chart: chart.Key, Title: doc.Title + " · " + chart.Title})
		}
	}
	return out, nil
}

func validDesignNote(note string, limit int) bool {
	return strings.TrimSpace(note) != "" && utf8.RuneCountInString(note) <= limit && !strings.ContainsRune(note, 0)
}
func validWidget(v p.DesignerWidget, choices []p.DesignerHomeChoice) bool {
	if v.Width < 1 || v.Width > 3 {
		return false
	}
	if v.Kind == "note" {
		return v.Key == "" && v.Chart == "" && validDesignNote(v.Note, 300)
	}
	return v.Note == "" && slices.ContainsFunc(choices, func(o p.DesignerHomeChoice) bool { return o.Kind == v.Kind && o.Key == v.Key && o.Chart == v.Chart })
}
func (c *request) homeSubject(role string) (string, string) {
	if role != "" {
		return "role", role
	}
	return "user", c.session.User.ID
}

const readHome = `SELECT revision,widgets FROM kit_designer_home WHERE audience=? AND subject_key=?`

func designerHome(c *request, in p.DesignerHomeQuery) (p.DesignerHome, error) {
	out, err := c.homeOptions(c.s.db, in.Role)
	if err != nil {
		return out, err
	}
	kind, key := c.homeSubject(in.Role)
	var raw string
	err = c.s.db.QueryRowContext(c.ctx(), readHome, kind, key).Scan(&out.Revision, &raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if kind == "user" && raw == "" {
		var rev int64
		err = c.s.db.QueryRowContext(c.ctx(), readHome, "role", c.session.Role.Key).Scan(&rev, &raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		out.Inherited = raw != ""
	}
	if raw == "" {
		// 第一次打开提供当前已授权的常用页面，可按需更换。
		if kind == "user" {
			for _, v := range out.Choices {
				if v.Kind == "menu" {
					out.Widgets = append(out.Widgets, p.DesignerWidget{Kind: v.Kind, Key: v.Key, Width: 1})
				}
				if len(out.Widgets) == 3 {
					break
				}
			}
		}
		return out, nil
	}
	var list []p.DesignerWidget
	if err = json.Unmarshal([]byte(raw), &list); err != nil {
		return out, err
	}
	for _, v := range list {
		if validWidget(v, out.Choices) {
			out.Widgets = append(out.Widgets, v)
		}
	}
	return out, nil
}

func designerHomeSave(c *request, in p.DesignerHomeChange) (p.Empty, error) {
	if len(in.Widgets) > 16 || in.Revision < 0 || in.Reset && len(in.Widgets) != 0 {
		return p.Empty{}, bad("widgets")
	}
	kind, key := c.homeSubject(in.Role)
	return mutate(c, nil, kind+"/"+key, func(tx *sql.Tx) (p.Empty, error) {
		ctx := c.ctx()
		opts, err := c.homeOptions(tx, in.Role)
		if err != nil {
			return p.Empty{}, err
		}
		var rev int64
		var raw string
		err = tx.QueryRowContext(ctx, readHome, kind, key).Scan(&rev, &raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return p.Empty{}, err
		}
		if rev != in.Revision {
			return p.Empty{}, conflict
		}
		reports, seen := map[string]bool{}, map[string]bool{}
		for _, v := range in.Widgets {
			if !validWidget(v, opts.Choices) {
				return p.Empty{}, denied
			}
			if v.Kind == "chart" {
				reports[v.Key] = true
			}
			slot := v.Kind + "/" + v.Key + "/" + v.Chart
			if v.Kind != "note" && seen[slot] || len(reports) > 6 {
				return p.Empty{}, bad("widgets")
			}
			seen[slot] = true
		}
		raw = encoded(in.Widgets)
		// 重置保留修订号，避免旧页面在重置后覆盖新选择。
		if in.Reset {
			raw = ""
		}
		if rev == 0 {
			_, err = tx.ExecContext(ctx, `INSERT INTO kit_designer_home(audience,subject_key,revision,widgets) VALUES(?,?,1,?)`, kind, key, raw)
		} else {
			err = revisionUpdated(tx.ExecContext(ctx, `UPDATE kit_designer_home SET widgets=?,revision=revision+1 WHERE audience=? AND subject_key=? AND revision=?`, raw, kind, key, rev))
		}
		return p.Empty{}, err
	})
}
