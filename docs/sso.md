# 为外部应用提供 SSO

[文档目录](README.md) · [登记应用](#登记应用) · [请求用户授权](#请求用户授权) · [获取用户信息](#获取用户信息) · [应用资料同步与统一退出](#应用资料同步与统一退出) · [投递失败处理](#投递失败处理)

让其他应用通过 YiSurKit 登录。启用 `federation`，完成[站点配置](federation.md#部署与回调)。对外使用 OAuth 查询身份，不签发 OIDC ID Token。接入上游身份源请看[企业单点登录](providers.md#企业单点登录)。

仅支持能够在服务端保密的客户端，使用 OAuth 2.0 授权码和 S256 PKCE。客户端必须核对每次请求的状态，授权码与回调严格绑定。[RFC 7636](https://datatracker.ietf.org/doc/html/rfc7636) 和 [RFC 9700](https://datatracker.ietf.org/doc/html/rfc9700) 说明了 PKCE 和 OAuth 安全建议。

## 登记应用

在「安全与接入 → 统一认证 → 授权应用」登记应用名、唯一回调地址和允许的范围。HTTPS 回调地址不得带片段、用户信息或预置的 `code`、`state`、`error` 参数。本地测试可用回环 HTTP。创建或轮换时只显示一次应用密钥，必须由应用后端保管。

## 请求用户授权

1. 应用为每次登录生成独立随机 `state` 和 `code_verifier`。`state` 长度为 16 至 256 字节。`code_verifier` 为 43 至 128 个 URI 非保留字符。对验证串取 SHA-256 摘要并用无填充的 Base64URL 编码得到 `code_challenge`。
2. 浏览器访问 `GET /v1/oauth/authorize`，传入 `response_type=code`、`client_id`、完整 `redirect_uri`、`state`、`scope`、`code_challenge_method=S256` 及 `code_challenge`。`scope` 可为 `profile`，获准读取邮箱时也可请求 `profile email`。参数须 URL 编码。
3. 登录后由用户在五分钟内明确批准或拒绝。客户端在回调核对 `state` 并消费对应状态。拒绝时回调包含 `error=access_denied`，批准时得到一次性 `code`，有效期 60 秒。

## 获取用户信息

1. 后端使用 HTTP Basic 提供客户端 ID 和密钥，向 `POST /v1/oauth/token` 发送 `application/x-www-form-urlencoded` 表单，包含 `grant_type=authorization_code`、`code`、原始 `redirect_uri`、`code_verifier`。也支持在表单中一起提交 `client_id` 和 `client_secret`，只能选择一种客户端认证方法。
2. 使用返回的 `access_token` 作为 Bearer 请求 `GET /v1/oauth/userinfo`。`sub` 是应用专属标识，`name` 是显示名。仅在授予邮箱范围且资料中存在邮箱时返回 `email` 和 `email_verified`。业务侧应以 `sub` 关联账号，只在 `email_verified=true` 时信任邮箱。

### 撤销授权

外部应用令牌最长 15 分钟，只能用于授权身份查询。应用可通过相同客户端认证向 `POST /v1/oauth/revoke` 提交表单字段 `token`。退出中心会话、编辑或停用应用、轮换密钥均会使相应授权失效。

外部应用应将本地会话有效期限制在 `expires_in` 之内，处理身份查询返回的 401，并在授权失效后清理本地会话。下文的签名通知可加快同步。

## 应用资料同步与统一退出

独立服务运行 `s.RunWorker(ctx)` 后，可按已登记应用启用 HTTPS 通知。由 `federation` 模块管理，无需开启 `events`。通知沿用 YiSurKit 签名事件协议。[OIDC Back-Channel Logout](https://openid.net/specs/openid-connect-backchannel-1_0.html) 规定使用 `logout_token`，这里使用应用独立密钥签名的 JSON 事件，接收端需按下述方式适配。

由部署者设置这些环境变量并重启服务，各实例须使用相同配置。以下变量以 `reports` 为示例。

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

### 接收通知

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

## 投递失败处理

后台通过事务队列至少一次投递。接收端返回 2xx 表示确认，失败后间隔十秒重试，累计五次失败进入隔离状态。

站点所有者可在授权应用行打开「通知记录」，筛选或查看状态，确认接收端恢复后以近期短信或安全邮箱登录重试。重试保留事件 ID 和原始正文，签名使用当前时间。已失效授权的待发资料事件会跳过。

> 更换接收 URL 不会自动转发旧授权的通知，请在切换前处置未完成投递，接收端应依赖原授权到期上限清理旧会话。

## 联调检查

`TestFederationSSO` 用两个独立的回环 HTTPS 接收端核对跨应用隔离、资料授权范围、统一退出、重试与幂等，外部测试库单独使用 `YISURKIT_SSO_TEST_DRIVER` 和 `YISURKIT_SSO_TEST_DSN`。`TestFederationSSOBrowser` 使用[浏览器验证目录](federation.md#验证)测试通知重试与移动端布局。外部应用接收端仍需在部署环境单独验收。
