# 第三方与企业登录

[文档目录](README.md) · [第三方账号](#第三方账号) · [企业单点登录](#企业单点登录) · [企业目录](#企业目录) · [联调检查](#联调检查)

让用户用现有账号登录 YiSurKit。先启用 `federation`，完成[站点地址和本地登录配置](federation.md#部署与回调)。如果需要让其他应用使用 YiSurKit 登录，请看[对外提供 SSO](sso.md)。

## 第三方账号

渠道变量均加 `YISURKIT_` 前缀。整组留空会隐藏该渠道，填写不全时拒绝启动。将下面的回调路径拼接到站点来源，在相应开放平台登记完整地址。请按实际应用类型配置身份读取权限和可见范围。

| 登录渠道 | 环境变量后缀 | 回调路径 | 绑定标识 |
| --- | --- | --- | --- |
| [GitHub OAuth Apps](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/authorizing-oauth-apps) | `OAUTH_GITHUB_ID` 和 `OAUTH_GITHUB_SECRET` | `/v1/auth/providers/github/callback` | GitHub 用户 ID |
| [飞书自建应用](https://open.feishu.cn/document/common-capabilities/sso/api/obtain-oauth-code) | `OAUTH_FEISHU_ID` 和 `OAUTH_FEISHU_SECRET` | `/v1/auth/providers/feishu/callback` | `open_id` |
| [钉钉应用](https://open.dingtalk.com/document/development/obtain-identity-credentials) | `OAUTH_DINGTALK_ID` 和 `OAUTH_DINGTALK_SECRET` | `/v1/auth/providers/dingtalk/callback` | `unionId` |
| [OpenID Connect](https://openid.net/specs/openid-connect-core-1_0.html#IDTokenValidation) | `OIDC_ISSUER`、`OIDC_ID` 和 `OIDC_SECRET` | `/v1/auth/providers/oidc/callback` | 发行者、客户端 ID 与 `sub` |
| 企业微信自建应用 | `OAUTH_WECOM_ID` 填企业 ID，另填 `OAUTH_WECOM_AGENT_ID` 和 `OAUTH_WECOM_SECRET` | `/v1/auth/providers/wecom/callback` | 内部成员 `userid` |

### 绑定和解绑

1. 在同一浏览器用手机或已验证邮箱的验证码登录，五分钟内在「个人中心 → 登录安全」绑定外部账号。
2. 在原浏览器完成授权回调。系统按渠道、应用和成员标识组合的摘要绑定。未绑定账号需先验证本地身份，同名或同邮箱的账号不会自动合并。
3. 解绑后，该渠道建立的会话及关联的 API 和外部应用令牌失效。

GitHub 和飞书使用 S256 PKCE，钉钉回调读取 `authCode`。企业微信仅限内部成员，接入前请向企业管理员核实网页登录授权、回调域和自建应用权限。

## 企业单点登录

站点可接入一个通用 OIDC 身份源。

1. 用 `YISURKIT_OIDC_ISSUER` 指定完整的 HTTPS 发行者地址，保留路径和末尾斜线。登记 Web 应用的固定回调，填写完整 URL。
2. 确认客户端支持授权码、S256 PKCE、`openid` 范围，以及 `client_secret_basic` 或 `client_secret_post`。
3. 默认只访问发行者的 HTTPS 来源。授权、令牌或公钥集使用其他域名时，将来源逐个加入 `YISURKIT_OIDC_EXTRA_ORIGINS`，用英文逗号分隔。每项只含 HTTPS 来源和可选端口。

首次登录时下载发现文档，缓存一小时。端点不允许查询串、片段、内嵌凭据或 HTTP 重定向。

服务端检查浏览器状态、一次性票据、签名、发行者、受众、授权方、时间、`nonce` 和可选的 `at_hash`，签名算法限 RS256、PS256、ES256。只使用验证后的稳定标识绑定已有账号，不依据姓名或邮箱创建、合并账号。私有证书链可用 `YISURKIT_OIDC_CA_PEM` 指定，仅对该身份源生效，替代系统根证书集合。

## 企业目录

企业目录独立启用。服务端仅使用 [TLS 保护的 LDAP 绑定](https://www.rfc-editor.org/rfc/rfc4513.html)，最低 TLS 1.2，核对服务器证书和主机名。要求企业客户端与本站之间也全程使用 HTTPS。代理、应用日志和诊断工具不得记录目录登录或绑定的请求体。

| 环境变量 | 部署方式 |
| --- | --- |
| `YISURKIT_LDAP_URL` | `ldaps://directory.example.org:636`，端口省略时为 636。地址中不携带账号、密码或路径。 |
| `YISURKIT_LDAP_BASE_DN` | 限定允许登录的用户目录，例如 `ou=people,dc=example,dc=org`。 |
| `YISURKIT_LDAP_BIND_DN`、`YISURKIT_LDAP_BIND_PASSWORD` | 可选，只读查询账号和密码必须成对配置。由部署环境注入。 |
| `YISURKIT_LDAP_LOGIN_ATTR` | 默认 `uid`。使用查询账号时还可选 `sAMAccountName` 或 `userPrincipalName`。 |
| `YISURKIT_LDAP_SUBJECT_ATTR` | 默认 `entryUUID`。Active Directory 一般选 16 字节的 `objectGUID`。 |
| `YISURKIT_LDAP_CA_PEM` | 可选的私有 CA 证书链，仅用于目录 TLS 连接，替代系统根证书集合。 |

### 选择连接方式

- 直接绑定。目录必须支持以 `uid=登录名,基础DN` 直接绑定。
- 使用查询账号。服务器在指定子树内按固定属性精确查找一个结果，再用用户 DN 和提交的密码绑定。

两种模式都要求用户能读到自身的登录属性和唯一稳定标识。查询与绑定之间标识改变、匹配多条、缺少唯一标识、返回转介或证书校验失败时均拒绝登录。密码只用于本次目录验证，不写入本地资料、审计或二次验证票据。

### 绑定和登录

1. 用短信或已验证邮箱验证码登录，在五分钟内于个人中心选择“登录安全 → 企业目录 → 绑定”，向 `POST /v1/session/directory` 提交 `account` 和 `password`。
2. 已绑定用户在“企业目录”入口提交相同字段到 `POST /v1/auth/directory/sessions`。未绑定与验证失败返回相同的提示。启用动态口令时先收到 `403 otp_required`，用同一客户端在三分钟内向 `POST /v1/auth/confirm` 提交 `otp`。Go 和 TypeScript SDK 对应 `DirectoryLogin` / `directoryLogin` 与 `OAuthConfirm` / `oAuthConfirm`。
3. 解绑沿用 `DELETE /v1/session/providers/ldap`。目录地址、端口、基础 DN 或标识属性变更时，原绑定可能不再匹配。请预留可用的本地验证方式，在变更前安排解绑和重新绑定。目录停用用户后，新认证由目录拒绝，已有本站会话需在“统一认证”中强制退出或等待过期。当前不进行账号同步、组到角色映射或目录写入。

## 联调检查

企业认证测试使用本机临时 OIDC 与 LDAPS 服务。`TestFederationDirectory` 另用 `YISURKIT_DIRECTORY_TEST_DRIVER` 与 `YISURKIT_DIRECTORY_TEST_DSN` 指向专用空库，避免和其他测试复用。`TestFederationEnterpriseValidation` 覆盖身份校验和带查询账号的目录模式。`TestFederationDirectoryBrowser` 复用[浏览器验证目录](federation.md#验证)，并可通过 `YISURKIT_DIRECTORY_TEST_SDK` 指向已构建的 `sdk/typescript/dist/index.js` 绝对路径追加 Node 客户端的登录、二次验证及退出检查。

正式启用前，请用实际的 OIDC 身份源、企业目录和各开放平台分别核对回调及授权范围。
