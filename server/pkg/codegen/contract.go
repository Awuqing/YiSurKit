package codegen

import (
	"github.com/Awuqing/YiSurKit/server/pkg/openapi"
	"reflect"
)

// 每个扩展单独携带接口契约，只有在宿主注册后才会出现这些路由。
type object = openapi.Object

func contract(m model) (*openapi.Document, error) {
	doc := openapi.New(m.Title, "1.0.0", "kit_session")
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
		"Input":   input,
		"Record":  object{"type": "object", "properties": read, "required": keys},
		"List":    object{"type": "object", "properties": object{"items": object{"type": "array", "items": openapi.Ref("Record")}, "total": object{"type": "integer"}}, "required": []string{"items", "total"}},
		"Empty":   object{"type": "object", "additionalProperties": false},
		"Problem": object{"type": "object", "properties": object{"code": object{"type": "string"}, "message": object{"type": "string"}, "requestId": object{"type": "string"}}},
	}
	types := openapi.NewRegistry(openapi.Options{})
	if _, err := types.Describe(reflect.TypeFor[Spec]()); err != nil {
		return nil, err
	}
	if err := doc.Include(types.Schemas()); err != nil {
		return nil, err
	}
	if err := doc.Include(schemas); err != nil {
		return nil, err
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
				"200":     openapi.Response("OK", openapi.Ref(response)),
				"default": openapi.Response("Request rejected", openapi.Ref("Problem")),
			},
		}
		if len(params) > 0 {
			v["parameters"] = params
		}
		if name == "Create" || name == "Update" {
			v["requestBody"] = openapi.Body(openapi.Ref("Input"))
		}
		return v
	}
	page := []object{param("offset", "query", 0, max), param("limit", "query", 1, 100)}
	if m.SearchTerm != "" {
		page = append(page, openapi.Parameter("q", "query", false, object{"type": "string", "maxLength": 256}))
	}
	id, revision := param("id", "path", 1, max), param("revision", "query", 1, max)
	item := m.Route + "/{id}"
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
		if err := doc.Add(endpoint.method, endpoint.path, endpoint.op); err != nil {
			return nil, err
		}
	}
	return doc, nil
}
