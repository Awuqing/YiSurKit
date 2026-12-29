package payment

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/cluster"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

const paymentOperations = `CREATE TABLE kit_payment_limits(
 provider VARCHAR(32) NOT NULL PRIMARY KEY, paused INTEGER NOT NULL, maximum BIGINT NOT NULL,
 revision BIGINT NOT NULL, CHECK(maximum BETWEEN 1 AND 99999999)
){{options}};
INSERT INTO kit_payment_limits(provider,paused,maximum,revision) VALUES
 ('alipay',0,99999999,1),('wechat_pay',0,99999999,1),('qq_wallet',0,99999999,1),
 ('unionpay',0,99999999,1),('jd_pay',0,99999999,1),('paypal',0,99999999,1),
 ('douyin_pay',0,99999999,1),('stripe',0,99999999,1),('worldfirst',0,99999999,1);
CREATE TABLE kit_payment_activity(
 order_id VARCHAR(32) NOT NULL, step_no BIGINT NOT NULL, operation_name VARCHAR(32) NOT NULL,
 source_kind VARCHAR(16) NOT NULL, status VARCHAR(24) NOT NULL, result_code VARCHAR(24) NOT NULL,
 revision BIGINT NOT NULL, created_at BIGINT NOT NULL, trace_id VARCHAR(32) NOT NULL,
 PRIMARY KEY(order_id,step_no),FOREIGN KEY(order_id) REFERENCES kit_payment_orders(id)
){{options}};`

var ErrLimited = errors.New("该渠道已暂停收款或超过单笔上限")

func gatewayCurrencies() []string { return []string{"CNY", "USD", "EUR", "GBP", "HKD", "SGD"} }
func directCurrencies(key string) []string {
	switch key {
	case "alipay", "wechat_pay", "qq_wallet", "douyin_pay", "unionpay":
		return []string{"CNY"}
	case "paypal":
		return gatewayCurrencies()[1:]
	case "stripe", "worldfirst":
		return gatewayCurrencies()
	default:
		return []string{}
	}
}

// 只返回字段名和能力，不从当前配置复制凭据、端点、回跳地址或任何字段值。
func describeChannel(v *p.PaymentChannel) {
	fields := map[string]string{
		"alipay":     "appId privateKey publicKey",
		"wechat_pay": "appId serial privateKey platformSerial publicKey secret",
		"qq_wallet":  "appId subMerchantId secret operatorId operatorDigest certificate privateKey",
		"unionpay":   "serial privateKey publicKey bizType channelType endpoint queryEndpoint refundEndpoint",
		"paypal":     "appId secret webhookId",
		"douyin_pay": "appId secret webhookSecret",
		"stripe":     "secret webhookSecret",
		"worldfirst": "appId endpoint privateKey publicKey serial platformSerial",
	}
	v.DirectFields = []string{}
	v.DirectCurrencies = directCurrencies(v.Key)
	if keys := fields[v.Key]; keys != "" {
		v.DirectFields = append([]string{"merchantId"}, strings.Fields(keys)...)
		v.DirectClose = v.Key == "alipay" || v.Key == "wechat_pay" || v.Key == "qq_wallet" || v.Key == "stripe"
		v.DirectSandbox = v.Key != "wechat_pay" && v.Key != "qq_wallet"
	}
	v.NotifyPath = "/v1/payments/notify/" + v.Key
}

// Catalog 返回可展示的配置与共享收款策略，缺少数据库策略时禁止把渠道视为可收款。
func (s *Service) Catalog(ctx context.Context, basePath string) (p.PaymentChannels, error) {
	type row struct {
		provider string
		limit    p.PaymentLimit
	}
	limits, err := storage.List(ctx, s.db, "SELECT provider,paused,maximum,revision FROM kit_payment_limits", nil, func(r storage.Scanner) (v row, e error) {
		e = r.Scan(&v.provider, &v.limit.Paused, &v.limit.Maximum, &v.limit.Revision)
		return
	})
	if err != nil {
		return p.PaymentChannels{}, err
	}
	out := s.Channels()
	for index := range out.Items {
		v := &out.Items[index]
		v.NotifyPath = basePath + v.NotifyPath
		for _, r := range limits {
			if v.Key == r.provider {
				v.Limit = r.limit
				break
			}
		}
		if v.Limit.Revision == 0 {
			return p.PaymentChannels{}, ErrUnavailable
		}
	}
	return out, nil
}

// SaveLimit 只控制新订单。关单、回调、查单和原路退款不受暂停或上限下调影响。
func (s *Service) SaveLimit(ctx context.Context, tx *sql.Tx, provider string, in p.PaymentLimit) (p.PaymentLimit, error) {
	if tx == nil || channelName(provider) == "" || in.Revision < 1 || in.Maximum < 1 || in.Maximum > MaxAmount {
		return p.PaymentLimit{}, ErrInput
	}
	res, err := tx.ExecContext(ctx, "UPDATE kit_payment_limits SET paused=?,maximum=?,revision=revision+1 WHERE provider=? AND revision=?", in.Paused, in.Maximum, provider, in.Revision)
	if err != nil {
		return p.PaymentLimit{}, err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return p.PaymentLimit{}, err
	}
	if count != 1 {
		return p.PaymentLimit{}, ErrConflict
	}
	in.Revision++
	return in, nil
}

func (s *Service) recordActivity(ctx context.Context, tx *sql.Tx, o stored, op Operation, notification bool, result string, at int64) error {
	// 必须持有对应订单行锁。只登记归一化状态，避免回调密文、凭据和第三方错误出现在查询结果。
	var next int64
	if err := tx.QueryRowContext(ctx, "SELECT step_no FROM kit_payment_activity WHERE order_id=? ORDER BY step_no DESC LIMIT 1"+s.lock, o.ID).Scan(&next); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	next++
	trace := ""
	if parent := cluster.Headers(ctx).Get("Traceparent"); len(parent) == 55 {
		trace = parent[3:35]
	}
	source := "operator"
	if notification {
		source = "notification"
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO kit_payment_activity(order_id,step_no,operation_name,source_kind,status,result_code,revision,created_at,trace_id)
 VALUES(?,?,?,?,?,?,?,?,?)`, o.ID, next, string(op), source, o.Status, result, o.Revision, at, trace)
	return err
}

func paymentActivity(ctx context.Context, tx *sql.Tx, id string) ([]p.PaymentActivity, error) {
	return storage.List(ctx, tx, `SELECT step_no,operation_name,source_kind,status,result_code,revision,created_at,trace_id
 FROM kit_payment_activity WHERE order_id=? ORDER BY step_no DESC LIMIT 100`, []any{id}, func(r storage.Scanner) (v p.PaymentActivity, e error) {
		e = r.Scan(&v.Number, &v.Operation, &v.Source, &v.Status, &v.Result, &v.Revision, &v.CreatedAt, &v.TraceID)
		return
	})
}
