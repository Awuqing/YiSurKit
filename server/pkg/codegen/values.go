package codegen

import (
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Awuqing/YiSurKit/server/pkg/httpkit"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const maxNumber = 1<<53 - 1

type record map[string]any

// 按列定义解码，不让 JSON 数字先变成浮点数，也不接受未声明的字段。
func (h *resource) input(r *http.Request) ([]any, error) {
	body, err := httpkit.ReadBody(r, 1<<20)
	var obj map[string]json.RawMessage
	if err != nil || httpkit.StrictJSON(body, &obj) != nil || obj == nil {
		return nil, badInput
	}
	values := make([]any, len(h.columns))
	for i, c := range h.columns {
		raw := obj[c.API]
		delete(obj, c.API)
		if len(raw) == 0 || string(raw) == "null" {
			if c.Required {
				return nil, badInput
			}
			continue
		}
		var target any
		switch c.Kind {
		case "boolean":
			target = new(bool)
		case "integer":
			target = new(int64)
		case "decimal":
			target = new(float64)
		default:
			target = new(string)
		}
		if json.Unmarshal(raw, target) != nil {
			return nil, badInput
		}
		switch v := target.(type) {
		case *int64:
			values[i] = *v
		case *float64:
			values[i] = *v
		case *string:
			values[i] = *v
		case *bool:
			values[i] = *v
		}
		if !c.accepts(values[i]) {
			return nil, badInput
		}
	}
	if len(obj) > 0 {
		return nil, badInput
	}
	return values, nil
}

func (c column) accepts(value any) bool {
	switch v := value.(type) {
	case nil:
		return !c.Required
	case int64:
		return v >= -maxNumber && v <= maxNumber
	case float64:
		return math.Abs(v) <= maxNumber
	case bool:
		return true
	case string:
		if c.Kind == "date" {
			_, err := time.Parse(time.DateOnly, v)
			return err == nil
		}
		return utf8.ValidString(v) && !strings.ContainsRune(v, 0) && utf8.RuneCountInString(v) <= c.MaxLength && (!c.Required || strings.TrimSpace(v) != "")
	}
	return false
}

// 原表的 DATE 可能由驱动返回 time.Time 或未解析的字符串。不能把不兼容
// 的历史数据静默截断后再交给编辑器保存。
func (c column) stored(raw any) (any, error) {
	if raw == nil {
		return nil, nil
	}
	switch c.Kind {
	case "integer":
		var v sql.NullInt64
		err := v.Scan(raw)
		return v.Int64, err
	case "decimal":
		var v sql.NullFloat64
		err := v.Scan(raw)
		return v.Float64, err
	case "boolean":
		var v sql.NullBool
		err := v.Scan(raw)
		return v.Bool, err
	case "date":
		if d, ok := raw.(time.Time); ok {
			return d.Format(time.DateOnly), nil
		}
	}
	var v sql.NullString
	err := v.Scan(raw)
	return v.String, err
}

func (h *resource) scan(s storage.Scanner) (record, error) {
	var id, rev, created, updated int64
	args := []any{&id}
	if !h.bound {
		args = append(args, &rev, &created, &updated)
	}
	cols := make([]any, len(h.columns))
	for i := range cols {
		args = append(args, &cols[i])
	}
	if err := s.Scan(args...); err != nil {
		return nil, err
	}
	if id < 1 || id > maxNumber {
		return nil, incompatible
	}
	out := record{"id": id}
	for i, c := range h.columns {
		value, err := c.stored(cols[i])
		if err != nil || !c.accepts(value) {
			return nil, incompatible
		}
		out[c.API] = value
	}
	if h.bound {
		// 不给已有业务表增加版本列。写事务锁定记录后重新比较当前可编辑字段。
		// JSON 的键顺序稳定，取 52 位保证浏览器以整数无损往返。
		data, err := json.Marshal(out)
		if err != nil {
			return nil, incompatible
		}
		sum := sha256.Sum256(data)
		rev = int64(binary.BigEndian.Uint64(sum[:8])>>12) + 1
	} else {
		out["createdAt"], out["updatedAt"] = created, updated
	}
	out["revision"] = rev
	return out, nil
}
