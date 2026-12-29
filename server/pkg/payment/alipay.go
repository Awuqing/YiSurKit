package payment

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

type alipay struct{ *remote }

func aliContent(form url.Values, notify bool) string {
	var keys []string
	for k := range form {
		if k != "sign" && (!notify || k != "sign_type") && form.Get(k) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for i, k := range keys {
		keys[i] = k + "=" + form.Get(k)
	}
	return strings.Join(keys, "&")
}

type aliResponse struct {
	Code         string `json:"code"`
	OrderID      string `json:"out_trade_no"`
	TradeID      string `json:"trade_no"`
	SellerID     string `json:"seller_id"`
	QRCode       string `json:"qr_code"`
	TradeStatus  string `json:"trade_status"`
	TotalAmount  string `json:"total_amount"`
	RequestID    string `json:"out_request_no"`
	RefundAmount string `json:"refund_amount"`
	RefundStatus string `json:"refund_status"`
}

func (v *alipay) call(ctx context.Context, method string, biz map[string]string) (aliResponse, error) {
	form := url.Values{
		"app_id": {v.cfg.AppID}, "method": {method}, "charset": {"utf-8"}, "format": {"JSON"},
		"version": {"1.0"}, "sign_type": {"RSA2"}, "biz_content": {payload(biz)},
		"timestamp": {v.now().In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04:05")},
	}
	if method == "alipay.trade.precreate" {
		form.Set("notify_url", v.notifyURL)
	}
	sig, err := v.sign(aliContent(form, false))
	if err != nil {
		return aliResponse{}, err
	}
	form.Set("sign", sig)
	endpoint := "https://openapi.alipay.com/gateway.do"
	if v.cfg.Sandbox {
		endpoint = "https://openapi-sandbox.dl.alipaydev.com/gateway.do"
	}
	data, _, err := v.send(ctx, "POST", endpoint, http.Header{"Content-Type": {"application/x-www-form-urlencoded;charset=utf-8"}}, form.Encode())
	if err != nil {
		return aliResponse{}, err
	}
	var envelope map[string]json.RawMessage
	if json.Unmarshal(data, &envelope) != nil {
		return aliResponse{}, ErrRemote
	}
	raw := envelope[strings.ReplaceAll(method, ".", "_")+"_response"]
	var signature string
	if json.Unmarshal(envelope["sign"], &signature) != nil || !v.valid(string(raw), signature) {
		return aliResponse{}, ErrUnverified
	}
	var res aliResponse
	if json.Unmarshal(raw, &res) != nil || res.Code != "10000" {
		return aliResponse{}, ErrRemote
	}
	if res.OrderID != biz["out_trade_no"] || res.SellerID != "" && res.SellerID != v.cfg.MerchantID {
		return aliResponse{}, ErrUnverified
	}
	return res, nil
}

func (v *alipay) Execute(ctx context.Context, op Operation, o p.PaymentOrder) (Result, error) {
	method := map[Operation]string{Create: "precreate", Query: "query", Close: "close", Refund: "refund", QueryRefund: "fastpay.refund.query"}[op]
	if method == "" {
		return Result{}, ErrUnsupported
	}
	fields := map[string]string{"out_trade_no": o.ID}
	switch op {
	case Create:
		fields["subject"] = o.Subject
		fields["seller_id"] = v.cfg.MerchantID
		fields["total_amount"] = decimal(o.Amount)
		fields["product_code"] = "QR_CODE_OFFLINE"
	case Refund, QueryRefund:
		fields["out_request_no"] = o.RefundID
		if op == Refund {
			fields["refund_amount"] = decimal(o.Amount)
		}
	}
	res, err := v.call(ctx, "alipay.trade."+method, fields)
	if err != nil {
		return Result{}, err
	}
	r := outcome(o, Pending)
	switch op {
	case Create:
		r.Checkout = res.QRCode
	case Close:
		r.Status = Closed
	case Query:
		if minor(res.TotalAmount) != o.Amount {
			return Result{}, ErrUnverified
		}
		switch res.TradeStatus {
		case "TRADE_SUCCESS", "TRADE_FINISHED":
			r.Status, r.Transaction = Paid, res.TradeID
		case "TRADE_CLOSED":
			r.Status = Closed
		case "WAIT_BUYER_PAY":
		default:
			return Result{}, ErrRemote
		}
	case Refund:
		if res.TradeID != o.Transaction {
			return Result{}, ErrUnverified
		}
		// 受理不代表退款已完成，稍后通过退款查询或回调确认。
		r.Status = Refunding
	case QueryRefund:
		if res.RequestID != o.RefundID || res.TradeID != o.Transaction || minor(res.RefundAmount) != o.Amount || res.TotalAmount != "" && minor(res.TotalAmount) != o.Amount {
			return Result{}, ErrUnverified
		}
		r.Status = Refunding
		if res.RefundStatus == "REFUND_SUCCESS" {
			// 支付宝退款查询以原交易号与商户退款请求号共同标识一笔退款。
			r.Status, r.RefundRef = Refunded, res.RequestID
		}
	}
	return r, nil
}

func (v *alipay) Verify(_ context.Context, _ http.Header, body []byte) (Notice, error) {
	f, e := url.ParseQuery(string(body))
	if e != nil {
		return Notice{}, ErrUnverified
	}
	for _, values := range f {
		if len(values) != 1 {
			return Notice{}, ErrUnverified
		}
	}
	if f.Get("sign_type") != "RSA2" || f.Get("app_id") != v.cfg.AppID || f.Get("seller_id") != v.cfg.MerchantID || !v.valid(aliContent(f, true), f.Get("sign")) {
		return Notice{}, ErrUnverified
	}
	n := Notice{EventID: f.Get("notify_id"), ID: f.Get("out_trade_no"), Transaction: f.Get("trade_no")}
	switch f.Get("trade_status") {
	case "TRADE_SUCCESS", "TRADE_FINISHED":
		n.Expected = Paid
	case "TRADE_CLOSED":
		n.Expected = Closed
		n.Transaction = ""
		if f.Get("refund_fee") != "" && f.Get("out_biz_no") != "" {
			n.RefundID = f.Get("out_biz_no")
			n.Expected = Refunded
		}
	case "WAIT_BUYER_PAY":
		n.Transaction = ""
	default:
		return Notice{}, ErrUnverified
	}
	return n, nil
}
