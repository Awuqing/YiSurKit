# 消息中心

[文档目录](README.md) · [收件箱和偏好](#收件箱和偏好) · [从模板到发布](#从模板到发布) · [配置渠道](#配置渠道) · [重试与回执](#重试与回执)

启用 `messages` 后，打开「业务管理 → 消息中心」。仅向可信发布人员授予全站发送权限 `messages.send`。发布人只可查看和撤回自己的公告，站点所有者可管理全部公告。

定时发送、首批以外的收件人和外部渠道投递均依赖 `RunWorker`。

## 收件箱和偏好

- 收件箱提供未读、分类、关键词和已移除筛选。打开详情会标记已读，要求确认的消息需另行点击“确认已阅”。确认前无法移除。已移除的消息可恢复，已过期或被发布人撤回的消息不再可见。关联地址只允许本站内部路径。
- 默认只接收站内信。分类规则先匹配精确分类，再匹配 `*`。规则的渠道列表为空代表静音，只有发布渠道和个人订阅渠道的交集会投递。账号安全和审批等内部事务提醒直接写入站内信。
- [报表摘要](designer.md#订阅报表)直接写入个人收件箱。清空外部提醒渠道后，站内摘要仍会继续。要停止摘要，请在报表中取消订阅。
- 时区使用 IANA 名称，默认 `Asia/Shanghai`。免打扰支持跨午夜，普通和重要消息延后到静默期结束。紧急消息可以越过静默期，仍需符合订阅规则。超过公告有效期的延迟消息会跳过。
- 邮件仅发往统一认证模块已验证的安全邮箱。短信绑定时须重新填写账号登记手机号，服务端核对原有摘要。绑定短信号码或移动推送标识须在验证码登录后五分钟内完成。号码和推送标识加密保存，查询偏好只返回已有绑定状态。变更安全邮箱或撤销订阅后，待投递项会在发送前再核对一次。

### 收件箱接口

| 操作 | 接口 |
| --- | --- |
| 查询和计数 | `GET /v1/inbox`、`GET /v1/inbox/count` |
| 标记、移除和确认 | `PUT /v1/inbox/{id}`，支持 `read`、`unread`、`archive`、`restore`、`confirm` |
| 批量操作 | `id=batch` 传入 `ids`，每次最多 200 条。确认须逐条操作。`id=all` 仅用于全部标记已读 |
| 读取和更新偏好 | `GET /v1/inbox/settings`、`PUT /v1/inbox/settings`，带修订号 |

### 设备与详情跳转

在「通知偏好」中除默认设备外，还可登记最多八台具名设备。先在个人中心复核身份。

- 登记。向 `POST /v1/inbox/devices` 提交 `name`、`platform` 和 `token`。平台可选 `ios`、`android`、`web` 或 `other`。
- 更新。补充 `id` 和 `revision`。
- 解绑。向 `DELETE /v1/inbox/devices/{id}` 提交修订号。每台设备有独立投递记录。发送前读取最新标识，跳过已解绑的设备。

默认设备和具名设备共用标识唯一性检查。升级时，服务端会给旧版默认设备的加密标识补齐不可逆索引。发现多账号重复绑定时，会保留绑定记录并暂停向该标识投递。请在原账号解除冲突后再使用。`TestPushDefaultOwnership` 覆盖旧数据升级以及解除冲突后的投递。

关联地址可以附带单个 `id`、`alert` 或 `incident` 参数。例如 `/workflow?id=<申请编号>`、`/jobs?id=<任务编号>`。点击后仍由目标页面和接口检查权限。不能使用外部 URL。

## 从模板到发布

1. 在“通知模板”创建版本，填写分类、标题、正文和变量名。`{{user}}` 由系统提供，其他变量必须声明并逐个提供值。模板只做命名替换，内容不作为程序执行。支持按语言和渠道覆盖，匹配优先级依次为渠道与语言同时匹配、仅渠道、仅语言和默认内容。
2. 在编辑框填入变量样例并预览，点击「试发给我」可投递当前草稿并查看结果，只接受当前账号，仍遵守个人订阅与渠道规则。关闭发布开关时保存草稿。历史版本可恢复为新版本，已排期的公告保留发布当时的模板快照。
3. 在“公告管理”选择“仅自己”测试。可直接撰写，或选用最近发布的模板。正式发送前核对接收范围、对象编号和渠道。支持用户、角色、部门、整个站点及组织模块中的用户组或岗位。每批最多 50 人。按接收时的账号状态和成员关系展开，单次最多指定 200 个对象编号。
4. 置顶与确认仅适用于站内信。可选择定时、有效期或周期，重复间隔至少 60 秒，额外发送次数最多 365。关联路径如 `/tasks`。正文允许换行，附件为发布人自己上传且有权读取的文件，最大 2 MiB。发送时复核归属和摘要。HTML 模式转义正文并保留换行，避免执行任意标签。
5. 在“投递记录”查看状态、阅读时间、确认时间和未确认人员。撤回会取消后续批次、周期和未发出的任务，并隐藏站内信。外部渠道已接收的消息无法撤回，正在传输的请求也可能完成。

### 公告与模板接口

| 管理接口 | 用途 |
| --- | --- |
| `GET /v1/messages/templates` 和 `POST /v1/messages/templates` | 列出、追加模板版本。写入时传入当前最新版本，首次为 0。 |
| `POST /v1/messages/preview` | 校验声明、试填参数并预览。 |
| `GET /v1/messages/templates/{key}/versions` | 分页查看一个模板的草稿和发布历史，每条包含当前最新版本号。 |
| `POST /v1/messages/templates/test` | 试发当前编辑中的模板，附带 `eventId`、语言与渠道，返回可查询投递结果的公告编号。 |
| `GET /v1/messages/templates/published` | 以 `word` 检索模板标识，仅返回每个模板最后发布的版本。 |
| `GET /v1/messages/channels` | 查看主备路由、投递方式和自动回执能力，不返回凭据。 |
| `GET /v1/messages/sms`、`POST /v1/messages/sms` | 用已发布的模板和版本管理厂商签名、模板编号和停启状态，仅限站点所有者。 |
| `POST /v1/messages` | 直接发布、定时或创建周期公告，传入稳定的 `eventId`。 |
| `GET /v1/messages` 和 `DELETE /v1/messages/{id}` | 查看公告及阅读统计，或撤回。 |
| `GET /v1/messages/deliveries` | 可按公告、渠道、状态和未确认人员筛选，附带各渠道和状态的统计结果。 |
| `PUT /v1/messages/deliveries/{id}` | 核对后记录 `delivered` 或 `failed` 回执，对明确失败项执行 `resend`。 |

同一发送者重复提交相同事件编号与内容时复用原公告，内容不同则返回冲突。`alertKey` 和 `suppressSeconds` 可合并同发送者、类别、渠道和目标范围内的重复告警，窗口最长一天。`recovered=true` 会结束原告警并单独发布恢复消息。

### 报表提醒

1. 启用表单与报表后，在「通知模板 → 报表提醒模板」编辑中英文固定文案。此模板的标识为 `designer_ready`，分类为 `designer`，不接受变量。没有发布版本时，邮件和推送使用内置文案。
2. 使用需要厂商模板的短信渠道时，发布后从「渠道与签名 → 绑定短信模板」选择「报表提醒」。版本号自动带入，请核对供应商已审核的签名和模板编号。主、备渠道分别配置。发布新版本后须为它配置对应的厂商模板。
3. 客户可在「通知偏好」中添加报表提醒，再从具体报表选择已绑定的个人渠道。主短信映射停用或缺少必需的供应商模板时，短信选项会隐藏。其他可用渠道和站内摘要继续投递。

## 配置渠道

通过服务端配置提供凭据，禁止将渠道密钥放入模板或前端。以下变量均加 `YISURKIT_` 前缀。本机模式默认使用站内信。真实环境须另外核对第三方签名、模板审核和服务商回执。

| 渠道 | 配置 |
| --- | --- |
| 邮件 | `SMTP_ADDR`、`SMTP_FROM` 及可选的 `SMTP_USERNAME` 和 `SMTP_PASSWORD`。使用隐式 TLS。 |
| 短信 | `SMS_URL` 和 `SMS_TOKEN` 指向受信任的短信中继。 |
| Webhook 和移动推送 | `WEBHOOK_URL`、`WEBHOOK_TOKEN` 或 `PUSH_URL`、`PUSH_TOKEN`。 |
| 钉钉、飞书和企业微信 | 分别设置 `NOTIFY_DINGTALK_URL`、`NOTIFY_FEISHU_URL`、`NOTIFY_WECOM_URL` 和对应的 `_TOKEN`。这三个地址须使用统一中继协议，由中继完成平台签名和用户映射。 |
| 备用渠道 | `SMS_BACKUP_URL`、`SMS_BACKUP_TOKEN` 或 `EMAIL_BACKUP_URL`、`EMAIL_BACKUP_TOKEN`，也可通过 `Config.Senders` 注入不同的邮件或网关账号。 |

使用第二个 SMTP 账号时设置 `NOTIFY_SMTP_BACKUP_ADDR`、`NOTIFY_SMTP_BACKUP_FROM` 和可选的 `NOTIFY_SMTP_BACKUP_USERNAME`、`NOTIFY_SMTP_BACKUP_PASSWORD`，不要同时设置备用邮件中继。

### 阿里云与腾讯云短信

使用统一中继时，主渠道设置以下变量，备用渠道使用 `NOTIFY_SMS_BACKUP_` 前缀。沿用上表的 `YISURKIT_` 前缀。

- `NOTIFY_SMS_VENDOR` 选择 `aliyun` 或 `tencent`。
- `NOTIFY_SMS_SIGNATURE` 填写签名。
- `NOTIFY_SMS_TEMPLATE_<模板标识大写>` 填写厂商模板，标识中的短横线改为下划线。

设置供应商后只投递已映射的模板。网关额外收到 `sms` 字段，含供应商、签名、模板编号和按声明顺序排列的变量参数。供应商请求签名和实际投递由中继完成。

中继接收 HTTPS POST，请求带 Bearer 认证和 `Idempotency-Key`。JSON 中 `id` 为稳定投递编号，`to` 是号码、推送标识、邮箱或站内用户编号，`subject` 和 `body` 为渲染后内容。邮件中继需支持可选的 `html` 和 `attachment`。渠道中继只负责通知触达，业务 Webhook 订阅由对应模块处理。

在「渠道与签名」核对路由。站点所有者可将已审核的阿里云、腾讯云短信签名和模板编号绑定到已发布版本，主路由和备用路由分别设置。部署指定的供应商优先约束可选厂商。版本映射优先于环境模板，已停用的映射不会降级发送普通短信。映射改变后，原有待发公告会在对应路由停止投递，请重新核对模板后发布。站点只管理发送参数，中继需实现真实厂商协议。

### 主备切换和延迟发送

「发布公告」可选优先使用备用短信或邮件账号，接口字段为 `preferBackup`，只接受已选渠道中配置备用路由的 `email` 和 `sms`。明确失败后的后续尝试切换回主账号。使用 `delaySeconds` 可以指定最多 366 天的延迟投递，不能与 `sendAt` 同时设置。重复使用同一 `eventId` 和内容不会推迟原定发送时间。

## 重试与回执

外部投递通过 `outbox` 领取租约，队列里只保存投递编号。用户偏好、收件人、业务类别、模板和渠道频率限制在投递前检查。明确拒绝按 30 秒、60 秒退避，后续尝试优先使用已配置的备用渠道。中断或渠道结果不明时标为 `unknown`，须先核实真实渠道回执才能补发。补发时沿用投递编号，请中继按该编号实现业务幂等。

站内信到达记为 `delivered`。SMTP 接收或 HTTPS 返回成功仅记为 `submitted`。运营人员核实渠道回执后通过投递记录更新状态，费用以约定币种的百万分之一录入 `costMicros`。统计仅反映已确认数据，未核实的外部投递不会计为送达。

### 中继自动回执

使用受信任的 HTTPS 中继时，可为每个实际发送路由设置独立密钥 `YISURKIT_NOTIFY_<路由大写>_RECEIPT_KEY`，例如 `YISURKIT_NOTIFY_SMS_RECEIPT_KEY` 与 `YISURKIT_NOTIFY_SMS_BACKUP_RECEIPT_KEY`。每项至少 32 字节随机值，单独保管且不与发送令牌共用。只为能提供真实结果的中继配置。SMTP 直接投递仍需人工核实。

配置后，中继收到的通知 JSON 增加 `attempt`，从 1 开始，重试和手动补发时递增。投递 `id` 保持不变。中继应先响应投递请求，等到渠道确认最终结果，再向站点 `POST /v1/messages/receipts` 发送 JSON。

| 字段 | 值 |
| --- | --- |
| `id`、`attempt` | 该次投递的编号和序号 |
| `route` | 实际发送路由，如 `sms`、`sms_backup`、`webhook` 或 `push` |
| `state` | 已确认送达使用 `delivered`，确定失败使用 `failed` |
| `costMicros` | 本次费用，以约定币种的百万分之一为单位，非负整数，无费用填 0 |
| `timestamp` | 发出回执的 Unix 秒，允许与站点相差五分钟 |
| `signature` | 对以下内容计算 HMAC-SHA256，使用无填充的 Base64URL 编码 |

按下列顺序拼接 UTF-8 文本，每行之间一个 LF，最后一行末尾不换行。第一行是固定文本，其余各行填对应字段值，整数使用十进制，无引号或空格。

```text
kit.notice.v1
id
route
attempt
state
costMicros
timestamp
```

### 回执异常

回执只能更新相同路由和投递序号下的 `submitted` 或 `unknown` 记录。重复回传相同结果只计费一次。日志中不得记录密钥、签名和完整请求体。

| 响应 | 处理 |
| --- | --- |
| HTTP 403 | 核对签名、字段和时间窗口 |
| HTTP 409 | 回执与当前记录不符。若回执先于投递结果到达，短暂等待后按当前时间重新签名，限制重试次数。已人工登记、补发或产生冲突结果时先核对记录 |

投递记录中的送达和失败占比以当前筛选结果为分母。费用按投递累计，回执统计使用每条记录当前发送序号对应的回执。平均回执耗时从写入发送结果起算，到站点登记回执为止，包含中继或人工处理的等待时间。

## 本地验证

在 `server` 目录执行

```sh
go test -race ./pkg/notify ./pkg/outbox
go test -race ./pkg/platform -run '^TestMessageCenter$'
```

测试使用内存中继和回环 TLS 邮件服务。可通过 `YISURKIT_MESSAGES_TEST_DRIVER` 与 `YISURKIT_MESSAGES_TEST_DSN` 指定隔离空库验证 MySQL 或 PostgreSQL。

将 `YISURKIT_MESSAGES_TEST_WEB` 设为已构建的 Web 工程目录后，运行 `go test -count=1 ./pkg/platform -run '^TestMessageBrowser$'`。页面验收覆盖草稿试发、设备管理、短信签名映射和站内信，不访问真实第三方渠道。

`TestPushDevicesAndDraft` 验证多设备投递与撤销，`TestNotificationRoutes` 验证短信模板参数、延迟、重试和主备切换。使用独立空库时分别设置 `YISURKIT_PUSH_TEST_DRIVER`、`YISURKIT_PUSH_TEST_DSN` 和 `YISURKIT_ROUTES_TEST_DRIVER`、`YISURKIT_ROUTES_TEST_DSN`。
