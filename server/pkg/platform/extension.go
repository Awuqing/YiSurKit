package platform

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
)

// Extension 只接受编译进应用的模块。菜单或 ZIP 不能在运行时注册服务端代码。
type Extension struct {
	Key, Name, Path, Component string
	Permissions                []string
	Migrate                    func(context.Context, *sql.DB) error
	Register                   func(*http.ServeMux, *sql.DB, func(*http.Request, string) bool) error
}

func (s *Server) extensions(ctx context.Context) error {
	for _, ext := range s.cfg.Extensions {
		if !validKey(ext.Key) || ext.Path != "/generated/"+ext.Key || ext.Component != "generated."+ext.Key || len(ext.Permissions) == 0 || ext.Migrate == nil || ext.Register == nil {
			return errors.New("无效的系统扩展")
		}
		if err := ext.Migrate(ctx, s.db); err != nil {
			return err
		}
		sub := http.NewServeMux()
		allow := func(r *http.Request, permission string) bool {
			req, ok := r.Context().Value(extensionKey{}).(*request)
			return ok && slices.Contains(ext.Permissions, permission) && req.allowed(permission)
		}
		if err := ext.Register(sub, s.db, allow); err != nil {
			return err
		}
		prefix := "/v1" + ext.Path
		h := func(w http.ResponseWriter, r *http.Request) {
			c := s.newRequest(w, r, Operation{Name: ext.Key, Permission: "session"})
			if err := c.authorize(); err != nil {
				writeProblem(w, c.id, err)
				return
			}
			if !strings.HasPrefix(r.URL.Path, prefix) {
				writeProblem(w, c.id, missing)
				return
			}
			sub.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), extensionKey{}, c)))
		}
		s.mux.HandleFunc(prefix, h)
		s.mux.HandleFunc(prefix+"/", h)
	}
	return nil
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
