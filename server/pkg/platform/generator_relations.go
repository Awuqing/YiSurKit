package platform

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
)

func (c *request) checkRelations(spec codegen.Spec) error {
	models := map[string]codegen.Spec{spec.Name: spec}
	get := func(key string) (codegen.Spec, error) {
		if v, ok := models[key]; ok {
			return v, nil
		}
		source, e := c.localSource(key)
		if e != nil {
			return source.Spec, e
		}
		models[key] = source.Spec
		return source.Spec, nil
	}
	for _, v := range spec.Relations {
		target, e := get(v.Target)
		if e != nil {
			return e
		}
		if v.Kind == "many" && !codegen.HasReference(target, v.Field, false) {
			return fail(422, "relation_invalid", "请选择子表中可见的整数关联字段")
		}
		if v.Kind == "bridge" {
			bridge, e := get(v.Bridge)
			if e != nil {
				return e
			}
			if !codegen.HasReference(bridge, v.Field, false) || !codegen.HasReference(bridge, v.Peer, false) {
				return fail(422, "relation_invalid", "中间表需要两列不同的可见整数关联字段")
			}
		}
	}
	return nil
}

// 手工维护的扩展可能不识别内部筛选，返回行时始终再次核对关联值。
func (c *request) selectLinked(module, field string, ids []int64) (designerDataset, error) {
	data, e := c.designerGenerated(module, false)
	if e != nil || !data.has(field) {
		return data, denied
	}
	if len(ids) == 0 {
		return data, nil
	}
	size := 0
	for values := range slices.Chunk(ids, 100) {
		req := *c
		req.r = c.r.WithContext(codegen.MatchReferences(c.ctx(), field, values))
		for offset := 0; offset < 500; offset += 100 {
			var part struct {
				Items []map[string]any `json:"items"`
				Total int              `json:"total"`
			}
			e = req.generatedRead("/v1/generated/"+module, "limit=100&offset="+strconv.Itoa(offset), &part)
			if errors.Is(e, largeDataset) || part.Total > 500 {
				return data, codegen.ErrRelationLimit
			}
			if e != nil {
				return data, e
			}
			for _, item := range part.Items {
				n, ok := item[field].(float64)
				if !ok || n != float64(int64(n)) || !slices.Contains(values, int64(n)) {
					continue
				}
				row := map[string]string{}
				for _, v := range data.columns {
					switch value := item[v.Value].(type) {
					case nil:
						continue
					case float64:
						row[v.Value] = strconv.FormatFloat(value, 'f', -1, 64)
					default:
						row[v.Value] = fmt.Sprint(value)
					}
					size += len(row[v.Value]) + 4
				}
				if size > 2<<20 || len(data.rows) >= 500 {
					return data, codegen.ErrRelationLimit
				}
				data.rows = append(data.rows, row)
			}
			if offset+100 >= part.Total {
				break
			}
		}
	}
	return data, nil
}

// GeneratedRelated 由已注册模块调用。当前记录已按其所属范围读取，目标表及中间表
// 继续通过各自的认证、操作权限、行范围和可见字段检查，禁止任意地址或 SQL。
func GeneratedRelated(r *http.Request, v codegen.Relation, id int64) (codegen.RelatedRecords, error) {
	out := codegen.RelatedRecords{Columns: []codegen.RelatedColumn{}, Rows: []codegen.RelatedRow{}}
	c, ok := r.Context().Value(extensionKey{}).(*request)
	if !ok {
		return out, denied
	}
	if e := c.limit("related:"+c.session.User.ID, 120, 60); e != nil {
		return out, e
	}
	field := "id"
	ids := []int64{}
	if id > 0 {
		ids = append(ids, id)
	}
	switch v.Kind {
	case "many":
		field = v.FieldAPI()
	case "bridge":
		via, e := c.selectLinked(v.Bridge, v.FieldAPI(), ids)
		if e != nil {
			return out, e
		}
		if !via.has(v.PeerAPI()) {
			return out, denied
		}
		ids = nil
		for _, item := range via.rows {
			key, e := strconv.ParseInt(item[v.PeerAPI()], 10, 64)
			if e == nil && key > 0 && !slices.Contains(ids, key) {
				ids = append(ids, key)
			}
		}
	case "one", "parent":
	default:
		return out, denied
	}
	linked, e := c.selectLinked(v.Target, field, ids)
	if e != nil {
		return out, e
	}
	for _, column := range linked.columns {
		out.Columns = append(out.Columns, codegen.RelatedColumn{Key: column.Value, Label: column.Label})
	}
	for _, item := range linked.rows {
		row := codegen.RelatedRow{}
		for _, column := range linked.columns {
			row.Values = append(row.Values, item[column.Value])
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}
