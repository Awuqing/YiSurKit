package payment

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/tls"
	"encoding/hex"
	"encoding/xml"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

type qqWallet struct{ *remote }
type buyerIPKey struct{}

func (v *remote) qqWallet() (Provider, error) {
	c := v.cfg
	cert, err := tls.X509KeyPair([]byte(c.Certificate), []byte(c.PrivateKey))
	op, e := hex.DecodeString(c.OperatorDigest)
	if c.Sandbox || err != nil || e != nil || len(op) != 16 || len(c.Secret) < 16 || !reference.MatchString(c.OperatorID) || !reference.MatchString(c.SubMerchantID) || len(v.notifyURL) > 256 {
		return nil, ErrInput
	}
	v.client.Transport = &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}}
	v.cfg.Certificate, v.cfg.PrivateKey = "", ""
	return &qqWallet{v}, nil
}

// QQ 钱包协议规定在 XML 非空字段按键名排序后追加商户密钥，计算大写 MD5。
// 仅在此渠道使用其原生算法，退款接口另需双向 TLS。
func (v *qqWallet) signature(m map[string]string) string {
	fields := make([]string, 0, len(m))
	for k, val := range m {
		if k != "sign" && val != "" {
			fields = append(fields, k)
		}
	}
	sort.Strings(fields)
	for i, k := range fields {
		fields[i] = k + "=" + m[k]
	}
	hash := md5.Sum([]byte(strings.Join(fields, "&") + "&key=" + v.cfg.Secret))
	return strings.ToUpper(hex.EncodeToString(hash[:]))
}

func encodeQQ(m map[string]string) string {
	var b strings.Builder
	b.WriteString("<xml>")
	for k, val := range m {
		b.WriteString("<" + k + ">")
		_ = xml.EscapeText(&b, []byte(val))
		b.WriteString("</" + k + ">")
	}
	b.WriteString("</xml>")
	return b.String()
}

func (v *qqWallet) decode(b []byte) (map[string]string, error) {
	m := map[string]string{}
	d := xml.NewDecoder(bytes.NewReader(b))
	var key string
	depth := 0
	done := false
	for {
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, ErrUnverified
		}
		switch t := token.(type) {
		case xml.StartElement:
			depth++
			if done || t.Name.Space != "" || len(t.Attr) > 0 || depth > 2 || depth == 1 && t.Name.Local != "xml" {
				return nil, ErrUnverified
			}
			if depth == 2 {
				key = t.Name.Local
				if _, exists := m[key]; exists || len(m) > 256 {
					return nil, ErrUnverified
				}
				m[key] = ""
			}
		case xml.CharData:
			if depth == 2 {
				m[key] += string(t)
			} else if len(bytes.TrimSpace(t)) > 0 {
				return nil, ErrUnverified
			}
		case xml.EndElement:
			depth--
			if depth == 0 {
				done = true
			}
		case xml.ProcInst:
			if t.Target != "xml" || depth != 0 {
				return nil, ErrUnverified
			}
		default:
			return nil, ErrUnverified
		}
	}
	if !done || m["mch_id"] != v.cfg.MerchantID || m["sub_mch_id"] != "" && m["sub_mch_id"] != v.cfg.SubMerchantID || m["appid"] != "" && m["appid"] != v.cfg.AppID || !hmac.Equal([]byte(v.signature(m)), []byte(m["sign"])) {
		return nil, ErrUnverified
	}
	return m, nil
}

func (v *qqWallet) Execute(ctx context.Context, op Operation, o p.PaymentOrder) (Result, error) {
	nonce, err := newID()
	if err != nil {
		return Result{}, err
	}
	amount := strconv.FormatInt(o.Amount, 10)
	host := "https://qpay.qq.com/cgi-bin/pay/"
	m := map[string]string{"mch_id": v.cfg.MerchantID, "appid": v.cfg.AppID, "sub_mch_id": v.cfg.SubMerchantID, "nonce_str": nonce, "out_trade_no": o.ID}
	var path string
	switch op {
	case Create:
		path = "qpay_unified_order.cgi"
		m["trade_type"] = "NATIVE"
		m["body"] = o.Subject
		m["notify_url"] = v.notifyURL
		m["total_fee"] = amount
		m["fee_type"] = o.Currency
		m["spbill_create_ip"], _ = ctx.Value(buyerIPKey{}).(string)
		if m["spbill_create_ip"] == "" {
			return Result{}, ErrInput
		}
	case Query:
		path = "qpay_order_query.cgi"
	case Close:
		if check, e := v.Execute(ctx, Query, o); e != nil || check.Status != Pending {
			return check, e
		}
		path = "qpay_close_order.cgi"
	case Refund, QueryRefund:
		delete(m, "out_trade_no")
		m["transaction_id"] = o.Transaction
		m["out_refund_no"] = o.RefundID
		path = "qpay_refund_query.cgi"
		if op == Refund {
			host = "https://api.qpay.qq.com/cgi-bin/pay/"
			path = "qpay_refund.cgi"
			m["op_user_id"], m["op_user_passwd"] = v.cfg.OperatorID, v.cfg.OperatorDigest
			m["refund_fee"] = amount
		}
	default:
		return Result{}, ErrUnsupported
	}
	m["sign"] = v.signature(m)
	data, _, err := v.send(ctx, "POST", host+path, http.Header{"Content-Type": {"text/xml; charset=utf-8"}}, encodeQQ(m))
	if err != nil {
		return Result{}, err
	}
	result, err := v.decode(data)
	if err != nil {
		return Result{}, err
	}
	if result["return_code"] != "SUCCESS" || result["result_code"] != "SUCCESS" {
		return Result{}, ErrRemote
	}
	if op != QueryRefund && result["sub_mch_id"] != v.cfg.SubMerchantID {
		return Result{}, ErrUnverified
	}
	if op == Query || op == Refund || op == QueryRefund {
		if result["out_trade_no"] != o.ID || result["total_fee"] != amount || result["fee_type"] != "" && result["fee_type"] != o.Currency {
			return Result{}, ErrUnverified
		}
	}
	r := outcome(o, Pending)
	switch op {
	case Create:
		r.Checkout = result["code_url"]
	case Close:
		r.Status = Closed
	case Query:
		switch result["trade_state"] {
		case "SUCCESS":
			r.Status, r.Transaction = Paid, result["transaction_id"]
		case "NOTPAY", "USERPAYING":
		case "CLOSED", "REVOKED":
			r.Status = Closed
		default:
			return Result{}, ErrRemote
		}
	case Refund, QueryRefund:
		suffix := ""
		if op == QueryRefund {
			suffix = "_0"
		}
		if result["transaction_id"] != o.Transaction || result["out_refund_no"+suffix] != o.RefundID || result["refund_fee"+suffix] != amount || result["refund_id"+suffix] == "" {
			return Result{}, ErrUnverified
		}
		r.Status, r.RefundRef = Refunding, result["refund_id"+suffix]
		if op == QueryRefund {
			switch result["refund_status_0"] {
			case "SUCCESS":
				r.Status = Refunded
			case "FAIL", "CHANGE":
				r.Status = RefundFailed
			case "PROCESSING":
			default:
				return Result{}, ErrRemote
			}
		}
	}
	return r, nil
}

func (v *qqWallet) Verify(_ context.Context, _ http.Header, b []byte) (Notice, error) {
	m, err := v.decode(b)
	if err != nil || m["sub_mch_id"] != v.cfg.SubMerchantID || m["trade_state"] != "SUCCESS" || m["transaction_id"] == "" {
		return Notice{}, ErrUnverified
	}
	return Notice{ID: m["out_trade_no"], EventID: m["transaction_id"], Transaction: m["transaction_id"], Expected: Paid}, nil
}
