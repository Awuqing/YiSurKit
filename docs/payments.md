# 支付管理

独立服务启用 `payments` 模块后，在「业务管理 → 支付管理」查看渠道、按业务单号查单、收款和原路全额退款。初始九个渠道全部关闭。系统不会用模拟成功、浏览器跳转或后台人工改状态代替渠道查单。

## 已有订单系统的项目

已有订单和财务流水的项目可通过 `payment.Configure` 生成驱动，调用 `payment.ExecuteVerified` 复用渠道请求和结果校验，无需创建另一套支付表。调用前需自行核对操作权限和原商户指纹，并持久化业务单号、支付号、退款号和创建时间。调用后将渠道单号、收款或退款凭据及状态写入本地事务。通知先用 `Provider.Verify` 验签并匹配原单，再主动查询。需要完整账本的项目直接使用 `payment.Open`。

Stripe 直连可在指定 `returnUrl` 的同时配置 `returnOrderParam`，成功和取消时都会把原业务单号作为该查询参数带回站点。回跳只用于定位记录。`AwaitingConfirmation` 表示付款页已结束、扣款结果仍需确认，应隐藏旧链接并继续查询。只有确认扣款已取消且未收款时才按关闭处理。超出 23 小时的重试期限时，创建响应丢失的退款只查原退款号。

## 收款与退款

1. 先分配全局唯一、稳定的业务单号。由服务端确定商品、金额和币种，再用具有创建权限的账号调用 SDK。该后台接口不能直接开放给买家自行定价。
2. `POST /v1/payments/orders` 接收 `orderNo`、`provider`、`subject`、`amount`、`currency`。业务单号 1–64 位，以字母或数字开头，可使用 `_.:-`。商品名称最多 120 个 UTF-8 字节。金额是 1–99999999 的整数，表示最小货币单位。当前仅支持两位小数货币，例如 CNY 1299 表示人民币 12.99 元。接口和账本不使用浮点金额。
3. 返回的 `id` 是本地支付单号。待支付订单的 `checkout` 为收银台链接、扫码链接或抖音专用参数。付款后通过回调或「查询渠道状态」核对。收银台跳转不触发入账。
4. 关闭和退款都要提交最新的 `revision`。金额固定为原订单全额。支付与退款各有一个独立的流水唯一键。原单收款为正，退款为负。退款受理可能处于 `refunding`，需要再次查询。其他金额、部分退款、争议、拒付和境外汇兑差额需另行对账，不能用后台全额退款代替。
5. 网络中断时保留原业务单、渠道订单号和退款申请号。按原单查询后再决定是否重试。相同创建人、商户、业务单号、买家编号、名称、金额和币种的重复创建会返回原单。渠道切换、商户变动或原单参数冲突会拒绝。已确认收款的订单不允许关单。退款失败先查商户平台，禁止另起退款单规避原单校验。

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

在「支付渠道 → 收款设置」暂停某渠道或降低上限。每个币种各自按最小单位应用同一数值，`maximum=2000` 表示 CNY 20.00 或 USD 20.00。新订单与配置变更共享渠道行锁。暂停不撤销已生成的收银台，仍允许读取相同业务单和处理原单查单、通知、关单、退款。未注入凭据的渠道始终禁用。

`#/payments?id=<支付单号>` 可打开详情。处理记录按提交、已更新、状态未变、校验失败和未确认分类，注明操作来源、时间和对应版本。无法验签的通知不写入具体订单。渠道返回异常时，失败信息按可用性尽力登记，不保存原始回调内容或证书。已提交和未确认均不表示到账。

所有管理写操作还需 `payments.read`。操作权限按站点全局授权。后台创建、查询、关单和退款请求在预留事务中写入操作审计，审计记录的是操作提交情况，最终财务结果以订单和收支明细为准。渠道回调按商户和事件编号去重，验签后由服务端主动查单，校验原单、账户、金额、币种和交易标识。同一事务锁定订单，写入回调记录、流水和状态。唯一约束阻止同一渠道交易被用于多笔订单。外部网络请求在数据库事务外执行。

## 部署配置

凭据由服务端环境变量注入。不要把密钥写入前端、源码、命令行、调试输出或可下载的配置文件。

- `YISURKIT_PAYMENT_PUBLIC_ORIGIN` 填外部可达的 HTTPS 站点源，不带查询参数。未设置时使用服务的 `Origin`。独立系统的 Stripe 回调路径为 `/v1/payments/notify/stripe`。渠道在后台单独设置回调时使用相同地址。反向代理需保留原始请求体、签名头和完整路径。
- `YISURKIT_PAYMENT_PROVIDERS` 是以渠道标识为键的 JSON 对象。缺省或 `{}` 表示禁用。不同站点应分开配置商户身份、网关密钥和回调地址。
- 每个渠道都要指定 `mode`、`merchantId`。可选 `returnUrl` 指定外部 HTTPS 买家返回页，默认回到当前站点的 `/#/payments` 管理页。可用 `currencies` 将币种收窄到商户合同范围。境内直连只允许 `CNY`。Stripe 和万里汇的候选币种为 `CNY USD EUR GBP HKD SGD`，PayPal 排除 CNY。实际可收币种、费率、上下限以签约能力为准。平台本地模式只接受明确 `sandbox: true` 的配置。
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

直连使用 `mode: "direct"`。所有渠道也可使用下节的 `gateway` 方式。直连遇到渠道不提供主动关单时，`canClose` 为假。不要将客户端离开收银台视为已关单。

| 渠道 | 配置和使用边界 |
| --- | --- |
| 支付宝 `alipay` | 当面付订单码，`merchantId` 为 seller_id，另配 `appId`、`privateKey`、`publicKey`。支持沙箱。RSA2 验证原始应答和异步表单，退款申请受理后需稍后查到 `REFUND_SUCCESS` 才记账。[预下单](https://opendocs.alipay.com/open/05osv0)和[退款查询](https://opendocs.alipay.com/open/02ivbv) |
| 微信支付 `wechat_pay` | 普通商户 API v3 Native。另配 `appId`、`serial` 商户证书序列号、`privateKey`、`platformSerial` 微信支付公钥 ID 或平台证书序列号、`publicKey`、`secret` 32 字节 APIv3 密钥。官方正式端点，回调 RSA 验签后解密。[Native 下单](https://pay.weixin.qq.com/doc/v3/merchant/4012791877)和[回调解密](https://pay.weixin.qq.com/doc/v3/merchant/4015119334) |
| QQ 钱包 `qq_wallet` | 服务商 NATIVE 直连，另配 `appId`、`subMerchantId`、`secret`、`operatorId`、`operatorDigest`、`certificate` 及 `privateKey`。操作员凭据摘要按官方要求为 32 位十六进制，须与私钥同等保护。创建时另传付款端真实 IPv4 `buyerIp`，仅在下单请求中使用。退款使用双向 TLS，退款查询按原退款号核对。[统一下单](https://mp.qpay.tenpay.com/buss/wiki/99/1178)、[安全规范](https://mp.qpay.tenpay.cn/buss/wiki/99/1172)和[退款](https://mp.qpay.tenpay.com/buss/wiki/99/1182) |
| 银联 `unionpay` | 全渠道 5.1.0 普通商户主扫二维码。按入网参数配置 15 位 `merchantId`、`serial` 商户证书十进制序列号、`privateKey`、预先核验的银联 `publicKey`、六位 `bizType`、两位 `channelType`、`endpoint` 申请二维码完整地址、`queryEndpoint` 和 `refundEndpoint`。按协议验证 RSA 签名，查原交易响应码确认结果。无主动关单。[银联二维码支付产品接口规范](https://open.unionpay.com/upload/download/%E4%BA%8C%E7%BB%B4%E7%A0%81%E6%94%AF%E4%BB%98%E4%BA%A7%E5%93%81%E6%8E%A5%E5%8F%A3%E8%A7%84%E8%8C%832.3.pdf) |
| 京东支付 `jd_pay` | 仅提供受信商户网关。商户端按签约产品、SDK 与证书执行京东下单、查询、关单、退款和原生通知验签，再按下节约定通信。仅配置京东商户号不能启用直连。[京东支付文档中心](https://jpay.jd.com/open?docId=78&navId=2&tenantId=2&topId=15) |
| PayPal `paypal` | Orders v2 CAPTURE，另配 `appId` 客户端 ID、`secret`、`webhookId`。订阅 `CHECKOUT.ORDER.APPROVED`、`PAYMENT.CAPTURE.COMPLETED` 和 `PAYMENT.CAPTURE.REFUNDED`。批准后由回调或有权限的主动查询完成扣款，资金捕获成功后记账。支持沙箱，无主动关单。创建响应丢失可在 5 小时内通过同步重发相同请求。[创建](https://developer.paypal.com/api/orders/v2/orders-create)、[捕获](https://developer.paypal.com/api/orders/v2/orders-capture)和[验签](https://developer.paypal.com/api/webhooks/v1/verify-webhook-signature-post) |
| 抖音支付 `douyin_pay` | 适用于已开通担保支付 v1 的生活服务自营小程序。`merchantId` 对应 seller_uid，另配 `appId`、`secret` 即 SALT、`webhookSecret` 即通知令牌。商品名最多 42 个字符。返回的 `checkout` 为含 `order_id`、`order_token` 的 JSON 字符串，需由商户的小程序调用收银台。支持沙箱，订单 15 分钟到期，无主动关单。新交易系统需另用商户网关。[预下单](https://developer.open-douyin.com/docs/resource/zh-CN/mini-app/develop/server/payment/ecpay/pay-list/pay)、[接入要求](https://developer.open-douyin.com/docs/resource/zh-CN/mini-app/open-capacity/business-monetization/guaranteed-payment/TE)和[退款](https://developer.open-douyin.com/docs/resource/zh-CN/mini-app/develop/server/payment/ecpay/refund-list/refund) |
| Stripe `stripe` | Checkout Session。使用 `merchantId` 即 acct_ 账号、`secret` 服务端密钥、`webhookSecret` 通知端点签名密钥。订阅 checkout.session 的 completed、async_payment_succeeded、async_payment_failed、expired 及 refund 的 created、updated、failed 事件。支持测试模式。创建响应丢失可在 23 小时内通过同步重发相同请求。[收银台](https://docs.stripe.com/api/checkout/sessions/create)、[幂等请求](https://docs.stripe.com/api/idempotent_requests)和[验签](https://docs.stripe.com/webhooks/signature) |
| 万里汇 `worldfirst` | 收银台支付，另配 `appId` 即 Client-ID、`endpoint` 为平台分配的 HTTPS 域名、`privateKey`、`publicKey`、`serial` 和 `platformSerial` 分别为商户及平台密钥版本。创建时另传真实平台买家编号 `buyerId`。单笔单收款人，使用 GET 跳转，按 payToId 确认和退款，无主动关单。[收银台接口](https://developers.worldfirst.com/docs/alipay-worldfirst/cashier_payment_zh/api_list)和[签名说明](https://developers.worldfirst.com/docs/alipay-worldfirst/cashier_payment_zh/sign_request_validate_signature) |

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

在 server 目录执行 `go test -race ./pkg/payment` 和 `go test ./pkg/platform -run '^TestPayment'`。测试使用隔离 SQLite、内存生成密钥、替代 HTTP 传输和本地 HTTPS 模拟商户网关。需要验证其他数据库时分两次分别设置 `YISURKIT_PAYMENT_TEST_DRIVER` 和 `YISURKIT_PAYMENT_TEST_DSN`，给两个测试包各提供独立空库。测试不会清空数据库。单独运行的九渠道网关联调用例可另设 `YISURKIT_MERCHANT_TEST_DRIVER` 与 `YISURKIT_MERCHANT_TEST_DSN` 指向第三个独立空库。

八个直连驱动分别用本地响应覆盖下单、查单、允许的关单或明确拒绝、退款、退款查询和回调。另有签名错误、重复签名头、重复通知、双实例并发处理同一网关随机数、并发创建、断线重试、跨订单复用流水、权限和退款平账用例。真实商户入网、证书链、支付机构沙箱、收银台和清结算未在本地测试中验证。正式收款前由各商户以其签约产品和沙箱完成验收。
