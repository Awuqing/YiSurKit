# 权限、组织、基础设施与模块

[核对目录](checklist.md) · [系统](system.md) · [组织与配置](governance.md) · [数据库与缓存](infrastructure.md) · [插件](plugins.md)

可在 [server](../server)、[extensions](../extensions) 查找 Go 测试，在 [web/e2e](../web/e2e) 查找浏览器用例。

## 1.2 权限控制

| 功能与入口 | 实现、验证与限制 |
| --- | --- |
| **RBAC 角色权限**<br>角色与权限、授权管理 | Casbin 策略与 CopyRole、GrantRole、ChangeAccess<br>`TestOrganizationGrants`，拒绝循环继承 |
| **动态菜单与路由**<br>菜单管理和页面标签 | Session 菜单树，SaveMenu 校验路由参数及外链<br>`TestDynamicTree`，页面按授权过滤 |
| **API 接口权限**<br>接口管理 | Endpoints 自动读取当前挂载的路由，SetEndpoint 调整分组和附加权限<br>`TestGatewayPolicyAndTrace`，保留管理和登录入口 |
| **按钮级权限**<br>系统列表和生成页面控制操作按钮 | 按动作校验权限，响应返回可用操作<br>`generator.spec.ts`，接口再次校验 |
| **行级数据权限**<br>角色与权限、附加授权 | Principal.For 生成本人、部门、下级及指定部门过滤条件<br>`TestAccountsRolesMenusAndFiles`、`TestOrganizationGrants` |
| **字段级权限**<br>授权管理 → 字段权限 | FieldRules、ProtectUser 和 Editable 分别限制展示、搜索、导出和写入<br>`TestOrganizationGrants`，隐藏列表列只影响展示 |
| **资源级权限**<br>授权管理 → 资源授权 | GrantResource、RevokeResource 和插件 Call.RequireResource<br>`TestResourcePermissions`、`people.spec.ts`，只读文件与显式注册的业务对象 |
| **多角色权限合并**<br>权限预览中的数据和字段范围 | Combine 按动作合并数据范围，字段规则取更严格者<br>`TestOrganizationGrants` |
| **临时授权**<br>附加授权、资源授权 | 按起止时间复核角色与单项资源，在写入事务中复核身份<br>`TestPolicyStreamAcrossInstances`、`TestResourcePermissions` |
| **权限预览与分析**<br>权限预览、角色影响范围 | AccessPreview 及 RoleImpact 展开继承、岗位和直接分配<br>`TestRelationsAndRoleImpact`，影响人数按在用账号去重 |
| **权限实时同步**<br>菜单、当前页与授权入口自动更新 | 事务提交版本号和定时授权边界，SSE 通知客户端重新加载会话<br>`TestPolicyStreamAcrossInstances`、`people.spec.ts`，实例轮询间隔 2 秒，接口不依赖浏览器同步 |

## 1.3 应用与接口

| 功能与入口 | 实现、验证与限制 |
| --- | --- |
| **API Token**<br>访问凭据 | CreateCredential、RotateCredential、RevokeCredential<br>`TestPersonalRotation`、`TestCredentialBridge`，限制到期时间、来源和可用接口 |
| **服务账号**<br>访问凭据 → 服务账号 | CreateService 分配独立账号、角色、部门和访问凭据<br>`TestCredentialBridge`，服务账号不使用普通交互登录 |
| **应用管理**<br>统一认证 → 应用管理 | CreateOAuthApp、SaveOAuthApp、授权码交换和会话撤销<br>`TestFederationSSO`、`TestApplicationLimits` |
| **接口调用配额**<br>接口管理 → 调用限额 | SetCallLimit 在数据库统一扣减分钟和日额度，程序凭据保留自身限额<br>`TestCallLimits`、`gateway.spec.ts`，跨实例并发及 UTC 跨日 |
| **接口调用统计**<br>接口管理 → 用量统计、访问日志 | AccessUsage 按接口汇总成功、超限、耗时和收发字节<br>`TestCallLimits`、`TestApplicationLimits`，统计范围和丢弃提示见 [调用控制](gateway.md) |
| **Webhook 事件订阅**<br>事件订阅 | events 订阅、签名验证、投递日志、重试和失败重放<br>`TestEventLifecycle`、`TestOperationsEventJobs`，真实目标需部署接收端 |

## 2.1 用户与组织

| 功能与入口 | 实现、验证与限制 |
| --- | --- |
| **用户管理**<br>用户管理、数据导入导出、个人中心 | CreateUser、ChangeAccess、CloseAccount 和 exchange 用户导入导出<br>`TestCloseAccount`、`TestExchangeLifecycle`、`people.spec.ts` |
| **个人中心**<br>账号菜单 → 个人中心、界面偏好 | 个人资料和密码管理、SaveAvatar、SavePreferences<br>`TestAvatar`、`people.spec.ts`，服务端只保存重编码的小图 |
| **部门管理**<br>部门管理、用户管理 | SaveUnit 校验上级、负责人及成员，ChangeAccess 调整部门<br>`TestAccountsRolesMenusAndFiles`、`TestRelationsAndRoleImpact` |
| **岗位管理**<br>岗位与用户组 → 岗位 | OrgTeams 的岗位成员与 GrantRole<br>`TestOrganizationGrants`、`TestRelationsAndRoleImpact` |
| **用户组管理**<br>岗位与用户组 → 用户组、授权管理 | 按组维护成员和分配附加角色，删除组同步取消组授权<br>`TestOrganizationGrants` |
| **组织关系管理**<br>岗位与用户组 → 调岗记录 | 主部门、主角色、跨部门岗位变更在同一事务写入 OrgChanges<br>`TestRelationsAndRoleImpact`、`people.spec.ts` |
| **数据归属与移交**<br>岗位与用户组 → 工作交接 | HandoverPreview、Handover 和 Handovers<br>`TestHandoverBatches`、`TestOxsHandover`，按启用模块预览可移交数据 |

## 2.3 系统配置

| 功能与入口 | 实现、验证与限制 |
| --- | --- |
| **系统配置管理**<br>站点设置、参数设置 | SiteControls、Configs 和业务 ReadConfig<br>`TestSiteControls`，密钥和数据库连接留在部署环境 |
| **配置热更新**<br>站点设置 → 生效状态 | ConfigStatus 返回各实例所见版本和最近更新时间<br>`TestEnvironmentAndRefresh`、`settings.spec.ts` |
| **配置版本管理**<br>配置历史的对比与恢复 | ConfigHistory、ConfigDiff、RestoreConfig，版本检查防止覆盖并发修改<br>`TestSiteControls` |
| **环境配置管理**<br>生效状态显示所在环境 | YISURKIT_ENVIRONMENT 区分开发、测试、预发布和生产，校验数据库环境标识<br>`TestEnvironmentAndRefresh`，每个环境独立建库 |
| **字典管理**<br>数据字典、层级编辑 | 配置字典与 DictionaryTree、SaveDictionaryTree<br>`TestSiteControls` |
| **参数管理**<br>参数设置的值类型和编辑器 | ConfigChange 校验字符串、数字、布尔值及 JSON<br>`TestConfigs`、`settings.spec.ts` |
| **功能开关**<br>站点设置 → 功能开关 | SiteFeatures 按账号、角色及灰度比例计算<br>`TestSiteControls`，不代替接口权限 |
| **系统维护模式**<br>站点设置、登录页和站内公告 | PublicSite 返回公告，按维护时段限制访问并允许指定人员处理<br>`TestSiteControls` |

## 2.4 语言与外观

| 功能与入口 | 实现、验证与限制 |
| --- | --- |
| **多语言管理**<br>站点设置、界面偏好 | 站点翻译词条和个人语言偏好<br>`TestSiteControls`，中英文内置词条 |
| **时区与区域设置**<br>界面偏好 → 区域相关选项 | 保存个人区域偏好，客户端按指定时区与格式展示<br>`TestPersonalSettings`，货币仅用于展示 |
| **主题管理**<br>站点设置和界面偏好 | 站点主题色、明暗模式与个人布局宽度<br>`TestPersonalSettings`、`settings.spec.ts` |
| **品牌配置**<br>站点设置、登录页和浏览器标签 | PublicSite 返回名称、Logo、独立网站图标、登录页与版权信息<br>`platform.spec.ts`、`TestSiteControls` |
| **用户界面偏好**<br>界面偏好和可关闭的页面标签 | SavePreferences 保存首页、菜单、分页和列表选项，按账号在浏览器保存打开页面<br>`settings.spec.ts`，列选择适用于提供此选项的桌面列表 |

## 3.1 网关与请求

| 功能与入口 | 实现、验证与限制 |
| --- | --- |
| **全栈管理平台底座**<br>系统后台、Go 和 TypeScript 客户端 | app、httpkit、protocol 与 platform 分离，统一解码、校验、错误与分页<br>`TestHTTPContract`、`TestAccountsRolesMenusAndFiles` |
| **统一请求上下文**<br>访问日志、追踪详情 | app.RequestID、cluster.Headers 和 Call 暴露追踪信息与当前身份<br>`TestObserverTraceAndTemplate`、`TestTraceWhitelist` |
| **网关中间件**<br>接口文档查看允许的跨站来源、访问日志 | 请求日志、异常恢复、超时、TLS、请求大小限制和独立部署 API_ORIGINS<br>`TestAPIOrigins`，只有明确允许的网页和程序凭据可跨站访问 |
| **请求限流**<br>调用限额、接口列表和访问凭据 | 缓存短期限流、接口规则、共享数据库配额<br>`TestCallLimits`、`TestApplicationLimits`，按规则区分全站、来源 IP、账号、凭据和外部应用 |
| **请求幂等控制**<br>新建用户、分配业务编号 | identity.Once 在业务事务中保存操作摘要和回执<br>`TestAccountsRolesMenusAndFiles`、`TestSequenceCatalog`，重复请求复用相同幂等键 |
| **API 版本管理**<br>接口管理 → 接口列表 | /v1 路由，接口废弃时间、接替接口和变更检查<br>`TestGatewayLifecycle`，kitgen -baseline 与旧文档比较 |
| **OpenAPI 文档**<br>接口管理 → 接口文档 | 根据实际挂载路由导出 OpenAPI、Swagger UI 与两份客户端<br>`TestRunningOpenAPI`、`TestGeneratedContract`，kitgen -check |
| **实时通信管理**<br>通知、任务进度、报表实时刷新和动态菜单 | SSE 和 WebSocket 会话复核、心跳和断开，订阅任务、消息及权限<br>`TestInboxLive`、`TestPolicyStreamAcrossInstances`、`TestDesignerEventVisibility` |

## 3.2 数据库与数据源

| 功能与入口 | 实现、验证与限制 |
| --- | --- |
| **多数据库适配**<br>数据源 → 添加数据源。只展示已编入的驱动 | 系统库支持 SQLite、MySQL、PostgreSQL。可选只读数据源另有 SQL Server、Oracle、达梦、人大金仓方言<br>`TestSystemDatabase`、`TestHostedSystemDatabase`、`TestQueries`。达梦、金仓需自备对应驱动，附加方言不承担系统库写入 |
| **多数据源管理**<br>数据源、测试连接 | SourceProviders 按部署别名解析连接，独立连接池、测试、启停和健康状态<br>`TestSourceLifecycle`、`datasources.spec.ts`，连接串仅保存在服务端 |
| **数据源权限控制**<br>数据源、数据集、编辑字段 | 白名单、主角色、所有者列、导出与设计器开关共同限制数据集和字段<br>`TestReadOnlySource`、`TestSourceLifecycle` |
| **数据库连接池**<br>数据源、查询趋势、服务监控 | storage.Options 和附加连接池控制上限、空闲数、寿命，记录等待和异常断开<br>`TestObservedApplication`、`TestSourceLifecycle` |
| **数据库版本迁移**<br>系统维护、预检记录、代码生成变更预览 | storage.Migrate 记录命名空间、版本与校验，拦截未完成的升级<br>`TestMigrationMetadataAndFailedDDLGate`、`TestModuleRevisionMigration` |
| **数据库事务管理**<br>业务写操作由服务端统一执行 | storage.Within 传播同库事务，支持回滚和 AfterCommit，插件通过 Call.WriteContext 使用<br>`TestWithin`，提交后的钩子失败返回 CommittedError，数据库变更已提交 |
| **慢查询管理**<br>数据源与缓存 → 查询趋势 | SourceTrends 汇总用量、耗时和慢查询，系统库只保留来源与耗时<br>`TestObservedApplication`、`TestSequenceCatalog`、`datasources.spec.ts`，系统库明细为实例内最近 100 次慢调用 |
| **数据集管理**<br>数据集、缓存与查询 | 配置表、字段、行过滤、参数、用途、角色和结果缓存，记录访问<br>`TestSourceLifecycle`、`datasources.spec.ts` |

## 3.3 缓存与队列

| 功能与入口 | 实现、验证与限制 |
| --- | --- |
| **多缓存适配**<br>部署配置、缓存与查询 | cache.Client 支持内存、Redis 与自定义 Backend<br>`TestExternalCache`、`TestLocalExpiryIsolationAndStats`、`TestObservationRedis` |
| **非关系型数据连接**<br>数据源 → 选择已编入的驱动 | 扩展驱动 mongosource 通过连接别名接入 MongoDB<br>`TestMongoOptions`，`TestLocalMongo` 需本机数据库程序 |
| **缓存管理**<br>数据集、缓存与查询 | 数据集按前缀管理条数、空间和有效期，清理限定受管范围<br>`TestSourceLifecycle` |
| **缓存监控**<br>缓存与查询、运行监控 | 记录命中率、耗时、占用和可用性<br>`TestObservationRedis`、`TestMemoryMetric` |
| **缓存一致性**<br>清理缓存、修改连接或数据集 | 数据集、连接修订和清理版本参与缓存键，跨实例读取共享版本<br>`TestSourceLifecycle`，外部写入数据不自动通知，强时效查询应关闭缓存 |
| **分布式锁**<br>应用服务接口，任务中心可查看任务租约 | Acquire、Renew 和 Release 依据租约持有人、期限互斥<br>`TestLeaseLocal`、`TestLeaseRedis` |
| **分布式 ID**<br>数据源与缓存 → 编号规则 | identity.ID 与事务内 NextNumber，编号规则支持前缀、日期和宽度<br>`TestNumberRule`、`TestSequenceCatalog`、`datasources.spec.ts` |
| **消息队列适配**<br>开发者可选消息代理，任务中心单独管理持久任务 | queue 和 redisqueue 提供发布、领取、确认、延期重试和过期重领<br>`TestConsume`、`TestRedisBroker`、`TestRedisExpiry` |

## 4.4 数据留存

| 功能与入口 | 实现、验证与限制 |
| --- | --- |
| **统一回收站**<br>回收站 → 回收记录 | 回收索引关联业务记录、文章和文件，恢复或清除前校验版本<br>`TestRecycle`、`TestOxsLifecycle` |
| **数据变更历史**<br>审计中心、授权管理、配置历史、文章版本 | 变更前后投影、字段差异、授权历史、配置历史和业务版本<br>`TestAuditPlusDatabase`、`TestRelationsAndRoleImpact`、`TestSiteControls`，敏感内容不进入日志 |
| **数据归档**<br>回收站 → 业务归档 | 按业务类型、状态和时间段预览，确认时复核版本，快照独立加密<br>`TestBusinessRetention`、`retention.spec.ts`，覆盖已关闭工单和已下架文章 |
| **数据脱敏**<br>数据集 → 显示方式、角色字段权限 | secret.Mask 处理手机、邮箱、证件号、姓名和全遮盖，另有角色字段策略<br>`TestDisplayMasks`、`TestOrganizationGrants`、`datasources.spec.ts`，遮盖列不能用原文筛选 |
| **数据保留策略**<br>回收站 → 保留规则、系统维护 → 数据清理 | 分类型配置归档等待期和保留天数，定时清理到期副本。系统维护提供过期记录预览<br>`TestBusinessRetention`、`TestMaintenanceDatabase`，仅清理到期副本，原业务记录保留 |

## 8.4 模块与插件

| 功能与入口 | 实现、验证与限制 |
| --- | --- |
| **模块注册机制**<br>接口管理 → 功能模块 | moduleSpec 与 Plugin 声明标识、名称、说明、版本、依赖和初始化回调<br>`TestInstancePlugin`、`TestModuleAccess` |
| **模块管理**<br>启动模块、功能模块 | ModulePlanFor 校验授权和依赖，按清单装配接口、任务和页面<br>`TestStartupSettings`、`modules.spec.ts`，启动配置在下次启动或重建时生效 |
| **模块生命周期**<br>功能模块 → 变更记录、本地插件注册命令 | 模块变更表跟踪安装、启停、升级与卸载，逆序停止，阻止版本降级<br>`TestModuleLifecycle`、`TestPluginLink`、`plugin.spec.ts`，卸载保留源码和数据 |
| **模块资源注册**<br>菜单、角色、字典、参数、通知模板 | 统一注册 API、菜单、权限、字典、参数、通知模板<br>`TestPluginDefaults`、`plugin.spec.ts`，初始化不覆盖后续人工修改 |
| **模块数据库迁移**<br>系统维护、模块变更记录 | 独立迁移命名空间与初始数据登记<br>`TestInstancePlugin`、`TestModuleLifecycle`、`TestPluginDefaults` |
| **模块事件机制**<br>事件订阅、任务中心、追踪 | 事件定义、事务内发布、订阅、异步投递和跨模块任务<br>`TestEventLifecycle`、`TestOperationsEventJobs` |
| **扩展接口**<br>装配代码、部署配置、各模块状态页 | Config、Host、Services 与 Provider 注入数据库、缓存、认证、文件和消息能力<br>`TestHostedSystemDatabase`、`TestExternalCache`、`TestProviderBoundary` |
| **模块脚手架**<br>本机启动模块 → 新建插件 | ScaffoldPlugin 与 kit plugin 共用模板，生成接口、权限、页面和注册文件<br>`TestScaffoldPlugin`、`plugin.spec.ts`，正式部署不开放项目写入 |
| **模块依赖管理**<br>启动模块自动补齐依赖，功能模块查看关联 | 按依赖顺序装配，检查缺失、循环和最低兼容版本<br>`TestProfileDependencies`、`TestInstancePlugin` |
| **模块授权管理**<br>功能模块、角色与权限 | 按产品、版本、套餐匹配可用清单，业务入口可追加角色权限<br>`TestModuleAccess`、`modules.spec.ts`。租户维度暂缓 |
