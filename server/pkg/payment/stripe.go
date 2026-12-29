package payment

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

type stripe struct {
	*remote
	accountChecked atomic.Bool
}

type stripeObject struct {
	ID            string            `json:"id"`
	URL           string            `json:"url"`
	Live          bool              `json:"livemode"`
	Mode          string            `json:"mode"`
	ClientRef     string            `json:"client_reference_id"`
	Total         int64             `json:"amount_total"`
	Amount        int64             `json:"amount"`
	Currency      string            `json:"currency"`
	PaymentIntent string            `json:"payment_intent"`
	PaymentStatus string            `json:"payment_status"`
	Status        string            `json:"status"`
	Metadata      map[string]string `json:"metadata"`
}

func (v *stripe) call(ctx context.Context, path, key string, form url.Values, dst any) error {
	method := "GET"
	h := http.Header{"Authorization": {"Bearer " + v.cfg.Secret}}
	if form != nil {
		method = "POST"
		h.Set("Content-Type", "application/x-www-form-urlencoded")
		h.Set("Idempotency-Key", key)
	}
	data, _, err := v.send(ctx, method, "https://api.stripe.com/v1/"+path, h, form.Encode())
	if err != nil {
		return err
	}
	if json.Unmarshal(data, dst) != nil {
		return ErrRemote
	}
	return nil
}

func (v *stripe) Execute(ctx context.Context, op Operation, o p.PaymentOrder) (Result, error) {
	// 校验密钥关联账号，避免切换密钥时无意在其他商户创建订单。
	if !v.accountChecked.Load() {
		var acct struct {
			ID string `json:"id"`
		}
		if err := v.call(ctx, "account", "", nil, &acct); err != nil {
			return Result{}, err
		}
		if acct.ID != v.cfg.MerchantID {
			return Result{}, ErrUnverified
		}
		v.accountChecked.Store(true)
	}
	// 超过本地的幂等重试期限，只按原退款号查询，不能重新发起资金操作。
	if op == Refund && o.RefundRequestedAt > 0 && v.now().Unix()-o.RefundRequestedAt >= 23*3600 {
		op = QueryRefund
	}
	if op == Refund || op == QueryRefund {
		return v.refund(ctx, op, o)
	}
	path := "checkout/sessions"
	var form url.Values
	switch op {
	case Create:
		returnURL := v.returnURL
		if name := v.cfg.ReturnOrderParam; name != "" {
			returnURL += "?" + url.Values{name: {o.OrderNo}}.Encode()
		}
		form = url.Values{
			"mode": {"payment"}, "success_url": {returnURL}, "cancel_url": {returnURL},
			"client_reference_id": {o.ID}, "metadata[order_id]": {o.ID},
			"line_items[0][price_data][currency]":           {strings.ToLower(o.Currency)},
			"line_items[0][price_data][product_data][name]": {o.Subject},
			"line_items[0][price_data][unit_amount]":        {strconv.FormatInt(o.Amount, 10)}, "line_items[0][quantity]": {"1"},
		}
	case Query, Close:
		// 丢失创建响应后，仅在 Stripe 保留幂等键的窗口内重发同一份创建请求。
		if op == Query && o.Status == Creating && o.ProviderOrder == "" && v.now().Unix()-o.CreatedAt < 23*3600 {
			return v.Execute(ctx, Create, o)
		}
		if !stripeID(o.ProviderOrder, "cs_") {
			return Result{}, ErrUnverified
		}
		path += "/" + o.ProviderOrder
		if op == Close {
			path += "/expire"
			form = url.Values{}
		}
	default:
		return Result{}, ErrUnsupported
	}
	var session stripeObject
	if err := v.call(ctx, path, string(op)+"-"+o.ID, form, &session); err != nil {
		return Result{}, err
	}
	if !stripeID(session.ID, "cs_") || session.Live == v.cfg.Sandbox || session.Mode != "payment" || session.ClientRef != o.ID || session.Metadata["order_id"] != o.ID ||
		session.Total != o.Amount || strings.ToUpper(session.Currency) != o.Currency || o.ProviderOrder != "" && o.ProviderOrder != session.ID {
		return Result{}, ErrUnverified
	}
	r := outcome(o, Pending)
	r.ProviderOrder = session.ID
	switch {
	case session.Status == "complete" && session.PaymentStatus == "paid":
		if !stripeID(session.PaymentIntent, "pi_") {
			return Result{}, ErrUnverified
		}
		r.Status, r.Transaction = Paid, session.PaymentIntent
	case session.Status == "expired":
		r.Status = Closed
	case session.Status == "open":
		r.Checkout = session.URL
	case session.Status == "complete" && session.PaymentStatus == "unpaid":
		// 付款页已经结束，异步扣款可能仍在处理。仅凭未付款不能允许二次收款。
		r.AwaitingConfirmation = true
		if !stripeID(session.PaymentIntent, "pi_") {
			return Result{}, ErrUnverified
		}
		var intent struct {
			ID       string `json:"id"`
			Status   string `json:"status"`
			Live     bool   `json:"livemode"`
			Currency string `json:"currency"`
			Amount   int64  `json:"amount"`
			Received *int64 `json:"amount_received"`
		}
		if err := v.call(ctx, "payment_intents/"+session.PaymentIntent, "", nil, &intent); err != nil {
			return Result{}, err
		}
		if intent.ID != session.PaymentIntent || intent.Live == v.cfg.Sandbox || intent.Amount != o.Amount || strings.ToUpper(intent.Currency) != o.Currency {
			return Result{}, ErrUnverified
		}
		if intent.Status == "canceled" && intent.Received != nil && *intent.Received == 0 {
			r.Status, r.AwaitingConfirmation = Closed, false
		}
	default:
		return Result{}, ErrRemote
	}
	return r, nil
}

func stripeID(s, prefix string) bool {
	return strings.HasPrefix(s, prefix) && !strings.ContainsAny(s, "/.") && reference.MatchString(s)
}

func (v *stripe) refund(ctx context.Context, op Operation, o p.PaymentOrder) (Result, error) {
	if !stripeID(o.Transaction, "pi_") {
		return Result{}, ErrUnverified
	}
	var ref stripeObject
	var err error
	switch {
	case o.RefundRef != "":
		if !stripeID(o.RefundRef, "re_") {
			return Result{}, ErrUnverified
		}
		err = v.call(ctx, "refunds/"+o.RefundRef, "", nil, &ref)
	case op == Refund:
		form := url.Values{"payment_intent": {o.Transaction}, "amount": {strconv.FormatInt(o.Amount, 10)}, "metadata[order_id]": {o.ID}, "metadata[refund_id]": {o.RefundID}}
		err = v.call(ctx, "refunds", o.RefundID, form, &ref)
	default:
		var list struct {
			Data []stripeObject `json:"data"`
		}
		err = v.call(ctx, "refunds?payment_intent="+url.QueryEscape(o.Transaction), "", nil, &list)
		for _, item := range list.Data {
			if item.Metadata["refund_id"] == o.RefundID {
				ref = item
				break
			}
		}
		if ref.ID == "" {
			return Result{}, ErrRemote
		}
	}
	if err != nil {
		return Result{}, err
	}
	if !stripeID(ref.ID, "re_") || ref.PaymentIntent != o.Transaction || ref.Metadata["order_id"] != o.ID || ref.Metadata["refund_id"] != o.RefundID ||
		ref.Amount != o.Amount || strings.ToUpper(ref.Currency) != o.Currency || o.RefundRef != "" && o.RefundRef != ref.ID {
		return Result{}, ErrUnverified
	}
	r := outcome(o, Refunding)
	r.RefundRef = ref.ID
	switch ref.Status {
	case "succeeded":
		r.Status = Refunded
	case "failed", "canceled":
		r.Status = RefundFailed
	case "pending", "requires_action":
	default:
		return Result{}, ErrRemote
	}
	return r, nil
}

func (v *stripe) Verify(_ context.Context, h http.Header, body []byte) (Notice, error) {
	if !signedHeaders(h, "Stripe-Signature") {
		return Notice{}, ErrUnverified
	}
	var ts string
	var signatures []string
	for _, part := range strings.Split(h.Get("Stripe-Signature"), ",") {
		k, val, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch k {
		case "t":
			if ts != "" || val == "" {
				return Notice{}, ErrUnverified
			}
			ts = val
		case "v1":
			signatures = append(signatures, val)
		}
	}
	if !v.fresh(ts) {
		return Notice{}, ErrUnverified
	}
	expected := mac(v.cfg.WebhookSecret, ts+"."+string(body))
	ok := false
	for _, sig := range signatures {
		if hmac.Equal([]byte(expected), []byte(sig)) {
			ok = true
		}
	}
	var event struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		Live bool   `json:"livemode"`
		Data struct {
			Object stripeObject `json:"object"`
		} `json:"data"`
	}
	if !ok || json.Unmarshal(body, &event) != nil || event.Live == v.cfg.Sandbox {
		return Notice{}, ErrUnverified
	}
	data := event.Data.Object
	n := Notice{EventID: event.ID, ID: data.Metadata["order_id"], Transaction: data.PaymentIntent}
	switch event.Type {
	case "checkout.session.completed", "checkout.session.async_payment_succeeded", "checkout.session.async_payment_failed", "checkout.session.expired":
		if data.ClientRef != n.ID || !stripeID(data.ID, "cs_") {
			return Notice{}, ErrUnverified
		}
		n.ProviderOrder = data.ID
		if data.PaymentStatus == "paid" {
			n.Expected = Paid
		} else {
			n.Transaction = ""
		}
		if event.Type == "checkout.session.expired" {
			n.Expected = Closed
		}
	case "refund.created", "refund.updated", "refund.failed":
		n.RefundID = data.Metadata["refund_id"]
		if n.RefundID == "" {
			return Notice{}, ErrUnverified
		}
		if data.Status == "succeeded" {
			n.Expected = Refunded
		}
	default:
		return Notice{}, ErrUnverified
	}
	return n, nil
}
