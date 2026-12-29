package platform

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/events"
	"github.com/Awuqing/YiSurKit/server/pkg/payment"
	"github.com/Awuqing/YiSurKit/server/pkg/sdk"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// 此测试专用商户只在回环 HTTPS 上接受临时签名，测试驱动明确标记结算后才返回已支付。
type browserMerchant struct {
	mu     sync.Mutex
	orders map[string]payment.Result
}

func (m *browserMerchant) execute(_ context.Context, in payment.MerchantRequest) (payment.Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.orders[in.ID]
	if !ok {
		if in.Operation != payment.Create {
			return v, payment.ErrRemote
		}
		v = payment.Result{ID: in.ID, Amount: in.Amount, Currency: in.Currency, Status: payment.Pending, Checkout: "https://cashier.invalid/" + in.ID, ProviderOrder: "ord." + in.ID}
	}
	if v.Amount != in.Amount || v.Currency != in.Currency {
		return v, payment.ErrConflict
	}
	switch in.Operation {
	case payment.Close:
		if v.Status == payment.Pending {
			v.Status, v.Checkout = payment.Closed, ""
		}
	case payment.Refund:
		if v.Status != payment.Paid || v.Transaction != in.Transaction {
			return v, payment.ErrConflict
		}
		v.Status, v.RefundID, v.RefundRef = payment.Refunded, in.RefundID, "refund."+in.ID
	}
	m.orders[in.ID] = v
	return v, nil
}

type localMerchantTransport struct {
	target    string
	transport http.RoundTripper
}

func (t localMerchantTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != t.target {
		return nil, errors.New("测试只允许本机商户端点")
	}
	return t.transport.RoundTrip(r)
}

func TestOperationsBrowser(t *testing.T) {
	web := os.Getenv("YISURKIT_OPERATIONS_TEST_WEB")
	if web == "" || testing.Short() {
		t.Skip("未指定本机静态 Web 构建目录")
	}
	mux := http.NewServeMux()
	server := httptest.NewUnstartedServer(mux)
	defer server.Close()
	origin := "http://" + server.Listener.Addr().String()
	merchantMux := http.NewServeMux()
	gateway := httptest.NewTLSServer(merchantMux)
	defer gateway.Close()
	previous := http.DefaultTransport
	http.DefaultTransport = localMerchantTransport{gateway.Listener.Addr().String(), gateway.Client().Transport}
	defer func() { http.DefaultTransport = previous }()
	db := must(storage.OpenApplication(ctx, storage.Options{Driver: storage.SQLite, DSN: filepath.Join(t.TempDir(), "gateway.db")}))
	defer db.Close()
	testMerchant := browserMerchant{orders: map[string]payment.Result{}}
	secret := sdk.NewKey() + sdk.NewKey()
	endpoint := gateway.URL + "/order"
	merchant := must(payment.OpenMerchant(ctx, db, payment.MerchantOptions{Provider: "jd_pay", MerchantID: "demo", Endpoint: endpoint, PublicURL: "https://shop.invalid", Secret: secret, Sandbox: true, Currencies: []string{"CNY"}}, testMerchant.execute))
	merchantMux.Handle("POST /order", merchant)
	t.Setenv("YISURKIT_PAYMENT_PUBLIC_ORIGIN", "https://shop.invalid")
	t.Setenv("YISURKIT_PAYMENT_PROVIDERS", encoded(map[string]any{"jd_pay": map[string]any{"mode": "gateway", "merchantId": "demo", "endpoint": endpoint, "secret": secret, "sandbox": true, "currencies": []string{"CNY"}}}))
	// 回调接收方与商户密钥互相独立。仅确认通过签名校验的本站调度记录。
	hookKey := []byte(sdk.NewKey() + sdk.NewKey())
	hook := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 8193))
		event, invalid := events.Verify(r.Header, raw, hookKey, time.Now())
		if err != nil || invalid != nil || event.Name != "SaveJobSchedule" || event.Version != 1 || len(r.Header.Get("Traceparent")) != 55 {
			t.Error("本地事件接收端未通过签名和调用链校验")
			w.WriteHeader(400)
			return
		}
		w.WriteHeader(202)
	}))
	defer hook.Close()
	// 不使用外部告警、Webhook 或追踪接收端。
	for _, key := range []string{"WEBHOOKS", "OTLP_TRACES_URL", "OTLP_TOKEN", "METRICS_TOKEN"} {
		t.Setenv("YISURKIT_"+key, "")
	}
	cfg := newConfig(t)
	cfg.Origin = origin
	cfg.Webhooks = map[string]events.Target{"local_stats": {URL: hook.URL, Secret: hookKey, Transport: hook.Client().Transport}}
	cfg.Modules = []string{"jobs", "events", "observability", "payments", "messages", "tickets"}
	app := must(Open(ctx, cfg))
	defer app.Close()
	mux.Handle("/", must(app.WithWeb(filepath.Join(web, "dist"))))
	worker, stop := context.WithCancel(ctx)
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		select {
		case <-worker.Done():
			done <- nil
		case <-ready:
			done <- app.RunWorker(worker)
		}
	}()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	// 在 Worker 领取前完成调序，避免靠轮询速度碰巧获得等待任务。
	var once sync.Once
	mux.HandleFunc("POST /local-test/start", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Operations-Test") != "1" {
			w.WriteHeader(403)
			return
		}
		once.Do(func() { close(ready) })
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /local-test/settle/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Operations-Test") != "1" {
			w.WriteHeader(403)
			return
		}
		id := r.PathValue("id")
		testMerchant.mu.Lock()
		v, ok := testMerchant.orders[id]
		if !ok || v.Status != payment.Pending {
			testMerchant.mu.Unlock()
			w.WriteHeader(409)
			return
		}
		v.Status, v.Checkout, v.Transaction = payment.Paid, "", "tx."+id
		testMerchant.orders[id] = v
		testMerchant.mu.Unlock()
		notice := payment.Notice{ID: id, Transaction: v.Transaction, Expected: payment.Paid, EventID: "event." + id}
		for range 2 {
			req, err := merchant.NewNotice(r.Context(), notice)
			if err != nil {
				w.WriteHeader(500)
				return
			}
			req.URL.Scheme, req.URL.Host = "http", server.Listener.Addr().String()
			req.Host = req.URL.Host
			res, err := server.Client().Do(req)
			if err != nil {
				t.Errorf("本机渠道回调连接异常 %T", err)
				w.WriteHeader(502)
				return
			}
			res.Body.Close()
			if res.StatusCode != 200 {
				t.Errorf("本机回调未确认 HTTP %d", res.StatusCode)
				w.WriteHeader(502)
				return
			}
		}
		w.WriteHeader(204)
	})
	server.Start()
	runner, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()
	command := exec.CommandContext(runner, "node", "src/features/jobs/acceptance.mjs", origin)
	command.Dir = web
	command.Env = append(os.Environ(), "DEBUG=")
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("运营功能浏览器联调失败 %v\n%s", err, out)
	}
}
