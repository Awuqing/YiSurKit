package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/secret"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

var designNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]{0,14})(\.[0-9]{1,6})?$`)

func designInvalid(msg string) error       { return fail(422, "designer_invalid", msg) }
func designNumeric(f p.DesignerField) bool { return f.Kind == "number" || f.Kind == "formula" }
func designSelect(f p.DesignerField) bool  { return f.Kind == "select" || f.Kind == "tree" }
func designDependencies(f p.DesignerField) []string {
	return []string{f.ShowIf, f.RequireIf, f.Left, f.Right, f.Parent}
}
func designDecimal(s string) (float64, bool) {
	n, e := strconv.ParseFloat(s, 64)
	return n, e == nil && designNumber.MatchString(s) && math.Abs(n) <= 999999999999999
}
func (c *request) validateDesign(doc p.DesignerDocument, publish bool) error {
	if len(encoded(doc)) > 128<<10 || len(doc.Fields) > 32 || len(doc.Charts) > 12 || doc.Revision < 0 || doc.Version < 0 || doc.Description != "" && !textOK(doc.Description, 480) {
		return designInvalid("请检查说明、字段或图表数量")
	}
	roles, e := storage.List(c.ctx(), c.s.db, `SELECT "key" FROM kit_roles`, nil, scanOxsID)
	if e != nil {
		return e
	}
	validRoles := func(list []string) bool {
		if len(list) > 64 {
			return false
		}
		for _, v := range list {
			if v != "*" && !slices.Contains(roles, v) {
				return false
			}
		}
		return true
	}
	if !validRoles(doc.Viewers) || !validRoles(doc.Submitters) || !validRoles(doc.Exporters) {
		return designInvalid("访问角色无效")
	}
	model := codegen.Spec{Name: doc.Key, Title: doc.Title}
	switch doc.Kind {
	case "form":
		if len(doc.Charts) > 0 || !slices.Contains([]string{"", "self", "role"}, doc.Scope) || publish && len(doc.Fields) == 0 {
			return designInvalid("请配置表单字段和数据范围")
		}
		seen := map[string]p.DesignerField{}
		for _, f := range doc.Fields {
			if f.Key == "submitted_at" || !slices.Contains([]string{"text", "textarea", "rich", "number", "date", "select", "tree", "file", "formula", "boolean"}, f.Kind) || f.Width < 0 || f.Width > 3 || f.Limit < 0 || f.Limit > 4096 || len(f.Options) > 200 || !validRoles(f.Readers) || !validRoles(f.Writers) || len(f.Hint) > 512 || len(f.Initial) > 4096 || len(f.Pattern) > 240 {
				return designInvalid("字段类型、长度或角色配置有误")
			}
			model.Fields = append(model.Fields, codegen.Field{Name: f.Key, Label: f.Label, Kind: "text", MaxLength: f.Limit})
			if !slices.Contains([]string{"", "phone", "email"}, f.Format) {
				return designInvalid("不支持的校验格式")
			}
			if f.Pattern != "" {
				if _, e := regexp.Compile("^(?:" + f.Pattern + ")$"); e != nil {
					return designInvalid("自定义校验须为有效的 Go 正则表达式")
				}
			}
			lo, a := designDecimal(f.Min)
			hi, b := designDecimal(f.Max)
			if f.Min != "" && !a || f.Max != "" && !b || a && b && lo > hi {
				return designInvalid("请核对数值范围")
			}
			for _, dep := range designDependencies(f) {
				if dep != "" && seen[dep].Key == "" {
					return designInvalid("联动和计算只能引用当前字段前面的字段")
				}
			}
			if f.Kind == "formula" {
				if publish && (!designNumeric(seen[f.Left]) || !designNumeric(seen[f.Right]) || !slices.Contains([]string{"+", "-", "*", "/"}, f.Operator)) {
					return designInvalid("计算字段须选择两个已有数值和运算符")
				}
			} else if f.Left != "" || f.Right != "" || f.Operator != "" {
				return designInvalid("非计算字段不能配置运算符")
			}
			if f.Kind == "file" && (!c.allowed("files") || f.Initial != "") {
				return designInvalid("附件需要文件权限，不能设置默认文件")
			}
			if !designSelect(f) && (f.Source != "" || len(f.Options) > 0 || f.Parent != "") {
				return designInvalid("只有选择字段可设置选项来源或级联")
			}
			if f.ParentKey != "" && (!designSelect(f) || f.Source == "" || f.Parent == "" && f.Kind != "tree" || len(f.ParentKey) > 96 || f.ParentKey == "id") {
				return designInvalid("只有来自数据源的树或级联选项可以指定上级关联列，请选择编号以外的字段")
			}
			if designSelect(f) && publish {
				if f.Parent != "" && !designSelect(seen[f.Parent]) {
					return designInvalid("级联上级应为选择字段")
				}
				if f.Source != "" {
					if f.Source == "form:"+doc.Key || len(f.Options) > 0 {
						return designInvalid("关联来源不能是当前表单或与静态选项混用")
					}
					dataset, e := c.designDataset(f.Source, false, false)
					if e != nil {
						return e
					}
					if !dataset.has(f.LabelKey) || !dataset.has("id") {
						return designInvalid("关联来源需要 id 列和可见的显示字段")
					}
					if !dataset.canLink(f) {
						return designInvalid(f.Label + " 需要选择可见的上级关联列")
					}
				} else {
					if len(f.Options) == 0 {
						return designInvalid("选择字段至少需要一个选项")
					}
					values := map[string]bool{}
					for _, o := range f.Options {
						if !textOK(o.Label, 100) || !textOK(o.Value, 100) || strings.TrimSpace(o.Value) != o.Value || values[o.Value] || o.Parent != "" && f.Parent == "" && (f.Kind != "tree" || !values[o.Parent]) {
							return designInvalid("选项值须唯一，树节点按父级在前排列")
						}
						if f.Parent != "" && o.Parent == "" {
							return designInvalid("级联选项须指定上级选项值")
						}
						values[o.Value] = true
					}
				}
			}
			seen[f.Key] = f
		}
	case "report":
		if len(doc.Fields) > 0 || publish && len(doc.Charts) == 0 {
			return designInvalid("请配置报表图表")
		}
		checked := map[string]designerDataset{}
		for _, v := range doc.Charts {
			model.Fields = append(model.Fields, codegen.Field{Name: v.Key, Label: v.Title, Kind: "text"})
			if !slices.Contains([]string{"bar", "line", "area", "pie", "scatter", "metric", "table", "note"}, v.Kind) || v.Width < 0 || v.Width > 3 || v.Height != 0 && (v.Height < 160 || v.Height > 600) || len(v.Equals) > 256 || len(v.Second) > 256 {
				return designInvalid("图表类型、高度或筛选值无效")
			}
			if v.Kind == "note" {
				if v.Source != "" || v.Field != "" || v.Aggregate != "" || v.Group != "" || v.Filter != "" || v.Equals != "" || v.Compare != "" || v.Second != "" || (publish || v.Body != "") && !validDesignNote(v.Body, 600) {
					return designInvalid("说明卡仅接受 600 字以内的纯文本")
				}
				continue
			}
			if v.Body != "" {
				return designInvalid("统计图表不接受自定义文本")
			}
			if !publish {
				continue
			}
			dataset, ok := checked[v.Source]
			if !ok {
				dataset, e = c.designDataset(v.Source, false, false)
				if e != nil {
					return e
				}
				checked[v.Source] = dataset
			}
			if _, e = checkChart(v, dataset); e != nil {
				return e
			}
		}
	default:
		return designInvalid("未知设计类型")
	}
	if len(model.Fields) == 0 {
		model.Fields = []codegen.Field{{Name: "placeholder", Label: "预览", Kind: "text"}}
	}
	if err := codegen.Validate(model); err != nil {
		return designInvalid(err.Error())
	}
	return nil
}

func (c *request) designFields(d design, doc p.DesignerDocument) []p.DesignerField {
	var out []p.DesignerField
	seen := map[string]bool{}
	for _, f := range doc.Fields {
		if !c.editsDesign(d) && len(f.Readers) > 0 && !c.designRole(f.Readers) {
			continue
		}
		if slices.ContainsFunc(designDependencies(f), func(k string) bool { return k != "" && !seen[k] }) {
			continue
		}
		f.ReadOnly = f.ReadOnly || f.Kind == "formula" || !c.editsDesign(d) && len(f.Writers) > 0 && !c.designRole(f.Writers)
		f.Readers, f.Writers = nil, nil
		out = append(out, f)
		seen[f.Key] = true
	}
	return out
}

// 旧表单按 parent、unit 顺序关联。显式选列后，不使用其他字段补空值。
func (d designerDataset) canLink(f p.DesignerField) bool {
	if f.ParentKey != "" {
		return d.has(f.ParentKey)
	}
	return f.Parent == "" || d.has("parent") || d.has("unit")
}

func (d designerDataset) optionParent(f p.DesignerField, row map[string]string) string {
	if f.ParentKey != "" {
		return row[f.ParentKey]
	}
	if (f.Kind == "tree" || f.Parent != "") && d.has("parent") && row["parent"] != "" {
		return row["parent"]
	}
	if f.Parent != "" && d.has("unit") {
		return row["unit"]
	}
	return ""
}

func (c *request) runtimeDesign(d design, resolve bool) (p.DesignerDocument, error) {
	doc := d.live
	doc.Viewers, doc.Submitters, doc.Exporters = nil, nil, nil
	doc.Fields = c.designFields(d, doc)
	cache := map[string]designerDataset{}
	if resolve {
		for i, f := range doc.Fields {
			if f.Source == "" {
				continue
			}
			dataset, ok := cache[f.Source]
			if !ok {
				var err error
				dataset, err = c.designDataset(f.Source, true, false)
				if err != nil {
					return p.DesignerDocument{}, err
				}
				cache[f.Source] = dataset
			}
			if !dataset.has(f.LabelKey) || !dataset.has("id") || !dataset.canLink(f) {
				return p.DesignerDocument{}, denied
			}
			if len(dataset.rows) > 1000 {
				return p.DesignerDocument{}, designInvalid("关联选项超过 1000 条，请使用更小的数据集")
			}
			seen := map[string]bool{}
			for _, item := range dataset.rows {
				label := item[f.LabelKey]
				if len(item["id"]) > 256 || strings.TrimSpace(item["id"]) == "" || seen[item["id"]] {
					return p.DesignerDocument{}, designInvalid("关联记录的 id 必须非空、唯一且不超过 256 字节")
				}
				seen[item["id"]] = true
				if label == "" {
					continue
				}
				parent := dataset.optionParent(f, item)
				if f.Parent != "" && parent == "" {
					continue
				}
				doc.Fields[i].Options = append(doc.Fields[i].Options, p.DesignerOption{Value: item["id"], Label: label, Parent: parent})
			}
		}
	}
	return doc, nil
}

func formula(f p.DesignerField, values map[string]string) (string, error) {
	a, ok := designDecimal(values[f.Left])
	b, present := designDecimal(values[f.Right])
	if !ok || !present {
		return "", nil
	}
	var v float64
	switch f.Operator {
	case "+":
		v = a + b
	case "-":
		v = a - b
	case "*":
		v = a * b
	case "/":
		if b == 0 {
			return "", designInvalid(f.Label + " 的除数不能为零")
		}
		v = a / b
	default:
		return "", bad("operator")
	}
	if math.IsNaN(v) || math.Abs(v) > 999999999999999 {
		return "", designInvalid(f.Label + " 的结果超出范围")
	}
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(v, 'f', 6, 64), "0"), "."), nil
}

func validateSubmission(doc p.DesignerDocument, input []p.DesignerValue) (map[string]string, error) {
	values := map[string]string{}
	raw := map[string]string{}
	if len(input) > 32 {
		return nil, bad("values")
	}
	for _, v := range input {
		if _, dup := raw[v.Key]; dup {
			return nil, bad("values")
		}
		raw[v.Key] = v.Value
	}
	for _, f := range doc.Fields {
		v, sent := raw[f.Key]
		delete(raw, f.Key)
		if f.ShowIf != "" && values[f.ShowIf] != f.ShowValue {
			if sent {
				return nil, denied
			}
			continue
		}
		if f.ReadOnly && sent {
			return nil, denied
		}
		if !sent {
			v = f.Initial
		}
		if f.Kind == "formula" {
			var err error
			v, err = formula(f, values)
			if err != nil {
				return nil, err
			}
		}
		if strings.TrimSpace(v) == "" {
			if f.Required || f.RequireIf != "" && values[f.RequireIf] == f.RequireValue {
				return nil, designInvalid("请填写" + f.Label)
			}
			continue
		}
		limit := f.Limit
		if limit == 0 {
			limit = 4096
		}
		ok := utf8.ValidString(v) && !strings.ContainsRune(v, 0) && utf8.RuneCountInString(v) <= limit
		if f.Pattern != "" {
			matched, err := regexp.MatchString("^(?:"+f.Pattern+")$", v)
			ok = ok && err == nil && matched
		}
		if f.Format == "email" {
			ok = ok && emailOK(v)
		}
		if f.Format == "phone" {
			ok = ok && identity.ValidPhone(v)
		}
		switch f.Kind {
		case "number", "formula":
			n, valid := designDecimal(v)
			ok = ok && valid
			if min, set := designDecimal(f.Min); set {
				ok = ok && n >= min
			}
			if max, set := designDecimal(f.Max); set {
				ok = ok && n <= max
			}
		case "boolean":
			ok = ok && (v == "true" || v == "false")
		case "date":
			_, e := time.Parse(time.DateOnly, v)
			ok = ok && e == nil
		case "select", "tree":
			ok = ok && slices.ContainsFunc(f.Options, func(o p.DesignerOption) bool {
				return v == o.Value && (f.Parent == "" || o.Parent != "" && o.Parent == values[f.Parent])
			})
		case "file":
			ok = ok && len(v) <= 64
		}
		if !ok {
			return nil, designInvalid(f.Label + " 不符合填写规则")
		}
		values[f.Key] = v
	}
	if len(raw) > 0 {
		return nil, denied
	}
	if len(values) == 0 || len(encoded(values)) > 32768 {
		return nil, designInvalid("提交不能为空且不得超过 32 KiB")
	}
	return values, nil
}
func designerSubmit(c *request, in p.DesignerInput) (p.DesignerEntry, error) {
	var out p.DesignerEntry
	key := c.path("key")
	ctx := c.ctx()
	if err := c.limit("designer-submit:"+c.session.User.ID, 60, 60); err != nil {
		return out, err
	}
	d, e := readDesign(ctx, c.s.db, key)
	if e != nil {
		return out, e
	}
	if !c.canSubmitDesign(d) {
		return out, denied
	}
	if in.Version != d.live.Version {
		return out, conflict
	}
	rules := encoded(c.designFields(d, d.live))
	doc, e := c.runtimeDesign(d, true)
	if e != nil {
		return out, e
	}
	values, e := validateSubmission(doc, in.Values)
	if e != nil {
		return out, e
	}
	id := identity.ID()
	result, err := mutate(c, nil, id, func(tx *sql.Tx) (p.DesignerEntry, error) {
		current, e := readDesign(ctx, tx, key)
		if e != nil {
			return out, e
		}
		if !c.canSubmitDesign(current) {
			return out, denied
		}
		if in.Version != current.live.Version || encoded(c.designFields(current, current.live)) != rules {
			return out, conflict
		}
		links := map[string]string{}
		out = p.DesignerEntry{ID: id, Version: doc.Version, Author: c.session.User.ID, CreatedAt: c.now(), Values: []p.DesignerValue{}}
		for _, f := range doc.Fields {
			v, found := values[f.Key]
			if !found {
				continue
			}
			if f.Kind == "file" || f.Source == "files" {
				links[f.Key] = v
				if !c.allowed("files") {
					return out, denied
				}
				q, args := c.fileView()
				if c.s.oxs() != nil {
					where, a, _ := c.oxsWhere("active", "")
					q, args = oxsSelect+where, a
				}
				var allowed bool
				if e = tx.QueryRowContext(ctx, "SELECT EXISTS("+q+" AND f.id=?)", append(args, v)...).Scan(&allowed); e != nil {
					return out, e
				}
				if !allowed {
					return out, denied
				}
			}
			out.Values = append(out.Values, p.DesignerValue{Key: f.Key, Value: v})
		}
		ciphertext, e := c.s.modules["designer"].(*secret.Box).Seal([]byte(encoded(values)), "entry/"+key+"/"+id)
		if e != nil {
			return out, e
		}
		_, e = tx.ExecContext(ctx, "INSERT INTO kit_designer_entries(id,doc_key,version_id,owner_id,sealed_data,created_at) VALUES(?,?,?,?,?,?)", id, key, doc.Version, out.Author, ciphertext, out.CreatedAt)
		if e != nil {
			return out, e
		}
		// 逐字段索引与密文同一事务提交。空附件不再造成历史密文的重复扫描。
		if len(links) == 0 && slices.ContainsFunc(current.live.Fields, func(f p.DesignerField) bool { return f.Kind == "file" || f.Source == "files" }) {
			links[""] = ""
		}
		for field, file := range links {
			if _, e = tx.ExecContext(ctx, "INSERT INTO kit_designer_attachments(entry_id,field_key,file_id,sealed_size) VALUES(?,?,NULLIF(?,''),?)", id, field, file, len(ciphertext)); e != nil {
				return out, e
			}
		}
		return out, nil
	})
	if err == nil {
		c.s.signalDesign(key)
	}
	return result, err
}

const designEntryBase = " FROM kit_designer_entries e JOIN kit_accounts u ON u.id=e.owner_id WHERE e.doc_key=? AND "

func (c *request) designEntryScope(d design) (string, []any) {
	scope, args := "u.id=?", []any{c.session.User.ID}
	if d.live.Scope == "role" {
		scope, args = c.actor.For("session").Scope()
	}
	query := designEntryBase + scope
	args = append([]any{d.live.Key}, args...)
	return query, args
}
func (c *request) readDesignEntries(ctx context.Context, d design, limit, offset int) (out p.DesignerEntries, err error) {
	if !c.canViewDesign(d) || d.live.Kind != "form" {
		return out, denied
	}
	query, args := c.designEntryScope(d)
	type row struct {
		entry  p.DesignerEntry
		sealed string
	}
	rows, total, e := storage.PageApplication(ctx, c.s.db, "SELECT COUNT(*)"+query, "SELECT e.id,e.owner_id,e.version_id,e.created_at,e.sealed_data"+query+" ORDER BY e.created_at DESC,e.id DESC", args, limit, offset, func(r scanner) (v row, e error) {
		e = r.Scan(&v.entry.ID, &v.entry.Author, &v.entry.Version, &v.entry.CreatedAt, &v.sealed)
		return
	})
	if e != nil {
		return out, e
	}
	out.Items = []p.DesignerEntry{}
	out.Total = total
	live := c.designFields(d, d.live)
	versions := map[int64]map[string]string{}
	for _, r := range rows {
		v := r.entry
		if _, ok := versions[v.Version]; !ok {
			doc, err := historicalDesign(ctx, c.s.db, d.live.Key, v.Version)
			if err != nil {
				return out, err
			}
			versions[v.Version] = map[string]string{}
			for _, f := range c.designFields(d, doc) {
				versions[v.Version][f.Key] = f.Kind
			}
		}
		raw, e := c.s.modules["designer"].(*secret.Box).Open(r.sealed, "entry/"+d.live.Key+"/"+v.ID)
		if e != nil {
			return out, e
		}
		var values map[string]string
		if e = json.Unmarshal(raw, &values); e != nil {
			return out, e
		}
		v.Values = []p.DesignerValue{}
		for _, f := range live {
			if value, ok := values[f.Key]; ok && versions[v.Version][f.Key] == f.Kind {
				v.Values = append(v.Values, p.DesignerValue{Key: f.Key, Value: value})
			}
		}
		out.Items = append(out.Items, v)
	}
	return out, nil
}
func designerEntries(c *request, in p.Page) (p.DesignerEntries, error) {
	d, e := readDesign(c.ctx(), c.s.db, c.path("key"))
	if e != nil {
		return p.DesignerEntries{}, e
	}
	return c.readDesignEntries(c.ctx(), d, in.Limit, in.Offset)
}
