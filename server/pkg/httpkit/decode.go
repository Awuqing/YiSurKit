package httpkit

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

var (
	ErrInput       = errors.New("请求字段或参数来源不正确")
	ErrBodySize    = errors.New("请求正文过大")
	ErrContentType = errors.New("请求正文需要 application/json")
	alphaDash      = regexp.MustCompile("^[A-Za-z0-9_-]+$")
	phone          = regexp.MustCompile("^1[3-9][0-9]{9}$")
	layouts        sync.Map
)

type field struct {
	index             []int
	name, source, def string
	rules             []string
}
type mapping struct {
	fields  []field
	origins map[string]string
}

func layout(t reflect.Type) *mapping {
	if v, ok := layouts.Load(t); ok {
		return v.(*mapping)
	}
	m := &mapping{origins: map[string]string{}}
	for _, f := range reflect.VisibleFields(t) {
		k, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if !f.IsExported() || k == "" || k == "-" {
			continue
		}
		source := f.Tag.Get("in")
		m.origins[k] = source
		m.fields = append(m.fields, field{f.Index, k, source, f.Tag.Get("d"), strings.Split(f.Tag.Get("v"), "|")})
	}
	v, _ := layouts.LoadOrStore(t, m)
	return v.(*mapping)
}
func ReadBody(r *http.Request, max int64) ([]byte, error) {
	if max <= 0 || r.ContentLength > max {
		return nil, ErrBodySize
	}
	if r.Body == nil {
		return nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	if err != nil {
		return nil, ErrInput
	}
	if int64(len(raw)) > max {
		return nil, ErrBodySize
	}
	return raw, nil
}

// Decode 严格区分路径、请求头、查询和正文，不允许同名参数相互覆盖。
func (op Operation) Decode(r *http.Request, body []byte) (any, error) {
	if op.Input == nil || op.Input.Kind() != reflect.Struct || r == nil || r.URL == nil {
		return nil, ErrInput
	}
	value := reflect.New(op.Input)
	m := layout(op.Input)
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, ErrInput
	}
	for k, v := range query {
		if len(v) != 1 || m.origins[k] != "query" {
			return nil, ErrInput
		}
	}
	var data map[string]json.RawMessage
	if len(body) > 0 {
		if r.Method == "GET" || r.Method == "DELETE" {
			return nil, ErrInput
		}
		content, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if e != nil || content != "application/json" {
			return nil, ErrContentType
		}
		if !utf8.Valid(body) || json.Unmarshal(body, &data) != nil || data == nil {
			return nil, ErrInput
		}
		for k, v := range data {
			if source, ok := m.origins[k]; !ok || source != "" || bytes.Equal(v, []byte("null")) {
				return nil, ErrInput
			}
		}
		if e := StrictJSON(body, value.Interface()); e != nil {
			return nil, e
		}
	}
	for _, f := range m.fields {
		dst, e := value.Elem().FieldByIndexErr(f.index)
		if e != nil || !dst.CanSet() {
			return nil, ErrInput
		}
		_, present := data[f.name]
		var text string
		switch f.source {
		case "path":
			text = r.PathValue(f.name)
			present = text != "" && !strings.ContainsAny(text, "/\\\x00")
			if !present {
				return nil, ErrInput
			}
		case "header":
			header := r.Header.Values(f.name)
			if len(header) > 1 {
				return nil, ErrInput
			}
			if len(header) == 1 {
				text = header[0]
				present = true
			}
		case "query":
			if query.Has(f.name) {
				text = query.Get(f.name)
				present = true
			} else if f.def != "" {
				text = f.def
				present = true
			}
		case "":
		default:
			return nil, ErrInput
		}
		if f.source != "" && present && !set(dst, text) {
			return nil, ErrInput
		}
		if !valid(dst, f.rules, present) {
			return nil, ErrInput
		}
	}
	return value.Interface(), nil
}

// StrictJSON 拒绝重复键、未知字段和尾随第二份文档。
func StrictJSON(body []byte, out any) error {
	if !utf8.Valid(body) {
		return ErrInput
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	if !unique(d, 0) {
		return ErrInput
	}
	if _, err := d.Token(); err != io.EOF {
		return ErrInput
	}
	d = json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return ErrInput
	}
	return nil
}
func unique(d *json.Decoder, depth int) bool {
	if depth > 64 {
		return false
	}
	token, err := d.Token()
	if err != nil {
		return false
	}
	switch token {
	case json.Delim('{'):
		keys := map[string]bool{}
		for d.More() {
			v, e := d.Token()
			k, ok := v.(string)
			if e != nil || !ok || keys[k] {
				return false
			}
			keys[k] = true
			if !unique(d, depth+1) {
				return false
			}
		}
	case json.Delim('['):
		for d.More() {
			if !unique(d, depth+1) {
				return false
			}
		}
	default:
		return true
	}
	_, err = d.Token()
	return err == nil
}
func set(v reflect.Value, text string) bool {
	switch v.Kind() {
	case reflect.String:
		v.SetString(text)
	case reflect.Int, reflect.Int64:
		n, e := strconv.ParseInt(text, 10, v.Type().Bits())
		if e != nil {
			return false
		}
		v.SetInt(n)
	case reflect.Bool:
		if text != "true" && text != "false" && text != "1" && text != "0" {
			return false
		}
		v.SetBool(text == "true" || text == "1")
	default:
		return false
	}
	return true
}
func valid(v reflect.Value, rules []string, present bool) bool {
	required := slices.Contains(rules, "required")
	if !present {
		return !required
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return !required
		}
		v = v.Elem()
	}
	var text string
	var number int64
	switch v.Kind() {
	case reflect.String:
		text = v.String()
		if text == "" {
			return !required
		}
		number = int64(utf8.RuneCountInString(text))
	case reflect.Int, reflect.Int64:
		number = v.Int()
		text = strconv.FormatInt(number, 10)
	case reflect.Array, reflect.Slice:
		number = int64(v.Len())
	}
	for _, rule := range rules {
		name, args, _ := strings.Cut(rule, ":")
		switch name {
		case "", "required":
		case "alpha-dash":
			if !alphaDash.MatchString(text) {
				return false
			}
		case "phone":
			if !phone.MatchString(text) {
				return false
			}
		case "url":
			u, e := url.ParseRequestURI(text)
			if e != nil || u.Hostname() == "" || u.User != nil || u.Scheme != "http" && u.Scheme != "https" {
				return false
			}
		case "in":
			if !slices.Contains(strings.Split(args, ","), text) {
				return false
			}
		case "min", "max", "max-length", "between", "length":
			low, high, pair := strings.Cut(args, ",")
			n, e := strconv.ParseInt(low, 10, 64)
			if e != nil {
				return false
			}
			switch name {
			case "min":
				if number < n {
					return false
				}
			case "max", "max-length":
				if number > n {
					return false
				}
			default:
				top, e := strconv.ParseInt(high, 10, 64)
				if !pair || e != nil || number < n || number > top {
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}
