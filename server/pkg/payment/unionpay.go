package payment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

// unionpay 对接银联全渠道 5.1.0 普通商户主扫。各产品地址与业务编码以入网协议为准。
type unionpay struct{ *remote }

func unionDigits(s string, n int) bool { return len(s) == n && strings.Trim(s, "0123456789") == "" }

func unionTime(t int64) string {
	return time.Unix(t, 0).In(time.FixedZone("CST", 8*3600)).Format("20060102150405")
}

// 银联的 RSA/SHA256 对已排序报文字段的 SHA256 小写十六进制摘要再签名。
func unionContent(m url.Values) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		if k != "signature" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for i, k := range keys {
		keys[i] = k + "=" + m.Get(k)
	}
	digest := sha256.Sum256([]byte(strings.Join(keys, "&")))
	return hex.EncodeToString(digest[:])
}

func (v *unionpay) decode(data []byte) (url.Values, error) {
	f, err := url.ParseQuery(string(data))
	if err != nil {
		return nil, ErrUnverified
	}
	for _, values := range f {
		if len(values) != 1 {
			return nil, ErrUnverified
		}
	}
	// 只使用已配置的银联公钥验签，不信任报文自行附带的证书。
	if f.Get("version") != "5.1.0" || f.Get("merId") != v.cfg.MerchantID || f.Get("signMethod") != "01" || !v.valid(unionContent(f), f.Get("signature")) {
		return nil, ErrUnverified
	}
	return f, nil
}

func (v *unionpay) Execute(ctx context.Context, op Operation, o p.PaymentOrder) (Result, error) {
	id, ts := o.ID, unionTime(o.CreatedAt)
	if op == Refund || op == QueryRefund {
		id, ts = o.RefundID, unionTime(o.RefundRequestedAt)
	}
	endpoint := v.cfg.QueryEndpoint
	amount := strconv.FormatInt(o.Amount, 10)
	f := url.Values{"version": {"5.1.0"}, "encoding": {"UTF-8"}, "certId": {v.cfg.Serial}, "signMethod": {"01"}, "accessType": {"0"}, "merId": {v.cfg.MerchantID}, "orderId": {id}, "txnTime": {ts}}
	switch op {
	case Create, Refund:
		f.Set("bizType", v.cfg.BizType)
		f.Set("channelType", v.cfg.ChannelType)
		f.Set("txnAmt", amount)
		f.Set("currencyCode", "156")
		f.Set("backUrl", v.notifyURL)
		if op == Create {
			endpoint = v.cfg.Endpoint
			f.Set("txnType", "01")
			f.Set("txnSubType", "07")
		} else {
			endpoint = v.cfg.RefundEndpoint
			f.Set("txnType", "04")
			f.Set("txnSubType", "00")
			f.Set("origQryId", o.Transaction)
		}
	case Query, QueryRefund:
		f.Set("txnType", "00")
		f.Set("txnSubType", "00")
		f.Set("bizType", "000000")
	default:
		return Result{}, ErrUnsupported
	}
	sig, err := v.sign(unionContent(f))
	if err != nil {
		return Result{}, err
	}
	f.Set("signature", sig)
	raw, _, err := v.send(ctx, "POST", endpoint, http.Header{"Content-Type": {"application/x-www-form-urlencoded; charset=UTF-8"}}, f.Encode())
	if err != nil {
		return Result{}, err
	}
	m, err := v.decode(raw)
	if err != nil {
		return Result{}, err
	}
	if m.Get("respCode") != "00" {
		return Result{}, ErrRemote
	}
	if m.Get("orderId") != id || m.Get("txnTime") != ts {
		return Result{}, ErrUnverified
	}
	r := outcome(o, Pending)
	switch op {
	case Create:
		if m.Get("txnType") != "01" || m.Get("txnSubType") != "07" {
			return Result{}, ErrUnverified
		}
		r.Checkout = m.Get("qrCode")
	case Refund:
		if m.Get("txnType") != "04" || m.Get("origQryId") != "" && m.Get("origQryId") != o.Transaction {
			return Result{}, ErrUnverified
		}
		r.Status, r.RefundRef = Refunding, m.Get("queryId")
	case Query, QueryRefund:
		// respCode 是本次查询的状态，必须同时检查原交易的结果、类型和金额。
		if m.Get("txnAmt") != amount || m.Get("currencyCode") != "156" {
			return Result{}, ErrUnverified
		}
		if op == QueryRefund {
			if m.Get("txnType") != "04" || m.Get("origOrderId") != o.ID || m.Get("origTxnTime") != unionTime(o.CreatedAt) {
				return Result{}, ErrUnverified
			}
			r.Status = Refunding
		} else if m.Get("txnType") != "01" {
			return Result{}, ErrUnverified
		}
		switch m.Get("origRespCode") {
		case "00":
			if op == QueryRefund {
				r.Status, r.RefundRef = Refunded, m.Get("queryId")
			} else {
				r.Status, r.Transaction = Paid, m.Get("queryId")
			}
		case "03", "04", "05":
		default:
			return Result{}, ErrRemote
		}
	}
	return r, nil
}

func (v *unionpay) Verify(_ context.Context, _ http.Header, b []byte) (Notice, error) {
	f, e := v.decode(b)
	if e != nil || f.Get("respCode") != "00" || f.Get("queryId") == "" || f.Get("currencyCode") != "156" {
		return Notice{}, ErrUnverified
	}
	n := Notice{ID: f.Get("orderId"), EventID: f.Get("queryId")}
	switch f.Get("txnType") {
	case "01":
		n.Transaction, n.Expected = n.EventID, Paid
	case "04":
		if f.Get("origOrderId") == "" || n.ID == "" {
			return Notice{}, ErrUnverified
		}
		n.RefundID, n.ID, n.Expected = n.ID, f.Get("origOrderId"), Refunded
	default:
		return Notice{}, ErrUnverified
	}
	return n, nil
}
