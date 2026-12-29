# 支付管理

[文档目录](README.md) · [收款与退款](#收款与退款) · [配置](#部署配置) · [九个渠道](#各渠道接入条件) · [商户网关](#受信商户网关协议)

启用 `payments` 后进入「业务管理 → 支付管理」。九个渠道默认关闭。接入前先选择账本和渠道，再用测试环境联调。

> 收银台回跳只用于定位订单。入账前由服务端核对渠道结果。

## 已有订单系统的项目

需要完整账本时用 `payment.Open`。已有订单和流水时可沿用原表。

1. 用 `payment.Configure` 创建驱动，核对操作权限和商户指纹，保存业务单号、支付号、退款号与创建时间。
2. 调用 `payment.ExecuteVerified` 完成渠道请求和结果校验，在本地事务中保存渠道单号、凭据和状态。
3. 收到通知后先用 `Provider.Verify` 验签并匹配原单，再主动查单。

## 收款与退款

1. **创建订单。** 服务端确定商品、金额和币种，分配唯一稳定的业务单号。买家不能自行定价。
2. **发起收款。** 返回的 `id` 是本地支付单号。`checkout` 提供收银台链接、扫码链接或小程序参数。付款后等回调或点击「查询渠道状态」。
3. **关闭或退款。** 提交最新 `revision`。已收款订单不能关闭。仅支持原路全额退款，`refunding` 需继续查单。收款和退款使用独立流水键，分别记正、负金额。部分退款、争议、拒付和汇兑差额需单独对账。
4. **处理中断。** 保留原业务单、渠道单号和退款申请号，先查单再重试。相同创建人、商户和交易参数返回原单，切换渠道、商户或修改参数会被拒绝。退款失败先核对商户平台，勿另起退款单。

### 下单参数

| 字段 | 约束 |
| --- | --- |
| `orderNo` | 1–64 位，以字母或数字开头，另可使用 `_.:-` |
| `provider` | [渠道标识](#各渠道接入条件) |
| `subject` | 商品名最多 120 个 UTF-8 字节，个别渠道另有限制 |
| `amount` | 最小货币单位的整数，范围 1–99999999。例如 CNY 1299 表示人民币 12.99 元 |
| `currency` | 仅支持两位小数币种 |

### 订单接口

管理写操作还需 `payments.read`，按站点全局授权。

| 请求 | 所需权限 | 用途 |
| --- | --- | --- |
| `GET /v1/payments/channels` | `payments.read` | 查看九个渠道的可用模式、沙箱标识、币种和关单能力 |
| `PUT /v1/payments/channels/{provider}` | `payments.manage` | 携带最新 `revision`，设置 `paused` 和单笔上限 `maximum`。还需近期登录 |
| `GET /v1/payments/orders` | `payments.read` | 按 `orderNo`、`provider`、`status` 精确筛选，支持 `offset`、`limit` |
| `GET /v1/payments/orders/{id}` | `payments.read` | 订单详情、已确认流水与最近 100 条处理记录 |
| `POST /v1/payments/orders` | `payments.create` | 预留订单并向渠道下单 |
| `POST /v1/payments/orders/{id}/sync` | `payments.sync` | 查单和确认收款，PayPal 会捕获买家已批准的付款 |
| `POST /v1/payments/orders/{id}/close` | `payments.close` | 关闭未支付订单 |
| `POST /v1/payments/orders/{id}/refund` | `payments.refund` | 原路全额退款 |
| `POST /v1/payments/notify/{provider}` | 渠道原生验签或网关验签 | 使用原始请求体，限 1 MiB，不带查询参数 |

### 渠道限额与核对

- 在「支付渠道 → 收款设置」暂停新收款或降低上限。`maximum=2000` 对应 CNY 20.00 或 USD 20.00。新订单与配置变更共享渠道行锁。未注入凭据的渠道始终禁用。
- 暂停后，已生成的收银台仍有效。原单仍可查看、查单、接收通知、关单和退款。
- 在 `#/payments?id=<支付单号>` 查看处理记录、来源、时间和版本。操作审计记录提交情况，最终结果以订单和收支明细为准。验签失败不关联订单，异常记录不保存原始回调或证书。
- 渠道回调按商户和事件编号去重。服务端核对原单、账户、金额、币种和交易标识。网络请求在事务外完成，回调、流水和状态在同一事务中写入。唯一约束防止跨订单复用交易。

## 部署配置

凭据由服务端环境变量注入。不要把密钥写入前端、源码、命令行、调试输出或可下载的配置文件。

- `YISURKIT_PAYMENT_PUBLIC_ORIGIN` 填外部可达的 HTTPS 站点源，不带查询参数。未设置时使用服务的 `Origin`。独立系统的 Stripe 回调路径为 `/v1/payments/notify/stripe`。渠道在后台单独设置回调时使用相同地址。反向代理需保留原始请求体、签名头和完整路径。
- `YISURKIT_PAYMENT_PROVIDERS` 是以渠道标识为键的 JSON 对象。缺省或 `{}` 表示禁用。不同站点应分开配置商户身份、网关密钥和回调地址。
- 每个渠道必填 `mode` 与 `merchantId`。可用 `returnUrl` 指定 HTTPS 买家返回页，默认是本站 `/#/payments`。本地模式须显式设置 `sandbox: true`。
- 用 `currencies` 将币种限定在签约范围内。境内直连仅限 `CNY`，Stripe 和万里汇可选 `CNY USD EUR GBP HKD SGD`，PayPal 排除 `CNY`。实际能力、费率和限额以商户签约为准。
- RSA 私钥为 PKCS#1 或 PKCS#8 PEM，公钥为 PKIX、PKCS#1 或官方证书 PEM，至少 2048 位。JSON 内使用转义换行。上线前核对受信公钥、证书有效期和序列号，按渠道通知同步轮换。HTTP 请求只允许 HTTPS，禁止跟随重定向。

以下示意只列出一项网关配置。占位符需要由部署系统替换。未接入真实商户后端时保留空配置。

```json
{
  "jd_pay": {
    "mode": "gateway",
    "merchantId": "merchant-example",
    "endpoint": "https://gateway.example.invalid/merchant/payments",
    "secret": "<inject-generated-shared-secret>",
    "sandbox": true,
    "currencies": ["CNY"]
  }
}
```

## 各渠道接入条件

直连使用 `mode: "direct"`，京东支付只支持[受信商户网关](#受信商户网关协议)。全部渠道均可选择 `gateway`。`canClose` 为假表示渠道不提供主动关单。离开收银台后仍需查询原单。

### 支付宝

`alipay` · 当面付订单码，`merchantId` 为 seller_id，另配 `appId`、`privateKey`、`publicKey`。

支持沙箱。RSA2 验证原始应答和异步表单，退款申请受理后需稍后查到 `REFUND_SUCCESS` 才记账。

[预下单](https://opendocs.alipay.com/open/05osv0) · [退款查询](https://opendocs.alipay.com/open/02ivbv)

### 微信支付

`wechat_pay` · 普通商户 API v3 Native。另配 `appId`、`serial` 商户证书序列号、`privateKey`、`platformSerial` 微信支付公钥 ID 或平台证书序列号、`publicKey`、`secret` 32 字节 APIv3 密钥。

官方正式端点，回调 RSA 验签后解密。

[Native 下单](https://pay.weixin.qq.com/doc/v3/merchant/4012791877) · [回调解密](https://pay.weixin.qq.com/doc/v3/merchant/4015119334)

### QQ 钱包

`qq_wallet` · 服务商 NATIVE 直连，另配 `appId`、`subMerchantId`、`secret`、`operatorId`、`operatorDigest`、`certificate` 及 `privateKey`。

操作员凭据摘要按官方要求为 32 位十六进制，须与私钥同等保护。创建时另传付款端真实 IPv4 `buyerIp`，仅在下单请求中使用。退款使用双向 TLS，退款查询按原退款号核对。

[统一下单](https://mp.qpay.tenpay.com/buss/wiki/99/1178) · [安全规范](https://mp.qpay.tenpay.cn/buss/wiki/99/1172) · [退款](https://mp.qpay.tenpay.com/buss/wiki/99/1182)

### 银联

`unionpay` · 全渠道 5.1.0 普通商户主扫二维码。按入网参数配置 15 位 `merchantId`、`serial` 商户证书十进制序列号、`privateKey`、预先核验的银联 `publicKey`、六位 `bizType`、两位 `channelType`、`endpoint` 申请二维码完整地址、`queryEndpoint` 和 `refundEndpoint`。

按协议验证 RSA 签名，查原交易响应码确认结果。无主动关单。

[银联二维码支付产品接口规范](https://open.unionpay.com/upload/download/%E4%BA%8C%E7%BB%B4%E7%A0%81%E6%94%AF%E4%BB%98%E4%BA%A7%E5%93%81%E6%8E%A5%E5%8F%A3%E8%A7%84%E8%8C%832.3.pdf)

### 京东支付

`jd_pay` · 仅提供受信商户网关。

商户端按签约产品、SDK 与证书执行京东下单、查询、关单、退款和原生通知验签，再按下节约定通信。仅配置京东商户号不能启用直连。

[京东支付文档中心](https://jpay.jd.com/open?docId=78&navId=2&tenantId=2&topId=15)

### PayPal

`paypal` · Orders v2 CAPTURE，另配 `appId` 客户端 ID、`secret`、`webhookId`。

订阅 `CHECKOUT.ORDER.APPROVED`、`PAYMENT.CAPTURE.COMPLETED` 和 `PAYMENT.CAPTURE.REFUNDED`。批准后由回调或有权限的主动查询完成扣款，资金捕获成功后记账。支持沙箱，无主动关单。创建响应丢失可在 5 小时内通过同步重发相同请求。

[创建](https://developer.paypal.com/api/orders/v2/orders-create) · [捕获](https://developer.paypal.com/api/orders/v2/orders-capture) · [验签](https://developer.paypal.com/api/webhooks/v1/verify-webhook-signature-post)

### 抖音支付

`douyin_pay` · 适用于已开通担保支付 v1 的生活服务自营小程序。`merchantId` 对应 seller_uid，另配 `appId`、`secret` 即 SALT、`webhookSecret` 即通知令牌。

商品名最多 42 个字符。返回的 `checkout` 为含 `order_id`、`order_token` 的 JSON 字符串，需由商户的小程序调用收银台。支持沙箱，订单 15 分钟到期，无主动关单。新交易系统需另用商户网关。

[预下单](https://developer.open-douyin.com/docs/resource/zh-CN/mini-app/develop/server/payment/ecpay/pay-list/pay) · [接入要求](https://developer.open-douyin.com/docs/resource/zh-CN/mini-app/open-capacity/business-monetization/guaranteed-payment/TE) · [退款](https://developer.open-douyin.com/docs/resource/zh-CN/mini-app/develop/server/payment/ecpay/refund-list/refund)

### Stripe

`stripe` · Checkout Session。使用 `merchantId` 即 acct_ 账号、`secret` 服务端密钥、`webhookSecret` 通知端点签名密钥。

订阅 checkout.session 的 completed、async_payment_succeeded、async_payment_failed、expired 及 refund 的 created、updated、failed 事件。支持测试模式。创建响应丢失可在 23 小时内通过同步重发相同请求。

[收银台](https://docs.stripe.com/api/checkout/sessions/create) · [幂等请求](https://docs.stripe.com/api/idempotent_requests) · [验签](https://docs.stripe.com/webhooks/signature)

- 回跳。可同时设置 `returnUrl` 和 `returnOrderParam`。成功和取消时，站点都能通过该查询参数定位原业务单。付款结果以服务端确认为准。
- 待确认。`AwaitingConfirmation` 表示付款页已结束，需隐藏旧链接并继续查询。确认扣款已取消且未收款后才能关闭订单。
- 退款。若创建响应丢失，超过 23 小时后只查询原退款号。

### 万里汇

`worldfirst` · 收银台支付，另配 `appId` 即 Client-ID、`endpoint` 为平台分配的 HTTPS 域名、`privateKey`、`publicKey`、`serial` 和 `platformSerial` 分别为商户及平台密钥版本。

创建时另传真实平台买家编号 `buyerId`。单笔单收款人，使用 GET 跳转，按 payToId 确认和退款，无主动关单。

[收银台接口](https://developers.worldfirst.com/docs/alipay-worldfirst/cashier_payment_zh/api_list) · [签名说明](https://developers.worldfirst.com/docs/alipay-worldfirst/cashier_payment_zh/sign_request_validate_signature)

## 受信商户网关协议

网关由部署方运营并承担原生渠道签名、回调验证和原单幂等。每个配置独立指定 `endpoint`、`merchantId`、至少 32 字节的随机 `secret` 和币种白名单。网关须实现五种操作，包括真实关单能力。端点通过 HTTPS POST 收发 JSON。回调发至请求指定的 `notifyUrl`。

- 请求头包含 `X-Ysp-Time`（Unix 秒）、`X-Ysp-Nonce`（1–64 字符随机数）、`X-Ysp-Signature`、`X-Ysp-Provider`、`X-Ysp-Merchant`、`X-Ysp-Tenant` 和 `X-Ysp-Sandbox`。默认站点的 tenant 是空字符串。应答沿用请求随机数，时间戳使用响应时刻。通知自选新随机数。时间偏差上限 300 秒。
- 签名为 HMAC-SHA256，密钥按 UTF-8 原文使用，输出小写十六进制。按下列顺序以单个 LF 连接全部字段。最后一行是原始请求体或响应体，不另加换行。第二行分别取 `request`、`response`、`notify`。路径使用端点或通知地址的 RequestURI，包含完整部署前缀。

```text
YSP1
<kind>
POST
<path>
<tenant>
<provider>
<merchantId>
<true|false>
<timestamp>
<nonce>
<raw JSON>
```

- 请求体固定字段为 `operation`、`id`、`amount`、`currency`、`subject`、`notifyUrl`、`returnUrl`。可选字段为 `buyerId`、`buyerIp`（仅 QQ 钱包创建时传递）、`providerOrder`、`transaction`、`refundId`、`refundRef`。以商户、渠道和 `id` 唯一标识原单，以 `refundId` 标识退款，重复请求只返回原结果。
- 正常应答为 2xx，包含 `id`、`amount`、`currency`、`status`。创建 `create` 只能返回 `pending` 和 HTTPS `checkout`。查询 `query`、关闭 `close` 返回 `pending`、`closed` 或 `paid`，支付成功必须带真实 `transaction`。退款 `refund` 和查询退款 `query_refund` 必须回传原 `transaction`、`refundId` 和明确状态 `refunding`、`refund_failed` 或 `refunded`。成功退款必须有 `refundRef`。网关请求结果未知时返回非 2xx，不能推测成功。
- 通知体包含 `eventId`、`id`，可附 `providerOrder`、`transaction`、`expected` 和退款的 `refundId`。重复通知须复用 `eventId`。服务端重新向网关查询，只有验签、核对和记账完成后返回 200。未确认时须按相同业务事件重试。

### 商户侧接收端

[merchant.go](../server/pkg/payment/merchant.go) 提供 `payment.OpenMerchant`。部署方在自己的网关应用调用以下接线函数。`db` 是由 `storage.OpenApplication` 创建的商户数据库连接，所有接收实例应共享该数据库。`cfg` 从商户的私密配置加载，与平台上同一渠道的配置保持一致。`cfg.Endpoint` 示例路径为 `/merchant/payments`，`cfg.PublicURL` 填平台 HTTPS 公共基址。`native` 是签约产品对应的处理器。

```go
func mount(mux *http.ServeMux, db *sql.DB, cfg payment.MerchantOptions,
    native payment.MerchantHandler) (*payment.Merchant, error) {
    merchant, err := payment.OpenMerchant(context.Background(), db, cfg, native)
    if err != nil { return nil, err }
    mux.Handle("POST /merchant/payments", merchant)
    return merchant, nil
}
```

接收端校验部署路径、唯一签名头、签约商户、环境、通知路径、回跳地址和操作参数，随后在 `kit_merchant_nonces` 中登记临时随机数摘要。五分钟时间偏差窗口内，同一签名请求重放被拒绝。终止 TLS 的受信代理应原样保留请求路径、签名头和正文。下游处理必须继续按订单及退款编号幂等，因为正常网络重试会使用新的随机数。

接到渠道原生异步通知时，先依照所签产品的官方协议核验原文，再按商户数据库中的映射获取平台订单号和渠道事件编号。对已验证的通知可使用以下发送函数，失败时由商户持久化投递队列重试。

```go
func relay(ctx context.Context, merchant *payment.Merchant, verified payment.Notice) error {
    req, err := merchant.NewNotice(ctx, verified)
    if err != nil { return err }
    client := http.Client{Timeout: 40 * time.Second,
        CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
    }
    response, err := client.Do(req)
    if err != nil { return err }
    defer response.Body.Close()
    if response.StatusCode != http.StatusOK { return payment.ErrRemote }
    return nil
}
```

可运行的完整闭环见 [merchant_test.go](../server/pkg/payment/merchant_test.go) 的 `TestMerchantGatewayAllChannels`。使用回环 TLS，独立验证九个网关渠道的下单、查单、原单去重、未付款通知拒绝、重复通知确认、原路退款及复核、关单和签名请求重放。测试内的 `merchantStub` 仅用于模拟，实际京东支付须由商户实现签约协议处理器。YSP1 接收端不会替商户调用京东原生 SDK。

## 验证范围

在 `server` 目录分别运行 `go test -race ./pkg/payment` 和 `go test ./pkg/platform -run '^TestPayment'`。

| 范围 | 验证方式 |
| --- | --- |
| 默认 | 隔离 SQLite、临时密钥、模拟 HTTP 传输和本机 HTTPS 商户网关 |
| 其他数据库 | 分两次设置 `YISURKIT_PAYMENT_TEST_DRIVER` 和 `YISURKIT_PAYMENT_TEST_DSN`，给两个测试包各提供独立空库，结束后保留 |
| 九渠道网关 | 单独运行时用 `YISURKIT_MERCHANT_TEST_DRIVER` 和 `YISURKIT_MERCHANT_TEST_DSN` 指向第三个空库 |

八个直连驱动使用本地响应验证收款、查询、关单、退款和回调，另覆盖异常签名、重复通知、并发与重试、跨单流水、权限和退款平账。正式收款前，还需在商户环境核验入网、证书、渠道沙箱、收银台和清结算。
