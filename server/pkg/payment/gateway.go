package payment

import (
	"context"
	"crypto/hmac"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/httpkit"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

// gateway 接入已持有各渠道合同和验签能力的受信商户后端，协议见 docs/payments.md。
// 请求和应答分别签名并绑定同一个随机数，防止串单、跨租户或把请求当作回调。
type gateway struct{ *remote }

// MerchantRequest 是受信网关收到的已签名操作。ID 和 RefundID 是调用原生渠道的稳定商户单号。
type MerchantRequest struct {
	Operation     Operation `json:"operation"`
	ID            string    `json:"id"`
	BuyerID       string    `json:"buyerId,omitempty"`
	BuyerIP       string    `json:"buyerIp,omitempty"`
	Amount        int64     `json:"amount"`
	Currency      string    `json:"currency"`
	Subject       string    `json:"subject"`
	ProviderOrder string    `json:"providerOrder,omitempty"`
	Transaction   string    `json:"transaction,omitempty"`
	RefundID      string    `json:"refundId,omitempty"`
	RefundRef     string    `json:"refundRef,omitempty"`
	NotifyURL     string    `json:"notifyUrl"`
	ReturnURL     string    `json:"returnUrl"`
}

func (v *gateway) signature(kind, uri, ts, nonce, raw string) string {
	return mac(v.cfg.Secret, strings.Join([]string{"YSP1", kind, "POST", uri, v.tenant, v.channel.Key, v.cfg.MerchantID, strconv.FormatBool(v.cfg.Sandbox), ts, nonce, raw}, "\n"))
}

func (v *gateway) verify(kind, uri, nonce string, h http.Header, b []byte) bool {
	if !signedHeaders(h, "X-Ysp-Time", "X-Ysp-Nonce", "X-Ysp-Signature") {
		return false
	}
	ts := h.Get("X-Ysp-Time")
	sig := v.signature(kind, uri, ts, nonce, string(b))
	return v.fresh(ts) && orderNumber.MatchString(nonce) && h.Get("X-Ysp-Nonce") == nonce && hmac.Equal([]byte(h.Get("X-Ysp-Signature")), []byte(sig))
}

func (v *gateway) headers(kind, path, ts, nonce, body string) http.Header {
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	h.Set("X-Ysp-Time", ts)
	h.Set("X-Ysp-Nonce", nonce)
	h.Set("X-Ysp-Provider", v.channel.Key)
	h.Set("X-Ysp-Merchant", v.cfg.MerchantID)
	h.Set("X-Ysp-Tenant", v.tenant)
	h.Set("X-Ysp-Sandbox", strconv.FormatBool(v.cfg.Sandbox))
	h.Set("X-Ysp-Signature", v.signature(kind, path, ts, nonce, body))
	return h
}
func (v *gateway) Execute(ctx context.Context, op Operation, o p.PaymentOrder) (Result, error) {
	uri, _ := url.Parse(v.cfg.Endpoint)
	nonce, err := newID()
	if err != nil {
		return Result{}, err
	}
	ts := strconv.FormatInt(v.now().Unix(), 10)
	ip, _ := ctx.Value(buyerIPKey{}).(string)
	data := payload(MerchantRequest{Operation: op, BuyerIP: ip, ID: o.ID, BuyerID: o.BuyerID, Amount: o.Amount, Currency: o.Currency, Subject: o.Subject, ProviderOrder: o.ProviderOrder, Transaction: o.Transaction, RefundID: o.RefundID, RefundRef: o.RefundRef, NotifyURL: v.notifyURL, ReturnURL: v.returnURL})
	h := v.headers("request", uri.RequestURI(), ts, nonce, data)
	body, headers, err := v.send(ctx, "POST", v.cfg.Endpoint, h, data)
	if err != nil {
		return Result{}, err
	}
	var r Result
	if !v.verify("response", uri.RequestURI(), nonce, headers, body) || httpkit.StrictJSON(body, &r) != nil || validateResult(op, o, r) != nil {
		return Result{}, ErrUnverified
	}
	if op == Refund && r.Status == Refunded {
		o.RefundRef = r.RefundRef
		return v.Execute(ctx, QueryRefund, o)
	}
	if op == Close && r.Status == Paid {
		return v.Execute(ctx, Query, o)
	}
	return r, nil
}

func (v *gateway) Verify(_ context.Context, h http.Header, b []byte) (Notice, error) {
	uri, _ := url.Parse(v.notifyURL)
	var n Notice
	if !v.verify("notify", uri.RequestURI(), h.Get("X-Ysp-Nonce"), h, b) || httpkit.StrictJSON(b, &n) != nil || n.ID == "" {
		return Notice{}, ErrUnverified
	}
	return n, nil
}
