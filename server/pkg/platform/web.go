package platform

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// WithWeb 同源提供独立构建的入口和静态资源，API 继续走原有鉴权，不回退到首页。
func (s *Server) WithWeb(dir string) (http.Handler, error) {
	if info, err := os.Lstat(filepath.Join(dir, "index.html")); err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("Web 目录缺少 index.html")
	}
	if info, err := os.Lstat(filepath.Join(dir, "assets")); err != nil || !info.IsDir() {
		return nil, errors.New("Web 目录缺少 assets")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tenantPage := false
		if strings.HasPrefix(r.URL.Path, "/t/") && s.tenants != nil {
			k, rest, hasSlash := strings.Cut(strings.TrimPrefix(r.URL.Path, "/t/"), "/")
			if !tenantPattern.MatchString(k) {
				http.NotFound(w, r)
				return
			}
			if !hasSlash {
				http.Redirect(w, r, "/t/"+k+"/", http.StatusTemporaryRedirect)
				return
			}
			tenantPage = rest == ""
		}
		if strings.HasPrefix(r.URL.Path, "/v1/") || strings.HasPrefix(r.URL.Path, "/t/") && !tenantPage {
			s.ServeHTTP(w, r)
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" || tenantPage {
			name = "index.html"
		}
		if name != "index.html" && (!strings.HasPrefix(name, "assets/") || strings.Count(name, "/") != 1 || !fs.ValidPath(name)) {
			http.NotFound(w, r)
			return
		}
		file := filepath.Join(dir, name)
		info, err := os.Lstat(file)
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; frame-ancestors 'none'; base-uri 'none'; object-src 'none'")
		if name == "index.html" {
			w.Header().Set("Cache-Control", "no-store")
		} else {
			w.Header().Set("Cache-Control", "public,max-age=31536000,immutable")
		}
		http.ServeFile(w, r, file)
	}), nil
}
