package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (fn transport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestGateway(t *testing.T) {
	ctx := context.Background()
	msg := Message{ID: "message-1", To: "example", Subject: "测试", Body: "联调"}
	calls, status := 0, 202
	g := Gateway{URL: "https://example.test/gateway", Token: "local", Transport: transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "POST" || r.URL.Path != "/gateway" || r.Header.Get("Idempotency-Key") != msg.ID || r.Header.Get("Authorization") != "Bearer local" {
			t.Error("目标或请求头错误")
		}
		var got Message
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil || got != msg {
			t.Error("消息内容错误")
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Location": {"https://redirect.test"}}, Body: http.NoBody}, nil
	})}
	if err := g.Send(ctx, msg); err != nil {
		t.Fatal(err)
	}
	status = 307
	if err := g.Send(ctx, msg); !errors.Is(err, ErrDelivery) {
		t.Fatal(err)
	}
	g.URL = "http://example.test"
	if err := g.Send(ctx, msg); !errors.Is(err, ErrDelivery) || calls != 2 {
		t.Fatal("应拒绝非 TLS 或重定向")
	}
}
