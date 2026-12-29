package platform

import (
	"bytes"
	"encoding/json"
	"errors"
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
const (
	designerLimit     = 2000
	designerScanLimit = 20000
)

// 先解析可见列，再按相同权限逐页读取。报表边读边汇总，表单选项才保留原始行。
type designVisit func(map[string]string) error

type designerDataset struct {
	columns []p.DesignerOption
	rows    []map[string]string
	scan    func(designVisit) error
}

func (s designerDataset) has(k string) bool {
	return slices.ContainsFunc(s.columns, func(o p.DesignerOption) bool { return o.Value == k })
}
func (s *designerDataset) add(key, label string, numeric bool) {
	s.columns = append(s.columns, p.DesignerOption{Value: key, Label: label, Numeric: numeric})
}

var (
	largeDataset    = designInvalid("可见记录超过 2000 条，请先缩小源数据范围")
	largeDesignScan = designInvalid("单个来源超过 20000 条可见记录，请先缩小数据源范围")
)

func designerColumns(c *request, in p.DesignerSources) (p.DesignerColumns, error) {
	v, e := c.designDataset(in.Source, false, false)
	return p.DesignerColumns{Items: v.columns}, e
}
func (c *request) designDataset(source string, load, export bool) (designerDataset, error) {
	ds, err := c.describeDesignSource(source, export)
	if err != nil || !load {
		return ds, err
	}
	err = ds.scan(func(row map[string]string) error {
		if len(ds.rows) >= designerLimit {
			return largeDataset
		}
		ds.rows = append(ds.rows, row)
		return nil
	})
	return ds, err
}

// 一次读取必须完整。翻页时行数变化会使结果重复或缺失，应重新查询。
func walkDesignPages[T any](size int, page func(int) ([]T, int, error), visit func(T) error) error {
	total := -1
	for offset := 0; ; offset += size {
		rows, count, err := page(offset)
		if err != nil {
			return err
		}
		if count > designerScanLimit {
			return largeDesignScan
		}
		if total >= 0 && total != count || len(rows) != min(count-offset, size) {
			return conflict
		}
		total = count
		for _, row := range rows {
			if err = visit(row); err != nil {
				return err
			}
		}
		if offset+size >= count {
			return nil
		}
	}
}

func (c *request) describeDesignSource(source string, export bool) (designerDataset, error) {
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
		ds.scan = func(visit designVisit) error {
			return walkDesignPages(200, func(offset int) ([]p.User, int, error) {
				list, e := ListUsers(ctx, c.s.db, c.actor, c.s.auth.OwnerKey(), p.UsersQuery{Offset: offset, Limit: 200})
				return list.Items, list.Total, e
			}, func(v p.User) error {
				c.actor.ProtectUser(&v, export)
				return visit(map[string]string{"id": v.ID, "name": v.Name, "account": v.Account, "unit": v.Unit, "role": v.Role, "created": designDay(v.CreatedAt)})
			})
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
		ds.scan = func(visit designVisit) error {
			for offset := 0; ; offset += 200 {
				rows, err := storage.List(ctx, c.s.db, "SELECT "+unitFields+` FROM kit_units WHERE enabled=1 ORDER BY position,"key" LIMIT 200 OFFSET ?`, []any{offset}, unitRow)
				if err != nil {
					return err
				}
				if offset+len(rows) > designerScanLimit {
					return largeDesignScan
				}
				for _, v := range rows {
					if err = visit(map[string]string{"id": v.Key, "name": v.Name, "parent": v.Parent, "position": strconv.Itoa(v.Position)}); err != nil {
						return err
					}
				}
				if len(rows) < 200 {
					return nil
				}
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
		ds.scan = func(visit designVisit) error {
			q, args := c.fileView()
			if c.s.oxs() != nil {
				where, a, _ := c.oxsWhere("active", "")
				q, args = "SELECT f.id,f.owner,f.name,f.size,f.digest,f.created"+oxsJoin+where, a
			}
			for offset := 0; ; offset += 200 {
				rows, err := storage.List(ctx, c.s.db, q+" ORDER BY f.created DESC,f.id LIMIT 200 OFFSET ?", append(args, offset), c.scanFile)
				if err != nil {
					return err
				}
				if offset+len(rows) > designerScanLimit {
					return largeDesignScan
				}
				for _, v := range rows {
					if err = visit(map[string]string{"id": v.ID, "name": v.Name, "size": strconv.FormatInt(v.Size, 10), "created": designDay(v.CreatedAt)}); err != nil {
						return err
					}
				}
				if len(rows) < 200 {
					return nil
				}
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
		ds.scan = func(visit designVisit) error {
			// 外部连接按服务允许的查询窗口取数，保留数据集遮盖、用量与权限复核。
			for offset := 0; ; offset += designerLimit {
				page, e := c.querySource(spec, purpose, p.SourceRequest{Limit: designerLimit, Offset: offset})
				if e != nil {
					return e
				}
				for _, record := range page.Rows {
					row := map[string]string{}
					for i, value := range record.Values {
						row[page.Columns[i].Key] = value
					}
					if e = visit(row); e != nil {
						return e
					}
				}
				if !page.More {
					return nil
				}
				if offset >= 10000 {
					return designInvalid("外部数据集超过 12000 条记录，请缩小数据集范围")
				}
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
		ds.scan = func(visit designVisit) error {
			var items map[string]string
			if e := json.Unmarshal([]byte(data), &items); e != nil {
				return e
			}
			if len(items) > designerScanLimit {
				return largeDesignScan
			}
			keys := make([]string, 0, len(items))
			for k := range items {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if e := visit(map[string]string{"id": k, "label": items[k]}); e != nil {
					return e
				}
			}
			return nil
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
		ds.scan = func(visit designVisit) error {
			return walkDesignPages(200, func(offset int) ([]p.DesignerEntry, int, error) {
				list, err := c.readDesignEntries(ctx, d, 200, offset)
				return list.Items, list.Total, err
			}, func(v p.DesignerEntry) error {
				r := map[string]string{"id": v.ID, "submitted_at": designDay(v.CreatedAt)}
				for _, field := range v.Values {
					if field.Key != "submitted_at" {
						r[field.Key] = field.Value
					}
				}
				return visit(r)
			})
		}
	case "generated":
		return c.designerGenerated(key)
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
func (c *request) designReporter(key string) (codegen.Spec, codegen.ReportReader, codegen.ReportScope, error) {
	def := c.s.definition()
	perm := "generated." + key + ".read"
	spec, ok := def.generated[key]
	scan := def.reporters[key]
	if !ok || scan == nil || !c.allowed(perm) {
		return codegen.Spec{}, nil, codegen.ReportScope{}, denied
	}
	actor := c.actor.For(perm)
	scope := codegen.ReportScope{UserID: actor.User.ID, Unit: actor.User.Unit, Scope: actor.Role.Scope}
	if scope.UserID == "" || spec.Table != "" && scope.Scope != "all" {
		return codegen.Spec{}, nil, codegen.ReportScope{}, denied
	}
	return spec, scan, scope, nil
}

func (c *request) designerGenerated(key string) (designerDataset, error) {
	var ds designerDataset
	component := "generated." + key
	if !validKey(key) || !c.allowed(component+".read") || !slices.ContainsFunc(c.s.definition().Menus, func(v p.Menu) bool { return v.Component == component && v.Path == "/generated/"+key }) {
		return ds, denied
	}
	route := "/v1/generated/" + key
	var model codegen.Spec
	var reader codegen.ReportReader
	var scope codegen.ReportScope
	if c.background {
		var err error
		model, reader, scope, err = c.designReporter(key)
		if err != nil {
			return ds, err
		}
	} else if e := c.generatedRead(route+"/schema", "", &model); e != nil {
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
	columns := ds.columns
	ds.scan = func(visit designVisit) error {
		convert := func(v map[string]any) error {
			item := map[string]string{}
			for _, col := range columns {
				if value := v[col.Value]; value != nil {
					if n, ok := value.(float64); ok {
						item[col.Value] = strconv.FormatFloat(n, 'f', -1, 64)
					} else {
						item[col.Value] = fmt.Sprint(value)
					}
				}
			}
			return visit(item)
		}
		if reader != nil {
			err := reader(c.ctx(), c.s.db, model, scope, designerScanLimit, convert)
			if errors.Is(err, codegen.ErrReportLimit) {
				return largeDesignScan
			}
			return err
		}
		return walkDesignPages(100, func(offset int) ([]map[string]any, int, error) {
			var list struct {
				Items []map[string]any `json:"items"`
				Total int              `json:"total"`
			}
			err := c.generatedRead(route, "limit=100&offset="+strconv.Itoa(offset), &list)
			return list.Items, list.Total, err
		}, convert)
	}
	return ds, nil
}
