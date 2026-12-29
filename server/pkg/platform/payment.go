package platform

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/httpkit"
	"github.com/Awuqing/YiSurKit/server/pkg/payment"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func init() {
	registerModule(moduleSpec{
		Key: "payments", Title: "支付", Description: "开通收款渠道，跟进订单、退款和对账", Permissions: []p.Permission{
			{Key: "payments.read", Name: "查看支付渠道、订单和收支明细", Global: true},
			{Key: "payments.manage", Name: "暂停或恢复收款、调整单笔限额", Global: true},
			{Key: "payments.create", Name: "创建支付订单", Global: true},
			{Key: "payments.sync", Name: "查询渠道并确认支付结果", Global: true},
			{Key: "payments.close", Name: "关闭未支付订单", Global: true},
			{Key: "payments.refund", Name: "发起支付退款", Global: true},
		},
		Menus: []p.Menu{{Key: "payments", Component: "payments", Path: "/payments", Parent: "kit_business", Title: "支付管理", TitleEn: "Payments", Permission: "payments.read", Enabled: true, Position: 40}},
		Routes: []route{
			endpoint("PaymentChannels", "GET", "/payments/channels", "payments.read", "查看支付渠道和支持的币种", handlePaymentChannels),
			endpoint("SavePaymentLimit", "PUT", "/payments/channels/{provider}", "payments.manage", "调整新订单单笔上限和收款开关", handlePaymentLimit),
			endpoint("PaymentOrders", "GET", "/payments/orders", "payments.read", "按渠道、状态或业务单号查询支付订单", handlePaymentOrders),
			endpoint("PaymentDetail", "GET", "/payments/orders/{id}", "payments.read", "查看支付订单与收支明细", handlePaymentDetail),
			endpoint("CreatePayment", "POST", "/payments/orders", "payments.create", "按唯一业务单号创建支付订单", handlePaymentCreate),
			endpoint("SyncPayment", "POST", "/payments/orders/{id}/sync", "payments.sync", "向渠道确认支付或退款状态", handlePaymentSync),
			endpoint("ClosePayment", "POST", "/payments/orders/{id}/close", "payments.close", "按当前版本关闭未支付订单", handlePaymentClose),
			endpoint("RefundPayment", "POST", "/payments/orders/{id}/refund", "payments.refund", "按当前版本发起原路全额退款", handlePaymentRefund),
		},
		Setup: setupPayments,
	})
}

func setupPayments(ctx context.Context, s *Server) error {
	origin := s.env("PAYMENT_PUBLIC_ORIGIN")
	if origin == "" {
		origin = s.cfg.Origin
	}
	channels, err := payment.Configure(s.env("PAYMENT_PROVIDERS"), strings.TrimSuffix(origin, "/")+s.cfg.BasePath, s.cfg.TenantKey, s.cfg.Clock)
	if err != nil {
		return err
	}
	if s.cfg.Local {
		for _, v := range channels {
			if !v.Channel().Sandbox {
				return errors.New("本地模式仅允许沙箱支付渠道")
			}
		}
	}
	service, err := payment.Open(ctx, s.db, s.cfg.Clock, channels...)
	if err != nil {
		return err
	}
	s.modules["payments"] = service
	// 回调使用渠道原始签名，不使用后台登录会话、CSRF 或 JSON API 解码。
	s.mountNative("PaymentNotify", func(w http.ResponseWriter, r *http.Request) {
		c := s.newRequest(w, r, Operation{Name: "PaymentNotify", Permission: "public"})
		if err := c.limit("payment_notify:"+c.ip, 300, 60); err != nil {
			writeProblem(w, c.id, err)
			return
		}
		if r.URL.RawQuery != "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		b, e := httpkit.ReadBody(r, 1<<20)
		if e != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
		defer cancel()
		provider := c.path("provider")
		if e = service.Notify(ctx, provider, r.Header, b); e != nil {
			if errors.Is(e, payment.ErrUnverified) {
				w.WriteHeader(http.StatusBadRequest)
			} else {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			return
		}
		service.Acknowledge(w, provider)
	})
	return nil
}

func payments(c *request) *payment.Service { return c.s.modules["payments"].(*payment.Service) }

func authorizePayment(c *request) payment.Authorize {
	return func(tx *sql.Tx, id string) error {
		if err := c.s.lockSystem(c.ctx(), tx); err != nil {
			return err
		}
		if err := c.authenticate(tx); err != nil {
			return err
		}
		if !c.allowed("payments.read") {
			return denied
		}
		return c.audit(tx, c.session.User.ID, id)
	}
}

func paymentResponse(o p.PaymentOrder, err error) (p.PaymentOrder, error) {
	switch {
	case errors.Is(err, payment.ErrInput):
		err = fail(400, "invalid_payment", payment.ErrInput.Error())
	case errors.Is(err, payment.ErrLimited):
		err = fail(409, "payment_limit", payment.ErrLimited.Error())
	case errors.Is(err, payment.ErrUnavailable):
		err = fail(409, "payment_unavailable", payment.ErrUnavailable.Error())
	case errors.Is(err, payment.ErrUnsupported):
		err = fail(422, "payment_unsupported", payment.ErrUnsupported.Error())
	case errors.Is(err, payment.ErrConflict):
		err = fail(409, "payment_conflict", payment.ErrConflict.Error())
	case errors.Is(err, payment.ErrUnverified):
		err = fail(502, "payment_unverified", payment.ErrUnverified.Error())
	case errors.Is(err, payment.ErrRemote):
		err = fail(502, "payment_pending", payment.ErrRemote.Error())
	}
	return o, err
}

func handlePaymentChannels(c *request, _ p.Empty) (p.PaymentChannels, error) {
	return payments(c).Catalog(c.ctx(), c.s.cfg.BasePath)
}
func handlePaymentLimit(c *request, in p.PaymentLimit) (p.PaymentLimit, error) {
	if err := c.confirmedLogin(); err != nil {
		return p.PaymentLimit{}, err
	}
	provider := c.path("provider")
	return mutate(c, nil, provider, func(tx *sql.Tx) (p.PaymentLimit, error) {
		if !c.allowed("payments.read") {
			return p.PaymentLimit{}, denied
		}
		limit, err := payments(c).SaveLimit(c.ctx(), tx, provider, in)
		_, err = paymentResponse(p.PaymentOrder{}, err)
		return limit, err
	})
}
func handlePaymentOrders(c *request, q p.PaymentsQuery) (p.PaymentOrders, error) {
	return payments(c).List(c.ctx(), q)
}
func handlePaymentDetail(c *request, _ p.Empty) (p.PaymentDetail, error) {
	return payments(c).Detail(c.ctx(), c.path("id"))
}
func handlePaymentCreate(c *request, in p.NewPayment) (p.PaymentOrder, error) {
	return paymentResponse(payments(c).Create(c.ctx(), in, c.session.User.ID, authorizePayment(c)))
}
func handlePaymentSync(c *request, _ p.Empty) (p.PaymentOrder, error) {
	return paymentResponse(payments(c).Act(c.ctx(), c.path("id"), payment.Query, 0, authorizePayment(c)))
}
func handlePaymentClose(c *request, in p.Revision) (p.PaymentOrder, error) {
	return paymentResponse(payments(c).Act(c.ctx(), c.path("id"), payment.Close, in.Revision, authorizePayment(c)))
}
func handlePaymentRefund(c *request, in p.Revision) (p.PaymentOrder, error) {
	return paymentResponse(payments(c).Act(c.ctx(), c.path("id"), payment.Refund, in.Revision, authorizePayment(c)))
}
