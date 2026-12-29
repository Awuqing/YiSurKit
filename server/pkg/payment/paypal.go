package payment

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

type paypal struct{ *remote }
type ppLink struct {
	Rel  string `json:"rel"`
	Href string `json:"href"`
}
type ppMoney struct {
	Currency string `json:"currency_code"`
	Value    string `json:"value"`
}

func (m ppMoney) matches(o p.PaymentOrder) bool {
	return m.Currency == o.Currency && minor(m.Value) == o.Amount
}

type ppTransfer struct {
	ID      string   `json:"id"`
	Status  string   `json:"status"`
	Invoice string   `json:"invoice_id"`
	Amount  ppMoney  `json:"amount"`
	Links   []ppLink `json:"links"`
}
type ppOrder struct {
	ID     string   `json:"id"`
	Intent string   `json:"intent"`
	Status string   `json:"status"`
	Links  []ppLink `json:"links"`
	Units  []struct {
		Reference string `json:"reference_id"`
		Payee     struct {
			Merchant string `json:"merchant_id"`
		} `json:"payee"`
		Amount   ppMoney `json:"amount"`
		Payments struct {
			Captures []ppTransfer `json:"captures"`
			Refunds  []ppTransfer `json:"refunds"`
		} `json:"payments"`
	} `json:"purchase_units"`
}

var ppID = regexp.MustCompile("^[A-Z0-9]{8,64}$")

func (v *paypal) base() string {
	if v.cfg.Sandbox {
		return "https://api-m.sandbox.paypal.com"
	}
	return "https://api-m.paypal.com"
}

func (v *paypal) token(ctx context.Context) (string, error) {
	h := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}
	h.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(v.cfg.AppID+":"+v.cfg.Secret)))
	data, _, err := v.send(ctx, "POST", v.base()+"/v1/oauth2/token", h, "grant_type=client_credentials")
	if err != nil {
		return "", err
	}
	var out struct {
		Token string `json:"access_token"`
	}
	if json.Unmarshal(data, &out) != nil || out.Token == "" {
		return "", ErrRemote
	}
	return out.Token, nil
}

func (v *paypal) call(ctx context.Context, token, path, key string, body, dst any) error {
	method, raw := "GET", ""
	h := http.Header{"Authorization": {"Bearer " + token}, "Content-Type": {"application/json"}, "Prefer": {"return=representation"}}
	if body != nil {
		method, raw = "POST", payload(body)
		if key != "" {
			h.Set("PayPal-Request-Id", key)
		}
	}
	data, _, err := v.send(ctx, method, v.base()+path, h, raw)
	if err != nil {
		return err
	}
	if json.Unmarshal(data, dst) != nil {
		return ErrRemote
	}
	return nil
}

func (v *paypal) order(ctx context.Context, token string, o p.PaymentOrder, create bool) (ppOrder, error) {
	var order ppOrder
	path, key := "/v2/checkout/orders", ""
	var body any
	if create {
		key = o.ID
		unit := map[string]any{"reference_id": o.ID, "custom_id": o.ID, "description": o.Subject, "amount": ppMoney{o.Currency, decimal(o.Amount)}, "payee": map[string]string{"merchant_id": v.cfg.MerchantID}}
		experience := map[string]string{"return_url": v.returnURL, "cancel_url": v.returnURL, "shipping_preference": "NO_SHIPPING", "user_action": "PAY_NOW"}
		body = map[string]any{"intent": "CAPTURE", "purchase_units": []any{unit}, "payment_source": map[string]any{"paypal": map[string]any{"experience_context": experience}}}
	} else {
		if !ppID.MatchString(o.ProviderOrder) {
			return ppOrder{}, ErrUnverified
		}
		path += "/" + o.ProviderOrder
	}
	if err := v.call(ctx, token, path, key, body, &order); err != nil {
		return ppOrder{}, err
	}
	if !ppID.MatchString(order.ID) || !create && order.ID != o.ProviderOrder || order.Intent != "CAPTURE" || len(order.Units) != 1 ||
		order.Units[0].Reference != o.ID || order.Units[0].Payee.Merchant != v.cfg.MerchantID || !order.Units[0].Amount.matches(o) {
		return ppOrder{}, ErrUnverified
	}
	return order, nil
}

func (v *paypal) Execute(ctx context.Context, op Operation, o p.PaymentOrder) (Result, error) {
	if op == Close {
		return Result{}, ErrUnsupported
	}
	token, err := v.token(ctx)
	if err != nil {
		return Result{}, err
	}
	if op == Refund || op == QueryRefund {
		return v.refund(ctx, token, op, o)
	}
	create := op == Create || op == Query && o.Status == Creating && o.ProviderOrder == "" && v.now().Unix()-o.CreatedAt < 5*3600
	order, err := v.order(ctx, token, o, create)
	if err != nil {
		return Result{}, err
	}
	r := outcome(o, Pending)
	r.ProviderOrder = order.ID
	if order.Status == "APPROVED" && !create {
		// 仅在官方查询已确认买家批准且金额和收款商户一致后捕获一次。
		var captured struct {
			ID string `json:"id"`
		}
		if err = v.call(ctx, token, "/v2/checkout/orders/"+order.ID+"/capture", "C"+o.ID, struct{}{}, &captured); err != nil {
			return Result{}, err
		}
		if captured.ID != order.ID {
			return Result{}, ErrUnverified
		}
		order, err = v.order(ctx, token, o, false)
		if err != nil {
			return Result{}, err
		}
	}
	switch order.Status {
	case "VOIDED":
		r.Status = Closed
	case "CREATED", "SAVED", "PAYER_ACTION_REQUIRED", "APPROVED":
		for _, l := range order.Links {
			if l.Rel == "approve" || l.Rel == "payer-action" {
				r.Checkout = l.Href
			}
		}
	case "COMPLETED":
		captures := order.Units[0].Payments.Captures
		if len(captures) != 1 || !captures[0].Amount.matches(o) || !ppID.MatchString(captures[0].ID) {
			return Result{}, ErrUnverified
		}
		switch captures[0].Status {
		case "COMPLETED":
			r.Transaction, r.Status = captures[0].ID, Paid
		case "PENDING":
		default:
			return Result{}, ErrRemote
		}
	default:
		return Result{}, ErrRemote
	}
	return r, nil
}

func (v *paypal) refund(ctx context.Context, token string, op Operation, o p.PaymentOrder) (Result, error) {
	if !ppID.MatchString(o.Transaction) {
		return Result{}, ErrUnverified
	}
	var ref ppTransfer
	if o.RefundRef == "" && op == QueryRefund {
		order, err := v.order(ctx, token, o, false)
		if err != nil {
			return Result{}, err
		}
		for _, item := range order.Units[0].Payments.Refunds {
			if item.Invoice == o.RefundID {
				o.RefundRef = item.ID
				break
			}
		}
		if o.RefundRef == "" {
			return Result{}, ErrRemote
		}
	}
	capture := "/v2/payments/captures/" + o.Transaction
	if o.RefundRef != "" {
		if !ppID.MatchString(o.RefundRef) {
			return Result{}, ErrUnverified
		}
		if err := v.call(ctx, token, "/v2/payments/refunds/"+o.RefundRef, "", nil, &ref); err != nil {
			return Result{}, err
		}
	} else {
		request := map[string]any{"invoice_id": o.RefundID, "amount": ppMoney{o.Currency, decimal(o.Amount)}}
		if err := v.call(ctx, token, capture+"/refund", o.RefundID, request, &ref); err != nil {
			return Result{}, err
		}
	}
	bound := false
	for _, link := range ref.Links {
		if u, e := url.Parse(link.Href); e == nil && link.Rel == "up" && u.Path == capture {
			bound = true
		}
	}
	if !ppID.MatchString(ref.ID) || !bound || ref.Invoice != o.RefundID || !ref.Amount.matches(o) || o.RefundRef != "" && o.RefundRef != ref.ID {
		return Result{}, ErrUnverified
	}
	r := outcome(o, Refunding)
	r.RefundRef = ref.ID
	switch ref.Status {
	case "COMPLETED":
		r.Status = Refunded
	case "FAILED", "CANCELLED":
		r.Status = RefundFailed
	case "PENDING":
	default:
		return Result{}, ErrRemote
	}
	return r, nil
}

func (v *paypal) Verify(ctx context.Context, h http.Header, b []byte) (Notice, error) {
	info := map[string]any{"webhook_id": v.cfg.WebhookID, "webhook_event": json.RawMessage(b)}
	for _, field := range []string{"auth_algo", "cert_url", "transmission_id", "transmission_sig", "transmission_time"} {
		header := "Paypal-" + strings.ReplaceAll(field, "_", "-")
		if !signedHeaders(h, header) {
			return Notice{}, ErrUnverified
		}
		info[field] = h.Get(header)
	}
	var event struct {
		ID       string `json:"id"`
		Type     string `json:"event_type"`
		Resource struct {
			ID      string `json:"id"`
			Invoice string `json:"invoice_id"`
			Data    struct {
				Related struct {
					Order string `json:"order_id"`
				} `json:"related_ids"`
			} `json:"supplementary_data"`
		} `json:"resource"`
	}
	if json.Unmarshal(b, &event) != nil {
		return Notice{}, ErrUnverified
	}
	n := Notice{EventID: event.ID}
	switch event.Type {
	case "CHECKOUT.ORDER.APPROVED":
		n.ProviderOrder = event.Resource.ID
	case "PAYMENT.CAPTURE.COMPLETED":
		n.ProviderOrder, n.Transaction, n.Expected = event.Resource.Data.Related.Order, event.Resource.ID, Paid
	case "PAYMENT.CAPTURE.REFUNDED":
		n.RefundID = event.Resource.Invoice
		if !strings.HasPrefix(n.RefundID, "R") || len(n.RefundID) != 31 {
			return Notice{}, ErrUnverified
		}
		n.ID, n.Expected = "P"+n.RefundID[1:], Refunded
	default:
		return Notice{}, ErrUnverified
	}
	// 使用 PayPal 官方验签端点，绝不自行请求回调提供的证书 URL。
	token, err := v.token(ctx)
	if err != nil {
		return Notice{}, err
	}
	var check struct {
		Status string `json:"verification_status"`
	}
	if err = v.call(ctx, token, "/v1/notifications/verify-webhook-signature", "", info, &check); err != nil {
		return Notice{}, err
	}
	if check.Status != "SUCCESS" {
		return Notice{}, ErrUnverified
	}
	return n, nil
}
