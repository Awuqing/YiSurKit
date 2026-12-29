package storage

import (
	"context"
	"strings"
)

// skipToken 跳过字符串、标识符、行注释、块注释或 PostgreSQL 美元引号。
func skipToken(s string, i int, d Dialect) int {
	c := s[i]
	if c == '\'' || c == '"' || c == '\x60' {
		backslash := d == MySQL && c == '\'' || d == PostgreSQL && c == '\'' && i > 0 && (s[i-1] == 'e' || s[i-1] == 'E')
		for j := i + 1; j < len(s); j++ {
			if backslash && s[j] == '\\' {
				j++
				continue
			}
			if s[j] != c {
				continue
			}
			if j+1 < len(s) && s[j+1] == c {
				j++
				continue
			}
			return j + 1
		}
		return len(s)
	}
	// MySQL 的双连字符后必须有空白，例如 2--1 是算术表达式。
	line := c == '-' && strings.HasPrefix(s[i:], "--") && (d != MySQL || i+2 == len(s) || s[i+2] <= ' ')
	if line || d == MySQL && c == '#' {
		if n := strings.IndexByte(s[i:], '\n'); n >= 0 {
			return i + n + 1
		}
		return len(s)
	}
	if c == '/' && strings.HasPrefix(s[i:], "/*") {
		depth := 1
		for j := i + 2; j+1 < len(s); j++ {
			if d == PostgreSQL && s[j:j+2] == "/*" {
				depth++
				j++
				continue
			}
			if s[j:j+2] == "*/" {
				depth--
				if depth == 0 {
					return j + 2
				}
				j++
			}
		}
		return len(s)
	}
	if d == PostgreSQL && c == '$' {
		for j := i + 1; j < len(s); j++ {
			v := s[j]
			if v == '$' {
				tag := s[i : j+1]
				if end := strings.Index(s[j+1:], tag); end >= 0 {
					return j + 1 + end + len(tag)
				}
				return len(s)
			}
			if !(v == '_' || v >= 'a' && v <= 'z' || v >= 'A' && v <= 'Z' || j > i+1 && v >= '0' && v <= '9') {
				break
			}
		}
	}
	return i
}

// MySQL 按顶层分号逐句执行受信迁移，无需为应用连接启用 multiStatements。
// 只接受普通 SQL，客户端 DELIMITER 指令和多语句存储过程不属于此接口。
func (d Dialect) runScript(ctx context.Context, db executor, script string) error {
	if d != MySQL {
		_, err := db.ExecContext(ctx, script)
		return err
	}
	start := 0
	code := false
	for i := 0; i <= len(script); {
		if i == len(script) || script[i] == ';' {
			if code {
				if _, err := db.ExecContext(ctx, strings.TrimSpace(script[start:i])); err != nil {
					return err
				}
			}
			i++
			start = i
			code = false
			continue
		}
		if next := skipToken(script, i, d); next > i {
			if script[i] != '#' && script[i] != '-' && script[i] != '/' || strings.HasPrefix(script[i:], "/*!") {
				code = true
			}
			i = next
			continue
		}
		if script[i] > ' ' {
			code = true
		}
		i++
	}
	return nil
}
