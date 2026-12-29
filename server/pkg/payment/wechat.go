package payment

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

type wechat struct{ *remote }

func (v *wechat) signed(h http.Header, body []byte) bool {
	ts, nonce := h.Get("Wechatpay-Timestamp"), h.Get("Wechatpay-Nonce")
	return signedHeaders(h, "Wechatpay-Serial", "Wechatpay-Timestamp", "Wechatpay-Nonce", "Wechatpay-Signature") &&
		h.Get("Wechatpay-Serial") == v.cfg.PlatformSerial && v.fresh(ts) &&
		v.valid(ts+"\n"+nonce+"\n"+string(body)+"\n", h.Get("Wechatpay-Signature"))
}

type wxTrade struct {
	AppID       string `json:"appid"`
	Merchant    string `json:"mchid"`
	ID          string `json:"out_trade_no"`
	Transaction string `json:"transaction_id"`
	State       string `json:"trade_state"`
	CodeURL     string `json:"code_url"`
	RefundID    string `json:"out_refund_no"`
	RefundRef   string `json:"refund_id"`
	Status      string `json:"status"`
	Amount      struct {
		Total    int64  `json:"total"`
		Currency string `json:"currency"`
		Refund   int64  `json:"refund"`
	} `json:"amount"`
}

func (v *wechat) call(ctx context.Context, method, path, data string) (res wxTrade, err error) {
	nonce, err := newID()
	if err != nil {
		return res, err
	}
	ts := strconv.FormatInt(v.now().Unix(), 10)
	sig, err := v.sign(strings.Join([]string{method, path, ts, nonce, data, ""}, "\n"))
	if err != nil {
		return res, err
	}
	h := http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json"}}
	h.Set("Authorization", fmt.Sprintf(`WECHATPAY2-SHA256-RSA2048 mchid="%s",nonce_str="%s",timestamp="%s",serial_no="%s",signature="%s"`, v.cfg.MerchantID, nonce, ts, v.cfg.Serial, sig))
	b, header, err := v.send(ctx, method, "https://api.mch.weixin.qq.com"+path, h, data)
	if err != nil {
		return res, err
	}
	if !v.signed(header, b) {
		return res, ErrUnverified
	}
	if len(b) > 0 && json.Unmarshal(b, &res) != nil {
		return res, ErrRemote
	}
	return res, nil
}

func (v *wechat) Execute(ctx context.Context, op Operation, o p.PaymentOrder) (Result, error) {
	path := "/v3/pay/transactions/out-trade-no/" + o.ID
	amount := map[string]any{"total": o.Amount, "currency": o.Currency}
	method, body := "POST", ""
	switch op {
	case Create:
		path = "/v3/pay/transactions/native"
		body = payload(map[string]any{"appid": v.cfg.AppID, "mchid": v.cfg.MerchantID, "description": o.Subject, "out_trade_no": o.ID, "notify_url": v.notifyURL, "amount": amount})
	case Query:
		method = "GET"
		path += "?mchid=" + url.QueryEscape(v.cfg.MerchantID)
	case Close:
		path += "/close"
		body = payload(map[string]string{"mchid": v.cfg.MerchantID})
	case Refund:
		path = "/v3/refund/domestic/refunds"
		amount["refund"] = o.Amount
		body = payload(map[string]any{"transaction_id": o.Transaction, "out_refund_no": o.RefundID, "notify_url": v.notifyURL, "amount": amount})
	case QueryRefund:
		method = "GET"
		path = "/v3/refund/domestic/refunds/" + o.RefundID
	default:
		return Result{}, ErrUnsupported
	}
	data, err := v.call(ctx, method, path, body)
	if err != nil {
		return Result{}, err
	}
	r := outcome(o, Pending)
	switch op {
	case Create:
		r.Checkout = data.CodeURL
	case Query:
		if data.Merchant != v.cfg.MerchantID || data.AppID != v.cfg.AppID || data.ID != o.ID || data.Amount.Total != o.Amount || data.Amount.Currency != o.Currency {
			return Result{}, ErrUnverified
		}
		switch data.State {
		case "SUCCESS":
			r.Status, r.Transaction = Paid, data.Transaction
		case "CLOSED", "REVOKED", "PAYERROR":
			r.Status = Closed
		case "NOTPAY", "USERPAYING":
		default:
			return Result{}, ErrRemote
		}
	case Close:
		r.Status = Closed
	case Refund, QueryRefund:
		if data.ID != o.ID || data.Transaction != o.Transaction || data.RefundID != o.RefundID || data.Amount.Refund != o.Amount || data.Amount.Total != o.Amount || data.Amount.Currency != o.Currency || data.RefundRef == "" {
			return Result{}, ErrUnverified
		}
		r.RefundRef = data.RefundRef
		switch data.Status {
		case "SUCCESS":
			r.Status = Refunded
		case "PROCESSING":
			r.Status = Refunding
		case "CLOSED", "ABNORMAL":
			r.Status = RefundFailed
		default:
			return Result{}, ErrRemote
		}
	}
	return r, nil
}

func (v *wechat) Verify(_ context.Context, h http.Header, b []byte) (Notice, error) {
	if !v.signed(h, b) {
		return Notice{}, ErrUnverified
	}
	var event struct {
		ID       string `json:"id"`
		Event    string `json:"event_type"`
		Resource struct {
			Algorithm  string `json:"algorithm"`
			Ciphertext string `json:"ciphertext"`
			Nonce      string `json:"nonce"`
			AAD        string `json:"associated_data"`
		} `json:"resource"`
	}
	if json.Unmarshal(b, &event) != nil || event.Resource.Algorithm != "AEAD_AES_256_GCM" {
		return Notice{}, ErrUnverified
	}
	block, err := aes.NewCipher([]byte(v.cfg.Secret))
	if err != nil {
		return Notice{}, ErrUnverified
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(event.Resource.Nonce) != gcm.NonceSize() {
		return Notice{}, ErrUnverified
	}
	ciphertext, err := base64.StdEncoding.DecodeString(event.Resource.Ciphertext)
	if err != nil {
		return Notice{}, ErrUnverified
	}
	plaintext, err := gcm.Open(nil, []byte(event.Resource.Nonce), ciphertext, []byte(event.Resource.AAD))
	var wx wxTrade
	if err != nil || json.Unmarshal(plaintext, &wx) != nil || wx.Merchant != v.cfg.MerchantID || wx.Transaction == "" {
		return Notice{}, ErrUnverified
	}
	n := Notice{EventID: event.ID, ID: wx.ID, Transaction: wx.Transaction}
	switch event.Event {
	case "TRANSACTION.SUCCESS":
		if wx.AppID != v.cfg.AppID || wx.State != "SUCCESS" {
			return Notice{}, ErrUnverified
		}
		n.Expected = Paid
	case "REFUND.SUCCESS", "REFUND.ABNORMAL", "REFUND.CLOSED":
		if wx.RefundID == "" {
			return Notice{}, ErrUnverified
		}
		n.RefundID = wx.RefundID
		if event.Event == "REFUND.SUCCESS" {
			n.Expected = Refunded
		}
	default:
		return Notice{}, ErrUnverified
	}
	return n, nil
}
