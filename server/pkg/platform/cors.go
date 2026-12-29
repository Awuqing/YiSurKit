package platform

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// 跨站调用显式开启，仅向已登记来源开放程序接口。Cookie 和浏览器会话仅在本站使用。
func (cfg *Config) prepareOrigins(embedded bool) error {
	cfg.APIOrigins = slices.Clone(cfg.APIOrigins)
	for i, raw := range cfg.APIOrigins {
		origin := strings.TrimSpace(raw)
		u, err := url.Parse(origin)
		if err != nil || embedded || u.Hostname() == "" || u.User != nil || strings.ContainsAny(u.Host, "* ,") || u.Scheme+"://"+u.Host != origin ||
			(u.Scheme != "https" && !(u.Scheme == "http" && cfg.Local && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()))) {
			return errors.New("API_ORIGINS 只接受独立后台明确的 HTTPS 来源，本地调试可用回环地址")
		}
		cfg.APIOrigins[i] = origin
	}
	slices.Sort(cfg.APIOrigins)
	cfg.APIOrigins = slices.Compact(cfg.APIOrigins)
	return nil
}

func (s *Server) acceptOrigin(w http.ResponseWriter, r *http.Request, id string) bool {
	if len(s.cfg.APIOrigins) > 0 {
		w.Header().Add("Vary", "Origin")
	}
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return true
	}
	reject := func() bool { writeProblem(w, id, denied); return false }
	if len(origins) != 1 || origins[0] == "" {
		return reject()
	}
	origin := origins[0]
	if origin == s.origin {
		return true
	}
	scheme := "https://"
	if r.TLS == nil {
		scheme = "http://"
	}
	if (!s.embedded || s.cfg.Local) && origin == scheme+r.Host {
		return true
	}
	if s.embedded || !s.cfg.active["apikeys"] || !slices.Contains(s.cfg.APIOrigins, origin) || len(r.Header.Values("Cookie")) > 0 {
		return reject()
	}
	method := r.Method
	preflight := method == "OPTIONS"
	if preflight {
		if len(r.Header.Values("Access-Control-Request-Method")) != 1 {
			return reject()
		}
		method = r.Header.Get("Access-Control-Request-Method")
		w.Header().Add("Vary", "Access-Control-Request-Method")
		w.Header().Add("Vary", "Access-Control-Request-Headers")
		auth := false
		for _, list := range r.Header.Values("Access-Control-Request-Headers") {
			for _, v := range strings.Split(list, ",") {
				switch strings.ToLower(strings.TrimSpace(v)) {
				case "authorization":
					auth = true
				case "accept", "content-type", "idempotency-key", "x-request-id", "traceparent", "tracestate":
				default:
					return reject()
				}
			}
		}
		if !auth {
			return reject()
		}
	} else if len(r.Header.Values("Authorization")) != 1 || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer "+credentialPrefix) {
		return reject()
	}
	candidate := new(http.Request)
	*candidate = *r
	candidate.Method = method
	_, pattern := s.mux.Handler(candidate)
	if pattern == "" {
		return reject()
	}
	allowed := false
	for _, op := range s.catalog() {
		if op.Method == method && programmatic(op) && (pattern == method+" "+op.Path || strings.HasPrefix(op.Name, "generated.") && strings.HasPrefix(r.URL.Path, "/v1/generated/") && strings.HasPrefix(op.Path, strings.TrimSuffix(pattern, "/")+"/")) {
			allowed = true
			break
		}
	}
	if !allowed {
		return reject()
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	if !preflight {
		w.Header().Set("Access-Control-Expose-Headers", "X-Request-ID, Retry-After, Deprecation, X-API-Successor")
		return true
	}
	w.Header().Set("Access-Control-Allow-Methods", method)
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, Idempotency-Key, X-Request-ID, Traceparent, Tracestate")
	w.Header().Set("Access-Control-Max-Age", "600")
	w.WriteHeader(http.StatusNoContent)
	return false
}
