package platform

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 设计器只消费注册的数据集。源选择不接受 URL、表名或任意查询。
const designerLimit = 2000

type designerDataset struct {
	columns []p.DesignerOption
	rows    []map[string]string
}

func (s designerDataset) has(k string) bool {
	return slices.ContainsFunc(s.columns, func(o p.DesignerOption) bool { return o.Value == k })
}
func (s *designerDataset) add(key, label string, numeric bool) {
	s.columns = append(s.columns, p.DesignerOption{Value: key, Label: label, Numeric: numeric})
}

var largeDataset = designInvalid("可见记录超过 2000 条，请先缩小源数据范围")

func designerColumns(c *request, in p.DesignerSources) (p.DesignerColumns, error) {
	v, e := c.designDataset(in.Source, false, false)
	return p.DesignerColumns{Items: v.columns}, e
}
func (c *request) designDataset(source string, load, export bool) (designerDataset, error) {
	var ds designerDataset
	ctx := c.ctx()
	kind, key, _ := strings.Cut(source, ":")
	if !validKey(kind) || key != "" && !validKey(key) {
		return ds, denied
	}
	switch source {
	case "users":
		if !c.allowed("users.read") {
			return ds, denied
		}
		ds.add("id", "用户编号", false)
		for _, field := range []p.DesignerOption{{Value: "name", Label: "姓名"}, {Value: "account", Label: "登录名"}} {
			if !slices.ContainsFunc(c.actor.Fields(), func(r p.FieldRule) bool { return r.Field == field.Value && (r.Mode == "hidden" || export && !r.Export) }) {
				ds.columns = append(ds.columns, field)
			}
		}
		ds.add("unit", "部门编号", false)
		ds.add("role", "角色编号", false)
		ds.add("created", "注册日期", false)
		if load {
			for offset := 0; ; offset += 200 {
				list, e := ListUsers(ctx, c.s.db, c.actor, c.s.auth.OwnerKey(), p.UsersQuery{Offset: offset, Limit: 200})
				if e != nil {
					return ds, e
				}
				if list.Total > designerLimit {
					return ds, largeDataset
				}
				for _, v := range list.Items {
					c.actor.ProtectUser(&v, export)
					ds.rows = append(ds.rows, map[string]string{"id": v.ID, "name": v.Name, "account": v.Account, "unit": v.Unit, "role": v.Role, "created": designDay(v.CreatedAt)})
				}
				if offset+200 >= list.Total {
					break
				}
			}
		}
		return ds, nil
	case "units":
		if !c.allowed("units.read") {
			return ds, denied
		}
		ds.add("id", "部门编号", false)
		ds.add("name", "部门名称", false)
		ds.add("parent", "上级部门", false)
		ds.add("position", "排序", true)
		if load {
			rows, e := storage.List(ctx, c.s.db, "SELECT "+unitFields+` FROM kit_units WHERE enabled=1 ORDER BY position,"key" LIMIT 2001`, nil, unitRow)
			if e != nil {
				return ds, e
			}
			if len(rows) > designerLimit {
				return ds, largeDataset
			}
			for _, v := range rows {
				ds.rows = append(ds.rows, map[string]string{"id": v.Key, "name": v.Name, "parent": v.Parent, "position": strconv.Itoa(v.Position)})
			}
		}
		return ds, nil
	case "files":
		if !c.allowed("files") {
			return ds, denied
		}
		ds.add("id", "文件编号", false)
		ds.add("name", "文件名", false)
		ds.add("size", "文件大小（字节）", true)
		ds.add("created", "上传日期", false)
		if load {
			q, args := c.fileView()
			if c.s.oxs() != nil {
				where, a, _ := c.oxsWhere("active", "")
				q, args = "SELECT f.id,f.owner,f.name,f.size,f.digest,f.created"+oxsJoin+where, a
			}
			rows, e := storage.List(ctx, c.s.db, q+" ORDER BY f.created DESC,f.id LIMIT 2001", args, c.scanFile)
			if e != nil {
				return ds, e
			}
			if len(rows) > designerLimit {
				return ds, largeDataset
			}
			for _, v := range rows {
				ds.rows = append(ds.rows, map[string]string{"id": v.ID, "name": v.Name, "size": strconv.FormatInt(v.Size, 10), "created": designDay(v.CreatedAt)})
			}
		}
		return ds, nil
	}
	switch kind {
	case "dataset":
		purpose := "designer"
		if export {
			purpose = "export"
		}
		spec, e := c.getSource(key, purpose)
		if e != nil {
			return ds, e
		}
		for _, v := range spec.set.Columns {
			ds.add(v.Key, v.Title, v.Numeric)
		}
		if load {
			page, e := c.querySource(spec, purpose, p.SourceRequest{Limit: designerLimit})
			if e != nil {
				return ds, e
			}
			if page.More {
				return ds, largeDataset
			}
			for _, record := range page.Rows {
				row := map[string]string{}
				for i, value := range record.Values {
					row[page.Columns[i].Key] = value
				}
				ds.rows = append(ds.rows, row)
			}
		}
	case "dictionary":
		if !c.allowed("settings.read") {
			return ds, denied
		}
		var data string
		if e := c.s.db.QueryRowContext(ctx, `SELECT value FROM kit_config WHERE kind='dictionary' AND "key"=?`, key).Scan(&data); e != nil {
			return ds, e
		}
		ds.add("id", "字典值", false)
		ds.add("label", "显示名称", false)
		if load {
			var items map[string]string
			if e := json.Unmarshal([]byte(data), &items); e != nil {
				return ds, e
			}
			if len(items) > designerLimit {
				return ds, largeDataset
			}
			var keys []string
			for k := range items {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				ds.rows = append(ds.rows, map[string]string{"id": k, "label": items[k]})
			}
		}
	case "form":
		d, e := readDesign(ctx, c.s.db, key)
		if e != nil {
			return ds, e
		}
		if !c.canViewDesign(d) || d.live.Kind != "form" || export && !c.canExportDesign(d) {
			return ds, denied
		}
		ds.add("id", "提交编号", false)
		ds.add("submitted_at", "提交日期", false)
		for _, f := range c.designFields(d, d.live) {
			if f.Key != "submitted_at" {
				ds.add(f.Key, f.Label, designNumeric(f))
			}
		}
		if load {
			rows, e := c.readDesignEntries(ctx, d, designerLimit, 0)
			if e != nil {
				return ds, e
			}
			if rows.Total > designerLimit {
				return ds, largeDataset
			}
			for _, v := range rows.Items {
				r := map[string]string{"id": v.ID, "submitted_at": designDay(v.CreatedAt)}
				for _, field := range v.Values {
					if field.Key != "submitted_at" {
						r[field.Key] = field.Value
					}
				}
				ds.rows = append(ds.rows, r)
			}
		}
	case "generated":
		return c.designerGenerated(key, load)
	default:
		return ds, denied
	}
	return ds, nil
}

// 编译和本机生成的模块都通过已注册的同进程 HTTP 入口读取，沿用校验、原表限制和数据范围。
type designerReply struct {
	header   http.Header
	code     int
	body     bytes.Buffer
	overflow bool
}

func (v *designerReply) Header() http.Header  { return v.header }
func (v *designerReply) WriteHeader(code int) { v.code = code }
func (v *designerReply) Write(b []byte) (int, error) {
	if v.body.Len()+len(b) > 8<<20 {
		v.overflow = true
		return 0, largeDataset
	}
	return v.body.Write(b)
}
func (c *request) generatedRead(route, q string, target any) error {
	if c.r.URL == nil {
		return denied
	}
	r := c.r.Clone(c.ctx())
	r.Method, r.Body, r.ContentLength = http.MethodGet, http.NoBody, 0
	r.URL.Path, r.URL.RawPath, r.URL.RawQuery = route, "", q
	r.RequestURI = r.URL.RequestURI()
	r.Header.Del("Content-Type")
	w := &designerReply{header: http.Header{}, code: 200}
	c.s.ServeHTTP(w, r)
	if w.overflow {
		return largeDataset
	}
	if w.code != 200 {
		return denied
	}
	return json.Unmarshal(w.body.Bytes(), target)
}
func (c *request) designerGenerated(key string, load bool) (designerDataset, error) {
	var ds designerDataset
	component := "generated." + key
	if !validKey(key) || !c.allowed(component+".read") || !slices.ContainsFunc(c.s.definition().Menus, func(v p.Menu) bool { return v.Component == component && v.Path == "/generated/"+key }) {
		return ds, denied
	}
	route := "/v1/generated/" + key
	var model codegen.Spec
	if e := c.generatedRead(route+"/schema", "", &model); e != nil {
		return ds, e
	}
	if model.Name != key || codegen.Validate(model) != nil {
		return ds, denied
	}
	ds.add("id", "编号", false)
	for _, f := range model.Fields {
		if f.Hidden {
			continue
		}
		words := strings.Split(f.Name, "_")
		for i := 1; i < len(words); i++ {
			words[i] = strings.ToUpper(words[i][:1]) + words[i][1:]
		}
		ds.add(strings.Join(words, ""), f.Label, f.Kind == "integer" || f.Kind == "decimal")
	}
	if !load {
		return ds, nil
	}
	for offset := 0; offset < designerLimit; offset += 100 {
		var list struct {
			Items []map[string]any `json:"items"`
			Total int              `json:"total"`
		}
		if e := c.generatedRead(route, "limit=100&offset="+strconv.Itoa(offset), &list); e != nil {
			return ds, e
		}
		if list.Total > designerLimit {
			return ds, largeDataset
		}
		for _, v := range list.Items {
			item := map[string]string{}
			for _, col := range ds.columns {
				if value := v[col.Value]; value != nil {
					if n, ok := value.(float64); ok {
						item[col.Value] = strconv.FormatFloat(n, 'f', -1, 64)
					} else {
						item[col.Value] = fmt.Sprint(value)
					}
				}
			}
			ds.rows = append(ds.rows, item)
		}
		if offset+100 >= list.Total {
			break
		}
	}
	return ds, nil
}
