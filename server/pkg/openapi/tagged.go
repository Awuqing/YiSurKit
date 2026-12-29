package openapi

import (
	"context"
	"fmt"
	"reflect"
	"strings"
)

// Tagged 适配使用嵌入 Meta 字段定义 path、method、tags、summary、security 的契约。
// Req/Res 的 Schema 引用和内联结构与 TypeScript 声明来自同一 Registry。
type Tagged struct {
	Name, Method, Path, Summary, Tag string
	Security                         []string
	Input, Output                    Shape
}

func (r *Registry) Contracts(prefix string, interfaces ...reflect.Type) ([]Tagged, error) {
	var routes []Tagged
	for _, t := range interfaces {
		if t == nil || t.Kind() != reflect.Interface {
			return nil, fmt.Errorf("契约必须是接口 %v", t)
		}
		for i := 0; i < t.NumMethod(); i++ {
			m := t.Method(i)
			sig := m.Type
			if sig.NumIn() != 2 || sig.NumOut() != 2 || sig.In(0) != reflect.TypeFor[context.Context]() || sig.Out(1) != reflect.TypeFor[error]() || sig.In(1).Kind() != reflect.Pointer || sig.In(1).Elem().Kind() != reflect.Struct || sig.In(1).Elem().NumField() == 0 || sig.Out(0).Kind() != reflect.Pointer || sig.Out(0).Elem().Kind() != reflect.Struct {
				return nil, fmt.Errorf("接口签名不匹配 %s.%s", t.Name(), m.Name)
			}
			meta := sig.In(1).Elem().Field(0)
			tag := meta.Tag
			if !meta.Anonymous || meta.Name != "Meta" || tag.Get("method") == "" || !strings.HasPrefix(tag.Get("path"), "/") || tag.Get("tags") == "" || tag.Get("summary") == "" {
				return nil, fmt.Errorf("接口缺少路由标记 %s.%s", t.Name(), m.Name)
			}
			input, err := r.Describe(sig.In(1))
			if err != nil {
				return nil, err
			}
			output, err := r.Describe(sig.Out(0))
			if err != nil {
				return nil, err
			}
			o := Tagged{Name: tag.Get("tags") + m.Name, Method: strings.ToLower(tag.Get("method")), Path: prefix + tag.Get("path"), Tag: tag.Get("tags"), Summary: tag.Get("summary"), Input: input, Output: output}
			if raw := tag.Get("security"); raw != "" {
				o.Security = strings.Split(raw, ",")
			}
			routes = append(routes, o)
		}
	}
	return routes, nil
}

// Operation 按宿主定义的成功模型和失败响应生成带参数的普通操作。
// 仅含路径、查询或 header 参数的请求没有 JSON 正文。
func (r Tagged) Operation(success, problem Object) Object {
	op := Object{"operationId": r.Name, "tags": []string{r.Tag}, "summary": r.Summary, "responses": Object{"200": Response(r.Summary, success), "default": problem}}
	if len(r.Security) > 0 {
		group := Object{}
		for _, name := range r.Security {
			group[name] = []string{}
		}
		op["security"] = []Object{group}
	}
	if len(r.Input.Parameters) > 0 {
		op["parameters"] = r.Input.Parameters
	}
	if !r.Input.Empty {
		body := r.Input.Schema
		if len(r.Input.Parameters) > 0 {
			body = r.Input.Inline
		}
		op["requestBody"] = Body(body)
	}
	return op
}
