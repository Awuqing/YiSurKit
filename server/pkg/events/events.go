// Package events 约定可在插件、应用和外部 Webhook 共用的事件信封。
package events

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
)

// Event 只含资源引用。接收者须使用自身权限另行读取详情。
type Event struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Version    int    `json:"version"`
	ResourceID string `json:"resourceId"`
	RequestID  string `json:"requestId"`
	CreatedAt  int64  `json:"createdAt"`
}
type Definition struct {
	Name, Title string
	Version     int
}

// BeforeCommit 仅使用传入的业务事务。订阅者不要在事务内等待网络。
// Deliver 在提交后执行，可能重试，需按事件 ID 进行幂等处理。
// ConsumeTx 是仅写本地数据库的异步替代方案。写入和消费成功记录一起提交。
// 每个订阅只能选择一种异步处理方式。
type Listener struct {
	Name         string
	BeforeCommit func(context.Context, *sql.Tx, Event) error
	Deliver      func(context.Context, Event) error
	ConsumeTx    func(context.Context, *sql.Tx, Event) error
}
type Target struct {
	URL       string
	Secret    []byte
	Transport http.RoundTripper
}

var ErrInvalid = errors.New("事件目标或签名无效")
var ErrRejected = errors.New("接收端未确认事件")

func (v Target) Validate() error {
	u, err := url.Parse(v.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || len(v.Secret) < 32 {
		return ErrInvalid
	}
	return nil
}
func mac(secret []byte, stamp string, body []byte) []byte {
	h := hmac.New(sha256.New, secret)
	_, _ = io.WriteString(h, "v1."+stamp+".")
	_, _ = h.Write(body)
	return h.Sum(nil)
}

// Send 不跟随重定向，不保留响应正文或目标地址。
func (v Target) Send(ctx context.Context, event Event) (int, error) {
	if v.Validate() != nil || event.ID == "" || event.Version < 1 || event.Name == "" {
		return 0, ErrInvalid
	}
	body, err := json.Marshal(event)
	if err != nil {
		return 0, ErrInvalid
	}
	req, err := http.NewRequestWithContext(ctx, "POST", v.URL, bytes.NewReader(body))
	if err != nil {
		return 0, ErrInvalid
	}
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	if parent := cluster.Headers(ctx).Get("Traceparent"); parent != "" {
		req.Header.Set("Traceparent", parent)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", event.ID)
	req.Header.Set("X-Kit-Timestamp", stamp)
	req.Header.Set("X-Kit-Signature", "v1="+hex.EncodeToString(mac(v.Secret, stamp, body)))
	client := http.Client{Transport: v.Transport, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return 0, ErrRejected
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1024))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return res.StatusCode, ErrRejected
	}
	return res.StatusCode, nil
}

// Verify 校验原始正文、签名及五分钟时效。处理业务前还需在本地记录事件 ID 去重。
func Verify(headers http.Header, body, secret []byte, now time.Time) (Event, error) {
	var e Event
	stamp := headers.Get("X-Kit-Timestamp")
	at, err := strconv.ParseInt(stamp, 10, 64)
	if len(secret) < 32 || len(body) > 8192 || err != nil || at < now.Unix()-300 || at > now.Unix()+300 {
		return e, ErrInvalid
	}
	for _, k := range []string{"X-Kit-Timestamp", "X-Kit-Signature", "Idempotency-Key"} {
		if len(headers.Values(k)) != 1 {
			return e, ErrInvalid
		}
	}
	sig := headers.Get("X-Kit-Signature")
	if len(sig) != 67 || sig[:3] != "v1=" {
		return e, ErrInvalid
	}
	sum, err := hex.DecodeString(sig[3:])
	if err != nil || !hmac.Equal(sum, mac(secret, stamp, body)) || json.Unmarshal(body, &e) != nil || e.ID == "" || e.Name == "" || e.Version < 1 || e.ID != headers.Get("Idempotency-Key") {
		return Event{}, ErrInvalid
	}
	return e, nil
}
