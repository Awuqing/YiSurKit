package platform

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/payment"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
)

func TestPaymentPlatform(t *testing.T) {
	opts := systemTestOptions(t, "YISURKIT_PAYMENT_TEST")
	secret := sdk.NewKey() + sdk.NewKey()
	sign := func(kind, path, ts, nonce, body string) string {
		h := hmac.New(sha256.New, []byte(secret))
		io.WriteString(h, strings.Join([]string{"YSP1", kind, "POST", path, "", "unionpay", "sample", "true", ts, nonce, body}, "\n"))
		return hex.EncodeToString(h.Sum(nil))
	}
	// 测试仅信任本进程临时 HTTPS 网关的证书，不接触第三方服务。
	gateway := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ts, nonce := r.Header.Get("X-Ysp-Time"), r.Header.Get("X-Ysp-Nonce")
		raw, _ := io.ReadAll(r.Body)
		if sign("request", "/orders", ts, nonce, string(raw)) != r.Header.Get("X-Ysp-Signature") {
			t.Error("请求验签失败")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var in struct {
			Operation                           payment.Operation
			ID, Transaction, Currency, RefundID string
			Amount                              int64
		}
		if json.Unmarshal(raw, &in) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		out := payment.Result{ID: in.ID, Amount: in.Amount, Currency: in.Currency}
		switch in.Operation {
		case payment.Create:
			out.Status = payment.Pending
			out.Checkout = "https://test.invalid/pay"
		case payment.Query:
			out.Status = payment.Paid
			out.Transaction = "tx-" + in.ID
		case payment.Refund, payment.QueryRefund:
			out.Status = payment.Refunded
			out.Transaction = in.Transaction
			out.RefundID = in.RefundID
			out.RefundRef = "ref-" + in.ID
		case payment.Close:
			out.Status = payment.Closed
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		data, _ := json.Marshal(out)
		w.Header().Set("X-Ysp-Time", ts)
		w.Header().Set("X-Ysp-Nonce", nonce)
		w.Header().Set("X-Ysp-Signature", sign("response", "/orders", ts, nonce, string(data)))
		w.Write(data)
	}))
	defer gateway.Close()
	previous := http.DefaultTransport
	http.DefaultTransport = gateway.Client().Transport
	defer func() { http.DefaultTransport = previous }()
	config := map[string]any{"unionpay": map[string]any{"mode": "gateway", "merchantId": "sample", "sandbox": true, "secret": secret, "endpoint": gateway.URL + "/orders", "currencies": []string{"CNY"}}}
	t.Setenv("YISURKIT_PAYMENT_PUBLIC_ORIGIN", "https://shop.invalid")
	t.Setenv("YISURKIT_PAYMENT_PROVIDERS", string(must(json.Marshal(config))))
	f := start(t, func(cfg *Config) {
		if opts.Driver != "" {
			cfg.Database, cfg.DatabaseOptions = "", opts
		}
		cfg.Modules = []string{"payments"}
	})
	admin := f.admin
	channels := must(admin.PaymentChannels(ctx))
	if len(channels.Items) != 9 || strings.Contains(string(must(json.Marshal(channels))), secret) || !slices.ContainsFunc(f.session.Menus, func(m p.Menu) bool { return m.Key == "payments" }) {
		t.Fatal("支付渠道或菜单错误")
	}
	input := p.NewPayment{OrderNo: "test1", Subject: "原路全额退款测试", Amount: 1101, Currency: "CNY", Provider: "unionpay"}
	o := must(admin.CreatePayment(ctx, input))
	if o.Status != payment.Pending || o.ID != must(admin.CreatePayment(ctx, input)).ID {
		t.Fatal("创建订单幂等失败")
	}
	user, session := f.login("19900000008")
	if slices.ContainsFunc(session.Menus, func(m p.Menu) bool { return m.Key == "payments" }) {
		t.Fatal("普通用户可见支付管理")
	}
	_, err := user.PaymentDetail(ctx, o.ID)
	wantCode(t, err, "forbidden")
	_, err = user.SyncPayment(ctx, o.ID)
	wantCode(t, err, "forbidden")
	callback := func(signed bool) int {
		path := "/v1/payments/notify/unionpay"
		text := string(must(json.Marshal(payment.Notice{ID: o.ID, EventID: "evt1", Expected: payment.Paid})))
		req := must(http.NewRequest("POST", f.url+path, strings.NewReader(text)))
		if signed {
			ts := strconv.FormatInt(f.clock.Load(), 10)
			req.Header.Set("X-Ysp-Time", ts)
			req.Header.Set("X-Ysp-Nonce", "abc")
			req.Header.Set("X-Ysp-Signature", sign("notify", path, ts, "abc", text))
		}
		resp := must(http.DefaultClient.Do(req))
		defer resp.Body.Close()
		return resp.StatusCode
	}
	if code := callback(false); code != 400 {
		t.Fatal("未签名回调未被拒绝", code)
	}
	for range 2 {
		if code := callback(true); code != 200 {
			t.Fatal("合法回调", code)
		}
	}
	paid := must(admin.SyncPayment(ctx, o.ID))
	if paid.Status != payment.Paid {
		t.Fatal("未确认支付")
	}
	_, err = admin.ClosePayment(ctx, o.ID, p.Revision{Revision: paid.Revision})
	wantCode(t, err, "payment_conflict")
	_, err = user.RefundPayment(ctx, o.ID, p.Revision{Revision: paid.Revision})
	wantCode(t, err, "forbidden")
	refund := must(admin.RefundPayment(ctx, o.ID, p.Revision{Revision: paid.Revision}))
	detail := must(admin.PaymentDetail(ctx, o.ID))
	if refund.Status != payment.Refunded || len(detail.Entries) != 2 || detail.Entries[1].Amount != -1101 {
		t.Fatal("退款账务错误")
	}
	if items := must(admin.PaymentOrders(ctx, p.PaymentsQuery{Status: payment.Refunded, OrderNo: input.OrderNo})); items.Total != 1 {
		t.Fatal("筛选支付订单", items.Total)
	}
	input.OrderNo = "test2"
	unpaid := must(admin.CreatePayment(ctx, input))
	if must(admin.ClosePayment(ctx, unpaid.ID, p.Revision{Revision: unpaid.Revision})).Status != payment.Closed {
		t.Fatal("未关单")
	}
	limit := p.PaymentLimit{Maximum: 500, Paused: true, Revision: 1}
	_, err = user.SavePaymentLimit(ctx, "unionpay", limit)
	wantCode(t, err, "forbidden")
	saved := must(admin.SavePaymentLimit(ctx, "unionpay", limit))
	_, err = admin.SavePaymentLimit(ctx, "unionpay", limit)
	wantCode(t, err, "payment_conflict")
	if saved.Revision != 2 || !saved.Paused {
		t.Fatal("收款设置未生效")
	}
	input.OrderNo = "test3"
	_, err = admin.CreatePayment(ctx, input)
	wantCode(t, err, "payment_limit")
	if !slices.ContainsFunc(detail.Activity, func(v p.PaymentActivity) bool { return v.Source == "notification" && v.Status == payment.Paid }) {
		t.Fatal("缺少验签后到账记录")
	}
	var count int
	if err = f.app.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_logs WHERE resource_id=? AND action=?", o.ID, "RefundPayment").Scan(&count); err != nil || count != 1 {
		t.Fatal("退款审计次数", count, err)
	}
}
