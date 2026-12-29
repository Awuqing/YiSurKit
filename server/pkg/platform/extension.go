package platform

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/codegen"
)

// Extension 的回调来自已编译的模块或固定的代码生成器。菜单和 ZIP 不能提供可执行代码。
type Extension struct {
	Tenant                     bool // 仅由应用开发者显式选择将扩展部署到每个独立租户库。
	Key, Name, Path, Component string
	Parent                     string
	Global                     bool
	Permissions                []string
	Describe                   func() (codegen.Spec, error)
	Report                     codegen.ReportReader // 可选，提供与模块列表相同的数据范围。
	Migrate                    func(context.Context, *sql.DB) error
	Register                   func(*http.ServeMux, *sql.DB, func(*http.Request, string) bool) error
}

func (s *Server) extensions(ctx context.Context) error {
	for _, ext := range s.cfg.Extensions {
		mount, err := s.prepareExtension(ctx, ext)
		if err != nil {
			return err
		}
		mount()
	}
	return nil
}

// 先验证并准备独立的路由，再在安装成功后一次挂载。
func (s *Server) prepareExtension(ctx context.Context, ext Extension) (func(), error) {
	if !validKey(ext.Key) || ext.Path != "/generated/"+ext.Key || ext.Component != "generated."+ext.Key || len(ext.Permissions) == 0 || ext.Migrate == nil || ext.Register == nil {
		return nil, errors.New("无效的系统扩展")
	}
	if err := ext.Migrate(ctx, s.db); err != nil {
		return nil, err
	}
	sub := http.NewServeMux()
	allow := func(r *http.Request, permission string) bool {
		req, ok := r.Context().Value(extensionKey{}).(*request)
		if !ok || !slices.Contains(ext.Permissions, permission) || !req.allowed(permission) {
			return false
		}
		actor := req.actor.For(permission)
		if ext.Global && actor.Role.Scope != "all" {
			return false
		}
		req.session.Role.Scope = actor.Role.Scope
		return true
	}
	if err := ext.Register(sub, s.db, allow); err != nil {
		return nil, err
	}
	prefix := "/v1" + ext.Path
	h := func(w http.ResponseWriter, r *http.Request) {
		suffix := strings.TrimPrefix(r.URL.Path, prefix)
		if suffix != "" && suffix != "/schema" {
			if _, rel, ok := strings.Cut(suffix, "/related/"); ok && rel != "" && !strings.Contains(rel, "/") && len(s.definition().generated[ext.Key].Relations) > 0 {
				suffix = relatedPattern
			} else {
				suffix = "/{id}"
			}
		}
		op := Operation{Name: generatedOperation(ext.Key, r.Method, suffix), Method: r.Method, Path: prefix + suffix, Permission: "session"}
		if len(ext.Permissions) == 4 {
			pos, ok := map[string]int{"GET": 0, "POST": 1, "PUT": 2, "DELETE": 3}[r.Method]
			if ok {
				op.Permission = ext.Permissions[pos]
			}
		}
		c := s.newRequest(w, r, op)
		if err := c.authorize(); err != nil {
			writeProblem(w, c.id, err)
			return
		}
		if !strings.HasPrefix(r.URL.Path, prefix) {
			writeProblem(w, c.id, missing)
			return
		}
		ctx := context.WithValue(r.Context(), extensionKey{}, c)
		if checks := s.definition().references[ext.Key]; len(checks) > 0 {
			switch r.Method {
			case http.MethodPost, http.MethodPut:
				ctx = codegen.WithReferences(ctx, checks, c.referenceVisible)
			case http.MethodGet:
				if suffix == "" {
					// 即使从子表菜单直接录入，也可用主表声明的选择器。未授权时不返回模块名。
					fields := slices.Clone(checks)
					for i, check := range fields {
						if !c.allowed("generated." + check.Target + ".read") {
							fields[i].Target = ""
						}
					}
					ctx = codegen.WithReferences(ctx, fields, nil)
				}
			}
		}
		if s.cfg.active["recycle"] && r.Method == http.MethodDelete && !ext.Global {
			ctx = codegen.WithRecycle(ctx, c.recordRecycling(ext))
		}
		sub.ServeHTTP(w, r.WithContext(ctx))
	}

	return func() {
		s.mux.HandleFunc(prefix, h)
		s.mux.HandleFunc(prefix+"/", h)
	}, nil
}

// Principal 返回通过宿主鉴权的当前账号，供扩展按需追加行级过滤。
func Principal(r *http.Request) (id string, ok bool) {
	c, ok := r.Context().Value(extensionKey{}).(*request)
	if !ok {
		return "", false
	}
	return c.session.User.ID, true
}
func Scope(r *http.Request) (userID, unit, scope string, ok bool) {
	c, ok := r.Context().Value(extensionKey{}).(*request)
	if !ok {
		return "", "", "", false
	}
	return c.session.User.ID, c.session.User.Unit, c.session.Role.Scope, true
}

type extensionKey struct{}
