# YiSurKit 身份、工作流、消息、审计与维护核对表

本表保留原清单中 1.1、1.4、5.4、6.1 至 6.4、7.1 和 7.4 的 68 个子功能。按单系统核对，排除多租户。操作名对应 `server/pkg/platform` 的注册入口，界面位于 `web/src/Account.tsx` 和 `web/src/features` 的相应模块。测试栏列出本地自动化证据或仍需部署验证的条件。

本轮在隔离环境运行 Go 相关包和平台用例的竞态检查，构建 TypeScript SDK、Web 并通过八个 Chrome 场景。维护数据库用例还在独立 MySQL、PostgreSQL 空库验证了备份、恢复演练、预检和任务清理。其他项目的用例默认使用 SQLite。外部登录、目录、投递和回执用本地模拟或回环服务验证，未连接真实企业账号、发送真实通知或操作生产库。

| 编号 | 子功能 | 后端入口及实际能力 | 界面或调用 | 测试、缺口或外部限制 |
| --- | --- | --- | --- | --- |
| 1.1 | 账号注册与登录 | `RegisterAccount` 以用户名和密码注册，先核验手机或邮箱。密码登录支持用户名、手机号和已验证安全邮箱，短信与邮箱也可验证码登录。 | 登录页的账号、短信、邮箱和注册入口，以及个人中心的设置账号。 | `TestFederationDatabase`、`TestFederationBrowser`。短信首次登录受站点注册策略约束。 |
| 1.1 | 密码管理 | `handleSetAccount`、`RecoverPassword`、`RequirePasswordReset` 修改、找回、强制改密。登录及保存时检查有效期和历史。 | 个人中心修改密码，登录页找回，统一认证 → 密码账号。 | `TestPasswordGuardDatabase`、`TestFederationDatabase`，浏览器验证管理端强制改密。 |
| 1.1 | JWT 身份认证 | `AccessToken` 签发短期 JWT，`RefreshToken` 轮换刷新凭据，`RevokeTokens` 撤销，重放旧刷新凭据撤销同一授权链。 | TypeScript `Client` 的第 4 个参数传入整对令牌，近过期请求共用一次刷新。普通站点页面沿用会话 Cookie。 | `TestFederationDatabase` 和 `TestDeliveryFactorBrowser` 的 Node SDK 分支。只传令牌字符串时需自行刷新。 |
| 1.1 | 在线用户管理 | `OnlineSessions` 返回有效设备、登录方式、来源、登录和活动时间。`ForceLogout` 强制选定会话下线。 | 统一认证 → 在线设备，按用户逐会话操作。 | `TestFederationDatabase` 覆盖会话控制。地址来自站点识别的客户端源。 |
| 1.1 | 会话管理 | `SessionDevices`、`RevokeDevice`、`LogoutAll`、`RenewSession` 及登录策略支持单端、全端、互斥、设备上限与空闲超时。 | 个人中心登录设备，统一认证 → 安全策略设置 1 至 10 台。 | `TestFederationDatabase` 验证收紧到一台、空闲失效和全端退出。 |
| 1.1 | 多因素认证 | `SetupFactor`、`SendVerification`、`FactorMethod`、`SendLoginFactor` 和 `VerifySession` 支持 TOTP、邮箱、短信与五分钟会话复核。 | 个人中心选择第二步、绑定、停用及身份复核，登录页按已绑定方式提示。 | `TestDeliveryFactors`、`TestVerificationSender`、`TestDeliveryFactorBrowser`、`TestFederationDatabase`。同一渠道不能兼任两步，需保管恢复码。 |
| 1.1 | 登录设备管理 | `rememberBrowser`、`LoginBrowsers` 和 `TrustBrowser` 登记浏览器、维护信任期，并对新设备或异常地址写入提醒。 | 个人中心查看、信任或移除信任，消息中心查看安全通知。 | `TestFederationDatabase`、`TestFederationBrowser`。信任期 30 天，不跳过二次验证。 |
| 1.1 | 第三方身份认证 | `pkg/federation` 与 `OAuthLogin`、`OAuthBind`、`DirectoryLogin` 对接 GitHub、企业微信、飞书、钉钉、OIDC 和 LDAPS。 | 登录页按配置显示，个人中心绑定、解绑。 | `TestProviderExchange`、`TestFederationDirectory`、`TestFederationDirectoryBrowser` 使用替身。真实企业和第三方账号待部署验收。 |
| 1.1 | 单点登录 SSO | OAuth 授权码、S256 PKCE、身份查询与撤销，签名事件传递授权范围内的资料变动和统一退出。 | 统一认证 → 授权应用，应用授权确认页和 SSO 事件记录。 | `TestFederationSSO`、`TestFederationSSOExpiry`、`TestFederationSSOBrowser`。外部应用需实现签名事件消费和本地退出。 |
| 1.4 | 登录安全策略 | 短信、邮件挑战分用途限频，`passwordFailure` 按账号聚合失败，15 分钟内错 5 次暂停密码登录 15 分钟。 | 登录验证码、统一认证 → 密码账号、消息中心的账号锁定和设备提醒。 | `TestPasswordGuardDatabase`、`TestFederationDatabase`。密码登录统一返回校验失败提示。 |
| 1.4 | 密码安全策略 | `SaveLoginPolicy` 与密码校验支持最小长度、字符种类、有效期及最近密码复用限制。 | 统一认证 → 安全策略。 | `TestFederationDatabase` 涵盖历史密码与复杂度，最大长度 72 字节。 |
| 1.4 | IP 访问控制 | `permittedIP` 和 `checkSessionIP` 解析单地址与 CIDR，拒绝优先。所有者和主角色 admin 另受管理员列表约束。 | 安全策略的全站与管理员允许、拒绝列表。 | `TestAdministratorIP`、`TestFederationBrowser`。接口凭据还要满足自身来源列表。 |
| 1.4 | 敏感操作保护 | `confirmedLogin` 要求近期验证码登录或当前会话复核，受保护操作再次鉴权、核对版本或操作对象并记录审计。 | 个人中心复核身份，停用二次验证、清理和回退等操作需确认。 | `TestDeliveryFactors`、`TestMaintenanceBrowser`。具体校验覆盖见各操作接口。 |
| 1.4 | 凭据与密钥管理 | 站点、渠道和目录从部署环境引用密钥，敏感绑定加密，访问凭据和第三方应用密钥支持轮换与撤销。 | 统一认证 → 授权应用，访问凭据页和个人中心撤销令牌。 | `TestCredentialBridge`、`TestPersonalRotation`、`TestFederationSSO`。站点根密钥和历史备份密钥另行保管。 |
| 1.4 | 安全事件管理 | 登录设备异常、锁定写入站内提醒。审计访问拒绝事件由 `securityDigest` 每五分钟合并提醒所有者。 | 消息中心安全分类、审计中心拒绝筛选、网关安全记录。 | `TestAuditFiles`、`TestPasswordGuardDatabase`。权限汇总需启用审计、消息和后台执行器。 |
| 5.4 | 流程设计器 | `SaveWorkflowDesign` 校验有向连接、入口、可达性、循环和金额或分类条件。 | 工作流与审批 → 流程设计，点选图中节点编辑后继、分支及人员。 | `TestWorkflowBrowser`、`TestWorkflowDatabase`。每个流程最多 32 个节点。 |
| 5.4 | 审批节点 | 进入节点时解析指定账号、角色和申请人所在部门的启用负责人，支持多级审批。 | 设计器设置审批人来源和下一个节点。 | `TestWorkflowDatabase`。负责人依赖组织模块，申请人不能审批本人申请。 |
| 5.4 | 审批方式 | `workflow_transition.go` 按会签、或签、顺签激活任务，条件节点选择执行路径。 | 审批节点选择方式，申请详情显示流转轨迹。 | `TestWorkflowDatabase`、`TestWorkflowBrowser`。拒绝时终止当前申请。 |
| 5.4 | 流程操作 | `StartWorkflow` 与 `ActWorkflow` 支持提交、撤回、通过、驳回、转交、抄送和催办。 | 发起申请及详情页按当前状态和权限提供操作。 | `TestWorkflowDatabase` 验证版本冲突、转交和终态，单申请催办间隔 60 秒。 |
| 5.4 | 待办中心 | `WorkflowInbox` 和 `WorkflowDetail` 区分待办、已办、我发起的、抄送和历史，按身份限制可见性。 | 分组列表、申请详情及消息直达。 | `TestWorkflowBrowser` 从收件箱打开审批详情，`TestWorkflowDatabase` 覆盖未到顺序的人员访问限制。 |
| 5.4 | 流程版本 | 保存生成新版本，发布与停用只影响后续发起，旧申请保持提交时版本。 | 流程设计的草稿、发布、历史编辑和停用。 | `TestWorkflowDatabase` 验证旧版本申请可完成。 |
| 5.4 | 流程联动 | 终态发布通过、驳回和撤回事件，通过后可幂等入队预设业务任务，事务内写站内通知。 | 设计器配置任务，审批详情可跳转有权限的任务记录。 | `TestWorkflowDatabase` 验证事件及任务入队。外部业务执行仍取决于所装任务、事件和接收系统。 |
| 6.1 | 站内信 | `Inbox` 与 `NoticeCount` 返回当前账号可见消息，支持分类、未读、关键词和已移除筛选。 | 消息中心 → 收件箱，顶部未读提醒。 | `TestMessageCenter`、`TestMessageBrowser`。 |
| 6.1 | 消息操作 | `MarkNotice` 支持单条、批量和全部已读、移除和恢复。`RecallNotice` 撤回公告及待发项。 | 收件箱操作栏、公告管理的撤回入口。 | `TestMessageCenter`。已交给外部渠道的内容无法收回。 |
| 6.1 | 系统公告 | `PublishNotice` 保存投放范围、置顶、定时、过期、确认要求和周期。 | 公告管理 → 发布公告。 | `TestMessageCenter`、`TestMessageBrowser`。定时与后续批次需要执行器。 |
| 6.1 | 实时消息推送 | `/v1/events` 推送未读状态，重连时重新获取服务端值。 | `features/InboxBell.tsx` 监听 SSE，未读变化驱动收件箱刷新。 | `TestInboxLive` 验证本机流事件。代理超时和真实跨网络断线仍需部署验证。 |
| 6.1 | 消息关联 | `messageTarget` 限制站内路径及单个 id、alert 或 incident 参数。 | 详情跳转工作流、任务、告警等内部页面，目标页面自行复核权限。 | `TestPushDevicesAndDraft`、`TestWorkflowBrowser`。禁止外部 URL。 |
| 6.1 | 消息确认 | 重要消息记录单独确认时间，未确认时不能移除，公告汇总已读、已确认与未确认。 | 详情确认已阅，投递记录筛选未确认人员。 | `TestMessageCenter`、`TestMessageBrowser` 验证阅读与明确确认。 |
| 6.2 | 站内通知 | `expandNotice` 按用户、组、岗位、角色、部门和全站展开。 | 发布公告选择范围并填入对象标识。 | `TestMessageCenter`。本轮按要求排除租户投放。 |
| 6.2 | 邮件通知 | `notify.Mail` 支持 TLS SMTP、转义 HTML、受权限约束的附件和主备账号。 | 部署配置账号，在渠道与签名查看，发布时选邮件、HTML、附件及备用优先。 | `TestMailTLS`、`TestMailAttachment`、`TestMessageCenter`。上限 2 MiB，仅向验证邮箱投递。 |
| 6.2 | 短信通知 | `SaveSMSMapping` 为主备路由绑定阿里云或腾讯云签名、供应商模板编号与已发布版本，按声明顺序传参。 | 渠道与签名 → 选择已发布的模板、绑定签名、编辑、停用。 | `TestNotificationRoutes`、`TestDesignerSMSMapping`、`TestMessageBrowser`。实际厂商签名及发送由受信任中继完成。 |
| 6.2 | Webhook 通知 | `notify.Gateway` 通过受控 HTTPS 中继支持通用 Webhook、钉钉、企业微信和飞书。 | 部署加载渠道，发布时选择并在投递记录核对。 | `TestGateway`、`TestMessageCenter` 测试替身中继，尚未使用实际平台账户。 |
| 6.2 | 移动端推送 | `RegisterPushDevice` 和 `RevokePushDevice` 管理设备标识，每设备独立排队，出队时复查绑定，发现重复归属时暂停投递。 | 通知偏好添加、更新和移除设备。 | `TestPushDevicesAndDraft`、`TestPushDefaultOwnership`、`TestMessageBrowser`。默认设备外最多 8 台具名设备，真实手机推送需接入渠道。 |
| 6.2 | 定时通知 | `sendAt` 与 `delaySeconds` 分别指定绝对时间或相对延迟，`interval`、`repeat` 配置周期。 | 公告编辑器的定时、周期和告警合并区域。 | `TestMessageCenter`、`TestNotificationRoutes`。幂等重发不改变原计划时间。 |
| 6.2 | 批量通知 | 指定多个标识，按收件人游标分批展开，外部渠道由队列限流。 | 公告管理多对象输入，投递记录查看分渠道状态。 | `TestMessageCenter`。每次指定最多 200 个对象，展开每批 50 人，未做大规模外部压测。 |
| 6.3 | 通知模板 | `SaveNoticeTemplate` 校验分类、标题、正文、变量及按渠道覆盖的内容。 | 通知模板 → 新建模板，填写变量和多渠道内容，或一键打开报表提醒模板。 | `TestMessageCenter`。模板仅替换声明的变量，不执行脚本。 |
| 6.3 | 模板版本管理 | 每次保存追加版本，列表给出最新版本号，`NoticeCatalog` 检索各模板最后发布版本，`NoticeTemplateVersions` 查询单个模板的草稿和版本，草稿不覆盖已发布内容。 | 通知模板列表编辑、发布或恢复为新版本。 | `TestNotificationRoutes`、`TestMessageBrowser`。使用修订号防止同时编辑互相覆盖。 |
| 6.3 | 模板测试 | `PreviewNotice` 校验变量和渲染。`TestNotice` 仅试发给当前账号，保留投递编号。 | 编辑器选择语言与渠道、预览和试发，查看结果。 | `TestPushDevicesAndDraft`、`TestMessageBrowser`。试发也受订阅和频率限制。 |
| 6.3 | 用户通知偏好 | `NoticePreferences`、`SaveNoticePreferences` 保存分类和渠道规则，优先匹配具体分类，空渠道表示关闭。 | 通知偏好设置分类、语言、接收方式和联系人。 | `TestMessageCenter`。部分内部安全和审批事务提醒直接写站内信。 |
| 6.3 | 免打扰时段 | `contactSettings.due` 根据 IANA 时区和跨午夜静默期计算延迟，出队时重新核验。 | 通知偏好设置时区和免打扰起止时间。 | `TestMessageCenter`。超出公告有效期则不投递。 |
| 6.3 | 消息优先级 | 普通、重要、紧急分别记录，紧急可跨越静默期且使用更高的收件人限额，仍核对订阅。 | 发布公告选择优先级，收件箱显示提示。 | `inbox_settings.go`、`inbox_dispatch.go`。重要消息可另设明确确认。 |
| 6.3 | 多语言模板 | `renderNotice` 依次匹配语言加渠道、渠道、语言和默认文案。 | 编辑覆盖项，预览指定语言，用户在偏好里选语言。 | `TestMessageCenter`、`TestPushDevicesAndDraft`。当前支持简体中文和美式英语。 |
| 6.4 | 投递记录 | `NoticeDeliveries` 记录渲染后标题、正文、收件人、设备、渠道、发送时间和结果。 | 投递记录列表和详情，查看公告范围和渠道统计。 | `TestMessageCenter`。发布者限本人公告，所有者可管理全站。 |
| 6.4 | 状态与回执 | 队列区分等待、发送、已提交、已送达、失败、跳过、取消与结果未知。`ReceiveDeliveryReceipt` 核对签名路由和尝试序号。 | 投递记录筛选状态，人工核实后登记回执；中继可调用签名回执接口。 | `TestMessageCenter`。发送成功只计提交，真实送达须有回执。 |
| 6.4 | 失败重试 | `dispatchNotice` 对明确拒绝按 30 秒、60 秒退避，`UpdateDelivery` 对指定失败记录补发。 | 按渠道筛选并打开投递详情补发。 | `TestMessageCenter`。结果未知先核实，避免重复发送。 |
| 6.4 | 消息去重 | `issueMessage` 按发送人、事件编号和内容核对，同一公告、批次、用户与渠道设备有唯一记录。 | 发布、试发和业务调用携带稳定的 `eventId`。 | `TestPushDevicesAndDraft`、`TestNotificationRoutes`。同编号不同内容冲突。 |
| 6.4 | 渠道故障切换 | `claimNotice` 按主备配置选路，由明确失败触发后续渠道切换。 | 渠道与签名展示主备账号，发布可指定短信或邮件备用优先。 | `TestMessageCenter` 和 `TestNotificationRoutes` 验证双向切换。依赖已配置备用发送器。 |
| 6.4 | 消息频率限制 | `throttleNotice` 限制收件人、渠道、模板和业务类型，超限延后再试，发布与试发另有限次。 | 投递状态及详情显示限流等待原因。 | `inbox_dispatch.go`。跨实例共享限额需使用共享缓存，未做真实负载验证。 |
| 6.4 | 告警合并与抑制 | 同一告警按发送者、范围、渠道、分类和告警标识合并计数，恢复通知关闭合并窗口。 | 发布公告指定告警标识、合并秒数和是否恢复。 | `TestMessageCenter`。业务告警可在事务中调用 `announceAlert`。 |
| 6.4 | 投递统计 | `NoticeDeliveries` 按渠道和状态统计数量、耗时、已确认的费用和回执。 | 投递记录按现有筛选显示送达率、失败率、平均耗时和费用。 | `TestMessageCenter` 检查回执、费用与去重。计费以渠道或人工提供的费用为准。 |
| 7.1 | 登录日志 | `auditRuntime.access` 记录登录时间、客户端类别、网段、结果及凭据、二次验证等失败分类，网关原始记录可定位来源。 | 审计中心按登录类型筛选，网关查看原始请求来源，在线设备查看当前登录。 | `TestAuditPlusDatabase`、`TestAuditPlusBrowser`。增强档案不导出原始 IP 或设备指纹。 |
| 7.1 | 操作日志 | `protectOperation` 记录操作主体、模块和资源。关联访问事件提供结果、耗时与受限的 limit、offset 数值。 | 审计记录按操作和请求代号查询详情。 | `TestAuditFiles`、`TestAuditPlusDatabase`。不保存原始请求体或任意查询参数。 |
| 7.1 | 访问日志 | `gateway.record` 按路由模板、方法、响应状态、来源、耗时和请求标识分批写入。 | 网关访问记录、审计中心访问类型。 | `TestGatewayPolicyAndTrace`。有界队列超载或写入失败会计入丢弃数。 |
| 7.1 | 错误日志 | `recordFault` 对捕获的 panic 保留最多 12 帧函数和行号。网关按错误码、状态和解决备注管理处置。 | 审计详情查看调用栈，网关按错误或未处理筛选和登记解决记录。 | `TestAuditFiles`、`TestGatewayPolicyAndTrace`。普通业务错误没有 panic 调用栈。 |
| 7.1 | 文件日志 | `AuditLogFiles`、`AuditLogRead` 按日期和文件读取已签名 JSONL，支持级别、关键词检索与下载。 | 审计中心 → 文件日志，支持信息、警告和异常。 | `TestAuditFiles`、`TestAuditPlusBrowser`。可配置专用磁盘目录，仅浏览系统生成的脱敏文件。 |
| 7.1 | 数据权限审计 | `auditRuntime.projection` 记录人员代号、授权方式、角色、所需权限、附加权限、作用域、部门及访问判定。 | 审计记录展开授权依据和数据范围。 | `TestAuditPlusDatabase` 验证部门范围与拒绝记录。 |
| 7.1 | 数据变更审计 | `auditBefore` 和 `differences` 在操作事务内对比账号访问、部门、菜单等关键字段的前后值。 | 变更类型详情显示新增、取消或修改的字段。 | `TestAuditPlusDatabase`。限明确定义的关键数据，不记录所有业务表内容。 |
| 7.1 | 权限变更审计 | 角色、权限、组织成员、授权范围和字段规则进入白名单差异记录。 | 按变更及操作标识过滤，查看前后对比。 | `TestAuditPlusDatabase` 验证角色范围、团队和授权调整。 |
| 7.1 | 审计日志保护 | 全局只读权限独立授予，所有者管理签名链、来源校验、外部校验点、归档和保留期。 | 归档与校验设置 1 至 3650 天，文件日志按到期时间确认清理受管副本。 | `TestAuditPlusDatabase`、`TestAuditFiles`。保留数据库原始链，独立校验点须另行保管。 |
| 7.1 | 日志脱敏 | 事件仅收录固定字段，身份使用代号、IP 取网段、异常只保留函数名及行号，过滤正文、令牌、密钥和登录资料。 | 查询、导出和归档使用同一脱敏事件。 | `TestAuditFiles`、`TestAuditPlusDatabase` 核对原始敏感文本不出现在归档中。 |
| 7.4 | 系统初始化 | `platform.Open` 核对数据库归属和部署环境，`installDatabase` 初始化基础表及初始管理员，装配模块和菜单。 | 首次按部署配置启动，登录后查看维护与备份 → 版本与迁移。 | `TestEnvironmentAndRefresh`、`TestMaintenanceDatabase`。针对独立系统，不接管陌生库。 |
| 7.4 | 版本管理 | `MaintenanceInfo` 展示发行标识、提交、源时间、Go 版本、数据库方言与迁移记录。`ReleaseHistory` 记录已实际加载的不同版本。 | 版本与迁移、升级记录。 | `TestMaintenanceLifecycle` 验证版本变化追加、相同版本去重。未注入发行标签时可能显示 dev。 |
| 7.4 | 系统升级 | `PreflightUpgrade` 校验已演练快照、有效期、模块和当前迁移；启动执行受信任迁移。`PrepareRollback` 登记失败并用原版本恢复隔离副本。 | 快照执行升级预检，在升级记录确认回退演练。 | `TestMaintenanceDatabase`、`TestMaintenanceBrowser`。目标程序部署、验证新迁移与生产切换仍由运维控制。 |
| 7.4 | 数据备份 | `CreateBackup` 从一致性快照读取业务数据、库内配置和文件清单，输出分块认证加密归档。 | 维护与备份 → 立即备份、查看记录和密文摘要。 | `TestMaintenanceDatabase`、`TestVault`。源码、环境变量、证书及外部配置需单独保护。 |
| 7.4 | 定时备份 | `SaveBackupPlan` 与后台执行器设置周期和保留时间，专用备份目录由部署指定，失败通知所有者。 | 备份计划、下次执行时间、到期提醒和消息中心。 | `TestMaintenanceDatabase`。保留期到期提示复核，不自动删除历史备份。 |
| 7.4 | 数据恢复 | `DrillBackup` 和离线 `kitbackup drill` 按快照核验归属、空库、结构、记录和文件，标记演练库并记录结果。 | 选择成功快照，输入完整编号确认恢复演练，或在受控环境运行离线命令。 | `TestMaintenanceDatabase`、`TestMaintenanceOffline`。只写全新隔离目录与空库，不覆盖在线数据。 |
| 7.4 | 备份完整性检查 | `VerifyBackup` 重读归档，检查摘要、块认证、结束标记及文件内容，恢复时额外核对迁移、表结构和行数。 | 快照重新校验、演练和任务详情，离线 `kitbackup verify`。 | `TestVault`、`TestMaintenanceDatabase` 覆盖损坏文件、非空库和成功恢复。 |
| 7.4 | 数据清理 | 维护清单核对过期会话、挑战和临时票据，已结束的定时任务转入可恢复归档。备份临时文件随操作清理，日志磁盘副本到期单独确认。 | 数据清理预览、确认、批次历史与放回，审计中心清理副本。 | `TestMaintenanceLifecycle`、`TestMaintenanceBrowser`、`TestAuditFiles`。仅限受管对象，业务缓存与业务归档由相应模块处理。 |

相关部署与复核说明见[统一认证](federation.md)、[工作流与审批](workflow.md)、[消息中心](messages.md)、[审计中心](auditplus.md)和[系统维护与备份](maintenance.md)。
