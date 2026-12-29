package cluster

import (
	"context"
	"net/http"
	"regexp"
	"strings"
)

type traceKey struct{}

type trace struct{ id, parent string }

var (
	validID     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	validParent = regexp.MustCompile(`^00-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}$`)
)

// WithHeaders 只保存一个合法请求号和 W3C 00 版 traceparent。
// 重复、格式无效以及其它入站头都不会进入服务间请求。
func WithHeaders(ctx context.Context, h http.Header) context.Context {
	var t trace
	if v := single(h, "X-Request-Id"); validID.MatchString(v) {
		t.id = v
	}
	if v := single(h, "Traceparent"); validParent.MatchString(v) &&
		v[3:35] != "00000000000000000000000000000000" && v[36:52] != "0000000000000000" {
		t.parent = v
	}
	return context.WithValue(ctx, traceKey{}, t)
}

func single(h http.Header, name string) string {
	value := ""
	for k, v := range h {
		if !strings.EqualFold(k, name) {
			continue
		}
		if len(v) != 1 || value != "" || v[0] == "" {
			return ""
		}
		value = v[0]
	}
	return value
}

// Headers 返回白名单头的独立副本。
func Headers(ctx context.Context) http.Header {
	h := make(http.Header)
	t, _ := ctx.Value(traceKey{}).(trace)
	if t.id != "" {
		h.Set("X-Request-ID", t.id)
	}
	if t.parent != "" {
		h.Set("traceparent", t.parent)
	}
	return h
}
