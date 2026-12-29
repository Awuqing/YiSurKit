// Package httpkit 通过标准库路由承载显式声明的强类型接口，不依赖容器或全局注册表。
package httpkit

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
)

type Meta struct{}
type Route struct{ Method, Path string }
type Operation struct {
	Route
	Name, Security, Summary, Group string
	Input, Output                  reflect.Type
	call                           reflect.Value
}
type Middleware func(http.Handler) http.Handler
type Router struct {
	mux      *http.ServeMux
	routes   []Route
	fallback http.Handler
}

func New(fallback http.Handler) *Router { return &Router{mux: http.NewServeMux(), fallback: fallback} }
func (r *Router) Routes() []Route       { return slices.Clone(r.routes) }
func (r *Router) Handle(method, path string, h http.Handler, guards ...Middleware) {
	for i := len(guards) - 1; i >= 0; i-- {
		h = guards[i](h)
	}
	r.mux.Handle(method+" "+path, h)
	r.routes = append(r.routes, Route{method, path})
}
func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if r.fallback != nil {
		if _, p := r.mux.Handler(req); p == "" {
			r.fallback.ServeHTTP(w, req)
			return
		}
	}
	r.mux.ServeHTTP(w, req)
}

// Bind 只从显式的契约注册方法，不扫描服务结构体上其他导出函数。
func Bind[T any](router *Router, prefix string, service T, wrap func(Operation) http.Handler) error {
	it := reflect.TypeFor[T]()
	v := reflect.ValueOf(service)
	if it.Kind() != reflect.Interface || !v.IsValid() || wrap == nil {
		return errors.New("需要指定接口、实现和适配器")
	}
	for i := 0; i < it.NumMethod(); i++ {
		m := it.Method(i)
		if m.Type.NumIn() != 2 || m.Type.In(0) != reflect.TypeFor[context.Context]() || m.Type.NumOut() != 2 || m.Type.Out(1) != reflect.TypeFor[error]() || m.Type.In(1).Kind() != reflect.Pointer || m.Type.In(1).Elem().Kind() != reflect.Struct {
			return fmt.Errorf("接口签名不正确 %s", m.Name)
		}
		input := m.Type.In(1).Elem()
		if input.NumField() == 0 || input.Field(0).Type != reflect.TypeFor[Meta]() {
			return fmt.Errorf("缺少路由元数据 %s", m.Name)
		}
		tag := input.Field(0).Tag
		path, method := tag.Get("path"), strings.ToUpper(tag.Get("method"))
		if !strings.HasPrefix(path, "/") || !slices.Contains([]string{"GET", "POST", "PUT", "PATCH", "DELETE"}, method) {
			return fmt.Errorf("未注册路由 %s", m.Name)
		}
		op := Operation{Route: Route{method, prefix + path}, Name: m.Name, Security: tag.Get("security"), Summary: tag.Get("summary"), Group: tag.Get("tags"), Input: input, Output: m.Type.Out(0), call: v.MethodByName(m.Name)}
		for _, r := range router.routes {
			if op.Route == r {
				return fmt.Errorf("路由重复 %s %s", method, path)
			}
		}
		router.Handle(method, op.Path, wrap(op))
	}
	return nil
}
func (op Operation) Invoke(ctx context.Context, input any) (any, error) {
	if reflect.TypeOf(input) != reflect.PointerTo(op.Input) {
		return nil, ErrInput
	}
	out := op.call.Call([]reflect.Value{reflect.ValueOf(ctx), reflect.ValueOf(input)})
	if !out[1].IsNil() {
		return nil, out[1].Interface().(error)
	}
	return out[0].Interface(), nil
}
