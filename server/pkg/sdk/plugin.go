package sdk

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"strings"
)

var pluginID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)

// Plugin 复用受信客户端的会话、CSRF、服务凭据及错误处理。
// path 为相对插件根目录的路径，例如 /notes/42。GET 的查询条件用带 json 标签的结构体传入。
func Plugin[T any](ctx context.Context, c *Client, key, method, path string, input any) (T, error) {
	var empty T
	if c == nil || !pluginID.MatchString(key) || !strings.HasPrefix(path, "/") || len(path) > 2048 {
		return empty, errors.New("无效的插件或路径")
	}
	for _, part := range strings.Split(path[1:], "/") {
		if !segment.MatchString(part) || part == "." || part == ".." {
			return empty, errors.New("插件路径参数无效")
		}
	}
	switch method {
	case http.MethodGet:
		if input != nil && reflect.TypeOf(input).Kind() != reflect.Struct {
			return empty, errors.New("查询条件需要使用结构体")
		}
	case http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch:
	default:
		return empty, errors.New("插件操作无效")
	}
	return invoke[T](ctx, c, method, "/v1/plugins/"+key+path, nil, input, "")
}
