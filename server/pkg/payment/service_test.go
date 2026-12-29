package payment

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

type transport func(*http.Request) (*http.Response, error)

func (rt transport) RoundTrip(req *http.Request) (*http.Response, error) { return rt(req) }

func reply(header http.Header, body string) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func randomSecret(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func testClock() time.Time         { return time.Unix(1784000000, 0) }
func permit(*sql.Tx, string) error { return nil }

func database(t *testing.T) *sql.DB {
	t.Helper()
	return paymentDB(t, "YISURKIT_PAYMENT_TEST")
}
func paymentDB(t *testing.T, prefix string) *sql.DB {
	t.Helper()
	d := storage.Dialect(os.Getenv(prefix + "_DRIVER"))
	dsn := os.Getenv(prefix + "_DSN")
	if d == "" && dsn == "" {
		d = storage.SQLite
		dsn = filepath.Join(t.TempDir(), "pay.db")
	} else if d != storage.MySQL && d != storage.PostgreSQL || dsn == "" {
		t.Fatal("外部测试仅接受独立的 MySQL 或 PostgreSQL 空库")
	}
	db, e := storage.OpenApplication(context.Background(), storage.Options{Driver: d, DSN: dsn})
	if e != nil {
		t.Fatal("无法连接测试库")
	}
	t.Cleanup(func() { db.Close() })
	if d != storage.SQLite {
		q := "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=current_schema()"
		if d == storage.MySQL {
			q = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()"
		}
		var count int
		if db.QueryRow(q).Scan(&count) != nil || count != 0 {
			t.Fatal("请使用独立空库，测试不会清空现有数据库")
		}
	}
	return db
}

func setupGateway(t *testing.T, key string) *gateway {
	t.Helper()
	vs, err := Configure(payload(map[string]config{key: {Mode: "gateway", MerchantID: "test", Endpoint: "https://merchant.invalid/v1/pay", Secret: randomSecret(t), Sandbox: true}}), "https://shop.invalid/t/demo", "demo", testClock)
	if err != nil {
		t.Fatal(err)
	}
	return vs[0].(*gateway)
}

func gatewayHeaders(v *gateway, kind, path, nonce, body string) http.Header {
	ts := strconv.FormatInt(v.now().Unix(), 10)
	return http.Header{"X-Ysp-Time": {ts}, "X-Ysp-Nonce": {nonce}, "X-Ysp-Signature": {v.signature(kind, path, ts, nonce, body)}}
}

func fakeGateway(t *testing.T, v *gateway, fn func(MerchantRequest) (Result, error)) {
	t.Helper()
	v.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		data, e := io.ReadAll(req.Body)
		var in MerchantRequest
		nonce := req.Header.Get("X-Ysp-Nonce")
		if e != nil || req.URL.String() != v.cfg.Endpoint || req.Method != "POST" || !v.verify("request", req.URL.RequestURI(), nonce, req.Header, data) || json.Unmarshal(data, &in) != nil || in.NotifyURL != "https://shop.invalid/t/demo/v1/payments/notify/"+v.channel.Key {
			t.Error("商户网关请求未绑定渠道、通知地址或签名")
			return nil, ErrRemote
		}
		r, err := fn(in)
		if err != nil {
			return nil, err
		}
		body := payload(r)
		return reply(gatewayHeaders(v, "response", req.URL.RequestURI(), nonce, body), body)
	})
}

func notify(v *gateway, s *Service, n Notice) error {
	body := payload(n)
	uri, _ := url.Parse(v.notifyURL)
	return s.Notify(context.Background(), v.channel.Key, gatewayHeaders(v, "notify", uri.RequestURI(), "eventnonce", body), []byte(body))
}

func simultaneous(t *testing.T, fn func() error) {
	t.Helper()
	var wg sync.WaitGroup
	begin := make(chan struct{})
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-begin
			if err := fn(); err != nil {
				t.Error(err)
			}
		}()
	}
	close(begin)
	wg.Wait()
}

func TestPaymentDatabase(t *testing.T) {
	ctx := context.Background()
	db := database(t)
	gateway := setupGateway(t, "jd_pay")
	var creates, queries, refunds atomic.Int32
	var wrongAmount, wrongCurrency, unconfirmed, remoteFail atomic.Bool
	fakeGateway(t, gateway, func(in MerchantRequest) (Result, error) {
		r := Result{ID: in.ID, Amount: in.Amount, Currency: in.Currency, ProviderOrder: "ord-" + in.ID}
		switch in.Operation {
		case Create:
			creates.Add(1)
			r.Status, r.Checkout = Pending, "https://cashier.invalid/"+in.ID
		case Query:
			queries.Add(1)
			r.Status, r.Transaction = Paid, "transaction-1"
			if wrongAmount.Load() {
				r.Amount++
			}
			if wrongCurrency.Load() {
				r.Currency = "USD"
			}
			if unconfirmed.Load() {
				r.Status, r.Transaction = Pending, ""
			}
		case Refund, QueryRefund:
			refunds.Add(1)
			if remoteFail.Load() {
				return Result{}, ErrRemote
			}
			r.Status, r.Transaction, r.RefundID, r.RefundRef = Refunding, in.Transaction, in.RefundID, "ref-1"
			if in.Operation == QueryRefund {
				r.Status = Refunded
			}
		case Close:
			r.Status = Closed
		default:
			return Result{}, ErrUnsupported
		}
		return r, nil
	})
	s, err := Open(ctx, db, testClock, gateway)
	if err != nil {
		t.Fatal(err)
	}
	in := p.NewPayment{OrderNo: "invoice-001", Provider: "jd_pay", Subject: "测试订单一", Amount: 3210, Currency: "CNY"}
	deny := errors.New("权限已撤销")
	if _, err := s.Create(ctx, in, "actor", func(*sql.Tx, string) error { return deny }); !errors.Is(err, deny) {
		t.Fatal(err)
	}
	simultaneous(t, func() error { _, err := s.Create(ctx, in, "actor", permit); return err })
	o, err := s.Create(ctx, in, "actor", permit)
	if err != nil || o.Status != Pending || o.Checkout == "" || creates.Load() != 1 {
		t.Fatal("提交次数", creates.Load(), o.Status, err)
	}
	changed := in
	changed.Amount++
	if _, err = s.Create(ctx, changed, "actor", permit); !errors.Is(err, ErrConflict) {
		t.Fatal("重复业务订单金额不符", err)
	}
	if _, err = s.Create(ctx, in, "different-actor", permit); !errors.Is(err, ErrConflict) {
		t.Fatal("跨账号重试", err)
	}
	if _, err = s.Act(ctx, o.ID, Refund, o.Revision, permit); !errors.Is(err, ErrConflict) {
		t.Fatal("未支付订单触发退款", err)
	}
	n := Notice{ID: o.ID, EventID: "event-1", Expected: Paid}
	if err = s.Notify(ctx, "jd_pay", http.Header{}, []byte(payload(n))); !errors.Is(err, ErrUnverified) || queries.Load() != 0 {
		t.Fatal("未验签先查单", err)
	}
	wrongAmount.Store(true)
	if err = notify(gateway, s, n); !errors.Is(err, ErrUnverified) {
		t.Fatal("金额不符", err)
	}
	wrongAmount.Store(false)
	wrongCurrency.Store(true)
	if err = notify(gateway, s, n); !errors.Is(err, ErrUnverified) {
		t.Fatal("币种不符", err)
	}
	wrongCurrency.Store(false)
	unconfirmed.Store(true)
	if err = notify(gateway, s, n); !errors.Is(err, ErrRemote) {
		t.Fatal("渠道未确认不应记账", err)
	}
	unconfirmed.Store(false)
	simultaneous(t, func() error { return notify(gateway, s, n) })
	before := queries.Load()
	if err = notify(gateway, s, n); err != nil || queries.Load() != before {
		t.Fatal("重复事件再次查单", err)
	}
	detail, err := s.Detail(ctx, o.ID)
	if err != nil || detail.Order.Status != Paid || len(detail.Entries) != 1 || detail.Entries[0].Amount != in.Amount || detail.Order.Checkout != "" {
		t.Fatal(detail, err)
	}
	if _, err = s.Act(ctx, o.ID, Refund, o.Revision, permit); !errors.Is(err, ErrConflict) {
		t.Fatal("旧版本未拦截", err)
	}
	if _, err = s.Act(ctx, o.ID, Close, detail.Order.Revision, permit); !errors.Is(err, ErrConflict) {
		t.Fatal("已付款不应关单", err)
	}
	remoteFail.Store(true)
	if _, err = s.Act(ctx, o.ID, Refund, detail.Order.Revision, permit); !errors.Is(err, ErrRemote) {
		t.Fatal(err)
	}
	failed, err := s.Detail(ctx, o.ID)
	if err != nil || failed.Order.Status != Refunding || failed.Order.RefundID == "" || len(failed.Entries) != 1 {
		t.Fatal("退款断线", failed, err)
	}
	remoteFail.Store(false)
	r, err := s.Act(ctx, o.ID, Refund, failed.Order.Revision, permit)
	if err != nil || r.Status != Refunding || r.RefundID != failed.Order.RefundID {
		t.Fatal("退款号变动", err)
	}
	ref := Notice{ID: o.ID, RefundID: r.RefundID, Expected: Refunded, EventID: "event-2"}
	simultaneous(t, func() error { return notify(gateway, s, ref) })
	n.EventID = "event-late"
	if err = notify(gateway, s, n); err != nil {
		t.Fatal(err)
	}
	detail, err = s.Detail(ctx, o.ID)
	if err != nil || detail.Order.Status != Refunded || len(detail.Entries) != 2 || detail.Entries[0].Amount+detail.Entries[1].Amount != 0 || detail.Entries[1].Kind != "refund" {
		t.Fatal(detail, err)
	}
	if _, err = s.Act(ctx, o.ID, Refund, detail.Order.Revision, permit); !errors.Is(err, ErrConflict) {
		t.Fatal("已退款单重复退款", err)
	}
	in.OrderNo = "invoice-002"
	other, err := s.Create(ctx, in, "actor", permit)
	if err != nil {
		t.Fatal(err)
	}
	n.ID = other.ID
	if err = notify(gateway, s, n); !errors.Is(err, ErrConflict) {
		t.Fatal("回调号跨单复用", err)
	}
	n.EventID = "event-3"
	if err = notify(gateway, s, n); !errors.Is(err, ErrConflict) {
		t.Fatal("入账流水跨单复用", err)
	}
	detail, err = s.Detail(ctx, other.ID)
	if err != nil || detail.Order.Status != Pending || len(detail.Entries) != 0 {
		t.Fatal("冲突账目没有回滚", detail, err)
	}
	closed, err := s.Act(ctx, other.ID, Close, other.Revision, permit)
	if err != nil || closed.Status != Closed {
		t.Fatal(closed, err)
	}
	s, err = Open(ctx, db, testClock, gateway)
	if err != nil {
		t.Fatal("重开数据库", err)
	}
	list, err := s.List(ctx, p.PaymentsQuery{OrderNo: "invoice-001", Status: Refunded, Provider: "jd_pay", Limit: 10})
	if err != nil || list.Total != 1 || list.Items[0].Transaction != "transaction-1" {
		t.Fatal(list, err)
	}
	gateway.cfg.MerchantID = "another"
	if _, err = s.Act(ctx, o.ID, Query, 0, permit); !errors.Is(err, ErrUnavailable) {
		t.Fatal("切换商户后操作原订单", err)
	}
}

func TestPaymentValidation(t *testing.T) {
	for input, want := range map[string]int64{"1": 100, "1.2": 120, "0.01": 1, "19.09": 1909, "1.999": -1, ".50": -1, "1.": -1, "+1": -1, "12e3": -1, "-1": -1} {
		if got := minor(input); got != want {
			t.Errorf("%s = %d", input, got)
		}
		if want > 0 && minor(decimal(want)) != want {
			t.Error("金额往返失败")
		}
	}
	for _, s := range []string{"javascript:alert(1)", "https://x@other.invalid/", "http://merchant.invalid", "weixin://invalid/"} {
		if validCheckout(s) {
			t.Error("收银台地址", s)
		}
	}
	for _, c := range channels {
		v := setupGateway(t, c.key)
		data := "{}"
		h := gatewayHeaders(v, "response", "/pay", "one", data)
		if v.verify("response", "/pay", "two", h, []byte(data)) || v.verify("notify", "/pay", "one", h, []byte(data)) || v.verify("response", "/pay", "one", h, []byte("changed")) {
			t.Error("网关签名关联失败", c.key)
		}
		v.tenant = "another"
		if v.verify("response", "/pay", "one", h, []byte(data)) {
			t.Error("跨租户回放", c.key)
		}
	}
	for _, raw := range []string{`{"unregistered":{}}`, `{"stripe":{"mode":"unknown"}}`, `{"paypal":{"mode":"gateway","secret":"private"}}`, `{"paypal":{},"paypal":{}}`} {
		if _, err := Configure(raw, "https://shop.invalid", "", nil); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("配置错误", err)
		}
	}
}
