package payment

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

type worldfirst struct{ *remote }

type wfMoney struct {
	Currency string      `json:"currency"`
	Value    json.Number `json:"value"`
}

func (m wfMoney) matches(o p.PaymentOrder) bool {
	n, err := m.Value.Int64()
	return err == nil && n == o.Amount && m.Currency == o.Currency
}

type wfResponse struct {
	Result struct {
		Status string `json:"resultStatus"`
	} `json:"result"`
	Payments []struct {
		ID      string  `json:"payToRequestId"`
		PayToID string  `json:"payToId"`
		Amount  wfMoney `json:"payToAmount"`
		Order   struct {
			Status string `json:"status"`
		} `json:"orderResult"`
	} `json:"payToSummaries"`
	Action    string `json:"actionForm"`
	PayToID   string `json:"payToId"`
	RequestID string `json:"refundRequestId"`
	RefundID  string `json:"refundId"`
	Refunds   []struct {
		PayToID   string  `json:"payToId"`
		RequestID string  `json:"refundRequestId"`
		RefundID  string  `json:"refundId"`
		Amount    wfMoney `json:"refundAmount"`
		Status    string  `json:"refundStatus"`
	} `json:"refundInformation"`
}

func (v *worldfirst) headers(path, timeHeader, body string) (http.Header, error) {
	ts := v.now().UTC().Format(time.RFC3339)
	sig, err := v.sign("POST " + path + "\n" + v.cfg.AppID + "." + ts + "." + body)
	if err != nil {
		return nil, err
	}
	h := http.Header{"Client-Id": {v.cfg.AppID}, "Content-Type": {"application/json; charset=UTF-8"}}
	h.Set(timeHeader, ts)
	h.Set("Signature", "algorithm=RSA256, keyVersion="+v.cfg.Serial+", signature="+url.QueryEscape(sig))
	return h, nil
}

func (v *worldfirst) signed(path, timeHeader string, h http.Header, b []byte) bool {
	ts := h.Get(timeHeader)
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil || !signedHeaders(h, "Client-Id", timeHeader, "Signature") || !v.fresh(strconv.FormatInt(t.Unix(), 10)) || h.Get("Client-Id") != v.cfg.AppID {
		return false
	}
	parts := map[string]string{}
	for _, field := range strings.Split(h.Get("Signature"), ",") {
		k, val, ok := strings.Cut(strings.TrimSpace(field), "=")
		if !ok || k == "" || val == "" || parts[k] != "" {
			return false
		}
		parts[k] = val
	}
	sig, e := url.PathUnescape(parts["signature"])
	return e == nil && parts["algorithm"] == "RSA256" && parts["keyVersion"] == v.cfg.PlatformSerial && v.valid("POST "+path+"\n"+v.cfg.AppID+"."+ts+"."+string(b), sig)
}

func (v *worldfirst) Execute(ctx context.Context, op Operation, o p.PaymentOrder) (Result, error) {
	path := "/amsin/api/v1/business/"
	money := map[string]string{"currency": o.Currency, "value": strconv.FormatInt(o.Amount, 10)}
	var body string
	switch op {
	case Create:
		path += "create"
		order := map[string]any{"referenceOrderId": o.ID, "transactionTime": time.Unix(o.CreatedAt, 0).UTC().Format(time.RFC3339), "orderDescription": o.Subject, "orderTotalAmount": money}
		group := map[string]any{"orderGroupId": o.ID, "orderBuyer": map[string]string{"referenceBuyerId": o.BuyerID}, "orders": []any{order}}
		method := map[string]string{"paymentMethodType": "WALLET_WF", "paymentMethodDataType": "PAYMENT_ACCOUNT_NO", "paymentMethodData": ""}
		detail := map[string]any{"payToRequestId": o.ID, "referenceOrderId": o.ID, "payToAmount": money, "paymentNotifyUrl": v.notifyURL, "payToMethod": method}
		body = payload(map[string]any{"orderGroup": group, "payToDetails": []any{detail}, "paymentRedirectUrl": v.returnURL, "industryProductCode": "ONLINE_DIRECT_PAY"})
	case Query:
		path += "inquiryPayOrder"
		body = payload(map[string][]string{"payToRequestIds": {o.ID}})
	case Refund:
		path += "refund"
		method := map[string]string{"paymentMethodType": "WALLET_WF"}
		details := []any{map[string]any{"refundMethod": method, "refundAmount": money}}
		to := []any{map[string]any{"refundMethod": method, "refundAmount": money, "refundToAmount": money}}
		body = payload(map[string]any{"refundRequestId": o.RefundID, "payToId": o.Transaction, "refundRequestTime": time.Unix(o.RefundRequestedAt, 0).UTC().Format(time.RFC3339), "refundReason": "Full refund", "refundToDetails": to, "refundDetails": details})
	case QueryRefund:
		path += "inquireRefund"
		body = payload(map[string][]string{"refundRequestIds": {o.RefundID}})
	default:
		return Result{}, ErrUnsupported
	}
	h, err := v.headers(path, "Request-Time", body)
	if err != nil {
		return Result{}, err
	}
	data, header, err := v.send(ctx, "POST", strings.TrimSuffix(v.cfg.Endpoint, "/")+path, h, body)
	if err != nil {
		return Result{}, err
	}
	if !v.signed(path, "Response-Time", header, data) {
		return Result{}, ErrUnverified
	}
	var result wfResponse
	if json.Unmarshal(data, &result) != nil || result.Result.Status != "S" {
		return Result{}, ErrRemote
	}
	r := outcome(o, Pending)
	switch op {
	case Create, Query:
		if len(result.Payments) != 1 {
			return Result{}, ErrRemote
		}
		pay := result.Payments[0]
		if pay.ID != o.ID || !pay.Amount.matches(o) || pay.PayToID == "" || o.ProviderOrder != "" && o.ProviderOrder != pay.PayToID {
			return Result{}, ErrUnverified
		}
		r.ProviderOrder = pay.PayToID
		if op == Create {
			var next struct {
				URL    string `json:"redirectUrl"`
				Method string `json:"method"`
			}
			if json.Unmarshal([]byte(result.Action), &next) != nil || next.Method != "" && !strings.EqualFold(next.Method, "GET") {
				return Result{}, ErrRemote
			}
			r.Checkout = next.URL
		} else {
			switch pay.Order.Status {
			case "WAIT_PAY":
			case "PAY_SUCCESS":
				r.Status, r.Transaction = Paid, pay.PayToID
			case "PAY_FAILED", "PAY_CANCELLED":
				r.Status = Closed
			default:
				return Result{}, ErrRemote
			}
		}
	case Refund:
		if result.PayToID != o.Transaction || result.RequestID != "" && result.RequestID != o.RefundID {
			return Result{}, ErrUnverified
		}
		r.Status, r.RefundRef = Refunding, result.RefundID
	case QueryRefund:
		if len(result.Refunds) != 1 {
			return Result{}, ErrRemote
		}
		ref := result.Refunds[0]
		if ref.PayToID != o.Transaction || ref.RequestID != o.RefundID || !ref.Amount.matches(o) || ref.RefundID == "" {
			return Result{}, ErrUnverified
		}
		r.Status, r.RefundRef = Refunding, ref.RefundID
		if ref.Status == "SUCCESS" {
			r.Status = Refunded
		}
	}
	return r, nil
}

func (v *worldfirst) Verify(_ context.Context, h http.Header, b []byte) (Notice, error) {
	u, _ := url.Parse(v.notifyURL)
	if !v.signed(u.RequestURI(), "Request-Time", h, b) {
		return Notice{}, ErrUnverified
	}
	var m struct {
		Type      string `json:"notifyType"`
		PaymentID string `json:"paymentId"`
		PayToID   string `json:"payToId"`
		OrderID   string `json:"payToRequestId"`
		Result    struct {
			Status string `json:"resultStatus"`
		} `json:"result"`
	}
	if json.Unmarshal(b, &m) != nil || m.PayToID == "" || m.PaymentID == "" || m.Type != "PAYMENT_RESULT" && m.Type != "PAYMENT_PROCESS" {
		return Notice{}, ErrUnverified
	}
	n := Notice{ID: m.OrderID, ProviderOrder: m.PayToID, EventID: m.Type + "-" + m.PaymentID}
	if m.Type == "PAYMENT_RESULT" && m.Result.Status == "S" {
		n.Expected = Paid
	}
	return n, nil
}
