package payment

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/httpkit"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

// douyin 只对接已开通担保支付的生活服务小程序自营商户，不代替小程序内的收银台。
type douyin struct{ *remote }

type dyCheckout struct {
	ID    string `json:"order_id"`
	Token string `json:"order_token"`
}

func validDouyinCheckout(r Result) bool {
	var in dyCheckout
	return len(r.Checkout) <= 8192 && httpkit.StrictJSON([]byte(r.Checkout), &in) == nil &&
		in.ID != "" && in.ID == r.ProviderOrder && in.Token != ""
}

// 担保支付 v1 按官方规则排列字段值。请求和回调使用不同密钥与签名格式。
func (v *douyin) signature(fields map[string]any) string {
	values := []string{v.cfg.Secret}
	for k, val := range fields {
		if k == "app_id" || k == "sign" || k == "thirdparty_id" || k == "prod_id" {
			continue
		}
		s := strings.TrimSpace(fmt.Sprint(val))
		if len(s) > 1 && s[0] == '"' && s[len(s)-1] == '"' {
			s = strings.TrimSpace(s[1 : len(s)-1])
		}
		if s != "" && s != "null" {
			values = append(values, s)
		}
	}
	sort.Strings(values)
	sum := md5.Sum([]byte(strings.Join(values, "&")))
	return hex.EncodeToString(sum[:])
}

func (v *douyin) Execute(ctx context.Context, op Operation, o p.PaymentOrder) (Result, error) {
	domain := "https://developer.toutiao.com"
	if v.cfg.Sandbox {
		domain = "https://open-sandbox.douyin.com"
	}
	fields := map[string]any{"app_id": v.cfg.AppID, "out_order_no": o.ID}
	var path string
	switch op {
	case Create:
		path = "create_order"
		fields["total_amount"] = o.Amount
		fields["subject"], fields["body"] = o.Subject, o.Subject
		fields["valid_time"] = 900
		fields["notify_url"] = v.notifyURL
	case Query:
		path = "query_order"
	case Refund:
		path = "create_refund"
		fields["refund_amount"] = o.Amount
		fields["out_refund_no"] = o.RefundID
		fields["reason"] = "商户全额退款"
		fields["notify_url"] = v.notifyURL
	case QueryRefund:
		path = "query_refund"
		delete(fields, "out_order_no")
		fields["out_refund_no"] = o.RefundID
	default:
		return Result{}, ErrUnsupported
	}
	fields["sign"] = v.signature(fields)
	data, _, err := v.send(ctx, "POST", domain+"/api/apps/ecpay/v1/"+path, http.Header{"Content-Type": {"application/json"}}, payload(fields))
	if err != nil {
		return Result{}, err
	}
	var res struct {
		Err        *int       `json:"err_no"`
		Data       dyCheckout `json:"data"`
		ID         string     `json:"out_order_no"`
		ProviderID string     `json:"order_id"`
		Info       struct {
			Total       int64  `json:"total_fee"`
			State       string `json:"order_status"`
			Seller      string `json:"seller_uid"`
			Transaction string `json:"channel_no"`
		} `json:"payment_info"`
		RefundNo   string `json:"refund_no"`
		RefundInfo struct {
			Amount   int64  `json:"refund_amount"`
			State    string `json:"refund_status"`
			RefundNo string `json:"refund_no"`
		} `json:"refundInfo"`
	}
	if json.Unmarshal(data, &res) != nil || res.Err == nil || *res.Err != 0 {
		return Result{}, ErrRemote
	}
	r := outcome(o, Pending)
	switch op {
	case Create:
		r.Checkout, r.ProviderOrder = payload(res.Data), res.Data.ID
	case Query:
		if res.ID != o.ID || res.ProviderID == "" || o.ProviderOrder != "" && o.ProviderOrder != res.ProviderID || res.Info.Total != o.Amount || res.Info.Seller != v.cfg.MerchantID {
			return Result{}, ErrUnverified
		}
		r.ProviderOrder = res.ProviderID
		switch res.Info.State {
		case "SUCCESS":
			r.Status, r.Transaction = Paid, res.Info.Transaction
		case "PROCESSING":
		case "TIMEOUT", "FAIL":
			r.Status = Closed
		default:
			return Result{}, ErrRemote
		}
	case Refund:
		r.Status, r.RefundRef = Refunding, res.RefundNo
	case QueryRefund:
		info := res.RefundInfo
		if info.Amount != o.Amount || info.RefundNo == "" || o.RefundRef != "" && o.RefundRef != info.RefundNo {
			return Result{}, ErrUnverified
		}
		r.Status, r.RefundRef = Refunding, info.RefundNo
		switch info.State {
		case "SUCCESS":
			r.Status = Refunded
		case "FAIL":
			r.Status = RefundFailed
		case "PROCESSING":
		default:
			return Result{}, ErrRemote
		}
	}
	return r, nil
}

func (v *douyin) Verify(_ context.Context, _ http.Header, b []byte) (Notice, error) {
	var data map[string]string
	if httpkit.StrictJSON(b, &data) != nil || !v.fresh(data["timestamp"]) || data["nonce"] == "" {
		return Notice{}, ErrUnverified
	}
	fields := []string{v.cfg.WebhookSecret}
	for k, val := range data {
		if k != "msg_signature" && k != "type" && val != "" {
			fields = append(fields, val)
		}
	}
	sort.Strings(fields)
	sum := sha1.Sum([]byte(strings.Join(fields, "")))
	if !hmac.Equal([]byte(hex.EncodeToString(sum[:])), []byte(data["msg_signature"])) {
		return Notice{}, ErrUnverified
	}
	var msg struct {
		AppID         string `json:"appid"`
		OrderID       string `json:"cp_orderno"`
		ProviderOrder string `json:"order_id"`
		RefundID      string `json:"cp_refundno"`
		RefundRef     string `json:"refund_no"`
		Seller        string `json:"seller_uid"`
		Transaction   string `json:"payment_order_no"`
		State         string `json:"status"`
	}
	if json.Unmarshal([]byte(data["msg"]), &msg) != nil || msg.AppID != v.cfg.AppID {
		return Notice{}, ErrUnverified
	}
	switch data["type"] {
	case "payment":
		if msg.State != "SUCCESS" || msg.Seller != v.cfg.MerchantID || msg.Transaction == "" {
			return Notice{}, ErrUnverified
		}
		return Notice{EventID: "payment-" + msg.Transaction, ID: msg.OrderID, Transaction: msg.Transaction, Expected: Paid}, nil
	case "refund":
		if msg.RefundID == "" || msg.RefundRef == "" || msg.ProviderOrder == "" {
			return Notice{}, ErrUnverified
		}
		n := Notice{EventID: "refund-" + msg.RefundRef + "-" + msg.State, ProviderOrder: msg.ProviderOrder, RefundID: msg.RefundID}
		if msg.State == "SUCCESS" {
			n.Expected = Refunded
		}
		return n, nil
	default:
		return Notice{}, ErrUnverified
	}
}
