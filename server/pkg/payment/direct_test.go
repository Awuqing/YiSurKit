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
	"maps"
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

// 使用真正的驱动构造请求、解析响应，再执行与 Service 相同的结果校验。
func executeDirect(t *testing.T, ctx context.Context, v Provider, op Operation, o p.PaymentOrder, want string) Result {
	t.Helper()
	r, err := v.Execute(ctx, op, o)
	if err != nil || r.Status != want || validateResult(op, o, r) != nil {
		t.Fatalf("操作 %s 状态 %s，预期 %s，错误 %v", op, r.Status, want, err)
	}
	return r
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
			switch method {
			case "alipay.trade.precreate":
				var biz map[string]string
				if json.Unmarshal([]byte(req.PostForm.Get("biz_content")), &biz) != nil || biz["total_amount"] != "12.00" || biz["seller_id"] != c.MerchantID || biz["out_trade_no"] != o.ID || req.PostForm.Get("notify_url") != v.notifyURL {
					t.Fatal("支付宝未传入商户、金额或回调")
				}
				m["qr_code"] = "https://cashier.invalid/qr"
			case "alipay.trade.close", "alipay.trade.query", "alipay.trade.refund":
			case "alipay.trade.fastpay.refund.query":
				m["out_request_no"] = "ref"
				m["refund_status"] = "REFUND_SUCCESS"
				m["refund_amount"] = "12.00"
			default:
				t.Fatal(method)
			}
			return reply(nil, payload(map[string]any{strings.ReplaceAll(method, ".", "_") + "_response": m, "sign": sign(payload(m))}))
		})
		executeDirect(t, ctx, v, Create, o, Pending)
		executeDirect(t, ctx, v, Close, o, Closed)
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
			if !strings.Contains(r.Header.Get("Authorization"), "WECHATPAY2-SHA256-RSA2048") {
				t.Fatal("微信缺少签名")
			}
			var data wxTrade
			if r.Method == "POST" && json.NewDecoder(r.Body).Decode(&data) != nil {
				t.Fatal("微信请求格式错误")
			}
			raw := tx
			switch r.Method + " " + r.URL.Path {
			case "POST /v3/pay/transactions/native":
				if data.ID != o.ID || data.AppID != c.AppID || data.Merchant != c.MerchantID || data.Amount.Total != o.Amount {
					t.Fatal("微信订单不符")
				}
				raw = `{"code_url":"weixin://wxpay/bizpayurl?k=sample"}`
			case "POST /v3/pay/transactions/out-trade-no/" + o.ID + "/close":
				if data.Merchant != c.MerchantID {
					t.Fatal("微信关单商户不符")
				}
				res, _ := reply(header(""), "")
				res.StatusCode = http.StatusNoContent
				return res, nil
			case "GET /v3/pay/transactions/out-trade-no/" + o.ID:
				if r.URL.Query().Get("mchid") != c.MerchantID {
					t.Fatal("微信查单商户不符")
				}
			case "POST /v3/refund/domestic/refunds", "GET /v3/refund/domestic/refunds/ref":
				state := "SUCCESS"
				if r.Method == "POST" {
					if data.Transaction != "wx1" || data.RefundID != "ref" || data.Amount.Refund != o.Amount {
						t.Fatal("微信退款单不符")
					}
					state = "PROCESSING"
				}
				raw = payload(map[string]any{"out_trade_no": o.ID, "transaction_id": "wx1", "out_refund_no": "ref", "refund_id": "wx_ref", "status": state, "amount": map[string]any{"total": o.Amount, "refund": o.Amount, "currency": "CNY"}})
			default:
				t.Fatal(r.Method, r.URL.Path)
			}
			return reply(header(raw), raw)
		})
		executeDirect(t, ctx, v, Create, o, Pending)
		executeDirect(t, ctx, v, Close, o, Closed)
		refund := o
		refund.Transaction, refund.RefundID = executeDirect(t, ctx, v, Query, o, Paid).Transaction, "ref"
		refund.RefundRef = executeDirect(t, ctx, v, Refund, refund, Refunding).RefundRef
		executeDirect(t, ctx, v, QueryRefund, refund, Refunded)
		block, _ := aes.NewCipher([]byte(c.Secret))
		gcm, _ := cipher.NewGCM(block)
		nonce := "nonce1234567"
		data := gcm.Seal(nil, []byte(nonce), []byte(tx), []byte("transaction"))
		event := payload(map[string]any{"id": "event", "event_type": "TRANSACTION.SUCCESS", "resource": map[string]string{"nonce": nonce, "associated_data": "transaction", "algorithm": "AEAD_AES_256_GCM", "ciphertext": base64.StdEncoding.EncodeToString(data)}})
		if n, e := v.Verify(ctx, header(event), []byte(event)); e != nil || n.ID != o.ID {
			t.Fatal(n, e)
		}
		duplicate := header(event)
		duplicate.Add("Wechatpay-Timestamp", ts)
		if _, e := v.Verify(ctx, duplicate, []byte(event)); !errors.Is(e, ErrUnverified) {
			t.Fatal("微信接受了重复时间戳")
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
			money := map[string]string{"currency": "CNY", "value": "1200"}
			result := map[string]any{"result": map[string]string{"resultStatus": "S"}}
			switch req.URL.Path {
			case "/amsin/api/v1/business/create", "/amsin/api/v1/business/inquiryPayOrder":
				if !strings.Contains(string(data), o.ID) {
					t.Fatal("万里汇订单编号缺失")
				}
				result["payToSummaries"] = []any{map[string]any{"payToId": "wf1", "payToRequestId": o.ID, "payToAmount": money, "orderResult": map[string]string{"status": "PAY_SUCCESS"}}}
				if strings.HasSuffix(req.URL.Path, "/create") {
					if !strings.Contains(string(data), `"referenceBuyerId":"buyer"`) {
						t.Fatal("万里汇缺少买家")
					}
					result["actionForm"] = payload(map[string]string{"redirectUrl": "https://cashier.invalid/checkout", "method": "GET"})
				}
			case "/amsin/api/v1/business/refund":
				if !strings.Contains(string(data), `"payToId":"wf1"`) || !strings.Contains(string(data), `"refundRequestId":"ref"`) {
					t.Fatal("万里汇退款未关联原单")
				}
				result["payToId"], result["refundRequestId"], result["refundId"] = "wf1", "ref", "wf_ref"
			case "/amsin/api/v1/business/inquireRefund":
				result["refundInformation"] = []any{map[string]any{"payToId": "wf1", "refundRequestId": "ref", "refundId": "wf_ref", "refundAmount": money, "refundStatus": "SUCCESS"}}
			default:
				t.Fatal(req.URL.Path)
			}
			raw := payload(result)
			h, e := peer.headers(req.URL.Path, "Response-Time", raw)
			if e != nil {
				t.Fatal(e)
			}
			return reply(h, raw)
		})
		order := o
		order.BuyerID = "buyer"
		order.ProviderOrder = executeDirect(t, ctx, v, Create, order, Pending).ProviderOrder
		order.Transaction, order.RefundID = executeDirect(t, ctx, v, Query, order, Paid).Transaction, "ref"
		order.RefundRequestedAt = o.CreatedAt + 10
		order.RefundRef = executeDirect(t, ctx, v, Refund, order, Refunding).RefundRef
		executeDirect(t, ctx, v, QueryRefund, order, Refunded)
		if _, err := v.Execute(ctx, Close, o); !errors.Is(err, ErrUnsupported) {
			t.Fatal("万里汇不支持主动关单")
		}
		raw := payload(map[string]string{"payToId": "wf1", "payToRequestId": o.ID, "paymentId": "pay1", "notifyType": "PAYMENT_RESULT"})
		h, _ := peer.headers("/v1/payments/notify/worldfirst", "Request-Time", raw)
		if n, e := v.Verify(ctx, h, []byte(raw)); e != nil || n.ID != o.ID {
			t.Fatal(n, e)
		}
		h.Set("Signature", h.Get("Signature")+", keyVersion="+c.PlatformSerial)
		if _, e := v.Verify(ctx, h, []byte(raw)); !errors.Is(e, ErrUnverified) {
			t.Fatal("万里汇接受了重复版本号")
		}
	})
	t.Run("unionpay", func(t *testing.T) {
		v := newDriver("unionpay").(*unionpay)
		form := url.Values{"version": {"5.1.0"}, "merId": {c.MerchantID}, "signMethod": {"01"}, "txnType": {"01"}, "txnSubType": {"07"}, "orderId": {o.ID}, "txnTime": {unionTime(o.CreatedAt)}, "currencyCode": {"156"}, "txnAmt": {"1200"}, "respCode": {"00"}, "origRespCode": {"00"}, "queryId": {"up1"}}
		form.Set("signature", sign(unionContent(form)))
		v.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
			if req.ParseForm() != nil || !networkSigner.valid(unionContent(req.PostForm), req.PostForm.Get("signature")) {
				t.Fatal("银联交易签名")
			}
			m := req.PostForm
			if req.URL.Path == "/query" && m.Get("orderId") == o.ID {
				return reply(nil, form.Encode())
			}
			out, _ := url.ParseQuery(form.Encode())
			switch req.URL.Path {
			case "/qr":
				if m.Get("txnType") != "01" || m.Get("txnSubType") != "07" || m.Get("orderId") != o.ID || m.Get("txnAmt") != "1200" {
					t.Fatal("银联二维码申请未关联订单")
				}
				out.Set("qrCode", "https://cashier.invalid/qr")
			case "/refund", "/query":
				if m.Get("orderId") != "ref" || m.Get("txnTime") != unionTime(o.CreatedAt+10) {
					t.Fatal("银联退款编号或退款时间不一致")
				}
				if req.URL.Path == "/refund" && (m.Get("origQryId") != "up1" || m.Get("txnType") != "04" || m.Get("txnAmt") != "1200") {
					t.Fatal("银联退款未关联原单")
				}
				out.Set("txnType", "04")
				out.Set("txnSubType", "00")
				out.Set("queryId", "up_ref")
				out.Set("origOrderId", o.ID)
				out.Set("origTxnTime", unionTime(o.CreatedAt))
				out.Set("orderId", "ref")
				out.Set("txnTime", unionTime(o.CreatedAt+10))
			default:
				t.Fatal(req.URL.Path)
			}
			out.Set("signature", sign(unionContent(out)))
			return reply(nil, out.Encode())
		})
		executeDirect(t, ctx, v, Create, o, Pending)
		refund := o
		refund.Transaction, refund.RefundID = executeDirect(t, ctx, v, Query, o, Paid).Transaction, "ref"
		refund.RefundRequestedAt = o.CreatedAt + 10
		refund.RefundRef = executeDirect(t, ctx, v, Refund, refund, Refunding).RefundRef
		executeDirect(t, ctx, v, QueryRefund, refund, Refunded)
		if _, err := v.Execute(ctx, Close, o); !errors.Is(err, ErrUnsupported) {
			t.Fatal("银联不支持主动关单")
		}
		if n, e := v.Verify(ctx, nil, []byte(form.Encode())); e != nil || n.ID != o.ID {
			t.Fatal(n, e)
		}
		form.Set("txnAmt", "1")
		if _, e := v.Execute(ctx, Query, o); !errors.Is(e, ErrUnverified) {
			t.Fatal("银联交易篡改")
		}
		form.Set("signature", sign(unionContent(form)))
		if _, e := v.Execute(ctx, Query, o); !errors.Is(e, ErrUnverified) {
			t.Fatal("通过验签但金额不符")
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
	paid := false
	v.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(req.Body)
		in, err := qq.decode(b)
		if err != nil {
			t.Fatal(err)
		}
		out := maps.Clone(m)
		switch req.URL.Path {
		case "/cgi-bin/pay/qpay_unified_order.cgi":
			if in["spbill_create_ip"] != "192.0.2.1" || in["total_fee"] != "1200" || in["trade_type"] != "NATIVE" {
				t.Fatal("QQ 钱包下单参数")
			}
			out["code_url"] = "https://cashier.invalid/qr"
		case "/cgi-bin/pay/qpay_order_query.cgi":
			if !paid {
				out["trade_state"] = "NOTPAY"
				delete(out, "transaction_id")
			}
		case "/cgi-bin/pay/qpay_close_order.cgi":
			if paid || in["out_trade_no"] != o.ID {
				t.Fatal("QQ 钱包不可对已付款订单关单")
			}
		case "/cgi-bin/pay/qpay_refund.cgi", "/cgi-bin/pay/qpay_refund_query.cgi":
			if in["out_refund_no"] != "ref" || in["transaction_id"] != "qq1" {
				t.Fatal("QQ 钱包退款未关联原单")
			}
			suffix := ""
			if strings.HasSuffix(req.URL.Path, "_query.cgi") {
				suffix, out["refund_status_0"] = "_0", "SUCCESS"
			} else if req.URL.Host != "api.qpay.qq.com" || in["refund_fee"] != "1200" {
				t.Fatal("QQ 钱包退款地址或金额不符")
			}
			out["refund_fee"+suffix], out["out_refund_no"+suffix], out["refund_id"+suffix] = "1200", "ref", "qq_ref"
		default:
			t.Fatal(req.URL.Path)
		}
		out["sign"] = qq.signature(out)
		return reply(nil, encodeQQ(out))
	})
	if _, err := qq.Execute(ctx, Create, o); !errors.Is(err, ErrInput) {
		t.Fatal("QQ 钱包缺少付款端地址")
	}
	executeDirect(t, context.WithValue(ctx, buyerIPKey{}, "192.0.2.1"), qq, Create, o, Pending)
	executeDirect(t, ctx, qq, Close, o, Closed)
	paid = true
	executeDirect(t, ctx, qq, Close, o, Paid)
	refund := o
	refund.Transaction, refund.RefundID = executeDirect(t, ctx, qq, Query, o, Paid).Transaction, "ref"
	refund.RefundRef = executeDirect(t, ctx, qq, Refund, refund, Refunding).RefundRef
	executeDirect(t, ctx, qq, QueryRefund, refund, Refunded)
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
		switch req.URL.Path {
		case "/api/apps/ecpay/v1/create_order":
			if data["out_order_no"] != o.ID || data["total_amount"] != float64(1200) {
				t.Fatal("抖音预下单金额或单号不符")
			}
			return reply(nil, `{"err_no":0,"data":{"order_id":"ord","order_token":"sample"}}`)
		case "/api/apps/ecpay/v1/query_order":
			return reply(nil, payload(map[string]any{"err_no": 0, "order_id": "ord", "out_order_no": o.ID, "payment_info": map[string]any{"total_fee": 1200, "seller_uid": "merchant", "channel_no": "dy1", "order_status": "SUCCESS"}}))
		case "/api/apps/ecpay/v1/create_refund":
			if data["out_order_no"] != o.ID || data["out_refund_no"] != "ref" || data["refund_amount"] != float64(1200) {
				t.Fatal("抖音退款未关联原单")
			}
			return reply(nil, `{"err_no":0,"refund_no":"dy_ref"}`)
		case "/api/apps/ecpay/v1/query_refund":
			if data["out_refund_no"] != "ref" {
				t.Fatal("抖音退款查询未关联退款申请")
			}
			return reply(nil, `{"err_no":0,"refundInfo":{"refund_amount":1200,"refund_status":"SUCCESS","refund_no":"dy_ref"}}`)
		default:
			t.Fatal(req.URL.Path)
			return nil, ErrUnsupported
		}
	})
	order := o
	order.Provider = "douyin_pay"
	order.ProviderOrder = executeDirect(t, ctx, dy, Create, order, Pending).ProviderOrder
	order.Transaction, order.RefundID = executeDirect(t, ctx, dy, Query, order, Paid).Transaction, "ref"
	order.RefundRef = executeDirect(t, ctx, dy, Refund, order, Refunding).RefundRef
	executeDirect(t, ctx, dy, QueryRefund, order, Refunded)
	if _, err := dy.Execute(ctx, Close, o); !errors.Is(err, ErrUnsupported) {
		t.Fatal("抖音不支持主动关单")
	}
}
