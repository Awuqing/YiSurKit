package httpkit

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

type Page struct {
	Current int `json:"current" in:"query" d:"1" v:"between:1,100"`
}
type update struct {
	Meta `path:"/items/{id}" method:"post" tags:"Items" security:"session" summary:"Update"`
	Page
	ID      string `json:"id" in:"path" v:"required|alpha-dash"`
	Key     string `json:"Idempotency-Key" in:"header" v:"required|length:4,12"`
	Lang    string `json:"Accept-Language" in:"header"`
	Phone   string `json:"phone" v:"required|phone"`
	Enabled bool   `json:"enabled" v:"required"`
	Cost    int64  `json:"cost" v:"required|min:0"`
}
type endpoint interface {
	Update(context.Context, *update) (*update, error)
}
type sample struct{}

func (*sample) Update(_ context.Context, v *update) (*update, error)       { return v, nil }
func (*sample) NotPublished(_ context.Context, v *update) (*update, error) { return v, nil }

func TestHTTPContract(t *testing.T) {
	r := New(nil)
	var op Operation
	wrap := func(o Operation) http.Handler {
		op = o
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			body, err := ReadBody(req, 128)
			if err != nil {
				t.Fatal(err)
			}
			v, err := op.Decode(req, body)
			if err != nil {
				t.Fatal(err)
			}
			out, err := op.Invoke(req.Context(), v)
			if err != nil || out != v {
				t.Fatalf("invoke failed: %v", err)
			}
			got := out.(*update)
			if got.ID != "a-42" || got.Current != 1 || got.Key != "key-1" || got.Cost != 0 || got.Enabled || got.Lang != "" {
				t.Fatalf("unexpected mapping: %+v", got)
			}
			w.WriteHeader(204)
		})
	}
	if err := Bind[endpoint](r, "/v1", &sample{}, wrap); err != nil {
		t.Fatal(err)
	}
	if op.Name != "Update" || op.Security != "session" || op.Group != "Items" || op.Summary != "Update" || len(r.Routes()) != 1 {
		t.Fatal("incorrect operation metadata")
	}
	req := httptest.NewRequest("POST", "/v1/items/a-42", strings.NewReader(`{"phone":"13900000001","enabled":false,"cost":0}`))
	req.Header.Set("Idempotency-Key", "key-1")
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 204 {
		t.Fatalf("status %d", w.Code)
	}
	for _, v := range []any{nil, (*update)(nil), &Page{}} {
		if _, err := op.Invoke(context.Background(), v); !errors.Is(err, ErrInput) {
			t.Fatal("invalid input invoked")
		}
	}
	if err := Bind[endpoint](r, "/v1", &sample{}, wrap); err == nil {
		t.Fatal("duplicate route accepted")
	}
	if err := Bind[endpoint](r, "/v2", (*sample)(nil), wrap); err == nil {
		t.Fatal("nil target accepted")
	}
	if err := Bind[endpoint](r, "/v2", &sample{}, func(Operation) http.Handler { return nil }); err == nil {
		t.Fatal("nil handler accepted")
	}
}

type clash struct {
	Meta `method:"POST" path:"/items/{other}"`
}
type conflictAPI interface {
	Update(context.Context, *update) (*update, error)
	Write(context.Context, *clash) (*update, error)
}

func (*sample) Write(context.Context, *clash) (*update, error) { return nil, nil }

func TestBindIsAtomic(t *testing.T) {
	r := New(http.NotFoundHandler())
	r.Handle("GET", "/livez", http.NotFoundHandler())
	err := Bind[conflictAPI](r, "/v1", &sample{}, func(Operation) http.Handler { return http.NotFoundHandler() })
	if err == nil || len(r.Routes()) != 1 {
		t.Fatal("invalid contract partially registered")
	}
}

func TestDecodeSources(t *testing.T) {
	op := Operation{Input: reflect.TypeFor[update]()}
	const good = `{"phone":"13900000001","enabled":false,"cost":0}`
	for _, tc := range []struct{ name, query, body string }{
		{"duplicate query", "current=1&current=2", good},
		{"wrong source", "phone=13900000001", good},
		{"query range", "current=0", good},
		{"malformed query", "current=1%ZZ", good},
		{"unknown", "bogus=1", good},
		{"malformed path", "", good},
		{"missing header", "", good},
		{"duplicate header", "", good},
		{"path in json", "", `{"id":"a","phone":"13900000001","enabled":false,"cost":0}`},
		{"missing zero", "", `{"phone":"13900000001","enabled":false}`},
		{"wrong type", "", `{"phone":"13900000001","enabled":"false","cost":0}`},
		{"duplicate", "", `{"phone":"13900000001","enabled":true,"enabled":false,"cost":0}`},
		{"case mismatch", "", `{"Phone":"13900000001","enabled":true,"cost":0}`},
		{"null", "", `{"phone":"13900000001","enabled":null,"cost":0}`},
		{"phone", "", `{"phone":"invalid","enabled":true,"cost":0}`},
		{"trailing", "", "{} []"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/", nil)
			req.URL.RawQuery = tc.query
			req.SetPathValue("id", "ok")
			if tc.name == "malformed path" {
				req.SetPathValue("id", "x/y")
			}
			if tc.name != "missing header" {
				req.Header.Add("Idempotency-Key", "key-1")
			}
			if tc.name == "duplicate header" {
				req.Header.Add("Idempotency-Key", "key-2")
			}
			req.Header.Set("Content-Type", "application/json")
			if _, err := op.Decode(req, []byte(tc.body)); !errors.Is(err, ErrInput) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestStrictJSONAndLimits(t *testing.T) {
	var dest struct {
		A []struct {
			X string `json:"x"`
		} `json:"a"`
	}
	for _, v := range []string{`{"a":[{"x":"a","x":"b"}]}`, `{"a":[{"y":"a"}]}`, `{"a":[]}{}`, "{\"a\":[{\"x\":\"\xff\"}]}"} {
		if !errors.Is(StrictJSON([]byte(v), &dest), ErrInput) {
			t.Errorf("accepted invalid input %q", v)
		}
	}
	for _, size := range []int64{4, -1} {
		req := httptest.NewRequest("POST", "/", strings.NewReader("1234"))
		req.ContentLength = size
		if _, err := ReadBody(req, 3); !errors.Is(err, ErrBodySize) {
			t.Fatalf("expected limit error, got %v", err)
		}
	}
}
