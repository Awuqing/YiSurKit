package events

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
)

func TestSignedWebhook(t *testing.T) {
	secret := bytes.Repeat([]byte{4}, 32)
	in := Event{ID: "unique", Name: "Created", Version: 1, ResourceID: "resource-id", CreatedAt: time.Now().Unix()}
	calls := make(chan bool, 3)
	parent := "00-b5829c421a583b35d0110001d2c37a1e-aabbccdd00112233-01"
	ctx := cluster.WithHeaders(context.Background(), http.Header{"Traceparent": {parent}, "Cookie": {"private"}})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got, err := Verify(r.Header, raw, secret, time.Now())
		if err != nil || got != in || r.Header.Get("Traceparent") != parent || r.Header.Get("Cookie") != "" {
			t.Error("签名未通过")
		}
		if _, err = Verify(r.Header, raw, secret, time.Now().Add(6*time.Minute)); err == nil {
			t.Error("接受过期请求")
		}
		if _, err = Verify(r.Header, append(raw, ' '), secret, time.Now()); err == nil {
			t.Error("未校验原始正文")
		}
		calls <- true
		http.Redirect(w, r, "/other", 307)
	}))
	defer server.Close()
	v := Target{URL: server.URL, Secret: secret, Transport: server.Client().Transport}
	if code, err := v.Send(ctx, in); code != 307 || err == nil || len(calls) != 1 {
		t.Fatal("未拒绝重定向", code, err)
	}
	v.URL = "http://example.invalid"
	if v.Validate() == nil {
		t.Fatal("接受了非 HTTPS 目标")
	}
}
