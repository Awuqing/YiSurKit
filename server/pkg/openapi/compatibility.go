package openapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// CompatibilityIssues 比较本包生成的两份 OpenAPI 3.1 契约。只读本地模型引用，
// 结果是需要发布者确认的变化，不尝试判定任意 JSON Schema 是否语义等价。
func CompatibilityIssues(previous, current []byte) ([]string, error) {
	var before, after contract
	for i, dst := range []*contract{&before, &after} {
		b := [][]byte{previous, current}[i]
		if err := json.Unmarshal(b, dst); err != nil {
			return nil, fmt.Errorf("第 %d 份接口文件无法解析: %w", i+1, err)
		}
		if dst.OpenAPI != "3.1.0" || len(dst.Paths) == 0 {
			return nil, errors.New("需要包含接口的 OpenAPI 3.1.0 文件")
		}
	}
	var issues []string
	for path, methods := range before.Paths {
		for method, old := range methods {
			op := strings.ToUpper(method) + " " + path
			next, ok := after.Paths[path][method]
			if !ok {
				issues = append(issues, op+" 接口已移除")
				continue
			}
			if old.ID == "" || next.ID == "" {
				return nil, fmt.Errorf("%s 缺少 operationId", op)
			}
			c := compatibility{before: before, after: after, seen: map[modelPair]bool{}}
			if old.ID != next.ID {
				c.add(op, "操作名变更")
			}
			if !reflect.DeepEqual(old.Security, next.Security) || old.Permission != next.Permission {
				c.add(op, "访问权限变更")
			}
			beforeParams, afterParams := old.params(), next.params()
			for name, prior := range beforeParams {
				param, ok := afterParams[name]
				if !ok {
					c.add(op+" "+name, "参数已移除")
					continue
				}
				c.check(op+" "+name, prior.Schema, param.Schema, true, 0)
			}
			for name, param := range afterParams {
				if param.Required && !beforeParams[name].Required {
					c.add(op+" "+name, "新增必填参数")
				}
			}
			if next.Body.Required && !old.Body.Required {
				c.add(op, "新增必填请求体")
			}
			c.content(op+" 请求", old.Body, next.Body, true)
			for code, prior := range old.Responses {
				response, ok := next.Responses[code]
				if !ok {
					c.add(op+" "+code, "响应已移除")
					continue
				}
				c.content(op+" "+code, prior, response, false)
			}
			issues = append(issues, c.issues...)
		}
	}
	slices.Sort(issues)
	return slices.Compact(issues), nil
}

type contract struct {
	OpenAPI    string
	Paths      map[string]map[string]contractOp
	Components struct{ Schemas map[string]Object }
}
type contractOp struct {
	ID         string `json:"operationId"`
	Permission string `json:"x-permission"`
	Security   []map[string][]string
	Parameters []contractParam
	Body       contractContent `json:"requestBody"`
	Responses  map[string]contractContent
}
type contractParam struct {
	In, Name string
	Required bool
	Schema   Object
}

func (op contractOp) params() map[string]contractParam {
	m := map[string]contractParam{}
	for _, v := range op.Parameters {
		m[v.In+"."+v.Name] = v
	}
	return m
}

type contractContent struct {
	Required bool
	Content  map[string]struct{ Schema Object }
}
type modelPair struct {
	before, after string
	input         bool
}
type compatibility struct {
	before, after contract
	seen          map[modelPair]bool
	issues        []string
}

func (c *compatibility) add(at, what string) { c.issues = append(c.issues, at+" "+what) }
func (c *compatibility) content(at string, a, b contractContent, input bool) {
	for media, prior := range a.Content {
		current, ok := b.Content[media]
		if !ok {
			c.add(at+" "+media, "格式已移除")
			continue
		}
		c.check(at+" "+media, prior.Schema, current.Schema, input, 0)
	}
}

func requiredFields(m Object) map[string]bool {
	required := map[string]bool{}
	keys, _ := m["required"].([]any)
	for _, key := range keys {
		if name, ok := key.(string); ok {
			required[name] = true
		}
	}
	return required
}
func (d contract) resolve(schema Object) (Object, string) {
	ref, ok := schema["$ref"].(string)
	if !ok {
		return schema, ""
	}
	key, local := strings.CutPrefix(ref, "#/components/schemas/")
	if !local {
		return nil, ref
	}
	return d.Components.Schemas[key], ref
}
func (c *compatibility) check(at string, a, b Object, input bool, depth int) {
	if depth > 96 {
		c.add(at, "模型嵌套过深")
		return
	}
	a, from := c.before.resolve(a)
	b, to := c.after.resolve(b)
	if from != "" && a == nil || to != "" && b == nil || a["$ref"] != nil || b["$ref"] != nil {
		c.add(at, "模型引用无效")
		return
	}
	if from != "" && to != "" {
		pair := modelPair{from, to, input}
		if c.seen[pair] {
			return
		}
		c.seen[pair] = true
		defer delete(c.seen, pair)
		if from != to {
			c.add(at, "模型名称变更")
		}
	}
	for _, k := range []string{"type", "format", "contentEncoding", "enum", "pattern", "minimum", "maximum", "minLength", "maxLength", "minItems", "maxItems"} {
		if !reflect.DeepEqual(a[k], b[k]) {
			c.add(at, k+" 变更")
		}
	}
	prev, _ := a["properties"].(Object)
	next, _ := b["properties"].(Object)
	oldReq, newReq := requiredFields(a), requiredFields(b)
	for name, schema := range prev {
		old, _ := schema.(Object)
		current, ok := next[name].(Object)
		if !ok {
			c.add(at+"."+name, "字段已移除")
			continue
		}
		if !input && oldReq[name] && !newReq[name] {
			c.add(at+"."+name, "响应可能缺少此字段")
		}
		c.check(at+"."+name, old, current, input, depth+1)
	}
	if input {
		for name := range newReq {
			if !oldReq[name] {
				c.add(at+"."+name, "新增必填字段")
			}
		}
	}
	for _, field := range []string{"items", "additionalProperties"} {
		x, _ := a[field].(Object)
		y, _ := b[field].(Object)
		if x != nil || y != nil {
			c.check(at+"."+field, x, y, input, depth+1)
		} else if !reflect.DeepEqual(a[field], b[field]) {
			c.add(at, field+" 变更")
		}
	}
}
