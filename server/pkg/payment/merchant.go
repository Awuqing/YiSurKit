package payment

import (
	"context"
	"database/sql"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/httpkit"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// MerchantOptions 属于商户侧。Endpoint 和 PublicURL 分别是商户网关地址及平台公开基址。
// 这两项都需要预先登记，不能从请求头或回调参数推断。
type MerchantOptions struct {
	Provider, MerchantID, Endpoint, PublicURL, ReturnURL, Tenant, Secret string
	Currencies                                                           []string
	Sandbox                                                              bool
	Clock                                                                func() time.Time
}

// MerchantHandler 由商户实现。必须核对原生渠道的商户、原单、金额和币种，按 ID / RefundID 幂等。
// 不确定时返回错误。不得使用请求数据构造成功结果。
type MerchantHandler func(context.Context, MerchantRequest) (Result, error)

type Merchant struct {
	gateway     *gateway
	db          *sql.DB
	path        string
	handle      MerchantHandler
	nextCleanup atomic.Int64
}

// OpenMerchant 创建 YSP1 接收端。多副本共用独立的商户数据库，随机数记录的提交早于任何外部调用。
func OpenMerchant(ctx context.Context, db *sql.DB, o MerchantOptions, handle MerchantHandler) (*Merchant, error) {
	if db == nil || handle == nil || o.Tenant != "" && !orderNumber.MatchString(o.Tenant) {
		return nil, ErrInput
	}
	conf := config{Mode: "gateway", MerchantID: o.MerchantID, Secret: o.Secret, Endpoint: o.Endpoint, ReturnURL: o.ReturnURL, Sandbox: o.Sandbox, Currencies: o.Currencies}
	providers, err := Configure(payload(map[string]config{o.Provider: conf}), o.PublicURL, o.Tenant, o.Clock)
	if err != nil {
		return nil, err
	}
	g := providers[0].(*gateway)
	u, _ := url.Parse(o.Endpoint)
	opt := ""
	if storage.DialectFor(db) == storage.MySQL {
		opt = " ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin"
	}
	if err = storage.Migrate(ctx, db, "kit.merchant", storage.Migration{Version: 1, SQL: `CREATE TABLE kit_merchant_nonces(
 nonce_hash VARCHAR(64) PRIMARY KEY, expires_at BIGINT NOT NULL
)` + opt + `;
CREATE INDEX kit_merchant_nonces_expiry ON kit_merchant_nonces(expires_at);`}); err != nil {
		return nil, err
	}
	return &Merchant{gateway: g, db: db, path: u.RequestURI(), handle: handle}, nil
}

func (m *Merchant) check(r *http.Request) (in MerchantRequest, nonce string, ok bool) {
	g := m.gateway
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if r.Method != "POST" || r.URL.RequestURI() != m.path || r.URL.IsAbs() || len(r.Header.Values("Content-Type")) != 1 || err != nil || media != "application/json" {
		return
	}
	for key, value := range map[string]string{"X-Ysp-Provider": g.channel.Key, "X-Ysp-Merchant": g.cfg.MerchantID, "X-Ysp-Tenant": g.tenant, "X-Ysp-Sandbox": strconv.FormatBool(g.cfg.Sandbox)} {
		if len(r.Header.Values(key)) != 1 || r.Header.Get(key) != value {
			return
		}
	}
	b, err := httpkit.ReadBody(r, 32<<10)
	nonce = r.Header.Get("X-Ysp-Nonce")
	if err != nil || !g.verify("request", m.path, nonce, r.Header, b) || httpkit.StrictJSON(b, &in) != nil || in.NotifyURL != g.notifyURL || in.ReturnURL != g.returnURL {
		return
	}
	order := p.NewPayment{Provider: g.channel.Key, OrderNo: in.ID, Subject: in.Subject, Amount: in.Amount, Currency: in.Currency, BuyerID: in.BuyerID, BuyerIP: in.BuyerIP}
	if !paymentID.MatchString(in.ID) || !validInput(order, g.channel) || in.BuyerIP != "" && (g.channel.Key != "qq_wallet" || in.Operation != Create) {
		return
	}
	for _, ref := range []string{in.ProviderOrder, in.Transaction, in.RefundRef} {
		if ref != "" && !reference.MatchString(ref) {
			return
		}
	}
	if in.RefundID != "" && in.RefundID != "R"+in.ID[1:] {
		return
	}
	switch in.Operation {
	case Create:
		ok = in.ProviderOrder == "" && in.Transaction == "" && in.RefundID == "" && in.RefundRef == ""
	case Query:
		ok = true
	case Close:
		ok = in.Transaction == "" && in.RefundID == "" && in.RefundRef == ""
	case Refund, QueryRefund:
		ok = in.Transaction != "" && in.RefundID != ""
	}
	return
}

// ServeHTTP 由商户在专用 HTTPS 路由上挂载。TLS 也可由受信反向代理终止，必须保留外部原始路径。
func (m *Merchant) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	in, nonce, ok := m.check(r)
	if !ok {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	g := m.gateway
	now := g.now().Unix()
	key := fingerprint(account(g), nonce)
	// 接受时钟偏差五分钟。覆盖最晚有效时间，拒绝另一实例同时领取同一个请求。
	_, err := m.db.ExecContext(r.Context(), "INSERT INTO kit_merchant_nonces(nonce_hash,expires_at) VALUES(?,?)", key, now+601)
	if storage.IsUniqueViolation(err) {
		w.WriteHeader(http.StatusConflict)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	// 清理独立于新请求的唯一键写入，避免并发请求在同一事务中先扫描过期范围再插入。
	if next := m.nextCleanup.Load(); next <= now && m.nextCleanup.CompareAndSwap(next, now+60) {
		defer func() {
			ctx, cancel := context.WithTimeout(r.Context(), time.Second)
			defer cancel()
			_, _ = m.db.ExecContext(ctx, "DELETE FROM kit_merchant_nonces WHERE expires_at<?", now)
		}()
	}
	result, err := m.handle(r.Context(), in)
	order := p.PaymentOrder{Provider: g.channel.Key, ID: in.ID, Amount: in.Amount, Currency: in.Currency, ProviderOrder: in.ProviderOrder, Transaction: in.Transaction, RefundID: in.RefundID, RefundRef: in.RefundRef}
	if err != nil || validateResult(in.Operation, order, result) != nil || result.ProviderOrder != "" && in.ProviderOrder != "" && result.ProviderOrder != in.ProviderOrder ||
		in.Transaction != "" && result.Transaction != "" && in.Transaction != result.Transaction || in.RefundRef != "" && result.RefundRef != "" && in.RefundRef != result.RefundRef {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	data := payload(result)
	for k, v := range g.headers("response", m.path, strconv.FormatInt(g.now().Unix(), 10), nonce, data) {
		w.Header().Set(k, v[0])
	}
	_, _ = w.Write([]byte(data))
}

// NewNotice 仅在商户完成原生回调验签后调用。目标由预置配置决定，不采信外部通知提供的 URL。
// 请求由商户的 HTTPS 客户端发送，须禁止重定向。失败重发复用 EventID，重新生成请求与签名。
func (m *Merchant) NewNotice(ctx context.Context, n Notice) (*http.Request, error) {
	if !paymentID.MatchString(n.ID) || n.EventID == "" || len(n.EventID) > 256 || strings.ContainsAny(n.EventID, "\r\n\x00") ||
		n.ProviderOrder != "" && !reference.MatchString(n.ProviderOrder) || n.Transaction != "" && !reference.MatchString(n.Transaction) ||
		n.RefundID != "" && n.RefundID != "R"+n.ID[1:] {
		return nil, ErrInput
	}
	switch n.Expected {
	case "":
	case Paid, Closed, Pending:
		if n.RefundID != "" {
			return nil, ErrInput
		}
	case Refunding, RefundFailed, Refunded:
		if n.RefundID == "" {
			return nil, ErrInput
		}
	default:
		return nil, ErrInput
	}
	g := m.gateway
	nonce, err := newID()
	if err != nil {
		return nil, err
	}
	body := payload(n)
	req, err := http.NewRequestWithContext(ctx, "POST", g.notifyURL, strings.NewReader(body))
	if err != nil {
		return nil, ErrInput
	}
	req.Header = g.headers("notify", req.URL.RequestURI(), strconv.FormatInt(g.now().Unix(), 10), nonce, body)
	return req, nil
}
