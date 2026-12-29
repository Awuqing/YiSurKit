package payment

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func directOrder() p.PaymentOrder {
	return p.PaymentOrder{ID: "P" + strings.Repeat("1", 30), CreatedAt: testClock().Unix(), Amount: 1200, Subject: "订单", Currency: "CNY", Status: Pending}
}

func TestDirectRSA(t *testing.T) {
	merchant, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	network, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	c := config{Mode: "direct", MerchantID: "123456789012345", AppID: "client", Serial: "11", PlatformSerial: "22", Secret: randomSecret(t),
		PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(merchant)})),
		PublicKey:  string(pem.EncodeToMemory(&pem.Block{Type: "RSA PUBLIC KEY", Bytes: x509.MarshalPKCS1PublicKey(&network.PublicKey)})),
	}
	networkSigner := &remote{private: network, public: &merchant.PublicKey, now: testClock, cfg: config{AppID: c.AppID, Serial: c.PlatformSerial, PlatformSerial: c.Serial}}
	sign := func(b string) string {
		v, e := networkSigner.sign(b)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	ctx := context.Background()
	o := directOrder()
	ts := strconv.FormatInt(testClock().Unix(), 10)
	newDriver := func(key string) Provider {
		t.Helper()
		conf := c
		if key == "worldfirst" {
			conf.Endpoint = "https://wf.invalid"
		}
		if key == "unionpay" {
			conf.Endpoint = "https://cup.invalid/qr"
			conf.QueryEndpoint = "https://cup.invalid/query"
			conf.RefundEndpoint = "https://cup.invalid/refund"
			conf.BizType = "000000"
			conf.ChannelType = "08"
		}
		drivers, e := Configure(payload(map[string]config{key: conf}), "https://shop.invalid", "", testClock)
		if e != nil {
			t.Fatal(e)
		}
		return drivers[0]
	}
	t.Run("alipay", func(t *testing.T) {
		v := newDriver("alipay").(*alipay)
		v.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
			if req.ParseForm() != nil || !networkSigner.valid(aliContent(req.PostForm, false), req.Form.Get("sign")) {
				t.Fatal("支付宝请求签名")
			}
			method := req.PostForm.Get("method")
			m := map[string]string{"code": "10000", "out_trade_no": o.ID, "trade_no": "tx", "total_amount": "12.00", "trade_status": "TRADE_SUCCESS"}
			if method == "alipay.trade.fastpay.refund.query" {
				m["out_request_no"] = "ref"
				m["refund_status"] = "REFUND_SUCCESS"
				m["refund_amount"] = "12.00"
			}
			return reply(nil, payload(map[string]any{strings.ReplaceAll(method, ".", "_") + "_response": m, "sign": sign(payload(m))}))
		})
		r, e := v.Execute(ctx, Query, o)
		if e != nil || r.Status != Paid || r.Transaction != "tx" {
			t.Fatal(r, e)
		}
		refund := o
		refund.Transaction, refund.RefundID = "tx", "ref"
		if r, e = v.Execute(ctx, Refund, refund); e != nil || r.Status != Refunding {
			t.Fatal("受理误记退款", r, e)
		}
		if r, e = v.Execute(ctx, QueryRefund, refund); e != nil || r.Status != Refunded {
			t.Fatal(r, e)
		}
		f := url.Values{"app_id": {c.AppID}, "seller_id": {c.MerchantID}, "sign_type": {"RSA2"}, "out_trade_no": {o.ID}, "notify_id": {"notify"}, "trade_status": {"TRADE_SUCCESS"}, "trade_no": {"tx"}}
		f.Set("sign", sign(aliContent(f, true)))
		if n, e := v.Verify(ctx, nil, []byte(f.Encode())); e != nil || n.ID != o.ID || n.Transaction != "tx" {
			t.Fatal(n, e)
		}
		f.Set("seller_id", "another")
		if _, e = v.Verify(ctx, nil, []byte(f.Encode())); !errors.Is(e, ErrUnverified) {
			t.Fatal("未拒绝串商户")
		}
	})
	t.Run("wechat", func(t *testing.T) {
		v := newDriver("wechat_pay").(*wechat)
		tx := payload(map[string]any{"appid": c.AppID, "mchid": c.MerchantID, "trade_state": "SUCCESS", "transaction_id": "wx1", "out_trade_no": o.ID, "amount": map[string]any{"total": o.Amount, "currency": "CNY"}})
		header := func(raw string) http.Header {
			h := http.Header{}
			h.Set("Wechatpay-Serial", c.PlatformSerial)
			h.Set("Wechatpay-Nonce", "nonce")
			h.Set("Wechatpay-Timestamp", ts)
			h.Set("Wechatpay-Signature", sign(ts+"\nnonce\n"+raw+"\n"))
			return h
		}
		v.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			if r.Method != "GET" || !strings.Contains(r.Header.Get("Authorization"), "WECHATPAY2-SHA256-RSA2048") || r.URL.Query().Get("mchid") != c.MerchantID {
				t.Fatal("微信查询")
			}
			return reply(header(tx), tx)
		})
		if r, e := v.Execute(ctx, Query, o); e != nil || r.Status != Paid || r.Transaction != "wx1" {
			t.Fatal(r, e)
		}
		block, _ := aes.NewCipher([]byte(c.Secret))
		gcm, _ := cipher.NewGCM(block)
		nonce := "nonce1234567"
		data := gcm.Seal(nil, []byte(nonce), []byte(tx), []byte("transaction"))
		event := payload(map[string]any{"id": "event", "event_type": "TRANSACTION.SUCCESS", "resource": map[string]string{"nonce": nonce, "associated_data": "transaction", "algorithm": "AEAD_AES_256_GCM", "ciphertext": base64.StdEncoding.EncodeToString(data)}})
		if n, e := v.Verify(ctx, header(event), []byte(event)); e != nil || n.ID != o.ID {
			t.Fatal(n, e)
		}
		bad := strings.Replace(event, nonce, "bad", 1)
		if _, e := v.Verify(ctx, header(bad), []byte(bad)); !errors.Is(e, ErrUnverified) {
			t.Fatal("异常密文")
		}
		if _, e := v.Verify(ctx, header(event), []byte(event+" ")); !errors.Is(e, ErrUnverified) {
			t.Fatal("签名不符")
		}
	})
	t.Run("worldfirst", func(t *testing.T) {
		v := newDriver("worldfirst").(*worldfirst)
		peer := &worldfirst{networkSigner}
		v.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
			data, _ := io.ReadAll(req.Body)
			if !peer.signed(req.URL.Path, "Request-Time", req.Header, data) {
				t.Fatal("万里汇请求验签")
			}
			raw := payload(map[string]any{"result": map[string]string{"resultStatus": "S"}, "payToSummaries": []any{map[string]any{"payToId": "wf1", "payToRequestId": o.ID, "payToAmount": map[string]string{"currency": "CNY", "value": "1200"}, "orderResult": map[string]string{"status": "PAY_SUCCESS"}}}})
			h, e := peer.headers(req.URL.Path, "Response-Time", raw)
			if e != nil {
				t.Fatal(e)
			}
			return reply(h, raw)
		})
		if r, e := v.Execute(ctx, Query, o); e != nil || r.Status != Paid || r.Transaction != "wf1" {
			t.Fatal(r, e)
		}
		raw := payload(map[string]string{"payToId": "wf1", "payToRequestId": o.ID, "paymentId": "pay1", "notifyType": "PAYMENT_RESULT"})
		h, _ := peer.headers("/v1/payments/notify/worldfirst", "Request-Time", raw)
		if n, e := v.Verify(ctx, h, []byte(raw)); e != nil || n.ID != o.ID {
			t.Fatal(n, e)
		}
	})
	t.Run("unionpay", func(t *testing.T) {
		v := newDriver("unionpay").(*unionpay)
		form := url.Values{"version": {"5.1.0"}, "merId": {c.MerchantID}, "signMethod": {"01"}, "txnType": {"01"}, "txnSubType": {"07"}, "orderId": {o.ID}, "txnTime": {unionTime(o.CreatedAt)}, "currencyCode": {"156"}, "txnAmt": {"1200"}, "respCode": {"00"}, "origRespCode": {"00"}, "queryId": {"up1"}}
		form.Set("signature", sign(unionContent(form)))
		v.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
			if req.ParseForm() != nil || !networkSigner.valid(unionContent(req.PostForm), req.PostForm.Get("signature")) || req.URL.Path != "/query" {
				t.Fatal("银联交易查询签名")
			}
			return reply(nil, form.Encode())
		})
		if r, e := v.Execute(ctx, Query, o); e != nil || r.Status != Paid || r.Transaction != "up1" {
			t.Fatal(r, e)
		}
		if n, e := v.Verify(ctx, nil, []byte(form.Encode())); e != nil || n.ID != o.ID {
			t.Fatal(n, e)
		}
		form.Set("txnAmt", "1")
		if _, e := v.Execute(ctx, Query, o); !errors.Is(e, ErrUnverified) {
			t.Fatal("银联交易篡改")
		}
	})
}

func TestDirectWallets(t *testing.T) {
	ctx := context.Background()
	o := directOrder()
	v := &remote{now: testClock, cfg: config{AppID: "app", MerchantID: "merchant", SubMerchantID: "sub", Secret: randomSecret(t), WebhookSecret: randomSecret(t)}, client: &http.Client{}}
	qq := &qqWallet{v}
	m := map[string]string{"return_code": "SUCCESS", "result_code": "SUCCESS", "trade_state": "SUCCESS", "mch_id": "merchant", "sub_mch_id": "sub", "out_trade_no": o.ID, "transaction_id": "qq1", "total_fee": "1200", "fee_type": "CNY"}
	m["sign"] = qq.signature(m)
	v.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(req.Body)
		if _, e := qq.decode(b); e != nil {
			t.Fatal(e)
		}
		return reply(nil, encodeQQ(m))
	})
	if r, e := qq.Execute(ctx, Query, o); e != nil || r.Status != Paid || r.Transaction != "qq1" {
		t.Fatal(r, e)
	}
	if n, e := qq.Verify(ctx, nil, []byte(encodeQQ(m))); e != nil || n.ID != o.ID {
		t.Fatal(n, e)
	}
	if _, e := qq.Verify(ctx, nil, []byte(strings.Replace(encodeQQ(m), "</xml>", "<mch_id>merchant</mch_id></xml>", 1))); !errors.Is(e, ErrUnverified) {
		t.Fatal("重复 XML 字段")
	}
	dy := &douyin{v}
	msg := payload(map[string]string{"appid": "app", "cp_orderno": o.ID, "seller_uid": "merchant", "payment_order_no": "dy1", "status": "SUCCESS"})
	ts := strconv.FormatInt(testClock().Unix(), 10)
	values := []string{v.cfg.WebhookSecret, "nonce", msg, ts}
	sort.Strings(values)
	sig := sha1.Sum([]byte(strings.Join(values, "")))
	body := payload(map[string]string{"msg": msg, "nonce": "nonce", "timestamp": ts, "type": "payment", "msg_signature": hex.EncodeToString(sig[:])})
	if n, e := dy.Verify(ctx, nil, []byte(body)); e != nil || n.ID != o.ID {
		t.Fatal(n, e)
	}
	v.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		var data map[string]any
		if json.NewDecoder(req.Body).Decode(&data) != nil || data["sign"] != dy.signature(data) {
			t.Fatal("抖音请求签名")
		}
		return reply(nil, payload(map[string]any{"err_no": 0, "order_id": "ord", "out_order_no": o.ID, "payment_info": map[string]any{"total_fee": 1200, "seller_uid": "merchant", "channel_no": "dy1", "order_status": "SUCCESS"}}))
	})
	if r, e := dy.Execute(ctx, Query, o); e != nil || r.Status != Paid || r.Transaction != "dy1" {
		t.Fatal(r, e)
	}
}
