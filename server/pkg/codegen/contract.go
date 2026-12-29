package codegen

import (
	"reflect"
	"slices"

	"github.com/Awuqing/YiSurKit/server/pkg/openapi"
)

// 每个扩展单独携带接口契约，只有在宿主注册后才会出现这些路由。
type object = openapi.Object

func contract(m model) (*openapi.Document, error) {
	doc := openapi.New(m.Title, "1.0.0", "kit_session")
	return doc, appendContract(doc, m, "", nil)
}

// IncludeContract 将模块的独立接口契约并入宿主。每个模块使用独立的模型名称，避免同名字段互相覆盖。
func IncludeContract(doc *openapi.Document, spec Spec, operationID func(method, path string) string) error {
	if err := Validate(spec); err != nil {
		return err
	}
	return appendContract(doc, describe(spec), "generated."+spec.Name+".", operationID)
}

func appendContract(doc *openapi.Document, m model, prefix string, operationID func(method, path string) string) error {
	add := func(method, path string, op object) error {
		if operationID != nil {
			op["operationId"] = operationID(method, path)
		}
		return doc.Add(method, path, op)
	}
	param := func(name, where string, min, max int64) object {
		return openapi.Parameter(name, where, where == "path" || name == "revision", object{"type": "integer", "minimum": min, "maximum": max})
	}
	const max int64 = 1<<53 - 1
	read := object{}
	write := object{}
	keys := []string{"id", "revision"}
	if m.Spec.Table == "" {
		keys = append(keys, "createdAt", "updatedAt")
	}
	for _, key := range keys {
		read[key] = object{"type": "integer", "format": "int64"}
	}
	var required []string
	for _, col := range m.Columns {
		typ := map[string]string{"integer": "integer", "decimal": "number", "boolean": "boolean", "date": "string", "text": "string"}[col.Kind]
		s := object{"type": typ, "title": col.Label, "x-unique": col.Unique, "x-searchable": col.Searchable}
		if !col.Required {
			s["type"] = []string{typ, "null"}
		} else {
			required = append(required, col.API)
		}
		switch col.Kind {
		case "text":
			s["maxLength"] = col.MaxLength
			if col.Required {
				s["minLength"] = 1
			}
		case "date":
			s["format"] = "date"
		case "integer", "decimal":
			s["minimum"] = -max
			s["maximum"] = max
		}
		read[col.API] = s
		write[col.API] = s
		keys = append(keys, col.API)
	}
	input := object{"type": "object", "additionalProperties": false, "properties": write, "example": m.Example[0]}
	if len(required) > 0 {
		input["required"] = required
	}
	schemas := object{
		prefix + "Input":   input,
		prefix + "Record":  object{"type": "object", "properties": read, "required": keys},
		prefix + "List":    object{"type": "object", "properties": object{"items": object{"type": "array", "items": openapi.Ref(prefix + "Record")}, "total": object{"type": "integer"}}, "required": []string{"items", "total"}},
		prefix + "Empty":   object{"type": "object", "additionalProperties": false},
		prefix + "Problem": object{"type": "object", "properties": object{"code": object{"type": "string"}, "message": object{"type": "string"}, "requestId": object{"type": "string"}}},
	}
	types := openapi.NewRegistry(openapi.Options{SchemaName: func(t reflect.Type) string { return prefix + t.Name() }})
	if _, err := types.Describe(reflect.TypeFor[Spec]()); err != nil {
		return err
	}
	if len(m.Relations) > 0 {
		if _, err := types.Describe(reflect.TypeFor[RelatedRecords]()); err != nil {
			return err
		}
	}
	models := types.Schemas()
	editable := slices.ContainsFunc(m.Relations, func(v Relation) bool { return v.Editable })
	// 已部署的模块还可能作为其他表的明细或中间表，运行时以宿主索引为准。
	if prefix != "" || editable {
		list := schemas[prefix+"List"].(object)["properties"].(object)
		list["references"] = object{"type": "object", "additionalProperties": object{"type": "string"}, "description": "可选的关联列及其目标模块，无查看权限时模块名为空"}
	}
	if !editable {
		// 保留旧模块的独立契约，兼容增量比较。
		schema, _ := models[prefix+"Relation"].(object)
		properties, _ := schema["properties"].(object)
		delete(properties, "editable")
	}
	// 未配置常量的存量模块不输出此属性，保持原接口文件可增量比较。
	if len(m.Constants) == 0 {
		schema, _ := models[prefix+"Spec"].(object)
		properties, _ := schema["properties"].(object)
		delete(properties, "constants")
		delete(models, prefix+"TemplateConstant")
	}
	if err := doc.Include(models); err != nil {
		return err
	}
	if err := doc.Include(schemas); err != nil {
		return err
	}
	op := func(name, response string, permission int, params ...object) object {
		security := object{"session": []string{}}
		if permission != 0 {
			security["csrf"] = []string{}
		}
		v := object{
			"security":    []object{security},
			"operationId": m.Package + name, "x-permission": m.Permissions[permission], "x-csrf-required": permission != 0,
			"responses": object{
				"200":     openapi.Response("OK", openapi.Ref(prefix+response)),
				"default": openapi.Response("Request rejected", openapi.Ref(prefix+"Problem")),
			},
		}
		if len(params) > 0 {
			v["parameters"] = params
		}
		if name == "Create" || name == "Update" {
			v["requestBody"] = openapi.Body(openapi.Ref(prefix + "Input"))
		}
		return v
	}
	page := []object{param("offset", "query", 0, max), param("limit", "query", 1, 100)}
	if m.SearchTerm != "" {
		page = append(page, openapi.Parameter("q", "query", false, object{"type": "string", "maxLength": 256}))
	}
	id, revision := param("id", "path", 1, max), param("revision", "query", 1, max)
	item := m.Route + "/{id}"
	if len(m.Relations) > 0 {
		var keys []string
		for _, rel := range m.Relations {
			keys = append(keys, rel.Key)
		}
		relation := openapi.Parameter("relation", "path", true, object{"type": "string", "enum": keys})
		if err := add("GET", item+"/related/{relation}", op("Related", "RelatedRecords", 0, id, relation)); err != nil {
			return err
		}
	}
	for _, endpoint := range []struct {
		method, path string
		op           object
	}{
		{"GET", m.Route + "/schema", op("Schema", "Spec", 0)}, {"GET", m.Route, op("List", "List", 0, page...)},
		{"GET", item, op("Detail", "Record", 0, id)},
		{"POST", m.Route, op("Create", "Record", 1)},
		{"PUT", item, op("Update", "Record", 2, id, revision)},
		{"DELETE", item, op("Delete", "Empty", 3, id, revision)},
	} {
		if err := add(endpoint.method, endpoint.path, endpoint.op); err != nil {
			return err
		}
	}
	return nil
}
