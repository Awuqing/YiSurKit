package payment

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestDirectStripe(t *testing.T) {
	ctx := context.Background()
	o := directOrder()
	o.Provider = "stripe"
	o.Currency = "USD"
	driver := &stripe{remote: &remote{cfg: config{MerchantID: "acct_sample", Sandbox: true, WebhookSecret: randomSecret(t)}, now: testClock, client: &http.Client{}}}
	session := stripeObject{ID: "cs_sample", URL: "https://checkout.stripe.invalid/session", Mode: "payment", ClientRef: o.ID, Metadata: map[string]string{"order_id": o.ID}, Total: o.Amount, Currency: "usd", Status: "open"}
	driver.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/v1/account":
			return reply(nil, `{"id":"acct_sample"}`)
		case "/v1/checkout/sessions":
			if r.FormValue("client_reference_id") != o.ID || r.FormValue("line_items[0][price_data][unit_amount]") != "1200" || r.Header.Get("Idempotency-Key") != "create-"+o.ID {
				t.Fatal("Stripe 未关联本地单号")
			}
		case "/v1/checkout/sessions/cs_sample":
			session.Status, session.PaymentStatus, session.PaymentIntent = "complete", "paid", "pi_tx"
		case "/v1/checkout/sessions/cs_sample/expire":
			session.Status, session.PaymentStatus = "expired", "unpaid"
		case "/v1/refunds", "/v1/refunds/re_1":
			ref := stripeObject{ID: "re_1", Amount: o.Amount, Currency: "usd", PaymentIntent: "pi_tx", Metadata: map[string]string{"order_id": o.ID, "refund_id": o.RefundID}, Status: "succeeded"}
			if r.Method == "POST" {
				if r.FormValue("payment_intent") != "pi_tx" || r.FormValue("amount") != "1200" || r.Header.Get("Idempotency-Key") != o.RefundID {
					t.Fatal("退款金额或幂等键错误")
				}
				ref.Status = "pending"
			} else if r.URL.Path == "/v1/refunds" {
				if r.URL.Query().Get("payment_intent") != "pi_tx" {
					t.Fatal("退款查询未带原付款流水")
				}
				return reply(nil, payload(map[string]any{"data": []stripeObject{ref}}))
			}
			return reply(nil, payload(ref))
		default:
			t.Fatal(r.URL.Path)
		}
		return reply(nil, payload(session))
	})
	check := func(op Operation, state string) Result {
		t.Helper()
		r, e := driver.Execute(ctx, op, o)
		if e != nil || r.Status != state || validateResult(op, o, r) != nil {
			t.Fatal(op, r, e)
		}
		return r
	}
	o.ProviderOrder = check(Create, Pending).ProviderOrder
	check(Close, Closed)
	o.Transaction = check(Query, Paid).Transaction
	o.RefundID = "R" + o.ID[1:]
	o.RefundRef = check(Refund, Refunding).RefundRef
	check(QueryRefund, Refunded)
	o.RefundRef = ""
	check(QueryRefund, Refunded)
	event := payload(map[string]any{"type": "checkout.session.completed", "id": "event", "livemode": false, "data": map[string]any{"object": session}})
	ts := strconv.FormatInt(driver.now().Unix(), 10)
	h := http.Header{"Stripe-Signature": {"t=" + ts + ",v1=other,v1=" + mac(driver.cfg.WebhookSecret, ts+"."+event)}}
	if n, e := driver.Verify(ctx, h, []byte(event)); e != nil || n.ID != o.ID || n.ProviderOrder != o.ProviderOrder {
		t.Fatal(n, e)
	}
	if _, e := driver.Verify(ctx, h, []byte(event+" ")); !errors.Is(e, ErrUnverified) {
		t.Fatal("Stripe 回调原文被修改")
	}
	dup := h.Clone()
	dup.Set("Stripe-Signature", "t="+ts+","+h.Get("Stripe-Signature"))
	if _, e := driver.Verify(ctx, dup, []byte(event)); !errors.Is(e, ErrUnverified) {
		t.Fatal("Stripe 回调接受了重复的时间戳")
	}
	old := strconv.FormatInt(driver.now().Unix()-301, 10)
	h.Set("Stripe-Signature", "t="+old+",v1="+mac(driver.cfg.WebhookSecret, old+"."+event))
	if _, e := driver.Verify(ctx, h, []byte(event)); !errors.Is(e, ErrUnverified) {
		t.Fatal("Stripe 回调过期")
	}
}

func TestDirectPayPal(t *testing.T) {
	ctx := context.Background()
	o := directOrder()
	o.Provider = "paypal"
	o.Currency = "USD"
	v := &paypal{&remote{cfg: config{AppID: "app", MerchantID: "merchant", WebhookID: "hook", Sandbox: true}, now: testClock, client: &http.Client{}}}
	const order = "PAYPAL12345"
	const tx = "PAYTX12345"
	captures := 0
	amount := ppMoney{Currency: o.Currency, Value: "12.00"}
	status := "APPROVED"
	verified := false
	v.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "api-m.sandbox.paypal.com" {
			t.Fatal("PayPal 环境")
		}
		switch req.URL.Path {
		case "/v1/oauth2/token":
			return reply(nil, `{"access_token":"sample"}`)
		case "/v2/checkout/orders", "/v2/checkout/orders/" + order:
			unit := map[string]any{"reference_id": o.ID, "payee": map[string]string{"merchant_id": "merchant"}, "amount": amount}
			if req.URL.Path == "/v2/checkout/orders" {
				var input ppOrder
				if req.Method != "POST" || req.Header.Get("PayPal-Request-Id") != o.ID || json.NewDecoder(req.Body).Decode(&input) != nil || len(input.Units) != 1 || input.Units[0].Reference != o.ID || input.Units[0].Payee.Merchant != "merchant" || !input.Units[0].Amount.matches(o) {
					t.Fatal("PayPal 创建参数不完整")
				}
				return reply(nil, payload(map[string]any{"id": order, "status": "PAYER_ACTION_REQUIRED", "intent": "CAPTURE", "purchase_units": []any{unit}, "links": []ppLink{{Rel: "payer-action", Href: "https://cashier.invalid/approve"}}}))
			}
			if status == "COMPLETED" {
				unit["payments"] = map[string]any{"captures": []any{ppTransfer{ID: tx, Status: "COMPLETED", Amount: amount}}, "refunds": []any{ppTransfer{ID: "PPREF12345", Invoice: o.RefundID}}}
			}
			return reply(nil, payload(map[string]any{"id": order, "status": status, "intent": "CAPTURE", "purchase_units": []any{unit}}))
		case "/v2/checkout/orders/" + order + "/capture":
			captures++
			if req.Header.Get("PayPal-Request-Id") != "C"+o.ID || status != "APPROVED" {
				t.Fatal("未绑定审批状态")
			}
			status = "COMPLETED"
			return reply(nil, payload(map[string]string{"id": order}))
		case "/v2/payments/captures/" + tx + "/refund", "/v2/payments/refunds/PPREF12345":
			state := "COMPLETED"
			if req.Method == "POST" {
				if req.Header.Get("PayPal-Request-Id") != o.RefundID {
					t.Fatal("退款幂等键错误")
				}
				state = "PENDING"
			}
			return reply(nil, payload(ppTransfer{ID: "PPREF12345", Invoice: o.RefundID, Amount: amount, Status: state, Links: []ppLink{{Rel: "up", Href: v.base() + "/v2/payments/captures/" + tx}}}))
		case "/v1/notifications/verify-webhook-signature":
			var fields map[string]any
			if json.NewDecoder(req.Body).Decode(&fields) != nil || fields["webhook_id"] != "hook" {
				t.Fatal("回调未绑定站点")
			}
			if verified {
				return reply(nil, `{"verification_status":"SUCCESS"}`)
			}
			return reply(nil, `{"verification_status":"FAILURE"}`)
		default:
			t.Fatal("未知端点", req.URL.Path)
		}
		return nil, ErrRemote
	})
	o.ProviderOrder = executeDirect(t, ctx, v, Create, o, Pending).ProviderOrder
	if _, err := v.Execute(ctx, Close, o); !errors.Is(err, ErrUnsupported) {
		t.Fatal("PayPal 不支持主动关单")
	}
	amount.Value = "11.00"
	if _, e := v.Execute(ctx, Query, o); !errors.Is(e, ErrUnverified) || captures != 0 {
		t.Fatal("金额未匹配就扣款")
	}
	amount.Value = "12.00"
	for range 2 {
		r, e := v.Execute(ctx, Query, o)
		if e != nil || r.Status != Paid || r.Transaction != tx || captures != 1 {
			t.Fatal(r, e)
		}
	}
	o.Transaction, o.RefundID = tx, "R"+o.ID[1:]
	o.RefundRef = executeDirect(t, ctx, v, Refund, o, Refunding).RefundRef
	executeDirect(t, ctx, v, QueryRefund, o, Refunded)
	o.RefundRef = ""
	executeDirect(t, ctx, v, QueryRefund, o, Refunded)
	h := http.Header{}
	for _, field := range []string{"Auth-Algo", "Cert-Url", "Transmission-Id", "Transmission-Sig", "Transmission-Time"} {
		h.Set("Paypal-"+field, "sample")
	}
	event := []byte(payload(map[string]any{"id": "event", "event_type": "CHECKOUT.ORDER.APPROVED", "resource": map[string]string{"id": order}}))
	if _, e := v.Verify(ctx, h, event); !errors.Is(e, ErrUnverified) {
		t.Fatal("PayPal 官方验签未通过")
	}
	verified = true
	dup := h.Clone()
	dup.Add("Paypal-Transmission-Id", "sample")
	if _, err := v.Verify(ctx, dup, event); !errors.Is(err, ErrUnverified) {
		t.Fatal("PayPal 回调接受了重复传输编号")
	}
	if n, e := v.Verify(ctx, h, event); e != nil || n.ProviderOrder != order {
		t.Fatal(n, e)
	}
}

func TestNoStateRegression(t *testing.T) {
	o := stored{PaymentOrder: p.PaymentOrder{Status: Refunded, Transaction: "t", RefundID: "r", RefundRef: "ref"}}
	for _, state := range []string{Paid, Pending, Refunding, RefundFailed} {
		if e := merge(&o, Result{Status: state, Transaction: "t", RefundID: "r"}); e != nil || o.Status != Refunded {
			t.Fatal("晚到响应回退了退款状态", state, e)
		}
	}
	if e := merge(&o, Result{Status: Paid, Transaction: "wrong"}); !errors.Is(e, ErrConflict) {
		t.Fatal("交易流水被覆盖")
	}
	if _, e := Configure(`{"unionpay":{"mode":"gateway","merchantId":"test","secret":"`+strings.Repeat("x", 32)+`","endpoint":"http://example.invalid"}}`, "https://site.invalid", "", nil); e == nil {
		t.Fatal("允许明文网关")
	}
}
