# 权限、组织、基础设施、数据和模块核对表

按原需求表核对单系统的 76 项功能。服务端测试可在 server、extensions 目录检索，浏览器用例位于 web/e2e。外部服务验收范围见[总表](checklist.md)。

## 1.2 权限控制体系

| 章节 | 功能 | 服务端 | 操作入口 | 验证与适用范围 |
| --- | --- | --- | --- | --- |
| 1.2 | RBAC 角色权限 | Casbin 策略与 CopyRole、GrantRole、ChangeAccess | 角色与权限、授权管理 | TestOrganizationGrants，拒绝循环继承 |
| 1.2 | 动态菜单与路由 | Session 菜单树，SaveMenu 校验路由参数及外链 | 菜单管理和页面标签 | TestDynamicTree，页面按授权过滤 |
| 1.2 | API 接口权限 | Endpoints 自动读取当前挂载的路由，SetEndpoint 调整分组和附加权限 | 接口管理 | TestGatewayPolicyAndTrace，保留管理和登录入口 |
| 1.2 | 按钮级权限 | 按动作校验权限，响应返回可用操作 | 系统列表和生成页面控制操作按钮 | generator.spec.ts，接口再次校验 |
| 1.2 | 行级数据权限 | Principal.For 生成本人、部门、下级及指定部门过滤条件 | 角色与权限、附加授权 | TestAccountsRolesMenusAndFiles、TestOrganizationGrants |
| 1.2 | 字段级权限 | FieldRules、ProtectUser 和 Editable 分别限制展示、搜索、导出和写入 | 授权管理 → 字段权限 | TestOrganizationGrants，隐藏列表列只影响展示 |
| 1.2 | 资源级权限 | GrantResource、RevokeResource 和插件 Call.RequireResource | 授权管理 → 资源授权 | TestResourcePermissions、people.spec.ts，只读文件与显式注册的业务对象 |
| 1.2 | 多角色权限合并 | Combine 按动作合并数据范围，字段规则取更严格者 | 权限预览中的数据和字段范围 | TestOrganizationGrants |
| 1.2 | 临时授权 | 按起止时间复核角色与单项资源，在写入事务中复核身份 | 附加授权、资源授权 | TestPolicyStreamAcrossInstances、TestResourcePermissions |
| 1.2 | 权限预览与分析 | AccessPreview 及 RoleImpact 展开继承、岗位和直接分配 | 权限预览、角色影响范围 | TestRelationsAndRoleImpact，影响人数按在用账号去重 |
| 1.2 | 权限实时同步 | 事务提交版本号和定时授权边界，SSE 通知客户端重新加载会话 | 菜单、当前页与授权入口自动更新 | TestPolicyStreamAcrossInstances、people.spec.ts，实例轮询间隔 2 秒，接口不依赖浏览器同步 |

## 1.3 程序化访问与开放平台

| 章节 | 功能 | 服务端 | 操作入口 | 验证与适用范围 |
| --- | --- | --- | --- | --- |
| 1.3 | API Token | CreateCredential、RotateCredential、RevokeCredential | 访问凭据 | TestPersonalRotation、TestCredentialBridge，限制到期时间、来源和可用接口 |
| 1.3 | 服务账号 | CreateService 分配独立账号、角色、部门和访问凭据 | 访问凭据 → 服务账号 | TestCredentialBridge，服务账号不使用普通交互登录 |
| 1.3 | 应用管理 | CreateOAuthApp、SaveOAuthApp、授权码交换和会话撤销 | 统一认证 → 应用管理 | TestFederationSSO、TestApplicationLimits |
| 1.3 | 接口调用配额 | SetCallLimit 在数据库统一扣减分钟和日额度，程序凭据保留自身限额 | 接口管理 → 调用限额 | TestCallLimits、gateway.spec.ts，跨实例并发及 UTC 跨日 |
| 1.3 | 接口调用统计 | AccessUsage 按接口汇总成功、超限、耗时和收发字节 | 接口管理 → 用量统计、访问日志 | TestCallLimits、TestApplicationLimits，统计范围和丢弃提示见 [调用控制](gateway.md) |
| 1.3 | Webhook 事件订阅 | events 订阅、签名验证、投递日志、重试和失败重放 | 事件订阅 | TestEventLifecycle、TestOperationsEventJobs，真实目标需部署接收端 |

## 2.1 用户与组织架构

| 章节 | 功能 | 服务端 | 操作入口 | 验证与适用范围 |
| --- | --- | --- | --- | --- |
| 2.1 | 用户管理 | CreateUser、ChangeAccess、CloseAccount 和 exchange 用户导入导出 | 用户管理、数据导入导出、个人中心 | TestCloseAccount、TestExchangeLifecycle、people.spec.ts |
| 2.1 | 个人中心 | 个人资料和密码管理、SaveAvatar、SavePreferences | 账号菜单 → 个人中心、界面偏好 | TestAvatar、people.spec.ts，服务端只保存重编码的小图 |
| 2.1 | 部门管理 | SaveUnit 校验上级、负责人及成员，ChangeAccess 调整部门 | 部门管理、用户管理 | TestAccountsRolesMenusAndFiles、TestRelationsAndRoleImpact |
| 2.1 | 岗位管理 | OrgTeams 的岗位成员与 GrantRole | 岗位与用户组 → 岗位 | TestOrganizationGrants、TestRelationsAndRoleImpact |
| 2.1 | 用户组管理 | 按组维护成员和分配附加角色，删除组同步取消组授权 | 岗位与用户组 → 用户组、授权管理 | TestOrganizationGrants |
| 2.1 | 组织关系管理 | 主部门、主角色、跨部门岗位变更在同一事务写入 OrgChanges | 岗位与用户组 → 调岗记录 | TestRelationsAndRoleImpact、people.spec.ts |
| 2.1 | 数据归属与移交 | HandoverPreview、Handover 和 Handovers | 岗位与用户组 → 工作交接 | TestHandoverBatches、TestOxsHandover，按启用模块预览可移交数据 |

## 2.3 系统配置与参数中心

| 章节 | 功能 | 服务端 | 操作入口 | 验证与适用范围 |
| --- | --- | --- | --- | --- |
| 2.3 | 系统配置管理 | SiteControls、Configs 和业务 ReadConfig | 站点设置、参数设置 | TestSiteControls，密钥和数据库连接留在部署环境 |
| 2.3 | 配置热更新 | ConfigStatus 返回各实例所见版本和最近更新时间 | 站点设置 → 生效状态 | TestEnvironmentAndRefresh、settings.spec.ts |
| 2.3 | 配置版本管理 | ConfigHistory、ConfigDiff、RestoreConfig，版本检查防止覆盖并发修改 | 配置历史的对比与恢复 | TestSiteControls |
| 2.3 | 环境配置管理 | YISURKIT_ENVIRONMENT 区分开发、测试、预发布和生产，校验数据库环境标识 | 生效状态显示所在环境 | TestEnvironmentAndRefresh，每个环境独立建库 |
| 2.3 | 字典管理 | 配置字典与 DictionaryTree、SaveDictionaryTree | 数据字典、层级编辑 | TestSiteControls |
| 2.3 | 参数管理 | ConfigChange 校验字符串、数字、布尔值及 JSON | 参数设置的值类型和编辑器 | TestConfigs、settings.spec.ts |
| 2.3 | 功能开关 | SiteFeatures 按账号、角色及灰度比例计算 | 站点设置 → 功能开关 | TestSiteControls，不代替接口权限 |
| 2.3 | 系统维护模式 | PublicSite 返回公告，按维护时段限制访问并允许指定人员处理 | 站点设置、登录页和站内公告 | TestSiteControls |

## 2.4 国际化与界面配置

| 章节 | 功能 | 服务端 | 操作入口 | 验证与适用范围 |
| --- | --- | --- | --- | --- |
| 2.4 | 多语言管理 | 站点翻译词条和个人语言偏好 | 站点设置、界面偏好 | TestSiteControls，中英文内置词条 |
| 2.4 | 时区与区域设置 | 保存个人区域偏好，客户端按指定时区与格式展示 | 界面偏好 → 区域相关选项 | TestPersonalSettings，货币仅用于展示 |
| 2.4 | 主题管理 | 站点主题色、明暗模式与个人布局宽度 | 站点设置和界面偏好 | TestPersonalSettings、settings.spec.ts |
| 2.4 | 品牌配置 | PublicSite 返回名称、Logo、独立网站图标、登录页与版权信息 | 站点设置、登录页和浏览器标签 | platform.spec.ts、TestSiteControls |
| 2.4 | 用户界面偏好 | SavePreferences 保存首页、菜单、分页和列表选项，按账号在浏览器保存打开页面 | 界面偏好和可关闭的页面标签 | settings.spec.ts，列选择适用于提供此选项的桌面列表 |

## 3.1 平台底座与网关中间件

| 章节 | 功能 | 服务端 | 操作入口 | 验证与适用范围 |
| --- | --- | --- | --- | --- |
| 3.1 | 全栈管理平台底座 | app、httpkit、protocol 与 platform 分离，统一解码、校验、错误与分页 | 系统后台、Go 和 TypeScript 客户端 | TestHTTPContract、TestAccountsRolesMenusAndFiles |
| 3.1 | 统一请求上下文 | app.RequestID、cluster.Headers 和 Call 暴露追踪信息与当前身份 | 访问日志、追踪详情 | TestObserverTraceAndTemplate、TestTraceWhitelist |
| 3.1 | 网关中间件 | 请求日志、异常恢复、超时、TLS、请求大小限制和独立部署 API_ORIGINS | 接口文档查看允许的跨站来源、访问日志 | TestAPIOrigins，只有明确允许的网页和程序凭据可跨站访问 |
| 3.1 | 请求限流 | 缓存短期限流、接口规则、共享数据库配额 | 调用限额、接口列表和访问凭据 | TestCallLimits、TestApplicationLimits，按规则区分全站、来源 IP、账号、凭据和外部应用 |
| 3.1 | 请求幂等控制 | identity.Once 在业务事务中保存操作摘要和回执 | 新建用户、分配业务编号 | TestAccountsRolesMenusAndFiles、TestSequenceCatalog，重复请求复用相同幂等键 |
| 3.1 | API 版本管理 | /v1 路由，接口废弃时间、接替接口和变更检查 | 接口管理 → 接口列表 | TestGatewayLifecycle，kitgen -baseline 与旧文档比较 |
| 3.1 | OpenAPI 文档 | 根据实际挂载路由导出 OpenAPI、Swagger UI 与两份客户端 | 接口管理 → 接口文档 | TestRunningOpenAPI、TestGeneratedContract，kitgen -check |
| 3.1 | 实时通信管理 | SSE 和 WebSocket 会话复核、心跳和断开，订阅任务、消息及权限 | 通知、任务进度、报表实时刷新和动态菜单 | TestInboxLive、TestPolicyStreamAcrossInstances、TestDesignerEventVisibility |

## 3.2 数据库与数据源管理

| 章节 | 功能 | 服务端 | 操作入口 | 验证与适用范围 |
| --- | --- | --- | --- | --- |
| 3.2 | 多数据库适配 | 系统库支持 SQLite、MySQL、PostgreSQL。可选只读数据源另有 SQL Server、Oracle、达梦、人大金仓方言 | 数据源 → 添加数据源。只展示已编入的驱动 | TestSystemDatabase、TestHostedSystemDatabase、TestQueries。达梦、金仓需自备对应驱动，附加方言不承担系统库写入 |
| 3.2 | 多数据源管理 | SourceProviders 按部署别名解析连接，独立连接池、测试、启停和健康状态 | 数据源、测试连接 | TestSourceLifecycle、datasources.spec.ts，连接串仅保存在服务端 |
| 3.2 | 数据源权限控制 | 白名单、主角色、所有者列、导出与设计器开关共同限制数据集和字段 | 数据源、数据集、编辑字段 | TestReadOnlySource、TestSourceLifecycle |
| 3.2 | 数据库连接池 | storage.Options 和附加连接池控制上限、空闲数、寿命，记录等待和异常断开 | 数据源、查询趋势、服务监控 | TestObservedApplication、TestSourceLifecycle |
| 3.2 | 数据库版本迁移 | storage.Migrate 记录命名空间、版本与校验，拦截未完成的升级 | 系统维护、预检记录、代码生成变更预览 | TestMigrationMetadataAndFailedDDLGate、TestModuleRevisionMigration |
| 3.2 | 数据库事务管理 | storage.Within 传播同库事务，支持回滚和 AfterCommit，插件通过 Call.WriteContext 使用 | 业务写操作由服务端统一执行 | TestWithin，提交后的钩子失败返回 CommittedError，数据库变更已提交 |
| 3.2 | 慢查询管理 | SourceTrends 汇总用量、耗时和慢查询，系统库只保留来源与耗时 | 数据源与缓存 → 查询趋势 | TestObservedApplication、TestSequenceCatalog、datasources.spec.ts，系统库明细为实例内最近 100 次慢调用 |
| 3.2 | 数据集管理 | 配置表、字段、行过滤、参数、用途、角色和结果缓存，记录访问 | 数据集、缓存与查询 | TestSourceLifecycle、datasources.spec.ts |

## 3.3 缓存与分布式支撑

| 章节 | 功能 | 服务端 | 操作入口 | 验证与适用范围 |
| --- | --- | --- | --- | --- |
| 3.3 | 多缓存适配 | cache.Client 支持内存、Redis 与自定义 Backend | 部署配置、缓存与查询 | TestExternalCache、TestLocalExpiryIsolationAndStats、TestObservationRedis |
| 3.3 | 非关系型数据连接 | 扩展驱动 mongosource 通过连接别名接入 MongoDB | 数据源 → 选择已编入的驱动 | TestMongoOptions，TestLocalMongo 需本机数据库程序 |
| 3.3 | 缓存管理 | 数据集按前缀管理条数、空间和有效期，清理限定受管范围 | 数据集、缓存与查询 | TestSourceLifecycle |
| 3.3 | 缓存监控 | 记录命中率、耗时、占用和可用性 | 缓存与查询、运行监控 | TestObservationRedis、TestMemoryMetric |
| 3.3 | 缓存一致性 | 数据集、连接修订和清理版本参与缓存键，跨实例读取共享版本 | 清理缓存、修改连接或数据集 | TestSourceLifecycle，外部写入数据不自动通知，强时效查询应关闭缓存 |
| 3.3 | 分布式锁 | Acquire、Renew 和 Release 依据租约持有人、期限互斥 | 应用服务接口，任务中心可查看任务租约 | TestLeaseLocal、TestLeaseRedis |
| 3.3 | 分布式 ID | identity.ID 与事务内 NextNumber，编号规则支持前缀、日期和宽度 | 数据源与缓存 → 编号规则 | TestNumberRule、TestSequenceCatalog、datasources.spec.ts |
| 3.3 | 消息队列适配 | queue 和 redisqueue 提供发布、领取、确认、延期重试和过期重领 | 开发者可选消息代理，任务中心单独管理持久任务 | TestConsume、TestRedisBroker、TestRedisExpiry |

## 4.4 数据生命周期管理

| 章节 | 功能 | 服务端 | 操作入口 | 验证与适用范围 |
| --- | --- | --- | --- | --- |
| 4.4 | 统一回收站 | 回收索引关联业务记录、文章和文件，恢复或清除前校验版本 | 回收站 → 回收记录 | TestRecycle、TestOxsLifecycle |
| 4.4 | 数据变更历史 | 变更前后投影、字段差异、授权历史、配置历史和业务版本 | 审计中心、授权管理、配置历史、文章版本 | TestAuditPlusDatabase、TestRelationsAndRoleImpact、TestSiteControls，敏感内容不进入日志 |
| 4.4 | 数据归档 | 按业务类型、状态和时间段预览，确认时复核版本，快照独立加密 | 回收站 → 业务归档 | TestBusinessRetention、retention.spec.ts，覆盖已关闭工单和已下架文章 |
| 4.4 | 数据脱敏 | secret.Mask 处理手机、邮箱、证件号、姓名和全遮盖，另有角色字段策略 | 数据集 → 显示方式、角色字段权限 | TestDisplayMasks、TestOrganizationGrants、datasources.spec.ts，遮盖列不能用原文筛选 |
| 4.4 | 数据保留策略 | 分类型配置归档等待期和保留天数，定时清理到期副本。系统维护提供过期记录预览 | 回收站 → 保留规则、系统维护 → 数据清理 | TestBusinessRetention、TestMaintenanceDatabase，仅清理到期副本，原业务记录保留 |

## 8.4 模块化扩展与应用管理

| 章节 | 功能 | 服务端 | 操作入口 | 验证与适用范围 |
| --- | --- | --- | --- | --- |
| 8.4 | 模块注册机制 | moduleSpec 与 Plugin 声明标识、名称、说明、版本、依赖和初始化回调 | 接口管理 → 功能模块 | TestInstancePlugin、TestModuleAccess |
| 8.4 | 模块管理 | ModulePlanFor 校验授权和依赖，按清单装配接口、任务和页面 | 启动模块、功能模块 | TestStartupSettings、modules.spec.ts，启动配置在下次启动或重建时生效 |
| 8.4 | 模块生命周期 | 模块变更表跟踪安装、启停、升级与卸载，逆序停止，阻止版本降级 | 功能模块 → 变更记录、本地插件注册命令 | TestModuleLifecycle、TestPluginLink、plugin.spec.ts，卸载保留源码和数据 |
| 8.4 | 模块资源注册 | 统一注册 API、菜单、权限、字典、参数、通知模板 | 菜单、角色、字典、参数、通知模板 | TestPluginDefaults、plugin.spec.ts，初始化不覆盖后续人工修改 |
| 8.4 | 模块数据库迁移 | 独立迁移命名空间与初始数据登记 | 系统维护、模块变更记录 | TestInstancePlugin、TestModuleLifecycle、TestPluginDefaults |
| 8.4 | 模块事件机制 | 事件定义、事务内发布、订阅、异步投递和跨模块任务 | 事件订阅、任务中心、追踪 | TestEventLifecycle、TestOperationsEventJobs |
| 8.4 | 扩展接口 | Config、Host、Services 与 Provider 注入数据库、缓存、认证、文件和消息能力 | 装配代码、部署配置、各模块状态页 | TestHostedSystemDatabase、TestExternalCache、TestProviderBoundary |
| 8.4 | 模块脚手架 | ScaffoldPlugin 与 kit plugin 共用模板，生成接口、权限、页面和注册文件 | 本机启动模块 → 新建插件 | TestScaffoldPlugin、plugin.spec.ts，正式部署不开放项目写入 |
| 8.4 | 模块依赖管理 | 按依赖顺序装配，检查缺失、循环和最低兼容版本 | 启动模块自动补齐依赖，功能模块查看关联 | TestProfileDependencies、TestInstancePlugin |
| 8.4 | 模块授权管理 | 按产品、版本、套餐匹配可用清单，业务入口可追加角色权限 | 功能模块、角色与权限 | TestModuleAccess、modules.spec.ts。租户维度暂缓 |
