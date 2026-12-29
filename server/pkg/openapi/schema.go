// Package openapi 从同一份 Go DTO 推导 OpenAPI 3.1 与 TypeScript 类型。
// 本包只读取类型和标签，不依赖 HTTP 框架、数据库或业务模块。
package openapi

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Object = map[string]any

type Options struct {
	// SchemaName 与 TypeName 默认使用结构体的短名。多模块项目可分别指定。
	SchemaName func(reflect.Type) string
	TypeName   func(reflect.Type) string
	// ValidationTags 对表单 API 按 v:"required" 推导请求约束，保留开放对象。
	// 默认按 Go JSON 标签推导必填键，拒绝未声明字段。
	ValidationTags bool
	// QueryTypes 为独立的查询参数 DTO 生成 TS 字段。业务接口可单独导出 URL 和请求头类型。
	QueryTypes bool
}

// Shape 区分嵌套引用、内联正文与非正文参数，TypeScript 始终根据 JSON 键推导。
type Shape struct {
	Schema      Object
	Inline      Object
	Type        string
	Declaration string
	Parameters  []Object
	Empty       bool
}

type Registry struct {
	opts    Options
	err     error
	cache   map[reflect.Type]*Shape
	names   map[string]reflect.Type
	tsNames map[string]reflect.Type
	schemas Object
	decls   map[string]string
}

func NewRegistry(opts Options) *Registry {
	if opts.SchemaName == nil {
		opts.SchemaName = func(t reflect.Type) string { return t.Name() }
	}
	if opts.TypeName == nil {
		opts.TypeName = func(t reflect.Type) string { return t.Name() }
	}
	return &Registry{opts: opts, cache: map[reflect.Type]*Shape{}, names: map[string]reflect.Type{}, tsNames: map[string]reflect.Type{}, schemas: Object{}, decls: map[string]string{}}
}

func (r *Registry) Declarations() map[string]string { return maps.Clone(r.decls) }
func (r *Registry) Schemas() Object                 { return maps.Clone(r.schemas) }
func Ref(name string) Object                        { return Object{"$ref": "#/components/schemas/" + name} }
func scalar(schema Object, ts string) Shape {
	return Shape{Schema: schema, Inline: schema, Type: ts, Declaration: ts}
}

var tsID = regexp.MustCompile(`^[a-zA-Z_$][a-zA-Z0-9_$]*$`)
var schemaID = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

func Upper(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// Describe 从 Go 类型构建引用图。具名结构体在递归前登记，支持树形和互相引用的结构。
func (r *Registry) Describe(t reflect.Type) (Shape, error) {
	// 失败的递归定义可能已登记前向引用。禁止在同一批次中继续消费这些半成品。
	if r.err != nil {
		return Shape{}, r.err
	}
	s, err := r.describe(t, 0)
	r.err = err
	return s, err
}

func (r *Registry) describe(t reflect.Type, depth int) (Shape, error) {
	if t == nil {
		return Shape{}, fmt.Errorf("缺少接口类型")
	}
	if depth > 64 {
		return Shape{}, fmt.Errorf("嵌套类型过深或含递归容器 %s", t)
	}
	if t.Kind() == reflect.Pointer {
		return r.describe(t.Elem(), depth+1)
	}
	if t == reflect.TypeFor[json.RawMessage]() {
		return scalar(Object{}, "unknown"), nil
	}
	if t == reflect.TypeFor[time.Time]() {
		return scalar(Object{"type": "string", "format": "date-time"}, "string"), nil
	}
	if item, ok := r.cache[t]; ok {
		return *item, nil
	}
	switch t.Kind() {
	case reflect.Struct:
		return r.structure(t, depth)
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return Shape{}, fmt.Errorf("JSON 字典键需为字符串 %s", t)
		}
		elem, err := r.describe(t.Elem(), depth+1)
		if err != nil {
			return Shape{}, err
		}
		return scalar(Object{"type": "object", "additionalProperties": elem.Schema}, "Record<string, "+elem.Type+">"), nil
	case reflect.Array, reflect.Slice:
		if t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8 {
			return scalar(Object{"type": "string", "contentEncoding": "base64"}, "string"), nil
		}
		elem, err := r.describe(t.Elem(), depth+1)
		if err != nil {
			return Shape{}, err
		}
		v := Object{"type": "array", "items": elem.Schema}
		if t.Kind() == reflect.Array {
			v["minItems"] = t.Len()
			v["maxItems"] = t.Len()
		}
		return scalar(v, elem.Type+"[]"), nil
	case reflect.Bool:
		return scalar(Object{"type": "boolean"}, "boolean"), nil
	case reflect.String:
		return scalar(Object{"type": "string"}, "string"), nil
	case reflect.Interface:
		return scalar(Object{}, "unknown"), nil
	case reflect.Int, reflect.Uint, reflect.Int8, reflect.Uint8, reflect.Int16, reflect.Uint16, reflect.Int32, reflect.Uint32, reflect.Int64, reflect.Uint64:
		v := Object{"type": "integer"}
		if t.Kind() == reflect.Int64 || t.Kind() == reflect.Uint64 {
			v["format"] = "int64"
		}
		return scalar(v, "number"), nil
	case reflect.Float32, reflect.Float64:
		return scalar(Object{"type": "number"}, "number"), nil
	}
	return Shape{}, fmt.Errorf("不支持的接口类型 %s", t)
}

func registered(names map[string]reflect.Type, key string, t reflect.Type) error {
	if prev, ok := names[key]; ok && prev != t {
		return fmt.Errorf("类型名 %s 冲突 %s.%s 与 %s.%s", key, prev.PkgPath(), prev.Name(), t.PkgPath(), t.Name())
	}
	names[key] = t
	return nil
}

func (r *Registry) structure(t reflect.Type, depth int) (Shape, error) {
	properties := Object{}
	shape := &Shape{Inline: Object{"type": "object", "properties": properties}}
	if !r.opts.ValidationTags {
		shape.Inline["additionalProperties"] = false
	}
	if t.Name() != "" {
		key, name := r.opts.SchemaName(t), r.opts.TypeName(t)
		if !schemaID.MatchString(key) || !tsID.MatchString(name) {
			return Shape{}, fmt.Errorf("无效的结构体名称 %s / %s", key, name)
		}
		if err := registered(r.names, key, t); err != nil {
			return Shape{}, err
		}
		if err := registered(r.tsNames, name, t); err != nil {
			return Shape{}, err
		}
		shape.Type = name
		shape.Schema = Ref(key)
		r.cache[t] = shape
		r.schemas[key] = shape.Inline
	}
	var declarations, required []string
	params := map[string]bool{}
	err := walk(t, map[reflect.Type]bool{}, func(f reflect.StructField, name string, omit bool) error {
		sub, err := r.describe(f.Type, depth+1)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", t, f.Name, err)
		}
		schema := maps.Clone(sub.Schema)
		must, err := constraints(f, schema)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", t, f.Name, err)
		}
		if in := f.Tag.Get("in"); in != "" {
			if !slices.Contains([]string{"path", "query", "header", "cookie"}, in) || params[in+":"+name] {
				return fmt.Errorf("参数位置错误或重复 %s %s", in, name)
			}
			params[in+":"+name] = true
			param := Parameter(name, in, must || in == "path", schema)
			if note := f.Tag.Get("dc"); note != "" {
				param["description"] = note
			}
			shape.Parameters = append(shape.Parameters, param)
			if r.opts.QueryTypes && in == "query" {
				if !tsID.MatchString(name) {
					name = strconv.Quote(name)
				}
				if !must {
					name += "?"
				}
				declarations = append(declarations, "  "+name+": "+sub.Type+";")
			}
			return nil
		}
		if _, duplicate := properties[name]; duplicate {
			return fmt.Errorf("%s 的 JSON 键 %s 重复", t, name)
		}
		properties[name] = schema
		if must || (!r.opts.ValidationTags && !omit) {
			required = append(required, name)
		}
		if !tsID.MatchString(name) {
			name = strconv.Quote(name)
		}
		if omit {
			name += "?"
		}
		declarations = append(declarations, "  "+name+": "+sub.Type+";")
		return nil
	})
	if err != nil {
		return Shape{}, err
	}
	if len(required) > 0 {
		shape.Inline["required"] = required
	}
	shape.Empty = len(declarations) == 0
	if shape.Empty {
		shape.Declaration = "Record<string, never>"
	} else {
		shape.Declaration = "{\n" + strings.Join(declarations, "\n") + "\n}"
	}
	if shape.Type == "" {
		shape.Type = shape.Declaration
		shape.Schema = shape.Inline
	} else {
		r.decls[shape.Type] = shape.Declaration
	}
	return *shape, nil
}

func walk(t reflect.Type, active map[reflect.Type]bool, visit func(reflect.StructField, string, bool) error) error {
	if active[t] {
		return fmt.Errorf("重复嵌入 %s", t)
	}
	active[t] = true
	defer delete(active, t)
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() || f.Anonymous && f.Name == "Meta" {
			continue
		}
		tag := strings.Split(f.Tag.Get("json"), ",")
		name := tag[0]
		if name == "-" {
			continue
		}
		if name == "" && f.Anonymous {
			elem := f.Type
			if elem.Kind() == reflect.Pointer {
				elem = elem.Elem()
			}
			if elem.Kind() == reflect.Struct {
				if err := walk(elem, active, visit); err != nil {
					return err
				}
				continue
			}
		}
		if name == "" {
			name = f.Name
		}
		if err := visit(f, name, slices.Contains(tag, "omitempty") || slices.Contains(tag, "omitzero")); err != nil {
			return err
		}
	}
	return nil
}
