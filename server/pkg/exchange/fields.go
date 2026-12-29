// Package exchange 处理受控数据集的工作簿与文本交换，数据权限由调用方复核。
package exchange

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

const (
	Chunk      = 256 << 10
	MaxInput   = 8 << 20
	MaxResult  = 64 << 20
	MaxRows    = 20000
	MaxExport  = 100000
	MaxColumns = 24
)

var (
	ErrFormat = errors.New("文件格式无效或文件包含公式、不支持的工作表")
	ErrLimit  = errors.New("文件、行数或单元格超过允许范围")
	ErrFields = errors.New("列标题、字段映射或数据转换无效")
)

func Fields(resource string) []p.ExchangeField {
	f := func(key, label string, write, required bool, opts ...string) p.ExchangeField {
		return p.ExchangeField{Key: key, Label: label, Import: write, Required: required, Transforms: append([]string{"plain"}, opts...)}
	}
	switch resource {
	case "users":
		return []p.ExchangeField{f("phone", "手机号", true, true, "phone"), f("name", "姓名", true, true, "mask"), f("email", "邮箱", true, false, "email"), f("unit", "部门编号", true, false), f("revision", "版本号", true, false), f("id", "用户编号", false, false, "identifier"), f("account", "登录名", false, false, "mask"), f("role", "角色编号", false, false), f("disabled", "已停用", false, false, "yesno"), f("createdAt", "创建时间", false, false, "date", "datetime")}
	case "units":
		return []p.ExchangeField{f("key", "部门编号", true, true), f("name", "部门名称", true, true), f("parent", "上级部门编号", true, true), f("position", "排序", true, false), f("revision", "版本号", true, false), f("enabled", "已启用", false, false, "yesno")}
	}
	return nil
}
func Format(f string) bool { return f == "csv" || f == "xlsx" || f == "json" }
func plain(s string, max int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= max && strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0
}
func Header(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && plain(s, 80) && !dangerous(s)
}
func Validate(resource string, columns []p.ExchangeColumn, headers []string, importing bool) error {
	fields := Fields(resource)
	if len(columns) == 0 || len(columns) > len(fields) {
		return ErrFields
	}
	keys, labels := map[string]bool{}, map[string]bool{}
	for _, c := range columns {
		i := slices.IndexFunc(fields, func(f p.ExchangeField) bool { return f.Key == c.Key })
		if i < 0 || !Header(c.Header) || keys[c.Key] || labels[c.Header] {
			return ErrFields
		}
		if importing {
			if !fields[i].Import || !slices.Contains(headers, c.Header) || c.Transform != "" && c.Transform != "plain" {
				return ErrFields
			}
		} else if c.Transform != "" && !slices.Contains(fields[i].Transforms, c.Transform) {
			return ErrFields
		}
		keys[c.Key], labels[c.Header] = true, true
	}
	for _, f := range fields {
		if importing && f.Required && !keys[f.Key] {
			return ErrFields
		}
	}
	return nil
}
func Convert(value, transform string) string {
	if value == "" {
		return ""
	}
	s := []rune(value)
	switch transform {
	case "mask":
		return string(s[0]) + "***"
	case "phone":
		if len(s) < 8 {
			return "****"
		}
		return string(s[:3]) + "****" + string(s[len(s)-4:])
	case "email":
		_, domain, ok := strings.Cut(value, "@")
		if !ok {
			return "***"
		}
		return string(s[0]) + "***@" + domain
	case "identifier":
		if len(s) < 8 {
			return "****"
		}
		return string(s[:2]) + "******" + string(s[len(s)-2:])
	case "date", "datetime":
		n, e := strconv.ParseInt(value, 10, 64)
		if e != nil {
			return ""
		}
		if transform == "date" {
			return time.Unix(n, 0).UTC().Format(time.DateOnly)
		}
		return time.Unix(n, 0).UTC().Format(time.RFC3339)
	case "yesno":
		if value == "true" || value == "1" {
			return "是"
		}
		return "否"
	}
	return value
}
func dangerous(value string) bool {
	s := strings.TrimSpace(value)
	return s != "" && strings.ContainsAny(s[:1], "=+-@")
}
