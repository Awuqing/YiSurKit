// Package payment 将支付渠道协议、订单状态机与本地收支明细分开。
// 第三方回调只能触发查单，不能直接改变金额或产生入账记录。
package payment

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

var (
	ErrInput       = errors.New("订单号、标题、金额或币种不正确")
	ErrUnavailable = errors.New("未配置此支付渠道或当前商户与订单不匹配")
	ErrConflict    = errors.New("订单号、流水号或订单状态冲突，请重新查询")
	ErrUnsupported = errors.New("该支付渠道不支持此操作")
	ErrUnverified  = errors.New("支付渠道的签名或订单信息校验失败")
	ErrRemote      = errors.New("渠道未确认结果，请通过原订单查询，勿更换订单号")
)

// MaxAmount 是统一支付单的单笔上限，单位为币种最小单位。
const MaxAmount = 99999999

type Operation string

const (
	Create      Operation = "create"
	Query       Operation = "query"
	Close       Operation = "close"
	Refund      Operation = "refund"
	QueryRefund Operation = "query_refund"

	Creating     = "creating"
	Pending      = "pending"
	Closing      = "closing"
	Closed       = "closed"
	Paid         = "paid"
	Refunding    = "refunding"
	Refunded     = "refunded"
	RefundFailed = "refund_failed"
)

// Provider 必须使用传入的 ID、RefundID 作为稳定商户单号，并校验查询结果所属商户。
// Execute 的金额均为最小货币单位。Query 和 QueryRefund 必须返回渠道的真实金额。
type Provider interface {
	Channel() p.PaymentChannel
	Account() string
	Execute(context.Context, Operation, p.PaymentOrder) (Result, error)
	Verify(context.Context, http.Header, []byte) (Notice, error)
}

// Result 中的 ProviderOrder 是渠道订单号，Transaction 是实际扣款流水号。
type Result struct {
	// 已提交扣款、等待确认时，旧收银台不能继续展示。
	AwaitingConfirmation bool   `json:"-"`
	ID                   string `json:"id"`
	Amount               int64  `json:"amount"`
	Currency             string `json:"currency"`
	Status               string `json:"status"`
	Checkout             string `json:"checkout,omitempty"`
	ProviderOrder        string `json:"providerOrder,omitempty"`
	Transaction          string `json:"transaction,omitempty"`
	RefundID             string `json:"refundId,omitempty"`
	RefundRef            string `json:"refundRef,omitempty"`
}

// Notice 只保存回调定位所需的数据，不持久化原始报文、用户或签名信息。
type Notice struct {
	EventID       string `json:"eventId"`
	ID            string `json:"id"`
	ProviderOrder string `json:"providerOrder,omitempty"`
	RefundID      string `json:"refundId,omitempty"`
	Transaction   string `json:"transaction,omitempty"`
	Expected      string `json:"expected,omitempty"`
}

var channels = []struct{ key, name string }{
	{"alipay", "支付宝"}, {"wechat_pay", "微信支付"}, {"qq_wallet", "QQ 钱包"},
	{"unionpay", "银联"}, {"jd_pay", "京东支付"}, {"paypal", "PayPal"},
	{"douyin_pay", "抖音支付"}, {"stripe", "Stripe"}, {"worldfirst", "万里汇"},
}
var (
	orderNumber = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,63}$")
	reference   = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_./:+-]{0,191}$")
	paymentID   = regexp.MustCompile("^P[0-9a-f]{30}$")
)

func channelName(key string) string {
	for _, c := range channels {
		if c.key == key {
			return c.name
		}
	}
	return ""
}

func newID() (string, error) {
	b := make([]byte, 15)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "P" + hex.EncodeToString(b), nil
}

func fingerprint(fields ...string) string {
	h := sha256.Sum256([]byte(strings.Join(fields, "\x00")))
	return hex.EncodeToString(h[:])
}

func validInput(in p.NewPayment, channel p.PaymentChannel) bool {
	if in.Provider == "qq_wallet" && (channel.Mode == "direct" || in.BuyerIP != "") {
		ip, err := netip.ParseAddr(in.BuyerIP)
		if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() {
			return false
		}
	}
	if channel.Mode == "direct" && in.Provider == "douyin_pay" && utf8.RuneCountInString(in.Subject) > 42 {
		return false
	}
	return (in.BuyerID == "" && in.Provider != "worldfirst" || orderNumber.MatchString(in.BuyerID)) && orderNumber.MatchString(in.OrderNo) && in.Amount > 0 && in.Amount <= MaxAmount &&
		slices.Contains(channel.Currencies, in.Currency) && in.Subject != "" &&
		strings.TrimSpace(in.Subject) == in.Subject && len(in.Subject) <= 120 &&
		utf8.ValidString(in.Subject) && strings.IndexFunc(in.Subject, unicode.IsControl) < 0
}

// 签名、时间和密钥标识等字段只能出现一次，避免两端对重复请求头的取值不一致。
func signedHeaders(h http.Header, keys ...string) bool {
	for _, key := range keys {
		if values := h.Values(key); len(values) != 1 || values[0] == "" {
			return false
		}
	}
	return true
}

func validCheckout(s string) bool {
	if s == "" {
		return true
	}
	u, err := url.Parse(s)
	return len(s) <= 4096 && err == nil && u.Hostname() != "" && u.User == nil &&
		(u.Scheme == "https" || u.Scheme == "weixin" && u.Host == "wxpay" && u.Path == "/bizpayurl")
}

func decimal(amount int64) string {
	return strconv.FormatInt(amount/100, 10) + "." + strconv.FormatInt(amount%100+100, 10)[1:]
}

// 只支持明确约定的两位小数货币，拒绝指数、符号、舍入或浮点运算。
func minor(s string) int64 {
	n, f, has := strings.Cut(s, ".")
	if n == "" || len(n) > 9 || has && (f == "" || len(f) > 2) || strings.Trim(n+f, "0123456789") != "" {
		return -1
	}
	v, err := strconv.ParseInt(n+(f + "00")[:2], 10, 64)
	if err != nil {
		return -1
	}
	return v
}

func outcome(o p.PaymentOrder, state string) Result {
	return Result{ID: o.ID, Amount: o.Amount, Currency: o.Currency, Status: state, ProviderOrder: o.ProviderOrder, Transaction: o.Transaction, RefundID: o.RefundID, RefundRef: o.RefundRef}
}
