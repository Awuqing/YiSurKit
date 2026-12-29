package openapi

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

type Meta struct{}
type Labels struct {
	Name string `json:"name" v:"required|length:1,60" dc:"名称"`
}
type Change struct {
	Meta `path:"/records/{id}" method:"put" tags:"catalog" summary:"Update" security:"session,csrf"`
	Labels
	ID    string `json:"id" in:"path"`
	Token string `json:"Idempotency-Key" in:"header" v:"required|length:16,128"`
	Limit int    `json:"limit" in:"query" v:"between:1,100" d:"20"`
	Mode  string `json:"mode,omitempty" v:"in:one,two"`
}
type Item struct {
	Labels
	Children []*Item              `json:"children,omitempty"`
	Times    map[string]time.Time `json:"times"`
	Payload  json.RawMessage      `json:"payload,omitempty"`
	Data     []byte               `json:"data"`
	Secret   string               `json:"-"`
}
type SampleAPI interface {
	Update(context.Context, *Change) (*Item, error)
}

func TestContractUsesOneShape(t *testing.T) {
	r := NewRegistry(Options{ValidationTags: true})
	all, err := r.Contracts("/api", reflect.TypeFor[SampleAPI]())
	if err != nil || len(all) != 1 {
		t.Fatal(err)
	}
	o := all[0]
	if o.Name != "catalogUpdate" || o.Path != "/api/records/{id}" || len(o.Input.Parameters) != 3 {
		t.Fatal(o)
	}
	decl := r.Declarations()
	if strings.Contains(decl["Change"], "Idempotency-Key") || !strings.Contains(decl["Change"], "mode?: string") || !strings.Contains(decl["Item"], "children?: Item[]") || !strings.Contains(decl["Item"], "times: Record<string, string>") || strings.Contains(decl["Item"], "Secret") {
		t.Fatal(decl)
	}
	schema := o.Input.Inline["properties"].(Object)
	if len(schema) != 2 || schema["name"].(Object)["maxLength"] != int64(60) || len(o.Input.Inline["required"].([]string)) != 1 || o.Input.Parameters[2]["schema"].(Object)["default"] != int64(20) {
		t.Fatal(schema)
	}
	doc := New("test", "1", "session")
	op := o.Operation(o.Output.Schema, Response("invalid", Object{}))
	if err := doc.Add(o.Method, o.Path, op); err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Encode(); err == nil {
		t.Fatal("missing response schema")
	}
	if err := doc.Include(r.Schemas()); err != nil {
		t.Fatal(err)
	}
	data, err := doc.Encode()
	if err != nil || !json.Valid(data) || !bytes.Contains(data, []byte(`"contentEncoding": "base64"`)) || bytes.Contains(data, []byte(`"Change"`)) {
		t.Fatalf("unexpected contract: %v", err)
	}
	again, err := doc.Encode()
	if err != nil || !bytes.Equal(data, again) {
		t.Fatal("non-deterministic output")
	}
	if err = doc.Add(o.Method, o.Path, op); err == nil {
		t.Fatal("duplicate operation")
	}
}

func TestInvalidDeclarations(t *testing.T) {
	type Bad interface{ Run(string) error }
	type Missing interface {
		Run(context.Context, *Labels) (*Item, error)
	}
	type Broken struct {
		Name string `v:"length:3"`
	}
	type Tree map[string]Tree
	type Unnamed []struct{ List Unnamed }
	for _, typ := range []reflect.Type{reflect.TypeFor[Bad](), reflect.TypeFor[Missing](), reflect.TypeFor[Item]()} {
		if _, err := NewRegistry(Options{}).Contracts("/v1", typ); err == nil {
			t.Fatal(typ)
		}
	}
	for _, typ := range []reflect.Type{reflect.TypeFor[Broken](), reflect.TypeFor[Tree](), reflect.TypeFor[Unnamed](), reflect.TypeFor[map[int]any](), reflect.TypeFor[chan string]()} {
		r := NewRegistry(Options{})
		for range 2 {
			if _, err := r.Describe(typ); err == nil {
				t.Fatal(typ)
			}
		}
	}
	d := New("test", "1", "session")
	for _, test := range []struct {
		method, path string
		op           Object
	}{
		{"GET", "/test", Object{"operationId": "test", "requestBody": Body(Object{})}},
		{"GET", "/test/{id}", Object{"operationId": "test"}},
		{"PUT", "/test", Object{"operationId": "test", "security": []Object{{"missing": []string{}}}}},
	} {
		if err := d.Add(test.method, test.path, test.op); err == nil {
			t.Fatal(test)
		}
	}
}

func TestSystemWithNamespace(t *testing.T) {
	type Page struct {
		Limit int `json:"limit,omitempty"`
	}
	type Problem struct {
		Code string `json:"code"`
	}
	d := New("test", "1", "session")
	calls, models, err := d.System([]Operation{
		{Name: "List", Method: "GET", Path: "/v1/items", Permission: "public", Input: reflect.TypeFor[Page](), Output: reflect.TypeFor[Item]()},
		{Name: "Create", Method: "POST", Path: "/v1/items/{unit}", Permission: "write", Idempotent: true, Input: reflect.TypeFor[Labels](), Output: reflect.TypeFor[Item]()},
	}, reflect.TypeFor[Problem](), "Test.")
	if err != nil || len(calls) != 2 || calls[1].Variables[0] != "unit" || models["Item"] == "" {
		t.Fatal(err)
	}
	list := d.Paths["/v1/items"].(Object)["get"].(Object)
	create := d.Paths["/v1/items/{unit}"].(Object)["post"].(Object)
	key := create["parameters"].([]Object)[1]["schema"].(Object)
	if list["security"] != nil || len(list["parameters"].([]Object)) != 2 || key["minLength"] != 16 || key["maxLength"] != 128 || len(create["security"].([]Object)[0]) != 2 {
		t.Fatal("inconsistent auth or pagination")
	}
	data, err := d.Encode()
	if err != nil || !bytes.Contains(data, []byte("#/components/schemas/Test.Problem")) {
		t.Fatal("missing namespace", err)
	}
}
