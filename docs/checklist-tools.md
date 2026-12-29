# 存储、文件、数据交换与低代码工具验收

按原清单 3.4、4.1 至 4.3、8.1 至 8.3 的 57 个子功能逐行核对。范围是单系统。表中接口名可在 `server/pkg/platform` 的对应模块及生成的 SDK 中查找。其余 Go 文件名相对于 `server/pkg`，前端功能目录相对于 `web/src/features`。

「浏览器」指 [tools.spec.ts](../web/e2e/tools.spec.ts) 在本机回环、隔离 SQLite、桌面 Chrome 上的操作。每条用例使用独立项目目录和测试账号。移动宽度页面不代表实体手机测试。「源码」说明该细节核对了实现，未单独执行该分支。测试名称指可重复运行的用例，不表示已连接云厂商或生产环境。

## 存储与文件

部署条件和限制见[存储策略及媒体库](oxs.md)。

| 章节 | 子功能 | 服务端入口及能力 | 界面或调用 | 验证和边界 |
| --- | --- | --- | --- | --- |
| 3.4 | 多云对象存储 | `blob` 与 `oxs` 按配置选择本地、MinIO、七牛、OSS、COS、OBS、S3 或 R2 | 存储策略 → 存储节点，选择驱动、桶和连接别名 | 本地 MinIO 经 HTTPS 用 MinIO、S3 两个驱动上传、读回、删除并复查。其他云端请求由 `TestProviderRequests`、`TestOxsProviders` 模拟验证 |
| 3.4 | 多存储实例 | `OxsPolicy` 维护默认节点及最多 24 个自定义节点，密钥从服务端环境读取，历史文件保留原定位 | 存储节点新增、停用、保存，原文件接口继续可读 | `TestOxsLifecycle`、`TestOxsDisabledCompatibility` |
| 3.4 | 存储策略 | `oxs/policy.go` 按实际类型、模块及大小从上到下匹配，未命中使用默认节点 | 存储策略维护路由范围与先后顺序 | `TestPolicyAndLocation`。本轮不处理多租户路由 |
| 3.4 | 存储健康检查 | `OxsProbe` 写、读、校验和清除随机小对象，报告阶段性故障及空间 | 存储节点 → 检测 | `TestOxsLifecycle`。本地可查系统剩余空间，云容量按配置上限和本站用量估算 |
| 3.4 | 存储迁移 | `OxsMigrate` 复制、回读并校验分片和全文件摘要，事务切换引用，失败保留源文件 | 迁移与流量选择源和目标，按剩余数量继续 | `TestMigrationChecksAndRollback`、`TestOxsLifecycle`。每次请求处理一个实体 |
| 3.4 | 存储统计 | `OxsStatus` 统计文件数、逻辑空间、去重占用、近 30 个 UTC 日读取与收发量 | 按节点查看空间表、流量合计和每日趋势图 | 浏览器验证图表，`TestOxsLifecycle` 核对空间。只统计本站访问 |
| 4.1 | 媒体库管理 | `OxsAssets`、`OxsRead`、`OxsChange` 支持检索、读写、分类、移动和回收 | 媒体库可筛文件名、目录、分类和引用，表单复用 `FilePicker` | 浏览器上传及业务引用，`TestOxsHandover`、`TestOxsLifecycle` 覆盖分类和可见性 |
| 4.1 | 文件夹管理 | `OxsFolders`、`OxsFolder` 管理八级目录及继承权限，批量移动、授权和移除空目录，冲突整批撤回 | 我的目录 → 批量处理目录 | 浏览器移动两个目录，`TestOxsLifecycle` 覆盖继承和冲突，每批最多 20 个互不嵌套的目录 |
| 4.1 | 大文件分片上传 | `OxsBegin`、`OxsPart`、`OxsFinish`、`OxsAbort` 维护会话、缺片补传和校验发布 | 上传窗口显示进度、速度、剩余时间，支持暂停、继续与取消 | `TestOxsLifecycle` 验证分片读取。浏览器每次最多三片并发，单文件 128 MiB，续传限 24 小时 |
| 4.1 | 文件秒传与去重 | `OxsBegin` 在同一账号、节点、类型、大小和摘要范围选有效实体，发布时复核，按逻辑文件计配额 | 选择已有内容后由 `oxs/transfer.ts` 跳过已复用的分片 | `TestOxsLifecycle` 验证复用后独立删除，不跨账号复用 |
| 4.1 | 图片处理 | 服务端按新文件重新检查类型、大小和完整性 | `oxs/ImageOptions.tsx` 在浏览器居中方裁、缩放、压缩、转换 PNG/JPEG/WebP、制作缩略图及加水印 | 浏览器对本地 PNG 设置方裁、180 像素缩略图和水印，上传 WebP。仅单张不超过 16 MiB、3200 万像素 |
| 4.1 | 扫码上传 | `OxsTicket` 绑定账号、目录、引用和 1 至 60 分钟期限，文件发布时消费一次 | 扫码上传生成二维码，目标页面确认目录和引用后上传 | 浏览器使用同源票据在 390 像素宽页面上传并验证不可复用，`TestOxsLifecycle` 检查跨账号拒绝，未使用实体摄像头 |
| 4.1 | 在线文件预览 | `OxsRead` 分片读取，`oxs/office.go` 限量提取 DOCX、XLSX、PPTX 文字 | 支持图片、音视频、PDF、文本和 Office 文本预览 | `TestOfficeText`。Office 限 4 MiB，不还原版式。音视频和 PDF 取决于浏览器解码支持 |
| 4.1 | 批量文件处理 | 多文件逐个上传，`OxsRead` 逐文件授权，`OxsChange` 批量移动、分类、回收或删除 | 多选后批量下载或打包 ZIP，`oxs/archive.ts` 在浏览器压缩 | 浏览器批量上传两个文本并与图片打包，验证 ZIP 头、条数、文件名和压缩效果。总量不超过 128 MiB |
| 4.2 | 文件访问权限 | `OxsChange` 支持私有、用户、角色、部门、可见范围和关联工单，`OxsShare` 支持站点所有者主动公开 | 文件管理 → 设置权限或分享链接 | `TestOxsChecks`、浏览器匿名访问与撤销。长期公开限无到期时间的普通现行文件，最大 4 MiB |
| 4.2 | 临时访问链接 | `OxsShare` 限时、限次、预览或下载，事务扣次，撤销和修订变更都会使旧链接失效 | 管理 → 分享链接，设置有效时间、次数及预览方式 | `TestOxsLifecycle` 核验单次访问。预览也消耗次数，不能阻止浏览器保存可见内容 |
| 4.2 | 文件引用管理 | `OxsReferences` 查手工标记、工单、消息、任务及计划、表单附件。表单提交同事务建索引，旧密文回查，未确认安全时保留 | 管理 → 业务引用，按权限隐藏对象编号，外部应用需主动登记 | `TestOxsChecks`、`TestOxsReferencesWithoutMediaLibrary`、浏览器登记查询。旧记录回查有 2000 条、16 MiB 上限 |
| 4.2 | 文件版本管理 | `OxsFinish` 发布同扩展名的新版本，`OxsAssets` 列历史，`OxsChange` 恢复并保留被替换版本 | 上传新版本、历史版本和恢复 | `TestOxsLifecycle` 验证版本切换及恢复 |
| 4.2 | 文件回收站 | `OxsChange` 软删除、还原、永久删除，后台任务按策略清理并重试对象删除 | 媒体库 → 回收站，存储策略设置保留天数 | `TestOxsLifecycle`、`TestOxsChecks`。永久清理天数为 0 时关闭 |
| 4.2 | 文件生命周期 | `platform/oxs_media.go` 清理过期分片、票据、过期文件和符合保留规则的未引用临时文件 | 上传时标为临时文件，存储策略设置回收期限 | `TestOxsChecks` 验证已关联和未关联文件分流。自动回收临时文件默认关闭 |
| 4.2 | 存储配额管理 | `platform/oxs_upload.go` 校验站点、用户、部门及节点空间，包含在途预留和单文件上限 | 存储策略配置限额并查看用量 | `TestOxsLifecycle`、`TestOxsHandover`。本轮不处理多租户配额 |
| 4.2 | 文件访问审计 | 管理写入随事务记录，文件读、预览及匿名链接读取分别记录操作者或匿名来源和文件编号 | 系统审计检索文件事件，如 `PreviewFile`、`OxsPublicDownload` | `TestOxsHandover` 检查原上传日志。其他事件按 `oxs_media.go`、`oxs_transfer.go` 源码核对 |
| 4.2 | 上传安全检查 | 上传前及合并时校验扩展名、内容签名、字节数及摘要，可选本机 clamd 整文件扫描，配置后故障拒绝发布 | 存储策略显示扫描配置，服务端设置 `YISURKIT_OXS_CLAMD_SOCKET` | `TestScanFrames`、`TestOxsScanner`、`TestOxsLifecycle`。扫描默认关闭，模拟本地协议，未接真实特征库 |

## 数据交换

当前[数据交换](exchange.md)限定站点所有者及用户、部门两类资料。

| 章节 | 子功能 | 服务端入口及能力 | 界面或调用 | 验证和边界 |
| --- | --- | --- | --- | --- |
| 4.3 | Excel 导入 | `ExchangeSample`、`ExchangeHeaders`、`ExchangeSubmit` 提供样表、映射识别、校验、跳过重复或按版本更新 | 导入资料 → 下载模板、识别字段、仅校验或开始导入 | `TestExchangeLifecycle`、`TestRejectUnsafeDocuments`。限单工作表 XLSX，不导入密码或角色 |
| 4.3 | Excel 导出 | `platform/exchange_export.go` 按授权字段、筛选条件、排序、模板分批取数，保护用户字段 | 新建导出选择对象、字段、过滤条件、格式及模板 | `TestFormats`、`TestExchangeLifecycle`，浏览器对 CSV 验证筛选下载 |
| 4.3 | 多格式支持 | `exchange` 统一处理 XLSX、UTF-8 CSV 与 JSON 对象数组 | 导入和导出可选三种格式 | `TestFormats`、`TestExchangeLifecycle` |
| 4.3 | 导入错误报告 | `ExchangeIssues` 按原映射读取错误行和原因，`ExchangeDownload` 下载报告，选中行按新任务提交 | 修正错误 → 修改字段、校验所选行或重新导入所选行 | 浏览器修正一条错误上级并核对导出，`TestExchangeLifecycle`。每页 15 行，旧报告有有效期 |
| 4.3 | 大数据量处理 | 导入按 100 行提交，导出按 500 行读取并流式编码，后台执行，结果按片下载 | 任务表查看处理进度，允许取消 | `TestExchangeLifecycle`、`TestFormats`。导入上限 2 万行或 8 MiB，导出 10 万行或 64 MiB，未做极限压测 |
| 4.3 | 导入导出记录 | `ExchangeJobs`、`ExchangeHistory`、`ExchangeAction` 记录归属、进度、耗时、结果、期限和变更 | 按类别、日期和状态筛选，查看详情、归档、回收和恢复 | `TestExchangeLifecycle`，浏览器验证错误任务和重提任务分开保留 |
| 4.3 | 导出权限复核 | 提交、执行和 `ExchangeDownload` 复核归属、会话、范围及字段权限，手机号等受保护 | 创建者在任务有效期内下载，失败显示拒绝原因 | `TestExchangeLifecycle` 覆盖字段保护和任务授权 |
| 4.3 | 导出模板管理 | `SaveExchangeLayout`、`DeleteExchangeLayout` 保存和删除列名、顺序、格式和转换，`ExchangePreview` 生成占位符 SQL | 新建导出 → 模板、预览查询 | 浏览器确认查询不显示真实过滤值，`TestExchangeLifecycle` 拒绝未开放字段。禁止任意 SQL |

## 代码生成、表单和报表

生成器写入需按[本机开发模式](generator.md)启动。差异、历史、模板及离线建表使用 `generator_tools` 模块。[表单、报表和工作台](designer.md)使用 `designer` 模块。

| 章节 | 子功能 | 服务端入口及能力 | 界面或调用 | 验证和边界 |
| --- | --- | --- | --- | --- |
| 8.1 | 数据库代码生成 | `codegen.Tables`、`CheckBinding` 读取当前库表、字段、类型、主键、索引及可见表间单列外键，校验原表写入条件 | 生成器 → 数据来源，选表查看约束、普通与联合索引及关联提示 | `TestTablesAndBinding`、`TestDiscoveryScopeAndLimit`。不显示敏感表和物理索引名，不复制复杂索引 |
| 8.1 | 全栈 CRUD 生成 | `codegen` 生成 Go 模型、扩展注册、迁移、菜单、OpenAPI、TS 客户端和页面，复用 `codegen/resource.go` 的控制、校验及存取逻辑 | 预览、下载 ZIP 或「生成并接入」后打开业务菜单 | `TestGeneratedResources` 编译并测试生成包，浏览器实际接入后新增和查询记录。控制器及数据访问复用框架实现 |
| 8.1 | 多数据库生成模板 | `codegen.DialectSQL` 输出八种建表模板。SQLite、MySQL、PostgreSQL 支持运行时迁移和 CRUD | 数据库脚本 → 选目标库、预览和下载 SQL | `TestDialectSQL`、浏览器下载 Oracle、人大金仓脚本。SQL Server、Oracle 19c、达梦 DM8、人大金仓 KingbaseES V8、openGauss 仅离线建表，未做目标库实机验证 |
| 8.1 | 自定义代码模板 | `GeneratorPatternSave`、`GeneratorCompose` 保存分类、字段、说明及最多 12 个参数，可编译为双端公开字符串常量 | 模板管理 → 新建、编辑、复制、保存版本和按版本载入 | `TestTemplateConstants`、`TestGeneratorRevision`，浏览器检查两端文件。限定结构化模板，不执行用户脚本 |
| 8.1 | 多表关联生成 | `codegen.Relation` 支持主从、唯一一对一、一对多及中间表多对多，启用录入时在保存前复核引用范围 | [配置关联](generator.md#查看和录入关联数据)，选择目标、在详情中新增明细或关联记录 | `TestGeneratorRevision`、`TestEditableRelations`、浏览器订单场景。不自动创建外键或级联删除 |
| 8.1 | 权限自动生成 | `handleApplyModule` 创建菜单、路由、读写动作及权限，按授权角色应用现有数据范围 | 生成器配置菜单目录和授权角色，生成页按权限显示操作 | `TestApplyModuleDatabase`、`TestGeneratorRevision`。直接读写原表仅适用于拥有全部范围的账号 |
| 8.1 | 表单与列表生成 | 按 `codegen.Spec` 生成字段合同、筛选条件和约束，查询时遵守隐藏和搜索配置 | 可视化字段编辑器与 `web/src/modules/Resource.tsx` 的列表、编辑、详情 | 浏览器创建并查看已接入模块的数据，`TestGeneratedResources` 检查接口 |
| 8.1 | 代码差异预览 | `GeneratorCompare` 比较新旧模板，标识新增、修改、不变及标记外手写冲突 | 比较代码差异 → 文件清单与逐行增删 | `TestModuleRevision`、`TestGeneratorRevision`。预览不传回手写区正文 |
| 8.1 | 增量代码生成 | `GeneratorRevise` 复核文件指纹，追加可空非唯一列，更新模型、界面、菜单与授权，保留 `kit:keep` 手写区 | 已接入模块可改展示和检索，按依赖选择说明、测试或必须一起更新的文件 | `TestModuleRevisionMigration`、`TestGeneratorRevision`。不自动删列、改型或覆盖冲突 |
| 8.1 | 测试代码生成 | 生成包附带接口、基础 CRUD 和各动作权限测试，复用平台测试设施 | 预览查看测试文件，在生成项目运行 `go test ./generated/...` | `TestGeneratedResources`、`TestPreviewAndArchive`。自定义业务规则仍需单独补测 |
| 8.1 | 生成历史 | `recordGeneration`、`GeneratorHistory` 保存成功接入和更新时的版本、配置、关联表、文件和授权 | 生成历史 → 查看记录并复制为草稿 | `TestGeneratorRevision`。复制草稿不会回退数据库或重复授权 |
| 8.2 | 表单设计器 | `DesignerSave` 校验字段、联动关系、顺序和布局，存储草稿及发布版本 | `designer/Editor.tsx` 拖动或用箭头排序，属性区配置宽度、标题和显示属性 | 浏览器创建、发布并填写数字表单，拖动与布局按源码核对。每份最多 32 个字段 |
| 8.2 | 表单组件库 | `platform/designer_form.go` 识别文本、多行、日期、数字、选择、树、布尔、文件、富文本和计算字段 | 组件面板添加，`designer/Runtime.tsx` 渲染和上传，媒体库启用时可选已有文件 | `TestOxsChecks` 验证文件提交，`TestDesignerLifecycle` 覆盖多种字段。富文本按限定标记渲染 |
| 8.2 | 表单校验 | `DesignerSubmit` 重新核对发布版本、必填、长度、数值、日期、选项和整值正则 | 字段属性设置校验规则，填报时提示错误 | `TestDesignerLifecycle`。自定义校验使用 Go 正则，数值最多六位小数 |
| 8.2 | 字段联动 | `designer_form.go` 校验前置依赖，按条件显示、动态必填、四则运算、级联父值及动态选项重新计算 | 字段属性选择联动条件、上级字段、关联列和运算列，切换后清空不匹配的选项 | `TestDesignerLifecycle`、`TestDesignerParentKey` 和浏览器验证生成表级联、计算与提交。只能依赖前面的字段 |
| 8.2 | 数据源绑定 | `DesignerColumns`、`designDataset` 支持字典、授权数据集、用户、部门、文件、其他表单和生成模块接口 | 表单选择组件绑定数据源、显示列和上级关联列，发布和提交时复核 | `TestDesignerLifecycle` 验证生成模块授权。仅开放登记来源，不能输入任意接口地址 |
| 8.2 | 表单版本管理 | `DesignerPreview`、`DesignerSave`、`DesignerVersions`、`DesignerChange` 实现草稿、预览、发布、停用及恢复 | 设计页保存草稿、发布、查看历史和恢复草稿 | `TestDesignerLifecycle` 验证旧版本冲突和停用。恢复后需重新发布 |
| 8.2 | 表单数据管理 | `DesignerSubmit` 加密保存，`DesignerEntries`、`DesignerExport` 核对当前及历史字段权限并导出 Excel | 填写与记录 → 提交、历史和导出 | 浏览器填报后统计，`TestDesignerLifecycle` 检查记录与授权导出 |
| 8.2 | 表单权限 | 分别限制文档查看、提交、导出和字段读写，按仅本人或角色数据范围查询 | 访问与数据权限、字段角色设置 | `TestDesignerLifecycle` 验证跨作者草稿隔离、越权写入及数据范围 |
| 8.3 | 报表设计器 | `DesignerColumns`、`DesignerReport` 读取授权数据，按条件过滤、分组并计数、求和、求平均或取极值 | 新建报表 → 数据源、字段、筛选、分组和指标 | `TestDesignerReportFilters`、浏览器验证跨页筛选和数字闭区间。按来源读取，单图筛选后最多 2000 条、200 组，详见[范围](designer.md) |
| 8.3 | 图表组件 | `platform/designer_report.go` 输出分组值及统计结果 | `designer/Charts.tsx` 渲染折线、柱状、饼、面积、散点、指标和表格 | 浏览器验证指标卡，`TestDesignerLifecycle` 核对柱图和指标数据，其余图形按渲染源码核对 |
| 8.3 | 仪表盘设计 | `DesignerSave` 保存组件次序、尺寸、标题、说明和图表配置，每份报表最多 12 个组件 | 拖动或箭头调整，可组合统计图和自定义说明卡 | 浏览器验证指标与说明卡发布及移动宽度，拖动按源码核对。限内置组件和纯文本 |
| 8.3 | 动态数据绑定 | `DesignerEvents` 在本实例表单提交和发布后复核可见变化，发送刷新提示，`DesignerReport` 按访问者重新取数 | `designer/refresh.ts` 为报表、工作台订阅事件，页面可见时每分钟刷新 | `TestDesignerEventVisibility`、浏览器跨页面提交后指标由 1 变 2。跨实例和外部数据变化使用定时刷新 |
| 8.3 | 报表权限 | 限作者且持设计权限者编辑，单独控制查看、导出和底层数据范围，分享链接重新校验 | 访问与数据权限、分享给有权限的人、导出 | `TestDesignerLifecycle` 对比两个身份的统计值和导出拒绝。分享不附带数据授权 |
| 8.3 | 定时报表 | `DesignerSubscribe`、`runDesigner` 按订阅人权限汇总，站内投递，支持额外个人提醒 | 报表内选频率、时间、时区、提醒渠道，查看下次发送和重试状态，或取消 | `TestDesignerSchedule`、`TestDesignerReportFilters` 验证跨时区、权限及退出登录后投递。需消息模块与后台执行器，定制模块需提供读取方法 |
| 8.3 | 个性化工作台 | `DesignerHome`、`DesignerHomeSave` 保存个人和角色默认布局，按当前账号过滤菜单、文档、图表及数据 | 我的工作台 → 配置布局、添加快捷入口、指标和便签、恢复默认 | `TestDesignerWorkbench`、浏览器验证刷新后保留和跳转。最多 16 个组件，图表最多来自 6 份报表。本轮不处理多租户首页 |

## 重复验证

在 `server` 目录运行以下命令，使用临时 SQLite 和本地测试服务。完整生成包测试会调用 Go 编译器，事件流和扫描器用例需要本机回环或 Unix 套接字。

```sh
go test -count=1 ./pkg/blob ./pkg/oxs ./pkg/exchange ./pkg/codegen
go test -count=1 ./pkg/platform -run '^Test(Oxs|Designer|Exchange|Generator|ApplyModule)'
```

按项目既有流程构建服务、Web 和 SDK，确保已安装 Playwright 浏览器或有可用的 Chrome。在 `web` 目录执行 `npm run e2e -- e2e/tools.spec.ts`。可用 `PLAYWRIGHT_CHANNEL=chrome` 指定本机 Chrome，`YISURKIT_BIN`、`YISURKIT_TEST_WEB` 和 `YISURKIT_RESULTS` 分别指定测试二进制、Web 产物和临时输出位置。不要对已有业务库运行这些验收。
