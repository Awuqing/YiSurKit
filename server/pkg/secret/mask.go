package secret

import "strings"

func ValidMask(kind string) bool {
	switch kind {
	case "", "phone", "email", "document", "name", "hidden":
		return true
	}
	return false
}

// Mask 用于展示和导出。空规则保留原值，未知规则、过短或格式不匹配的数据不显示原文。
func Mask(kind, value string) string {
	if kind == "" || value == "" {
		return value
	}
	s := []rune(strings.TrimSpace(value))
	switch kind {
	case "phone":
		if len(s) >= 10 && len(s) <= 15 && strings.Trim(string(s), "0123456789") == "" {
			return string(s[:3]) + "****" + string(s[len(s)-4:])
		}
	case "email":
		before, after, ok := strings.Cut(string(s), "@")
		if ok && before != "" && after != "" && !strings.ContainsAny(after, "@\t \r\n") {
			return string(s[0]) + "***@" + after
		}
	case "document":
		if len(s) >= 10 {
			return string(s[:2]) + "********" + string(s[len(s)-2:])
		}
	case "name":
		if len(s) > 0 {
			return string(s[0]) + "***"
		}
	}
	return "***"
}
