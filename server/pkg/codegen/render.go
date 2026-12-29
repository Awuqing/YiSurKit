package codegen

import (
	"archive/zip"
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"go/format"
	"strings"
	"text/template"
)

// 所有文件名、SQL 语法、模板和类型映射均来自本包。输入只提供结构化字段。
//
//go:embed templates/*.tmpl
var source embed.FS

var templates = template.Must(template.New("files").Delims("[[", "]]").Funcs(template.FuncMap{"json": asJSON}).ParseFS(source, "templates/*.tmpl"))

type column struct {
	Field
	API, Go, GoType, TS, SQL string
	MySQL, Postgres          string
	DigestUnique             bool
}

type model struct {
	Spec
	Example                                 [2]map[string]any
	HasUnique                               bool
	Columns                                 []column
	Package, Table, Route, Component, Path  string
	Permissions                             []string
	Projection, Params, Assignments, Filter string
	MySQLFilter, PostgresFilter, SearchTerm string
	SearchCount                             int
}

func describe(spec Spec) model {
	m := model{Spec: spec, Package: "gen" + camel(spec.Name), Table: "gen_" + spec.Name, Path: "/generated/" + spec.Name, Component: "generated." + spec.Name}
	m.Route = "/v1" + m.Path
	m.Example = [2]map[string]any{{}, {}}
	for _, op := range []string{"read", "create", "update", "delete"} {
		m.Permissions = append(m.Permissions, m.Component+"."+op)
	}
	var projection, params, assignments, filters, mysqlFilters, postgresFilters []string
	for _, field := range spec.Fields {
		api := camel(field.Name)
		c := column{Field: field, API: api, Go: "F" + strings.ToUpper(api[:1]) + api[1:]}
		switch field.Kind {
		case "integer":
			c.SQL, c.GoType, c.TS = "INTEGER", "int64", "number"
			c.MySQL, c.Postgres = "BIGINT", "BIGINT"
			m.Example[0][api], m.Example[1][api] = 0, 8
		case "decimal":
			c.SQL, c.GoType, c.TS = "REAL", "float64", "number"
			c.MySQL, c.Postgres = "DOUBLE", "DOUBLE PRECISION"
			m.Example[0][api], m.Example[1][api] = 4.5, -12.5
		case "boolean":
			c.SQL, c.GoType, c.TS = "INTEGER", "bool", "boolean"
			c.MySQL, c.Postgres = "BOOLEAN", "BOOLEAN"
			m.Example[0][api], m.Example[1][api] = false, true
		case "date":
			c.SQL, c.GoType, c.TS = "TEXT", "string", "string"
			// 沿用 ISO 日期字符串，避免驱动的 parseTime 和时区改变返回格式。
			c.MySQL, c.Postgres = "VARCHAR(10)", "VARCHAR(10)"
			m.Example[0][api], m.Example[1][api] = "2026-01-01", "2026-01-02"
		case "text":
			c.SQL, c.GoType, c.TS = "TEXT", "string", "string"
			m.Example[0][api], m.Example[1][api] = "A", "B"
			if c.MaxLength == 0 {
				c.MaxLength = defaultTextLength
			}
			c.MySQL = fmt.Sprintf("VARCHAR(%d)", c.MaxLength)
			c.Postgres = c.MySQL
			// 32 个 utf8mb4 字段也要留在 MySQL 的行长限制内。大文本的
			// 唯一约束用完整内容的摘要，避免截断前缀及 PostgreSQL 索引项超长。
			if c.MaxLength > 448 {
				c.MySQL = "TEXT"
				c.DigestUnique = c.Unique
			}
		}
		m.HasUnique = m.HasUnique || field.Unique
		m.Columns = append(m.Columns, c)
		name := "f_" + field.Name
		projection = append(projection, name)
		params = append(params, "?")
		assignments = append(assignments, name+"=?")
		if c.Searchable {
			if m.SearchTerm == "" {
				m.SearchTerm = map[string]string{"text": "a", "integer": "0", "decimal": "4.5", "date": "2026", "boolean": "0"}[c.Kind]
			}
			m.SearchCount++
			filters = append(filters, "instr(lower(CAST("+name+" AS TEXT)),lower(?))>0")
			mysqlFilters = append(mysqlFilters, "instr(lower(CAST("+name+" AS CHAR CHARACTER SET utf8mb4)) COLLATE utf8mb4_0900_bin,lower(CONVERT(? USING utf8mb4)))>0")
			if c.Kind == "boolean" {
				name = "CAST(" + name + " AS INTEGER)"
			}
			postgresFilters = append(postgresFilters, "strpos(lower(CAST("+name+" AS TEXT)),lower(?))>0")
		}
	}
	m.Projection = strings.Join(projection, ",")
	m.Params = strings.Join(params, ",")
	m.Assignments = strings.Join(assignments, ",")
	if len(filters) > 0 {
		m.Filter = "(" + strings.Join(filters, " OR ") + ")"
		m.MySQLFilter = "(" + strings.Join(mysqlFilters, " OR ") + ")"
		m.PostgresFilter = "(" + strings.Join(postgresFilters, " OR ") + ")"
	}
	return m
}

func render(name string, m model) (string, error) {
	var buf bytes.Buffer
	if err := templates.ExecuteTemplate(&buf, name+".tmpl", m); err != nil {
		return "", err
	}
	if strings.HasSuffix(name, ".go") {
		data, err := format.Source(buf.Bytes())
		if err != nil {
			return "", fmt.Errorf("codegen %s: %w", name, err)
		}
		return string(data), nil
	}
	return buf.String(), nil
}

// Preview 不访问业务数据库和文件系统。源码与模板作为只读资源随服务编译。
func Preview(spec Spec) (Result, error) {
	if err := Validate(spec); err != nil {
		return Result{}, err
	}
	m := describe(spec)
	out := Result{Filename: Filename(spec), Route: m.Route, Permissions: m.Permissions}
	server := "server/generated/" + spec.Name + "/"
	web := "web/src/generated/" + spec.Name + "/"
	files := []struct{ dir, name string }{
		{server, "resource.go"}, {server, "migration.sql"}, {server, "migration.mysql.sql"}, {server, "migration.postgres.sql"},
		{server, "extension.go"}, {server, "resource_test.go"}, {server, "extension_test.go"},
		{server, "README.md"}, {web, "client.ts"}, {web, "index.tsx"},
	}
	for _, f := range files {
		content, err := render(f.name, m)
		if err != nil {
			return Result{}, err
		}
		out.Files = append(out.Files, SourceFile{Path: f.dir + f.name, Content: content})
	}
	menu := object{
		"key": "ext_" + spec.Name, "title": spec.Title, "titleEn": spec.Title,
		"path": m.Path, "component": m.Component, "permission": m.Permissions[0], "permissions": m.Permissions, "enabled": true,
	}
	for _, f := range []struct {
		path  string
		value any
	}{{server + "menu.json", menu}, {server + "spec.json", spec}} {
		data, err := json.MarshalIndent(f.value, "", "  ")
		if err != nil {
			return Result{}, err
		}
		out.Files = append(out.Files, SourceFile{Path: f.path, Content: string(data) + "\n"})
	}
	doc, err := contract(m)
	if err != nil {
		return Result{}, err
	}
	data, err := doc.Encode()
	if err != nil {
		return Result{}, err
	}
	out.Files = append(out.Files, SourceFile{Path: server + "openapi.json", Content: string(data)})
	return out, nil
}

// Archive 重新校验同一份 spec，客户端不能指定 ZIP 条目、模板内容或输出路径。
func Archive(spec Spec) ([]byte, error) {
	preview, err := Preview(spec)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, file := range preview.Files {
		w, err := zw.Create(file.Path)
		if err != nil {
			return nil, err
		}
		if _, err = w.Write([]byte(file.Content)); err != nil {
			return nil, err
		}
	}
	if err = zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
