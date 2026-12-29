package payment

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/monitor"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

// Authorize 在预留业务单、关单或退款前重新校验会话，并在同一事务中审计操作。
type Authorize func(*sql.Tx, string) error

func account(v Provider) string { return fingerprint(v.Channel().Key, v.Account()) }

func (s *Service) provider(o stored) (Provider, error) {
	v := s.providers[o.Provider]
	if v == nil || account(v) != o.account {
		return nil, ErrUnavailable
	}
	return v, nil
}

// Create 先提交唯一业务单号，再调用第三方。断线重试不会分配新商户单号。
func (s *Service) Create(ctx context.Context, in p.NewPayment, actor string, authorize Authorize) (p.PaymentOrder, error) {
	v := s.providers[in.Provider]
	if v == nil {
		return p.PaymentOrder{}, ErrUnavailable
	}
	if actor == "" || authorize == nil || !validInput(in, v.Channel()) {
		return p.PaymentOrder{}, ErrInput
	}
	id, err := newID()
	if err != nil {
		return p.PaymentOrder{}, err
	}
	now := s.now().Unix()
	o := stored{p.PaymentOrder{ID: id, OrderNo: in.OrderNo, Provider: in.Provider, BuyerID: in.BuyerID, Subject: in.Subject, Amount: in.Amount, Currency: in.Currency, Status: Creating, CreatedBy: actor, CreatedAt: now, UpdatedAt: now, Revision: 1}, account(v)}
	duplicate := errors.New("付款单已存在")
	err = storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		if e := authorize(tx, id); e != nil {
			return e
		}
		var paused bool
		var maximum int64
		if e := tx.QueryRowContext(ctx, "SELECT paused,maximum FROM kit_payment_limits WHERE provider=?"+s.lock, in.Provider).Scan(&paused, &maximum); e != nil {
			return e
		}
		if paused || in.Amount > maximum {
			// 原单只读重试不受新策略影响，也不能再向渠道发起下单。
			var exists bool
			if e := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kit_payment_orders WHERE order_no=?)", in.OrderNo).Scan(&exists); e != nil {
				return e
			}
			if exists {
				return duplicate
			}
			return ErrLimited
		}
		_, e := tx.ExecContext(ctx, `INSERT INTO kit_payment_orders(id,order_no,provider,buyer_id,subject,amount,currency,status,checkout,provider_order,transaction_ref,refund_requested_at,refund_id,refund_ref,created_by,created_at,updated_at,revision,account_hash)
  VALUES(?,?,?,?,?,?,?,?,'',NULL,'',0,'','',?,?,?,?,?)`, id, in.OrderNo, in.Provider, in.BuyerID, in.Subject, in.Amount, in.Currency, Creating, actor, now, now, 1, o.account)
		if storage.IsUniqueViolation(e) {
			return duplicate
		}
		if e != nil {
			return e
		}
		return s.recordActivity(ctx, tx, o, Create, false, "reserved", now)
	})
	if errors.Is(err, duplicate) {
		old, e := scanOrder(s.db.QueryRowContext(ctx, "SELECT "+columns+" FROM kit_payment_orders WHERE order_no=?", in.OrderNo))
		if e != nil {
			return p.PaymentOrder{}, e
		}
		if old.account != o.account || old.BuyerID != in.BuyerID || old.Subject != in.Subject || old.Amount != in.Amount || old.Currency != in.Currency || old.CreatedBy != actor {
			return p.PaymentOrder{}, ErrConflict
		}
		return old.PaymentOrder, nil
	}
	if err != nil {
		return p.PaymentOrder{}, err
	}
	if in.Provider == "qq_wallet" {
		ctx = context.WithValue(ctx, buyerIPKey{}, in.BuyerIP)
	}
	return s.execute(ctx, v, o, Create, Notice{})
}

// Act 的 revision 用于确认操作者看到的是当前版本。查单不要求版本。
// 关单、退款失败或网络结果未知时保留预留状态，继续使用同一个操作号。
func (s *Service) Act(ctx context.Context, id string, op Operation, revision int64, authorize Authorize) (p.PaymentOrder, error) {
	if !paymentID.MatchString(id) || authorize == nil {
		return p.PaymentOrder{}, ErrInput
	}
	var o stored
	var v Provider
	err := storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		if e := authorize(tx, id); e != nil {
			return e
		}
		var e error
		o, e = s.get(ctx, tx, id, true)
		if e != nil {
			return e
		}
		if v, e = s.provider(o); e != nil {
			return e
		}
		if op != Query && revision != o.Revision {
			return ErrConflict
		}
		switch op {
		case Query:
			if o.Status == Refunding || o.Status == RefundFailed {
				op = QueryRefund
			}
			return nil
		case Close:
			if !v.Channel().CanClose {
				return ErrUnsupported
			}
			if o.Status != Pending && o.Status != Closing {
				return ErrConflict
			}
			o.Status = Closing
			o.Checkout = ""
		case Refund:
			if o.Status != Paid && o.Status != Refunding {
				return ErrConflict
			}
			if o.RefundRequestedAt == 0 {
				o.RefundRequestedAt = s.now().Unix()
			}
			o.Status = Refunding
			o.RefundID = "R" + o.ID[1:]
		default:
			return ErrInput
		}
		now := s.now().Unix()
		if e = save(ctx, tx, &o, now); e != nil {
			return e
		}
		return s.recordActivity(ctx, tx, o, op, false, "reserved", now)
	})
	if err != nil {
		return p.PaymentOrder{}, err
	}
	return s.execute(ctx, v, o, op, Notice{})
}

func seen(ctx context.Context, db storage.Reader, key, id string) (bool, error) {
	var prev string
	err := db.QueryRowContext(ctx, "SELECT order_id FROM kit_payment_events WHERE event_hash=?", key).Scan(&prev)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if prev != id {
		return false, ErrConflict
	}
	return true, nil
}

// Notify 严格先验签后定位订单。对同一事件的最终去重与记账在同一事务中完成。
func (s *Service) Notify(ctx context.Context, channel string, h http.Header, body []byte) error {
	v := s.providers[channel]
	if v == nil || len(body) == 0 || len(body) > 1<<20 {
		return ErrUnverified
	}
	verification, done := monitor.Child(ctx, "payments."+channel+".verify", "internal")
	n, err := v.Verify(verification, h, body)
	done(err == nil)
	if err != nil {
		return err
	}
	if n.EventID == "" || len(n.EventID) > 256 {
		return ErrUnverified
	}
	if n.ID == "" && reference.MatchString(n.ProviderOrder) {
		err = s.db.QueryRowContext(ctx, "SELECT id FROM kit_payment_orders WHERE account_hash=? AND provider_order=?", account(v), n.ProviderOrder).Scan(&n.ID)
		if err != nil {
			return err
		}
	}
	if !paymentID.MatchString(n.ID) {
		return ErrUnverified
	}
	n.EventID = fingerprint(account(v), n.EventID)
	if ok, e := seen(ctx, s.db, n.EventID, n.ID); e != nil || ok {
		return e
	}
	o, err := s.get(ctx, s.db, n.ID, false)
	if err != nil {
		return err
	}
	if account(v) != o.account || n.ProviderOrder != "" && n.ProviderOrder != o.ProviderOrder || n.Transaction != "" && o.Transaction != "" && n.Transaction != o.Transaction {
		return ErrUnverified
	}
	op := Query
	if n.RefundID != "" {
		if n.RefundID != o.RefundID {
			return ErrUnverified
		}
		op = QueryRefund
	}
	_, err = s.execute(ctx, v, o, op, n)
	return err
}

func (s *Service) execute(ctx context.Context, v Provider, o stored, op Operation, n Notice) (p.PaymentOrder, error) {
	child, done := monitor.Child(ctx, "payments."+o.Provider+"."+string(op), "client")
	remote, cancel := context.WithTimeout(child, 30*time.Second)
	res, err := ExecuteVerified(remote, v, op, o.PaymentOrder)
	cancel()
	if err == nil && n.Transaction != "" && n.Transaction != res.Transaction {
		err = ErrUnverified
	}
	if err == nil && n.Expected != "" && n.Expected != res.Status {
		err = ErrRemote
	}
	done(err == nil)
	if err != nil {
		// 网络结果不明或校验失败只记原因，不改变订单状态和账务。
		code := "unconfirmed"
		if errors.Is(err, ErrUnverified) {
			code = "unverified"
		}
		audit, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = storage.Write(audit, s.db, func(tx *sql.Tx) error {
			current, e := s.get(audit, tx, o.ID, true)
			if e != nil {
				return e
			}
			return s.recordActivity(audit, tx, current, op, n.EventID != "", code, s.now().Unix())
		})
		return p.PaymentOrder{}, err
	}
	var updated stored
	err = storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		current, e := s.get(ctx, tx, o.ID, true)
		if e != nil {
			return e
		}
		updated = current
		now := s.now().Unix()
		if n.EventID != "" {
			if ok, e := seen(ctx, tx, n.EventID, o.ID); e != nil || ok {
				return e
			}
			if _, e := tx.ExecContext(ctx, "INSERT INTO kit_payment_events(event_hash,order_id,received_at) VALUES(?,?,?)", n.EventID, o.ID, now); e != nil {
				return e
			}
		}
		if e := merge(&updated, res); e != nil {
			return e
		}
		if updated == current {
			return s.recordActivity(ctx, tx, current, op, n.EventID != "", "unchanged", now)
		}
		if updated.Status != current.Status && (updated.Status == Paid || updated.Status == Refunded) {
			if e := book(ctx, tx, updated, now); e != nil {
				return e
			}
		}
		if e := save(ctx, tx, &updated, now); e != nil {
			return e
		}
		return s.recordActivity(ctx, tx, updated, op, n.EventID != "", "confirmed", now)
	})
	if storage.IsUniqueViolation(err) {
		err = ErrConflict
	}
	return updated.PaymentOrder, err
}

// ExecuteVerified 用于已有订单与账本的宿主。渠道、金额及流水号以原支付单为准。
// 调用方负责绑定原商户、限制可执行的操作、保存幂等编号和提交本地事务。
func ExecuteVerified(ctx context.Context, v Provider, op Operation, order p.PaymentOrder) (Result, error) {
	if v == nil || order.Provider != v.Channel().Key || order.ID == "" || order.Amount <= 0 || order.Amount > MaxAmount {
		return Result{}, ErrInput
	}
	if op == Close && !v.Channel().CanClose {
		return Result{}, ErrUnsupported
	}
	res, err := v.Execute(ctx, op, order)
	if err != nil {
		return Result{}, err
	}
	if err = validateResult(op, order, res); err != nil {
		return Result{}, err
	}
	if order.ProviderOrder != "" && res.ProviderOrder != "" && order.ProviderOrder != res.ProviderOrder ||
		order.Transaction != "" && res.Transaction != "" && order.Transaction != res.Transaction ||
		order.RefundRef != "" && res.RefundRef != "" && order.RefundRef != res.RefundRef {
		return Result{}, ErrUnverified
	}
	return res, nil
}

func validateResult(op Operation, o p.PaymentOrder, r Result) error {
	if r.ID != o.ID || r.Amount != o.Amount || r.Currency != o.Currency || (!validCheckout(r.Checkout) && !(o.Provider == "douyin_pay" && validDouyinCheckout(r))) ||
		r.ProviderOrder != "" && !reference.MatchString(r.ProviderOrder) || r.Transaction != "" && !reference.MatchString(r.Transaction) || r.RefundRef != "" && !reference.MatchString(r.RefundRef) {
		return ErrUnverified
	}
	switch op {
	case Create:
		if r.Status != Pending || r.Checkout == "" {
			return ErrUnverified
		}
	case Query, Close:
		if r.Status != Pending && r.Status != Closed && r.Status != Paid {
			return ErrUnverified
		}
		if r.Status == Paid && r.Transaction == "" {
			return ErrUnverified
		}
	case Refund, QueryRefund:
		if r.RefundID == "" || r.RefundID != o.RefundID || r.Transaction != o.Transaction || r.Status != Refunding && r.Status != RefundFailed && r.Status != Refunded || r.Status == Refunded && r.RefundRef == "" {
			return ErrUnverified
		}
	default:
		return ErrUnsupported
	}
	return nil
}

// merge 只允许单向迁移。网络调用期间另一请求可能已经确认付款或退款。
func merge(o *stored, r Result) error {
	if r.ProviderOrder != "" && o.ProviderOrder != "" && o.ProviderOrder != r.ProviderOrder ||
		r.Transaction != "" && o.Transaction != "" && r.Transaction != o.Transaction ||
		r.RefundRef != "" && o.RefundRef != "" && o.RefundRef != r.RefundRef {
		return ErrConflict
	}
	if r.ProviderOrder != "" {
		o.ProviderOrder = r.ProviderOrder
	}
	switch r.Status {
	case Pending:
		if o.Status != Creating && o.Status != Pending {
			return nil
		}
		if r.Checkout != "" || r.AwaitingConfirmation {
			o.Checkout = r.Checkout
		}
	case Closed:
		if o.Status != Creating && o.Status != Closing && o.Status != Pending && o.Status != Closed {
			return ErrConflict
		}
	case Paid:
		if o.Status == Closed {
			return ErrConflict
		}
		if o.Transaction != "" {
			return nil
		}
		o.Transaction = r.Transaction
	case Refunding, Refunded, RefundFailed:
		if o.Status == Refunded || o.Status == RefundFailed && r.Status == Refunding {
			return nil
		}
		if o.Status != Refunding && o.Status != RefundFailed || o.RefundID != r.RefundID {
			return ErrConflict
		}
		if r.RefundRef != "" {
			o.RefundRef = r.RefundRef
		}
	default:
		return ErrUnverified
	}
	if r.Status != Pending {
		o.Checkout = ""
	}
	o.Status = r.Status
	return nil
}
