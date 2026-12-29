package openapi

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

func literal(schema Object, raw string) (any, error) {
	switch schema["type"] {
	case "integer":
		return strconv.ParseInt(raw, 10, 64)
	case "number":
		return strconv.ParseFloat(raw, 64)
	case "boolean":
		return strconv.ParseBool(raw)
	}
	return raw, nil
}

// constraints 将公开的校验和字段说明映射到 JSON Schema。人类可读说明保留在字段上。
func constraints(f reflect.StructField, schema Object) (bool, error) {
	if note := f.Tag.Get("dc"); note != "" {
		schema["description"] = note
	}
	if d, ok := f.Tag.Lookup("d"); ok {
		value, err := literal(schema, d)
		if err != nil {
			return false, err
		}
		schema["default"] = value
	}
	required := false
	for _, rule := range strings.Split(f.Tag.Get("v"), "|") {
		key, arg, _ := strings.Cut(rule, ":")
		switch key {
		case "", "phone", "alpha-dash", "url":
			// 自定义校验由运行时完成，不推断不等价的正则。
		case "required":
			required = true
		case "in":
			var values []any
			for _, s := range strings.Split(arg, ",") {
				v, err := literal(schema, s)
				if err != nil {
					return false, err
				}
				values = append(values, v)
			}
			schema["enum"] = values
		case "length", "min-length", "max-length", "between", "min", "max":
			lo, hi := "minimum", "maximum"
			if key == "length" || strings.HasSuffix(key, "-length") {
				lo, hi = "minLength", "maxLength"
				if schema["type"] == "array" {
					lo, hi = "minItems", "maxItems"
				}
			}
			args := strings.Split(arg, ",")
			n := 1
			if key == "length" || key == "between" {
				n = 2
			}
			if len(args) != n {
				return false, fmt.Errorf("约束缺少范围 %s", rule)
			}
			for i, part := range args {
				value, err := strconv.ParseInt(part, 10, 64)
				if err != nil {
					return false, err
				}
				if i == 1 || strings.HasPrefix(key, "max") {
					schema[hi] = value
				} else {
					schema[lo] = value
				}
			}
		default:
			return false, fmt.Errorf("未识别的校验规则 %q", key)
		}
	}
	return required, nil
}
