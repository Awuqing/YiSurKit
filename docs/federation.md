# 登录与会话管理

[文档目录](README.md) · [部署与回调](#部署与回调) · [账号与设备](#账号与设备) · [二次验证与身份复核](#二次验证与身份复核) · [浏览器与 API](#浏览器与-api) · [验证](#验证)

启用 `federation` 后，登录页提供注册、找回密码和已配置的登录渠道。用户从「个人中心 → 登录安全」管理邮箱、关联账号、验证器、浏览器和会话。站点所有者从「安全与接入 → 统一认证」管理策略、设备和授权应用。

| 希望实现 | 参考 |
| --- | --- |
| 让用户通过 GitHub、飞书、钉钉或企业微信登录 | [第三方账号](providers.md#第三方账号) |
| 让员工使用企业账号登录 | [OIDC 单点登录](providers.md#企业单点登录) · [LDAP 企业目录](providers.md#企业目录) |
| 让其他应用使用 YiSurKit 的登录账号 | [为外部应用提供 SSO](sso.md) |

> 停用模块会隐藏这些入口。已启用验证器的账号无法降级登录，请先完成迁移。

## 部署与回调

保留原管理员和 `YISURKIT_SECRET`。站点密钥用于派生 JWT 和验证器的独立密钥、核对已绑定身份。密钥应和数据库分开备份，丢失或直接替换会影响已有账号。

| 设置 | 环境变量 |
| --- | --- |
| 正式站点 | `YISURKIT_ORIGIN` 填写浏览器实际访问的 HTTPS 来源，只含协议、主机和可选端口。按[渠道回调路径](providers.md#第三方账号)登记完整地址 |
| 短信验证码 | `YISURKIT_SMS_URL`、`YISURKIT_SMS_TOKEN` |
| 安全邮箱 | `YISURKIT_SMTP_ADDR`（隐式 TLS，含端口）、`YISURKIT_SMTP_FROM`。按需成对填写 `YISURKIT_SMTP_USERNAME`、`YISURKIT_SMTP_PASSWORD` |

禁止代理记录验证码、授权回调查询串、Cookie 和认证头。`-local` 会在响应中携带验证码并自动填入，只能用于隔离联调。

## 账号与设备

- 注册须验证手机号或邮箱。手机登录沿用站点既有首次注册规则。账号以字母开头，允许字母、数字、点、下划线和短横线，共 3 至 64 位。密码登录接受账号名、手机号或已验证邮箱。
- 邮箱验证码有效期五分钟，同地址至少间隔一分钟，每个挑战最多五次错误。登录、注册、找回和绑定各自校验用途。绑定还要校验发起验证的用户和会话。个人资料中的联系邮箱可以独立更改，不会替代安全邮箱。成功更换安全邮箱会同步更新联系邮箱并退出其他设备。
- 找回密码仅接受该账号的已验证联系方式。已启用二次验证时仍须输入动态口令或一次性恢复码。首次设置密码请用验证码登录后进入个人中心。密码变更会清除设备信任、撤销旧凭据并退出其他会话。
- 启用验证器时可扫码或手动录入密钥。请离线保存一次性恢复码。动态口令按 30 秒轮换，每个时间片只能使用一次，允许相邻一个时间片的时钟误差。使用恢复码须先通过主认证，成功后解除验证器并退出旧会话，应尽快重新绑定。
- 可信浏览器使用独立 HttpOnly Cookie 和服务端记录标记，信任期 30 天，只抑制该浏览器的地址变更提醒。二次验证照常执行。新设备或未受信任的浏览器变更地址时，会登记登录提醒。启用 `messages` 后还会发送站内信。浏览器列表展示最近 50 项。
### 登录策略

- 并发会话数可设为 1 至 10，支持空闲超时。降低上限会立即清理较早的会话。
- 可按 IP 或 CIDR 设置来源允许和拒绝列表，拒绝优先。保存前确保当前地址仍可访问。
- 密码至少 12 个字符、最多 72 字节。可要求 1 至 4 类字符组合、最多 365 天有效期及最近 5 个密码的复用限制。开启有效期后，无变更记录的老账号须通过验证码更新密码。

### 二次验证与身份复核

个人中心 → 登录安全可选择验证器、已验证安全邮箱或已登记手机号，一次启用一种。使用短信或邮箱作为第二步前，请先设置密码并保管好离线恢复码。短信或邮箱登录、密码找回使用的主渠道若与第二步相同，不会再发送同一渠道的验证码。请改用密码或另一独立主渠道，或使用一次性恢复码。使用恢复码会解除当前二次验证并撤销旧会话。

短信和邮箱是可选的兼容渠道。应按业务风险选择认证方式。对照 [NIST SP 800-63B 第 3.1.3 节](https://pages.nist.gov/800-63-4/sp800-63b.html)，邮箱不能用作该标准下的带外认证，公用电话网短信也有限制。这些选项不构成对相应安全等级的承诺。

1. 绑定前，先在个人中心复核当前身份。用 `POST /v1/session/verification/challenge` 发送 `purpose=setup` 与 `method=email` 或 `sms`，短信要填写已登记手机号。妥善保存返回的恢复码，三分钟内向 `POST /v1/session/factor` 提交 `otp`。停用时使用 `purpose=disable`，向 `DELETE /v1/session/factor` 提交本次验证码。
2. 主认证后如出现 `otp_required`，保留同一客户端和验证 Cookie。使用 `GET /v1/auth/factor` 查看是否需要受保护的短信或邮件挑战。若为验证器，直接输入动态口令。如 `recoveryOnly` 为真，改用其他主渠道或恢复码。其余情况可向 `POST /v1/auth/factor/challenge` 申请验证码，三分钟内携带 `otp` 重新提交主认证。外部授权和目录登录通过 `POST /v1/auth/confirm` 提交。
3. 已登录的浏览器可在个人中心复核身份。已启用验证器时可直接向 `POST /v1/session/verification` 提交 `method=totp` 与当前口令。也可发送 `purpose=verify` 的短信或邮件挑战，再向该接口提交对应 `otp`。复核仅对当前 Cookie 会话生效五分钟，不提升 Bearer 凭据。每个时间片已用的验证器口令不能再次使用。

每次重发二次验证码都会分配独立投递编号，避免渠道将重发误判为重复请求。同一挑战只接受最近一次成功提交给渠道的有效验证码。重发失败时，先前的验证码仍按原时限生效。非本机模式的接口不返回验证码。`TestVerificationSender` 使用内存发送器验证这三项行为。

「统一认证 → 安全策略」的管理员来源列表额外限制站点所有者和主角色为 `admin` 的账号。普通用户受全站列表限制，拒绝规则优先。站点所有者保存策略时必须保留当前来源的访问权，变更对已有会话、JWT 和绑定账号的接口凭据同时生效。

### 登录失败与强制改密

登录名、手机号和安全邮箱共用一个密码失败计数。15 分钟内连续输错 5 次后，暂停该账号的密码登录 15 分钟。锁定期间不会因再次输错而延长，登录页统一提示核对账号和密码。成功完成密码登录或设置新密码后清除计数。锁定期间仍可通过原有已验证渠道登录或找回密码，已启用验证器时仍需二次验证。启用消息中心后，用户会收到一次锁定提醒。来源地址及各登录标识另有频率限制。

站点所有者可在「统一认证 → 密码账号」按姓名、登录名或受限状态筛选，查看上次改密、临时锁定期限和待改密时间。对已有可用验证方式的其他账号执行「强制改密」前，所有者需在五分钟内通过短信或安全邮箱验证码登录。请先确认用户实际可接收验证码。系统只核对本地验证记录与渠道配置，无法确认号码或邮箱当前可达。

确认后会撤销该用户的全部会话、关联令牌和浏览器信任，其他登录渠道也会暂停。用户须从登录页点击「找回密码」，使用原手机号或安全邮箱验证身份并设置不同的新密码。管理员不会获取或代设密码。停用统一认证前需确保待改密账号已完成恢复，否则这些账号仍受限。

管理接口使用 `GET /v1/security/passwords` 查询，支持 `keyword`、`restricted` 和分页。调用 `POST /v1/security/passwords/{id}/reset` 提交列表中的 `revision`。账号已被修改时请重新查询并核对。

## 浏览器与 API

| 操作 | 接口与参数 |
| --- | --- |
| 获取验证码 | 手机用 `POST /v1/auth/sms`。邮箱用 `POST /v1/auth/email`，传入 `email` 和 `purpose`（`register`、`recover` 或 `login`） |
| 注册 | `POST /v1/auth/register` 提交 `account`、`password`、`challengeId`、`code` 和 `phone` 或 `email` 之一 |
| 重置密码 | `POST /v1/auth/recover`，省略注册参数中的 `account` |
| 邮箱验证码登录 | `POST /v1/auth/email/sessions` |

收到 `otp_required` 后按[二次验证](#二次验证与身份复核)继续。

所有方式共用站点会话。浏览器使用 HttpOnly Cookie，写操作发送 `X-CSRF-Token`。当前会话默认八小时，在用户操作时可调用 `POST /v1/session/renew` 续期，从首次登录起最长七天。SDK 会处理会话与 CSRF，浏览器不需要持久保存访问令牌。

| 操作 | 行为 |
| --- | --- |
| `POST /v1/auth/token` | 使用浏览器会话与 CSRF 签发 `accessToken`、`refreshToken` 及各自的 Unix 秒时间戳 `expiresAt`、`refreshExpiresAt`。重新签发会替换本会话原有的一对令牌。 |
| `Authorization: Bearer <accessToken>` | 以独立 API 请求访问已获授权的站点资源，避免同时携带会话 Cookie。JWT 最长 15 分钟，每次还会校验服务端会话、令牌版本和账号状态。 |
| `POST /v1/auth/refresh` | 请求体只携带 `refreshToken`。刷新成功后原有两枚令牌同时失效。客户端应串行刷新并原子替换凭据，重用已消费的刷新令牌将撤销该授权链。 |
| `DELETE /v1/session/tokens` | 撤销当前会话的 API 令牌和对外授权，保留浏览器会话。 |
| `GET /v1/session/devices` | 查询在线设备。`DELETE /v1/session/devices/{id}` 退出指定会话，省略 ID 和末尾斜杠可退出全部设备。 |

### TypeScript 自动续期

以专用的 API 客户端持有完整凭据对。下面的 `origin` 是站点来源，`sessionClient` 是完成登录的客户端。不要输出令牌、放入 URL 或存入不受保护的浏览器持久化存储。

```ts
const pair = await sessionClient.accessToken()
const api = new Client(origin, fetch, undefined, pair)
const session = await api.session()
```

同一客户端的并发请求共享一次刷新，通常在访问凭据到期前一分钟内、下一次请求开始时触发。可传入第五个同步回调接收轮换后的新凭据对。旧刷新凭据不可在其他客户端复用。刷新失败或结果未知时客户端停止使用原凭据，需要重新认证，业务写请求不会自动重放。仅传入访问令牌字符串时仍由调用方管理刷新。普通站点页面继续使用 HttpOnly 会话 Cookie。

## 验证

在 `server` 目录执行

```sh
go test -race ./pkg/federation ./pkg/identity
go test -race ./pkg/platform -run '^TestFederation'
go test -race ./pkg/platform -run '^TestPasswordGuardDatabase$'
```

默认使用独立 SQLite。验证 MySQL 或 PostgreSQL 时，为每组测试分别准备独占空库，使用对应前缀加 `_DRIVER` 和 `_DSN`。测试会建表并写入示例数据。

| 前缀 | 覆盖场景 |
| --- | --- |
| `YISURKIT_FEDERATION_TEST` | `TestFederationDatabase`，登录会话和凭据撤销 |
| `YISURKIT_FACTORS_TEST` | `TestDeliveryFactors`，投递二次验证码和会话内复核。管理员来源限制另见 `TestAdministratorIP` |
| `YISURKIT_GUARD_TEST` | `TestPasswordGuardDatabase`，登录锁定、强制改密和会话撤销 |

### 浏览器验证

将 `YISURKIT_FEDERATION_TEST_WEB` 设为含已构建 `dist` 和 Playwright 的 Web 工程绝对路径，按需设置 `PLAYWRIGHT_CHANNEL`。

```sh
go test ./pkg/platform -count=1 -run '^TestFederationBrowser$'
```

运行 `TestDeliveryFactorBrowser` 时，还需将 `YISURKIT_FACTORS_TEST_SDK` 设为已编译 TypeScript SDK 的 `dist/index.js` 绝对路径。用例访问临时回环服务，模拟外部页面和身份，不会发送真实短信或邮件。企业目录和外部应用分别见[企业登录检查](providers.md#联调检查)和[SSO 检查](sso.md#联调检查)。
