package openapi

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
)

type Document struct {
	Info            Object
	Paths           Object
	Schemas         Object
	SecuritySchemes Object
	ids             map[string]bool
}

func New(title, version, cookie string) *Document {
	return &Document{
		Info: Object{"title": title, "version": version}, Paths: Object{}, Schemas: Object{}, ids: map[string]bool{},
		SecuritySchemes: Object{
			"session": Object{"type": "apiKey", "name": cookie, "in": "cookie"},
			"csrf":    Object{"type": "apiKey", "name": "X-CSRF-Token", "in": "header"},
		},
	}
}
func Content(schema Object) Object { return Object{"application/json": Object{"schema": schema}} }
func Response(description string, schema Object) Object {
	return Object{"description": description, "content": Content(schema)}
}
func Body(schema Object) Object { return Object{"required": true, "content": Content(schema)} }
func Parameter(name, in string, required bool, schema Object) Object {
	return Object{"name": name, "in": in, "required": required, "schema": schema}
}

var placeholder = regexp.MustCompile(`\{([a-zA-Z_][a-zA-Z0-9_]*)\}`)

// Add 核对方法、路径参数、操作名和声明的安全方案后才注册。
func (d *Document) Add(method, path string, op Object) error {
	method = strings.ToLower(method)
	switch method {
	case "get", "post", "put", "patch", "delete", "head", "options":
	default:
		return fmt.Errorf("未识别的方法 %q", method)
	}
	id, _ := op["operationId"].(string)
	if id == "" || d.ids[id] || !strings.HasPrefix(path, "/") {
		return fmt.Errorf("操作标识重复或路由无效 %q %s", id, path)
	}
	if method == "get" && op["requestBody"] != nil {
		return fmt.Errorf("查询不能包含正文 %s", id)
	}
	if security, ok := op["security"].([]Object); ok {
		for _, set := range security {
			for name := range set {
				if d.SecuritySchemes[name] == nil {
					return fmt.Errorf("%s 缺少安全方案 %s", id, name)
				}
			}
		}
	}
	want := map[string]bool{}
	for _, part := range placeholder.FindAllStringSubmatch(path, -1) {
		want[part[1]] = true
	}
	params, _ := op["parameters"].([]Object)
	for _, p := range params {
		if p["in"] == "path" {
			name, _ := p["name"].(string)
			if !want[name] || p["required"] != true {
				return fmt.Errorf("路径参数不匹配 %s %s", id, name)
			}
			delete(want, name)
		}
	}
	if len(want) > 0 {
		return fmt.Errorf("缺少路径参数 %s", id)
	}
	if d.Paths[path] == nil {
		d.Paths[path] = Object{}
	}
	pathItem := d.Paths[path].(Object)
	if pathItem[method] != nil {
		return fmt.Errorf("重复接口 %s %s", method, path)
	}
	pathItem[method] = op
	d.ids[id] = true
	return nil
}

func (d *Document) Include(schemas Object) error {
	for name, schema := range schemas {
		if d.Schemas[name] != nil {
			return fmt.Errorf("重复模型 %s", name)
		}
		d.Schemas[name] = schema
	}
	return nil
}

// Encode 仅包含接口实际引用的模型。循环引用会终止，引用缺失时拒绝输出。
func (d *Document) Encode() ([]byte, error) {
	included := Object{}
	var visit func(any) error
	visit = func(x any) error {
		switch v := x.(type) {
		case Object:
			if ref, ok := v["$ref"].(string); ok {
				name, local := strings.CutPrefix(ref, "#/components/schemas/")
				if !local || d.Schemas[name] == nil {
					return fmt.Errorf("缺少引用 %s", ref)
				}
				if included[name] == nil {
					included[name] = d.Schemas[name]
					if err := visit(included[name]); err != nil {
						return err
					}
				}
			}
			for _, item := range v {
				if err := visit(item); err != nil {
					return err
				}
			}
		case []Object:
			for _, item := range v {
				if err := visit(item); err != nil {
					return err
				}
			}
		case []any:
			for _, item := range v {
				if err := visit(item); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := visit(d.Paths); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(Object{"openapi": "3.1.0", "info": d.Info, "paths": d.Paths, "components": Object{"schemas": included, "securitySchemes": d.SecuritySchemes}}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// Operation 与宿主路由描述符使用同样的字段，生成器不引入宿主服务自身。
type Operation struct {
	Name, Method, Path, Permission, Summary string
	Input, Output                           reflect.Type
	Idempotent                              bool
}

type Call struct {
	Operation
	InputName, OutputName string
	Variables             []string
}

// System 为直接返回 JSON 的系统接口同时构建 HTTP 契约和 SDK 调用信息。
// 宿主可将外部路径和操作标识提前重映射，再通过 namespace 区分同名模型。
func (d *Document) System(ops []Operation, problem reflect.Type, namespace string) ([]Call, map[string]string, error) {
	r := NewRegistry(Options{QueryTypes: true, SchemaName: func(t reflect.Type) string { return namespace + t.Name() }})
	failure, err := r.Describe(problem)
	if err != nil {
		return nil, nil, err
	}
	var calls []Call
	for _, o := range ops {
		in, err := r.Describe(o.Input)
		if err != nil {
			return nil, nil, err
		}
		out, err := r.Describe(o.Output)
		if err != nil {
			return nil, nil, err
		}
		call := Call{Operation: o, InputName: in.Type, OutputName: out.Type}
		method := strings.ToUpper(o.Method)
		op := Object{"summary": o.Summary, "operationId": o.Name, "x-permission": o.Permission, "responses": Object{
			"200": Response("成功", out.Schema), "default": Response("请求失败", failure.Schema),
		}}
		var params []Object
		for _, match := range placeholder.FindAllStringSubmatch(o.Path, -1) {
			call.Variables = append(call.Variables, match[1])
			params = append(params, Parameter(match[1], "path", true, Object{"type": "string"}))
		}
		switch {
		case len(in.Parameters) > 0 && method == "GET":
			params = append(params, in.Parameters...)
		case in.Type == "Page":
			params = append(params, Parameter("offset", "query", false, Object{"type": "integer", "minimum": 0, "default": 0}), Parameter("limit", "query", false, Object{"type": "integer", "minimum": 1, "maximum": 200, "default": 50}))
		case in.Type == "Empty":
		default:
			op["requestBody"] = Body(in.Schema)
		}
		if o.Permission != "public" {
			sec := Object{"session": []string{}}
			if method != "GET" {
				sec["csrf"] = []string{}
			}
			op["security"] = []Object{sec}
		}
		if o.Idempotent {
			params = append(params, Parameter("Idempotency-Key", "header", true, Object{"type": "string", "minLength": 16, "maxLength": 128}))
		}
		if len(params) > 0 {
			op["parameters"] = params
		}
		if err = d.Add(method, o.Path, op); err != nil {
			return nil, nil, err
		}
		calls = append(calls, call)
	}
	return calls, r.Declarations(), d.Include(r.Schemas())
}
