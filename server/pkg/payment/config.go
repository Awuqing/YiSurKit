package payment

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/httpkit"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

type config struct {
	ReturnOrderParam string   `json:"returnOrderParam"`
	ReturnURL        string   `json:"returnUrl"`
	QueryEndpoint    string   `json:"queryEndpoint"`
	RefundEndpoint   string   `json:"refundEndpoint"`
	BizType          string   `json:"bizType"`
	ChannelType      string   `json:"channelType"`
	Mode             string   `json:"mode"`
	MerchantID       string   `json:"merchantId"`
	AppID            string   `json:"appId"`
	Secret           string   `json:"secret"`
	WebhookSecret    string   `json:"webhookSecret"`
	WebhookID        string   `json:"webhookId"`
	PrivateKey       string   `json:"privateKey"`
	PublicKey        string   `json:"publicKey"`
	Serial           string   `json:"serial"`
	PlatformSerial   string   `json:"platformSerial"`
	SubMerchantID    string   `json:"subMerchantId"`
	OperatorID       string   `json:"operatorId"`
	OperatorDigest   string   `json:"operatorDigest"`
	Certificate      string   `json:"certificate"`
	Endpoint         string   `json:"endpoint"`
	Sandbox          bool     `json:"sandbox"`
	Currencies       []string `json:"currencies"`
}

type remote struct {
	cfg                          config
	channel                      p.PaymentChannel
	client                       *http.Client
	now                          func() time.Time
	tenant, notifyURL, returnURL string
	private                      *rsa.PrivateKey
	public                       *rsa.PublicKey
}

func (v *remote) Channel() p.PaymentChannel { return v.channel }
func (v *remote) Account() string {
	// 密钥可轮换。账号、渠道模式、租户或环境变动后，旧订单禁止改用新账号操作。
	return fingerprint(v.tenant, v.channel.Mode, v.cfg.MerchantID, v.cfg.SubMerchantID, v.cfg.AppID, strconv.FormatBool(v.cfg.Sandbox), v.cfg.Endpoint)
}

func origin(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && u.RawPath == "" && !strings.Contains(s, "#")
}

// Configure 解析由部署方提供的渠道配置。空配置保留订单查询功能，并禁用所有渠道。
// publicURL 包含租户前缀，只允许管理员预设的 HTTPS 地址。
func Configure(raw, publicURL, tenant string, clock func() time.Time) ([]Provider, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var cfgs map[string]config
	if httpkit.StrictJSON([]byte(raw), &cfgs) != nil || cfgs == nil {
		return nil, errors.New("支付渠道配置格式错误")
	}
	if len(cfgs) > 0 && !origin(publicURL) {
		return nil, errors.New("启用支付渠道须配置有效的 HTTPS 公网地址")
	}
	if clock == nil {
		clock = time.Now
	}
	base := strings.TrimSuffix(publicURL, "/")
	var providers []Provider
	for key, cfg := range cfgs {
		name := channelName(key)
		if name == "" {
			return nil, errors.New("未知的支付渠道")
		}
		v := &remote{cfg: cfg, channel: p.PaymentChannel{Key: key, Name: name, Mode: cfg.Mode, CanClose: true, Sandbox: cfg.Sandbox}, now: clock, tenant: tenant,
			notifyURL: base + "/v1/payments/notify/" + key, returnURL: base + "/#/payments",
			client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		}
		if cfg.ReturnOrderParam != "" && (key != "stripe" || cfg.Mode != "direct" || cfg.ReturnURL == "" || !orderNumber.MatchString(cfg.ReturnOrderParam)) {
			return nil, errors.New("回跳订单参数仅适用于提供返回页的 Stripe 直连")
		}
		if cfg.ReturnURL != "" {
			if !origin(cfg.ReturnURL) || len(cfg.ReturnURL) > 1024 {
				return nil, fmt.Errorf("%s：返回页必须为受信 HTTPS 地址", name)
			}
			v.returnURL = cfg.ReturnURL
		}
		driver, err := v.configure()
		if err != nil {
			return nil, fmt.Errorf("%s：支付参数或凭据无效", name)
		}
		providers = append(providers, driver)
	}
	return providers, nil
}

func (v *remote) configure() (Provider, error) {
	c := v.cfg
	if !reference.MatchString(c.MerchantID) || c.AppID != "" && !reference.MatchString(c.AppID) {
		return nil, ErrInput
	}
	currencies := gatewayCurrencies()
	if c.Mode == "direct" {
		if c.Endpoint != "" && v.channel.Key != "worldfirst" && v.channel.Key != "unionpay" {
			return nil, ErrInput
		}
		currencies = directCurrencies(v.channel.Key)
	}
	if len(c.Currencies) > 0 {
		for _, currency := range c.Currencies {
			if !slices.Contains(currencies, currency) {
				return nil, ErrInput
			}
		}
		currencies = slices.Clone(c.Currencies)
	}
	v.channel.Currencies = currencies
	if c.Mode == "gateway" {
		if !origin(c.Endpoint) || len(c.Secret) < 32 || strings.TrimSpace(c.Secret) != c.Secret {
			return nil, ErrInput
		}
		return &gateway{v}, nil
	}
	if c.Mode != "direct" || c.AppID == "" && v.channel.Key != "stripe" && v.channel.Key != "unionpay" {
		return nil, ErrInput
	}
	switch v.channel.Key {
	case "alipay":
		if !v.loadKeys() {
			return nil, ErrInput
		}
		return &alipay{v}, nil
	case "wechat_pay":
		if c.Sandbox || !reference.MatchString(c.Serial) || !reference.MatchString(c.PlatformSerial) || len(c.Secret) != 32 || !v.loadKeys() {
			return nil, ErrInput
		}
		return &wechat{v}, nil
	case "unionpay":
		v.channel.CanClose = false
		if !origin(c.Endpoint) || !origin(c.QueryEndpoint) || !origin(c.RefundEndpoint) || !unionDigits(c.MerchantID, 15) || !unionDigits(c.BizType, 6) || !unionDigits(c.ChannelType, 2) || c.Serial == "" || !unionDigits(c.Serial, len(c.Serial)) || !v.loadKeys() {
			return nil, ErrInput
		}
		return &unionpay{v}, nil
	case "qq_wallet":
		return v.qqWallet()
	case "douyin_pay":
		if c.Secret == "" || c.WebhookSecret == "" || len(v.notifyURL) > 256 {
			return nil, ErrInput
		}
		v.channel.CanClose = false
		return &douyin{v}, nil
	case "stripe":
		if !strings.HasPrefix(c.MerchantID, "acct_") || !strings.HasPrefix(c.WebhookSecret, "whsec_") ||
			!strings.HasPrefix(c.Secret, "sk_test_") && !strings.HasPrefix(c.Secret, "sk_live_") ||
			c.Sandbox != strings.HasPrefix(c.Secret, "sk_test_") {
			return nil, ErrInput
		}
		return &stripe{remote: v}, nil
	case "paypal":
		v.channel.CanClose = false
		if c.Secret == "" || !reference.MatchString(c.WebhookID) {
			return nil, ErrInput
		}
		return &paypal{v}, nil
	case "worldfirst":
		v.channel.CanClose = false
		if !origin(c.Endpoint) || !reference.MatchString(c.Serial) || !reference.MatchString(c.PlatformSerial) || !v.loadKeys() {
			return nil, ErrInput
		}
		u, _ := url.Parse(c.Endpoint)
		if u.Path != "" && u.Path != "/" {
			return nil, ErrInput
		}
		return &worldfirst{v}, nil
	default:
		return nil, ErrUnsupported
	}
}

func (v *remote) loadKeys() bool {
	priv, _ := pem.Decode([]byte(v.cfg.PrivateKey))
	pub, _ := pem.Decode([]byte(v.cfg.PublicKey))
	if priv == nil || pub == nil {
		return false
	}
	if parsed, err := x509.ParsePKCS8PrivateKey(priv.Bytes); err == nil {
		v.private, _ = parsed.(*rsa.PrivateKey)
	} else {
		v.private, _ = x509.ParsePKCS1PrivateKey(priv.Bytes)
	}
	if parsed, err := x509.ParsePKIXPublicKey(pub.Bytes); err == nil {
		v.public, _ = parsed.(*rsa.PublicKey)
	} else if cert, err := x509.ParseCertificate(pub.Bytes); err == nil {
		v.public, _ = cert.PublicKey.(*rsa.PublicKey)
	} else {
		v.public, _ = x509.ParsePKCS1PublicKey(pub.Bytes)
	}
	if v.private == nil || v.public == nil || v.private.N.BitLen() < 2048 || v.public.N.BitLen() < 2048 || v.private.PublicKey.Equal(v.public) {
		return false
	}
	v.cfg.PrivateKey, v.cfg.PublicKey = "", ""
	return true
}

func (v *remote) sign(content string) (string, error) {
	hash := sha256.Sum256([]byte(content))
	b, e := rsa.SignPKCS1v15(rand.Reader, v.private, crypto.SHA256, hash[:])
	if e != nil {
		return "", ErrUnverified
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

func (v *remote) valid(content, signature string) bool {
	b, e := base64.StdEncoding.DecodeString(signature)
	h := sha256.Sum256([]byte(content))
	return e == nil && rsa.VerifyPKCS1v15(v.public, crypto.SHA256, h[:], b) == nil
}

func (v *remote) fresh(stamp string) bool {
	t, e := strconv.ParseInt(stamp, 10, 64)
	now := v.now().Unix()
	return e == nil && t >= now-300 && t <= now+300
}

func mac(secret, content string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(content))
	return hex.EncodeToString(h.Sum(nil))
}

func (v *remote) send(ctx context.Context, method, address string, h http.Header, body string) ([]byte, http.Header, error) {
	req, e := http.NewRequestWithContext(ctx, method, address, strings.NewReader(body))
	if e != nil {
		return nil, nil, ErrRemote
	}
	req.Header = h
	resp, e := v.client.Do(req)
	if e != nil {
		return nil, nil, ErrRemote
	}
	defer resp.Body.Close()
	data, e := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if e != nil || len(data) > 1<<20 || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, ErrRemote
	}
	return data, resp.Header, nil
}

// 所有调用方传入的都是 JSON 原始字符串、整数、切片或明确的结构体。
func payload(obj any) string {
	b, err := json.Marshal(obj)
	if err != nil {
		return ""
	}
	return string(b)
}
