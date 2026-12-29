// Package codegen 从受限的字段模型生成源码与迁移。预览与本地接入使用同一份定义。
package codegen

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type TemplateConstant struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type Spec struct {
	Constants []TemplateConstant `json:"constants,omitempty"`
	Relations []Relation         `json:"relations,omitempty"`
	Name      string             `json:"name"`
	Title     string             `json:"title"`
	Fields    []Field            `json:"fields"`
	// Table 为空时创建独立模块表，非空时只绑定经校验的现有表。
	Table  string `json:"table,omitempty"`
	Parent string `json:"parent,omitempty"`
	// BaseFields 由增量生成器记录第一版字段数，0 表示未追加字段。
	BaseFields int    `json:"baseFields,omitempty"`
	Note       string `json:"note,omitempty"`
}

type Field struct {
	Name       string `json:"name"`
	Label      string `json:"label"`
	Kind       string `json:"kind"`
	Required   bool   `json:"required"`
	Searchable bool   `json:"searchable"`
	Unique     bool   `json:"unique"`
	MaxLength  int    `json:"maxLength,omitempty"`
	Hidden     bool   `json:"hidden,omitempty"`
	Multiline  bool   `json:"multiline,omitempty"`
}

// SourceFile 与平台私有文件类型 File 采用不同的契约名称。
type SourceFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type Result struct {
	Filename    string       `json:"filename"`
	Route       string       `json:"route"`
	Permissions []string     `json:"permissions"`
	Files       []SourceFile `json:"files"`
}

type ValidationError struct {
	Code    string `json:"code"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e *ValidationError) Error() string { return e.Message + " (" + e.Field + ")" }
func invalid(code, field, message string) error {
	return &ValidationError{Code: code, Field: field, Message: message}
}

const (
	maxFields         = 32
	maxName           = 40
	defaultTextLength = 255
	maxTextLength     = 4096
)

var (
	parentKey    = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
	identifier   = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z][a-z0-9]*)*$`)
	reservedPath = regexp.MustCompile(`^(con|prn|aux|nul|com[0-9]|lpt[0-9]|sqlite|kit|testdata|vendor|node_modules)$`)
)

func validName(s string) bool {
	return len(s) <= maxName && identifier.MatchString(s) && s != "constructor" && s != "prototype"
}
func validModule(s string) bool {
	return validName(s) && !reservedPath.MatchString(s) && !strings.HasPrefix(s, "sqlite_") && !strings.HasPrefix(s, "kit_")
}
func reservedField(s string) bool {
	switch strings.ReplaceAll(s, "_", "") {
	case "id", "rowid", "revision", "createdat", "updatedat", "deletedat", "ownerid", "unitkey", "constructor", "prototype":
		return true
	}
	return false
}

func validLabel(s string, max int) bool {
	if s == "" || !utf8.ValidString(s) || strings.TrimSpace(s) != s || utf8.RuneCountInString(s) > max {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// Validate 不修改调用方数据，先限制生成工作量，再检查标识、显示文本和类型约束。
func Validate(spec Spec) error {
	if !validModule(spec.Name) {
		return invalid("invalid_name", "name", "请使用不超过 40 字符的小写英文标识，单词用下划线连接，避免系统保留名")
	}
	if spec.Parent != "" && (!parentKey.MatchString(spec.Parent) || spec.Parent == "ext_"+spec.Name) {
		return invalid("invalid_parent", "parent", "请选择有效的菜单目录")
	}
	if spec.Table != "" {
		if _, err := inspectNames([]string{spec.Table}); err != nil {
			return err
		}
	}
	if len(spec.Constants) > 12 {
		return invalid("invalid_constant", "constants", "最多配置 12 个公开常量")
	}
	constants := map[string]bool{}
	for _, v := range spec.Constants {
		if !validName(v.Key) || secretColumn.MatchString(v.Key) || constants[v.Key] || !validLabel(v.Value, 120) {
			return invalid("invalid_constant", "constants", "公开常量须使用唯一的非敏感小写标识，值最长 120 个可见字符")
		}
		constants[v.Key] = true
	}
	if spec.Note != "" && (!validLabel(spec.Note, 1024) || strings.ContainsAny(spec.Note, "<>`")) {
		return invalid("invalid_note", "note", "模块说明不能包含换行、反引号、尖括号或超过 1024 个字符")
	}
	if !validLabel(spec.Title, 80) {
		return invalid("invalid_title", "title", "标题须为 1 至 80 个可见字符，首尾不留空格")
	}
	if len(spec.Fields) == 0 || len(spec.Fields) > maxFields {
		return invalid("invalid_field_count", "fields", "请配置 1 至 32 个字段")
	}
	if spec.BaseFields < 0 || spec.BaseFields >= len(spec.Fields) || spec.Table != "" && spec.BaseFields != 0 {
		return invalid("invalid_base", "fields", "初始字段数量无效")
	}
	visible := false
	seen := make(map[string]bool, len(spec.Fields))
	for i, col := range spec.Fields {
		path := fmt.Sprintf("fields[%d].", i)
		if spec.BaseFields > 0 && i >= spec.BaseFields && (col.Required || col.Unique) {
			return invalid("schema_change", path+"name", "追加字段须可空且不带唯一约束")
		}
		if !validName(col.Name) || reservedField(col.Name) {
			return invalid("invalid_field_name", path+"name", "字段标识应使用小写英文或数字，单词用下划线连接，不能使用系统字段")
		}
		// encoding/json 也可按大小写不敏感的键匹配，不生成仅大小写不同的 JSON 属性。
		key := strings.ReplaceAll(col.Name, "_", "")
		if seen[key] {
			return invalid("duplicate_field", path+"name", "字段标识重复")
		}
		seen[key] = true
		if !validLabel(col.Label, 60) {
			return invalid("invalid_label", path+"label", "字段标题须为 1 至 60 个可见字符，首尾不留空格")
		}
		visible = visible || !col.Hidden
		if col.Multiline && col.Kind != "text" {
			return invalid("invalid_control", path+"multiline", "只有文本字段能设置多行输入")
		}
		switch col.Kind {
		case "text":
			if col.MaxLength < 0 || col.MaxLength > maxTextLength {
				return invalid("invalid_length", path+"maxLength", "文本上限为 1 至 4096 个字符，省略时使用 255")
			}
		case "integer", "decimal", "boolean", "date":
			if col.MaxLength != 0 {
				return invalid("invalid_length", path+"maxLength", "只有文本字段能设置长度")
			}
		default:
			return invalid("invalid_kind", path+"kind", "仅支持文本、整数、小数、布尔和日期")
		}
	}
	if !visible {
		return invalid("missing_column", "fields", "请至少选择一个列表显示字段")
	}
	return validateRelations(spec)
}

// Permissions 固定首项为菜单和查询权限。
func (s Spec) Permissions() []string {
	prefix := "generated." + s.Name + "."
	return []string{prefix + "read", prefix + "create", prefix + "update", prefix + "delete"}
}

// Filename 不允许将未校验的客户端字符串直接拼入下载头。
func Filename(spec Spec) string {
	if !validModule(spec.Name) {
		return "generated.zip"
	}
	return spec.Name + ".zip"
}

func camel(name string) string {
	parts := strings.Split(name, "_")
	for i := 1; i < len(parts); i++ {
		parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
	}
	return strings.Join(parts, "")
}
func asJSON(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic("codegen: unexpected internal JSON value")
	}
	return string(data)
}
