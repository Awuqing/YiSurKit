package payment

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const schema = `CREATE TABLE kit_payment_orders (
 id VARCHAR(32) NOT NULL PRIMARY KEY,
 order_no VARCHAR(64) NOT NULL UNIQUE,
 provider VARCHAR(32) NOT NULL,
 account_hash VARCHAR(64) NOT NULL,
 buyer_id VARCHAR(64) NOT NULL,
 subject VARCHAR(120) NOT NULL,
 amount BIGINT NOT NULL CHECK(amount > 0),
 currency VARCHAR(3) NOT NULL,
 status VARCHAR(24) NOT NULL,
 checkout TEXT NOT NULL,
 provider_order VARCHAR(192),
 transaction_ref VARCHAR(192) NOT NULL,
 refund_requested_at BIGINT NOT NULL,
 refund_id VARCHAR(32) NOT NULL,
 refund_ref VARCHAR(192) NOT NULL,
 created_by VARCHAR(128) NOT NULL,
 created_at BIGINT NOT NULL,
 updated_at BIGINT NOT NULL,
 revision BIGINT NOT NULL,
 UNIQUE(account_hash,provider_order)
){{options}};
CREATE INDEX kit_payments_recent ON kit_payment_orders(created_at,id);
CREATE INDEX kit_payments_status ON kit_payment_orders(status,provider,created_at);
CREATE TABLE kit_payment_entries (
 order_id VARCHAR(32) NOT NULL,
 account_hash VARCHAR(64) NOT NULL,
 kind VARCHAR(16) NOT NULL,
 provider_ref VARCHAR(192) NOT NULL,
 amount BIGINT NOT NULL,
 currency VARCHAR(3) NOT NULL,
 created_at BIGINT NOT NULL,
 PRIMARY KEY(order_id,kind),
 UNIQUE(account_hash,kind,provider_ref),
 FOREIGN KEY(order_id) REFERENCES kit_payment_orders(id),
 CHECK((kind='payment' AND amount>0) OR (kind='refund' AND amount<0))
){{options}};
CREATE TABLE kit_payment_events (
 event_hash VARCHAR(64) NOT NULL PRIMARY KEY,
 order_id VARCHAR(32) NOT NULL,
 received_at BIGINT NOT NULL,
 FOREIGN KEY(order_id) REFERENCES kit_payment_orders(id)
){{options}};`

type Service struct {
	db        *sql.DB
	now       func() time.Time
	providers map[string]Provider
	lock      string
}

// Open 使用 storage.OpenApplication 连接池，独立迁移支付表。
func Open(ctx context.Context, db *sql.DB, clock func() time.Time, providers ...Provider) (*Service, error) {
	if clock == nil {
		clock = time.Now
	}
	s := &Service{db: db, now: clock, providers: map[string]Provider{}}
	for _, v := range providers {
		c := v.Channel()
		if channelName(c.Key) == "" || s.providers[c.Key] != nil || v.Account() == "" || len(c.Currencies) == 0 {
			return nil, ErrInput
		}
		s.providers[c.Key] = v
	}
	opts := ""
	if storage.DialectFor(db) != storage.SQLite {
		s.lock = " FOR UPDATE"
	}
	if storage.DialectFor(db) == storage.MySQL {
		opts = " ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin"
	}
	if err := storage.Migrate(ctx, db, "kit.payments", storage.Migration{Version: 1, SQL: strings.ReplaceAll(schema, "{{options}}", opts)}, storage.Migration{Version: 2, SQL: strings.ReplaceAll(paymentOperations, "{{options}}", opts)}); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Service) Channels() p.PaymentChannels {
	var out p.PaymentChannels
	for _, item := range channels {
		ch := p.PaymentChannel{Key: item.key, Name: item.name, Mode: "disabled", Currencies: []string{}}
		if v := s.providers[item.key]; v != nil {
			ch = v.Channel()
			ch.Name = item.name
			ch.Currencies = slices.Clone(ch.Currencies)
		}
		describeChannel(&ch)
		out.Items = append(out.Items, ch)
	}
	return out
}

const columns = `id,order_no,provider,buyer_id,subject,amount,currency,status,checkout,COALESCE(provider_order,''),transaction_ref,refund_requested_at,refund_id,refund_ref,created_by,created_at,updated_at,revision,account_hash`

type stored struct {
	p.PaymentOrder
	account string
}

func scanOrder(row storage.Scanner) (o stored, err error) {
	err = row.Scan(&o.ID, &o.OrderNo, &o.Provider, &o.BuyerID, &o.Subject, &o.Amount, &o.Currency, &o.Status, &o.Checkout, &o.ProviderOrder, &o.Transaction, &o.RefundRequestedAt, &o.RefundID, &o.RefundRef, &o.CreatedBy, &o.CreatedAt, &o.UpdatedAt, &o.Revision, &o.account)
	return
}

func (s *Service) get(ctx context.Context, db storage.Reader, id string, lock bool) (stored, error) {
	q := "SELECT " + columns + " FROM kit_payment_orders WHERE id=?"
	if lock {
		q += s.lock
	}
	return scanOrder(db.QueryRowContext(ctx, q, id))
}

func (s *Service) List(ctx context.Context, q p.PaymentsQuery) (p.PaymentOrders, error) {
	sqlWhere := " FROM kit_payment_orders WHERE 1=1"
	var args []any
	if q.Provider != "" {
		sqlWhere += " AND provider=?"
		args = append(args, q.Provider)
	}
	if q.Status != "" {
		sqlWhere += " AND status=?"
		args = append(args, q.Status)
	}
	if q.OrderNo != "" {
		sqlWhere += " AND order_no=?"
		args = append(args, q.OrderNo)
	}
	list := "SELECT " + columns + sqlWhere + " ORDER BY created_at DESC,id DESC"
	items, total, err := storage.PageApplication(ctx, s.db, "SELECT COUNT(*)"+sqlWhere, list, args, q.Limit, q.Offset, func(r storage.Scanner) (p.PaymentOrder, error) {
		o, e := scanOrder(r)
		return o.PaymentOrder, e
	})
	return p.PaymentOrders{Items: items, Total: total}, err
}

func (s *Service) Detail(ctx context.Context, id string) (out p.PaymentDetail, err error) {
	err = storage.Write(ctx, s.db, func(tx *sql.Tx) error {
		o, e := s.get(ctx, tx, id, true)
		if e != nil {
			return e
		}
		out.Order = o.PaymentOrder
		out.Entries, e = storage.List(ctx, tx, `SELECT kind,provider_ref,amount,currency,created_at FROM kit_payment_entries WHERE order_id=? ORDER BY created_at,kind`, []any{id}, func(r storage.Scanner) (v p.PaymentEntry, err error) {
			err = r.Scan(&v.Kind, &v.Reference, &v.Amount, &v.Currency, &v.CreatedAt)
			return
		})
		if e != nil {
			return e
		}
		out.Activity, e = paymentActivity(ctx, tx, id)
		return e
	})
	return
}

func save(ctx context.Context, tx *sql.Tx, o *stored, now int64) error {
	o.UpdatedAt = now
	o.Revision++
	_, err := tx.ExecContext(ctx, `UPDATE kit_payment_orders SET status=?,checkout=?,provider_order=NULLIF(?,''),transaction_ref=?,refund_requested_at=?,refund_id=?,refund_ref=?,updated_at=?,revision=? WHERE id=?`, o.Status, o.Checkout, o.ProviderOrder, o.Transaction, o.RefundRequestedAt, o.RefundID, o.RefundRef, now, o.Revision, o.ID)
	return err
}

func book(ctx context.Context, tx *sql.Tx, o stored, now int64) error {
	kind, ref, amount := "payment", o.Transaction, o.Amount
	if o.Status == Refunded {
		kind, ref, amount = "refund", o.RefundRef, -o.Amount
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO kit_payment_entries(order_id,account_hash,kind,provider_ref,amount,currency,created_at) VALUES(?,?,?,?,?,?,?)`, o.ID, o.account, kind, ref, amount, o.Currency, now)
	return err
}
