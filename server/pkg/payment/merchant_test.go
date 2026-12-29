package payment

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Awuqing/YiSurKit/server/pkg/httpkit"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// merchantStub 只存在于测试中。付款由测试显式推进，通知本身不能生成收款结果。
type merchantStub struct {
	mu      sync.Mutex
	orders  map[string]Result
	queries int
}

func (m *merchantStub) execute(ctx context.Context, in MerchantRequest) (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, found := m.orders[in.ID]
	if !found {
		if in.Operation != Create {
			return Result{}, ErrRemote
		}
		v = Result{ID: in.ID, Currency: in.Currency, Amount: in.Amount, ProviderOrder: "ord." + in.ID, Status: Pending, Checkout: "https://cashier.invalid/" + in.ID}
	} else if v.Amount != in.Amount || v.Currency != in.Currency || in.ProviderOrder != "" && in.ProviderOrder != v.ProviderOrder {
		return Result{}, ErrConflict
	}
	switch in.Operation {
	case Query:
		m.queries++
	case Close:
		if v.Status == Pending {
			v.Status, v.Checkout = Closed, ""
		}
	case Refund:
		if v.Status != Paid && v.Status != Refunded || v.Transaction != in.Transaction {
			return Result{}, ErrConflict
		}
		v.Status, v.RefundID, v.RefundRef = Refunded, in.RefundID, "return."+in.ID
	case QueryRefund:
		if v.RefundID == "" || v.RefundID != in.RefundID {
			return Result{}, ErrConflict
		}
	}
	m.orders[in.ID] = v
	return v, nil
}

func (m *merchantStub) settle(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.orders[id]
	v.Transaction, v.Status, v.Checkout = "tx."+id, Paid, ""
	m.orders[id] = v
}
func TestMerchantGatewayAllChannels(t *testing.T) {
	ctx := context.Background()
	db := paymentDB(t, "YISURKIT_MERCHANT_TEST")
	mux := http.NewServeMux()
	bank := httptest.NewTLSServer(mux)
	defer bank.Close()
	cb := http.NewServeMux()
	shop := httptest.NewTLSServer(cb)
	defer shop.Close()
	for _, channel := range channels {
		t.Run(channel.key, func(t *testing.T) {
			secret := randomSecret(t)
			key := channel.key
			path := "/merchant/" + key
			base := shop.URL + "/shop"
			options := MerchantOptions{Provider: key, MerchantID: "demo", Endpoint: bank.URL + path, PublicURL: base, Secret: secret, Sandbox: true, Clock: testClock, Currencies: []string{"CNY"}}
			stub := &merchantStub{orders: map[string]Result{}}
			merchant, err := OpenMerchant(ctx, db, options, stub.execute)
			if err != nil {
				t.Fatal(err)
			}
			mux.Handle("POST "+path, merchant)
			cfg := config{MerchantID: "demo", Endpoint: options.Endpoint, Mode: "gateway", Secret: secret, Sandbox: true, Currencies: options.Currencies}
			providers, err := Configure(payload(map[string]config{key: cfg}), base, "", testClock)
			if err != nil {
				t.Fatal(err)
			}
			client := providers[0].(*gateway)
			client.client.Transport = bank.Client().Transport
			svc, err := Open(ctx, db, testClock, providers...)
			if err != nil {
				t.Fatal(err)
			}
			cb.HandleFunc("POST /shop/v1/payments/notify/"+key, func(w http.ResponseWriter, r *http.Request) {
				data, err := httpkit.ReadBody(r, 1<<20)
				if err != nil || svc.Notify(r.Context(), key, r.Header, data) != nil {
					w.WriteHeader(400)
					return
				}
				svc.Acknowledge(w, key)
			})
			submit := p.NewPayment{OrderNo: key + ".one", Provider: key, Amount: 1201, Subject: "隔离下单", Currency: "CNY"}
			if key == "worldfirst" {
				submit.BuyerID = "fixture"
			}
			row, err := svc.Create(ctx, submit, "owner", permit)
			if err != nil || row.Status != Pending || row.Checkout == "" {
				t.Fatal("网关下单", err, row.Status)
			}
			again, err := svc.Create(ctx, submit, "owner", permit)
			if err != nil || again.ID != row.ID {
				t.Fatal("业务单号未去重", err)
			}
			emit := func(n Notice) int {
				req, err := merchant.NewNotice(ctx, n)
				if err != nil {
					t.Fatal(err)
				}
				res, err := shop.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				if _, err = io.Copy(io.Discard, res.Body); err != nil {
					t.Fatal(err)
				}
				return res.StatusCode
			}
			event := Notice{EventID: "pay-event", ID: row.ID, Expected: Paid}
			if emit(event) != 400 {
				t.Fatal("未复核渠道实际状态")
			}
			stub.settle(row.ID)
			if emit(event) != 200 || emit(event) != 200 {
				t.Fatal("重复通知未得到确认")
			}
			stub.mu.Lock()
			queries := stub.queries
			stub.mu.Unlock()
			if queries != 2 {
				t.Fatal("重复回调不应再次触发查单", queries)
			}
			detail, err := svc.Detail(ctx, row.ID)
			if err != nil || detail.Order.Status != Paid || len(detail.Entries) != 1 || len(detail.Activity) != 4 || detail.Activity[0].Source != "notification" {
				t.Fatal("支付确认或活动记录异常", err)
			}
			// 新策略不得改变旧单的查单、回调或退款。
			err = storage.Write(ctx, db, func(tx *sql.Tx) error {
				_, e := svc.SaveLimit(ctx, tx, key, p.PaymentLimit{Revision: 1, Maximum: 100, Paused: true})
				return e
			})
			if err != nil {
				t.Fatal(err)
			}
			if replay, err := svc.Create(ctx, submit, "owner", permit); err != nil || replay.ID != row.ID {
				t.Fatal("停用时不能读取原单", err)
			}
			submit.OrderNo = key + ".two"
			if _, err = svc.Create(ctx, submit, "owner", permit); !errors.Is(err, ErrLimited) {
				t.Fatal("暂停或限额失效", err)
			}
			refund, err := svc.Act(ctx, row.ID, Refund, detail.Order.Revision, permit)
			if err != nil || refund.Status != Refunded {
				t.Fatal("退款没有完成原单复核", err)
			}
			if emit(Notice{ID: row.ID, RefundID: refund.RefundID, EventID: "refund-event", Expected: Refunded}) != 200 {
				t.Fatal("未确认退款回调")
			}
			detail, err = svc.Detail(ctx, row.ID)
			if err != nil || len(detail.Entries) != 2 || detail.Entries[0].Amount+detail.Entries[1].Amount != 0 || strings.Contains(payload(detail.Activity), secret) {
				t.Fatal("重复入账或退款不平", err)
			}
			err = storage.Write(ctx, db, func(tx *sql.Tx) error {
				_, e := svc.SaveLimit(ctx, tx, key, p.PaymentLimit{Revision: 2, Maximum: 100})
				return e
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = svc.Create(ctx, submit, "owner", permit); !errors.Is(err, ErrLimited) {
				t.Fatal("降额失效", err)
			}
			submit.Amount = 100
			separate, err := svc.Create(ctx, submit, "owner", permit)
			if err != nil {
				t.Fatal(err)
			}
			closed, err := svc.Act(ctx, separate.ID, Close, separate.Revision, permit)
			if err != nil || closed.Status != Closed {
				t.Fatal("独立订单未关闭", err)
			}
			catalog, err := svc.Catalog(ctx, "/shop")
			if err != nil || len(catalog.Items) != 9 {
				t.Fatal(err)
			}
			for _, c := range catalog.Items {
				if (len(c.DirectFields) == 0) != (c.Key == "jd_pay") || c.Key == key && (c.Limit.Maximum != 100 || c.NotifyPath != "/shop/v1/payments/notify/"+key) {
					t.Fatal("渠道能力或收款配置不一致", c.Key)
				}
			}
			// 对相同已签名请求跨进程重复投递时，随机数只允许使用一次。
			in := MerchantRequest{ID: separate.ID, Operation: Query, Amount: 100, Subject: submit.Subject, BuyerID: submit.BuyerID, Currency: "CNY", NotifyURL: client.notifyURL, ReturnURL: client.returnURL}
			raw := payload(in)
			nonce := "job-" + key
			headers := client.headers("request", path, strconv.FormatInt(testClock().Unix(), 10), nonce, raw)
			check := func(srv *Merchant, h http.Header, want int) {
				r := httptest.NewRequest("POST", path, strings.NewReader(raw))
				r.Header = h
				w := httptest.NewRecorder()
				srv.ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("商户入口 got %d want %d", w.Code, want)
				}
			}
			dup := headers.Clone()
			dup.Add("X-Ysp-Nonce", nonce)
			check(merchant, dup, 400)
			wrong := headers.Clone()
			wrong.Set("X-Ysp-Merchant", "wrong")
			check(merchant, wrong, 400)
			check(merchant, headers, 200)
			reopened, err := OpenMerchant(ctx, db, options, stub.execute)
			if err != nil {
				t.Fatal(err)
			}
			check(reopened, headers, 409)
			// 同一个请求在两个商户实例同时到达时，唯一键先落库，仅一个处理器执行。
			parallel := client.headers("request", path, strconv.FormatInt(testClock().Unix(), 10), "parallel-"+key, raw)
			codes := make(chan int, 2)
			for _, srv := range []*Merchant{merchant, reopened} {
				go func() {
					r := httptest.NewRequest("POST", path, strings.NewReader(raw))
					r.Header = parallel.Clone()
					w := httptest.NewRecorder()
					srv.ServeHTTP(w, r)
					codes <- w.Code
				}()
			}
			a, b := <-codes, <-codes
			if !((a == 200 && b == 409) || (a == 409 && b == 200)) {
				t.Fatalf("并发商户请求响应 %d 和 %d", a, b)
			}
		})
	}
}
