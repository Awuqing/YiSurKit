# 统一认证与外部应用接入

系统工程启用 `federation` 模块后，登录页提供账号注册、找回密码和已配置的登录渠道。个人中心的“登录安全”管理安全邮箱、关联账号、验证器、浏览器和会话。站点所有者在“安全与接入 → 统一认证”管理授权应用、在线设备和登录策略。停用模块会隐藏这些入口，已启用验证器的账号会拒绝降级登录，请先妥善完成迁移。

## 部署与回调

保留原有的 `YISURKIT_SECRET` 和管理员配置。站点密钥用于派生 JWT 和验证器的独立密钥，也用于核对已绑定身份。备份时与数据库分开保管，丢失或直接替换会影响既有账号。正式站点通过 `YISURKIT_ORIGIN` 指定浏览器实际访问的 HTTPS 来源，只填写协议、主机和可选端口。禁止在代理访问日志中记录验证码、授权回调查询串、Cookie 和认证头。

短信验证码使用 `YISURKIT_SMS_URL`、`YISURKIT_SMS_TOKEN`。安全邮箱功能需配置 `YISURKIT_SMTP_ADDR`、`YISURKIT_SMTP_FROM` 和按需成对填写的 `YISURKIT_SMTP_USERNAME`、`YISURKIT_SMTP_PASSWORD`。邮件连接使用隐式 TLS，服务地址须带端口。`-local` 只用于隔离联调，验证码由响应携带并自动填入，绝不能在公开站点启用。

渠道变量均加 `YISURKIT_` 前缀。整组留空会隐藏该渠道，填写不全时拒绝启动。将下面的回调路径拼接到站点来源，在相应开放平台登记完整地址。请按实际应用类型配置身份读取权限和可见范围。

| 登录渠道 | 环境变量后缀 | 回调路径 | 绑定标识 |
| --- | --- | --- | --- |
| [GitHub OAuth Apps](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/authorizing-oauth-apps) | `OAUTH_GITHUB_ID` 和 `OAUTH_GITHUB_SECRET` | `/v1/auth/providers/github/callback` | GitHub 用户 ID |
| [飞书自建应用](https://open.feishu.cn/document/common-capabilities/sso/api/obtain-oauth-code) | `OAUTH_FEISHU_ID` 和 `OAUTH_FEISHU_SECRET` | `/v1/auth/providers/feishu/callback` | `open_id` |
| [钉钉应用](https://open.dingtalk.com/document/development/obtain-identity-credentials) | `OAUTH_DINGTALK_ID` 和 `OAUTH_DINGTALK_SECRET` | `/v1/auth/providers/dingtalk/callback` | `unionId` |
| [OpenID Connect](https://openid.net/specs/openid-connect-core-1_0.html#IDTokenValidation) | `OIDC_ISSUER`、`OIDC_ID` 和 `OIDC_SECRET` | `/v1/auth/providers/oidc/callback` | 发行者、客户端 ID 与 `sub` |
| 企业微信自建应用 | `OAUTH_WECOM_ID` 填企业 ID，另填 `OAUTH_WECOM_AGENT_ID` 和 `OAUTH_WECOM_SECRET` | `/v1/auth/providers/wecom/callback` | 内部成员 `userid` |

先用手机或已验证邮箱的验证码登录，在五分钟内绑定外部账号。回调须来自发起授权的浏览器。绑定使用渠道、应用与成员标识组合的摘要，姓名和邮箱相同的账号不会自动合并。未绑定的第三方账号须先通过本地身份验证。解绑会退出该渠道建立的会话，并使相应 API 与外部应用令牌失效。GitHub 和飞书使用 S256 PKCE，钉钉回调读取 `authCode`。企业微信只处理内部成员，正式接入前请向企业管理员核实网页登录授权、回调域与自建应用权限。

### 企业单点登录

站点可配置一个通用 OIDC 身份源。`YISURKIT_OIDC_ISSUER` 填写完整 HTTPS 发行者地址，区分路径和末尾斜线。客户端需支持授权码、S256 PKCE、`openid` 范围，以及 `client_secret_basic` 或 `client_secret_post`。将回调以完整 URL 登记为 Web 应用的固定回调。首次发起登录时下载发现文档，缓存一小时。服务器只访问发行者所在的 HTTPS 来源。如果授权、令牌或公钥集使用其他域名，逐一填入 `YISURKIT_OIDC_EXTRA_ORIGINS`，用英文逗号分隔，每项只含 HTTPS 来源及可选端口。端点不允许查询串、片段、内嵌凭据或 HTTP 重定向。

服务端检查浏览器状态、一次性票据、签名、发行者、受众、授权方、时间、`nonce` 和可选的 `at_hash`，签名算法限 RS256、PS256、ES256。只使用验证后的稳定标识绑定已有账号，不依据姓名或邮箱创建、合并账号。私有证书链可用 `YISURKIT_OIDC_CA_PEM` 指定，仅对该身份源生效，替代系统根证书集合。

### 企业目录

企业目录独立启用。服务端仅使用 [TLS 保护的 LDAP 绑定](https://www.rfc-editor.org/rfc/rfc4513.html)，最低 TLS 1.2，核对服务器证书和主机名。要求企业客户端与本站之间也全程使用 HTTPS。代理、应用日志和诊断工具不得记录目录登录或绑定的请求体。

| 环境变量 | 部署方式 |
| --- | --- |
| `YISURKIT_LDAP_URL` | `ldaps://directory.example.org:636`，端口省略时为 636。地址中不携带账号、密码或路径。 |
| `YISURKIT_LDAP_BASE_DN` | 限定允许登录的用户目录，例如 `ou=people,dc=example,dc=org`。 |
| `YISURKIT_LDAP_BIND_DN`、`YISURKIT_LDAP_BIND_PASSWORD` | 可选，只读查询账号和密码必须成对配置。由部署环境注入。 |
| `YISURKIT_LDAP_LOGIN_ATTR` | 默认 `uid`。使用查询账号时还可选 `sAMAccountName` 或 `userPrincipalName`。 |
| `YISURKIT_LDAP_SUBJECT_ATTR` | 默认 `entryUUID`。Active Directory 一般选 16 字节的 `objectGUID`。 |
| `YISURKIT_LDAP_CA_PEM` | 可选的私有 CA 证书链，仅用于目录 TLS 连接，替代系统根证书集合。 |

不使用查询账号时，目录必须支持以 `uid=登录名,基础DN` 直接绑定。使用查询账号时，服务端先在指定子树内按固定属性精确查找，限定一个结果，再以用户 DN 和提交的密码绑定。两种模式都要求用户能读到自身的登录属性和唯一稳定标识。查询与绑定之间标识改变、匹配多条、缺少唯一标识、返回转介或证书校验失败时均拒绝登录。密码只用于本次目录验证，不写入本地资料、审计或二次验证票据。

1. 用短信或已验证邮箱验证码登录，在五分钟内于个人中心选择“登录安全 → 企业目录 → 绑定”，向 `POST /v1/session/directory` 提交 `account` 和 `password`。
2. 已绑定用户在“企业目录”入口提交相同字段到 `POST /v1/auth/directory/sessions`。未绑定与验证失败返回相同的提示。启用动态口令时先收到 `403 otp_required`，用同一客户端在三分钟内向 `POST /v1/auth/confirm` 提交 `otp`。Go 和 TypeScript SDK 对应 `DirectoryLogin` / `directoryLogin` 与 `OAuthConfirm` / `oAuthConfirm`。
3. 解绑沿用 `DELETE /v1/session/providers/ldap`。目录地址、端口、基础 DN 或标识属性变更时，原绑定可能不再匹配。请预留可用的本地验证方式，在变更前安排解绑和重新绑定。目录停用用户后，新认证由目录拒绝，已有本站会话需在“统一认证”中强制退出或等待过期。当前不进行账号同步、组到角色映射或目录写入。

## 账号与设备

- 注册须验证手机号或邮箱。手机登录沿用站点既有首次注册规则。账号以字母开头，允许字母、数字、点、下划线和短横线，共 3 至 64 位。密码登录接受账号名、手机号或已验证邮箱。
- 邮箱验证码有效期五分钟，同地址至少间隔一分钟，每个挑战最多五次错误。登录、注册、找回和绑定各自校验用途。绑定还要校验发起验证的用户和会话。个人资料中的联系邮箱可以独立更改，不会替代安全邮箱。成功更换安全邮箱会同步更新联系邮箱并退出其他设备。
- 找回密码仅接受该账号的已验证联系方式。已启用二次验证时仍须输入动态口令或一次性恢复码。首次设置密码请用验证码登录后进入个人中心。密码变更会清除设备信任、撤销旧凭据并退出其他会话。
- 启用验证器时可扫码或手动录入密钥。请离线保存一次性恢复码。动态口令按 30 秒轮换，每个时间片只能使用一次，允许相邻一个时间片的时钟误差。使用恢复码须先通过主认证，成功后解除验证器并退出旧会话，应尽快重新绑定。
- 可信浏览器使用独立 HttpOnly Cookie 和服务端记录标记，信任期 30 天，只抑制该浏览器的地址变更提醒。二次验证照常执行。新设备或未受信任的浏览器变更地址时，会登记登录提醒。启用 `messages` 后还会发送站内信。浏览器列表展示最近 50 项。
- 登录策略支持 1 至 10 个并发会话、空闲超时、来源 IP 或 CIDR 允许与拒绝列表。拒绝优先，设置前须确保当前地址仍可访问。降低会话上限会立即清理较早的会话。密码至少 12 个字符、最多 72 字节，可要求 1 至 4 类字符组合、最多 365 天有效期及最近 5 个密码的复用限制。启用密码有效期后，缺少变更记录的老账号须通过验证码更新密码。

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

`POST /v1/auth/sms` 获取手机验证挑战。邮箱使用 `POST /v1/auth/email`，提交 `email` 和 `purpose`，用途为 `register`、`recover` 或 `login`。注册提交 `POST /v1/auth/register`，提供 `account`、`password`、`challengeId`、`code` 和 `phone` 或 `email` 之一。重置使用 `POST /v1/auth/recover`，省略 `account`。邮箱验证码登录使用 `POST /v1/auth/email/sessions`。当响应为 `otp_required` 时，以原请求加 `otp` 重新提交。第三方回调要求二次验证时使用 `POST /v1/auth/confirm`。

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

## 为外部应用提供 SSO

仅支持能够在服务端保密的客户端，使用 OAuth 2.0 授权码和 S256 PKCE。客户端必须核对每次请求的状态，授权码与回调严格绑定。[RFC 7636](https://datatracker.ietf.org/doc/html/rfc7636) 和 [RFC 9700](https://datatracker.ietf.org/doc/html/rfc9700) 说明了 PKCE 和 OAuth 安全建议。

1. 在“授权应用”登记应用名、唯一回调地址和允许的范围。HTTPS 回调地址不得带片段、用户信息或预置的 `code`、`state`、`error` 参数。本地测试可用回环 HTTP。创建或轮换时只显示一次应用密钥，必须由应用后端保管。
2. 应用为每次登录生成独立随机 `state` 和 `code_verifier`。`state` 长度为 16 至 256 字节。`code_verifier` 为 43 至 128 个 URI 非保留字符。对验证串取 SHA-256 摘要并用无填充的 Base64URL 编码得到 `code_challenge`。
3. 浏览器访问 `GET /v1/oauth/authorize`，传入 `response_type=code`、`client_id`、完整 `redirect_uri`、`state`、`scope`、`code_challenge_method=S256` 及 `code_challenge`。`scope` 可为 `profile`，获准读取邮箱时也可请求 `profile email`。参数须 URL 编码。
4. 登录后由用户在五分钟内明确批准或拒绝。客户端在回调核对 `state` 并消费对应状态。拒绝时回调包含 `error=access_denied`，批准时得到一次性 `code`，有效期 60 秒。
5. 后端使用 HTTP Basic 提供客户端 ID 和密钥，向 `POST /v1/oauth/token` 发送 `application/x-www-form-urlencoded` 表单，包含 `grant_type=authorization_code`、`code`、原始 `redirect_uri`、`code_verifier`。也支持在表单中一起提交 `client_id` 和 `client_secret`，只能选择一种客户端认证方法。
6. 使用返回的 `access_token` 作为 Bearer 请求 `GET /v1/oauth/userinfo`。`sub` 是应用专属标识，`name` 是显示名。仅在授予邮箱范围且资料中存在邮箱时返回 `email` 和 `email_verified`。业务侧应以 `sub` 关联账号，只在 `email_verified=true` 时信任邮箱。
7. 外部应用令牌最长 15 分钟，只能用于授权身份查询。应用可通过相同客户端认证向 `POST /v1/oauth/revoke` 提交表单字段 `token`。退出中心会话、编辑或停用应用、轮换密钥均会使相应授权失效。外部应用应将本地会话有效期限制在 `expires_in` 之内，处理身份查询返回的 401，并在授权失效后清理本地会话。下文的签名通知可加快同步。

对外授权应用通过 OAuth 查询身份。本站仅作为上游 OIDC 的登录客户端，暂不向外部应用签发 OIDC ID Token。验收使用隔离数据库和模拟渠道。正式启用前，需由应用管理员完成各开放平台的实际回调及授权范围核验。

### 应用资料同步与统一退出

独立服务运行 `s.RunWorker(ctx)` 后，可按已登记应用启用 HTTPS 通知。由 `federation` 模块管理，无需开启 `events`。通知沿用 YiSurKit 签名事件协议。[OIDC Back-Channel Logout](https://openid.net/specs/openid-connect-backchannel-1_0.html) 规定使用 `logout_token`，这里使用应用独立密钥签名的 JSON 事件，接收端需按下述方式适配。

先在「统一认证 → 授权应用」注册应用。由部署者设置这些环境变量并重启服务，各实例须使用相同配置。以下变量以 `reports` 为示例。

| 变量 | 内容 |
| --- | --- |
| `YISURKIT_SSO_TARGETS` | 以英文逗号分隔的标识列表，例如 `reports,crm`。每组标识只含小写字母、数字、下划线，以字母开头。留空时停用签名通知。 |
| `YISURKIT_SSO_REPORTS_CLIENT_ID` | 已登记授权应用的 Client ID。每个应用最多配置一个接收端。 |
| `YISURKIT_SSO_REPORTS_URL` | 固定 HTTPS 接收地址，不允许内嵌账号、查询串、片段或重定向。与浏览器授权回调地址分开配置。 |
| `YISURKIT_SSO_REPORTS_SECRET` | 由安全配置渠道分发的独立随机密钥，至少 32 字节。不可复用 OAuth 客户端密钥或其他接收端的签名密钥。 |

配置后新兑换的令牌响应多出 `sid`。每次授权都生成独立随机标识，接收方建立本地会话时保存与该标识的关联。不同应用、不同授权使用不同标识。`sid` 不能替代 Bearer 令牌读取资料。未配置通知的应用继续使用原有响应结构。存量授权不会补发 `sid`。

- `SSOProfileChanged` 表示本次授权可见的资料发生变化。以这次授权的令牌重新请求 `GET /v1/oauth/userinfo`，按最新资料更新本地缓存。仅授予 `profile` 的应用不会因邮箱单独变化收到通知。若授权已经结束，忽略迟到的资料事件。
- `SSOLogout` 表示该次授权已失效。停止其关联的本地会话，清除凭据和缓存。不要按用户名清除同一用户的其他授权，也不要让旧事件覆盖更新的登录。单独撤销应用令牌只影响该次授权，用户退出本站会话会同时撤销这个会话关联的全部应用授权。应用关闭、密钥轮换及授权到期也会使相应授权失效。
- 每秒调度检查，每次最多 64 条到期记录，每一授权通常每三秒检查一次。短时间内的资料变化会合并。积压、网络故障或接收端停机可能造成延迟。接收端仍须检查 `expires_in` 和 401，不得等待通知才停止已过期的会话。

接收端用当前应用的独立签名密钥和原始请求体验签。下面示例中的 `secret` 由接收端在服务启动时加载。

```go
body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
if err != nil {
    w.WriteHeader(http.StatusBadRequest)
    return
}
event, err := events.Verify(r.Header, body, secret, time.Now())
if err != nil || event.Version != 1 || event.ResourceID == "" ||
    (event.Name != "SSOLogout" && event.Name != "SSOProfileChanged") {
    w.WriteHeader(http.StatusUnauthorized)
    return
}
// event.ResourceID 是授权响应中的 sid。用 event.ID 在本应用内幂等去重。
// 处理结果或待办与去重记录持久化成功后，再返回 2xx。重复事件也应返回 2xx。
```

其他语言的接收端按 UTF-8 拼接 `v1.`、`X-Kit-Timestamp` 的十进制 Unix 秒、单个点及原始 JSON 字节，计算 HMAC-SHA256。签名头 `X-Kit-Signature` 为 `v1=` 加小写十六进制结果。恒定时间比较，要求时间偏差不超过五分钟、签名相关头各一个值，并校验 `Idempotency-Key` 与正文 `id` 一致。事件只有 `id`、`name`、`version`、`resourceId`、`requestId` 和 `createdAt`，不包含应用密钥、令牌、姓名或邮箱。

后台通过事务队列至少一次投递。接收端返回 2xx 表示确认，失败后间隔十秒重试，累计五次失败进入隔离状态。站点所有者可在授权应用行打开「通知记录」，筛选或查看状态，确认接收端恢复后以近期短信或安全邮箱登录重试。重试保留事件 ID 和原始正文，签名使用当前时间。已失效授权的待发资料事件会跳过。更换接收 URL 不会自动转发旧授权的通知，请在切换前处置未完成投递，接收端应依赖原授权到期上限清理旧会话。

## 验证

`TestDeliveryFactors`、`TestAdministratorIP` 和 `TestFederationDatabase` 验证受保护的登录挑战、会话内复核、管理来源限制和凭据撤销。设置 `YISURKIT_FACTORS_TEST_DRIVER` 与 `YISURKIT_FACTORS_TEST_DSN` 可在独立空库执行投递二因素用例。浏览器联调设置 `YISURKIT_FEDERATION_TEST_WEB` 为带有 dist 和浏览器依赖的 Web 目录，`YISURKIT_FACTORS_TEST_SDK` 为编译后的 TypeScript SDK 的 `dist/index.js` 绝对路径，运行 `TestDeliveryFactorBrowser`。本机验证码和模拟渠道不会发送真实短信或邮件。

在 `server` 目录运行 `go test -race ./pkg/federation ./pkg/identity` 和 `go test -race ./pkg/platform -run '^TestFederation'`。默认使用独立 SQLite 库。通过 `YISURKIT_FEDERATION_TEST_DRIVER` 与 `YISURKIT_FEDERATION_TEST_DSN` 指向专用空的 MySQL 或 PostgreSQL 库可运行同一数据库场景。测试会建表并写入示例数据。

登录锁定、强制改密和会话撤销另用 `go test -race ./pkg/platform -run '^TestPasswordGuardDatabase$'`，如需验证外部数据库，单独配置 `YISURKIT_GUARD_TEST_DRIVER` 和 `YISURKIT_GUARD_TEST_DSN` 指向另一个专用空库。

浏览器验证需将 `YISURKIT_FEDERATION_TEST_WEB` 设为已构建 `dist` 且可用 Playwright 的 Web 工程绝对路径，按环境设置 `PLAYWRIGHT_CHANNEL`，运行 `go test ./pkg/platform -count=1 -run '^TestFederationBrowser$'`。测试只访问临时回环服务器，对外页面和用户身份由脚本模拟。

企业认证测试使用本机临时 OIDC 与 LDAPS 服务。`TestFederationDirectory` 另用 `YISURKIT_DIRECTORY_TEST_DRIVER` 与 `YISURKIT_DIRECTORY_TEST_DSN` 指向专用空库，避免和其他测试复用。`TestFederationEnterpriseValidation` 覆盖身份校验和带查询账号的目录模式。`TestFederationDirectoryBrowser` 复用上述 Web 路径，并可通过 `YISURKIT_DIRECTORY_TEST_SDK` 指向已构建的 `sdk/typescript/dist/index.js` 绝对路径追加 Node 客户端的登录、二次验证及退出检查。

`TestFederationSSO` 用两个独立的回环 HTTPS 接收端核对跨应用隔离、资料授权范围、统一退出、重试与幂等，外部测试库单独使用 `YISURKIT_SSO_TEST_DRIVER` 和 `YISURKIT_SSO_TEST_DSN`。`TestFederationSSOBrowser` 使用相同的 Web 验证目录测试通知重试与移动端布局。实际企业目录、真实 OIDC 身份提供商及外部应用接收端仍需在部署环境单独验收。
