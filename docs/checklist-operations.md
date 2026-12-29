# 任务、事件、监控与支付

[核对目录](checklist.md) · [任务](jobs.md) · [事件](events.md) · [监控](observability.md) · [支付专项](#支付专项) · [复核方式](#复核方式)

后端路径相对 [server/pkg](../server/pkg)，前端路径相对 [web/src/features](../web/src/features)。浏览器联调使用本机回环、独立 SQLite 和模拟商户，未连接生产监控或真实支付渠道。

## 5.1 定时任务

| 功能与入口 | 实现、验证与限制 |
| --- | --- |
| **定时任务**<br>任务中心 → 定时调度 → 创建、编辑、启停、删除、立即执行、记录 | `platform/jobs.go` 的 SaveJobSchedule、DeleteJobSchedule、TriggerJobSchedule 按版本创建、编辑、启停、删除和手动触发<br>`TestJobPlatform`、`TestOperationsBrowser`。删除调度保留已发出的任务 |
| **调度规则**<br>创建调度 → 调度方式、时区、预览执行时间 | `jobs/schedule.go` 共用时间解析器处理五段 Cron、指定时区、固定间隔与指定时间，PreviewJobSchedule 计算未来最多五次触发<br>`TestRules`、`TestOperationsEventJobs`。间隔至少 5 秒，Cron 精度为分钟 |
| **注册方法管理**<br>任务中心 → 注册方法，提交或订阅时按参数类型显示输入控件 | `platform.Config.Tasks` 注册 Async，JobOverview 返回方法说明和参数类型，`jobs.Engine.Validate` 检查入参<br>`TestJobPlatform`、`TestControls`。新增代码方法须随应用部署 |
| **调度策略**<br>定时调度 → 上次任务未结束时、错过执行时间时 | 配置并行上限、排队、跳过及错过时间后的合并补发、逐次补发或跳过<br>`TestManualSkipOverlap`、`TestJobDatabase`。补发分批执行 |
| **分布式调度**<br>任务中心 → 执行节点，配置唯一的 YISURKIT_JOBS_NODE | `jobs/worker.go` 和 `schedule.go` 共用数据库调度游标、到期时间幂等键、领取事务和租约，失联后其他节点接管<br>`TestJobDatabase` 运行两个引擎并模拟旧节点失联。真实跨机故障未演练 |
| **执行日志**<br>定时调度 → 记录 → 执行记录 | JobDetail 关联计划时间、执行节点、参数、进度、累计耗时、每次尝试、结果与错误<br>`TestJobDatabase`、`TestJobPlatform`。异常仅保留安全错误码或方法指定的详情 |

## 5.2 异步任务

| 功能与入口 | 实现、验证与限制 |
| --- | --- |
| **任务创建与分发**<br>任务队列按来源过滤，事件订阅 → 任务订阅可绑定方法 | Enqueue、EnqueueTx、SubmitJob、scheduleDue 和 EventTx 分别覆盖业务、人工、定时和事件触发<br>`TestJobDatabase`、`TestOperationsEventJobs`、`TestOperationsBrowser` |
| **任务队列**<br>任务队列 → 调整，可改队列、优先级、排序和节点 | `jobs/control.go` 的 Route 使用版本检查，在同优先级内置顶或移至队尾，保留原等待截止时间<br>`TestJobRoutingOrder`、`TestOperationsEventJobs`。只允许等待和暂停状态 |
| **任务执行器**<br>执行节点 → 设置并发上限，提交时指定首选节点 | Tick 检查心跳、首选节点与全局并发上限。ConfigureJobs 动态调整容量<br>`TestJobDatabase`、`TestJobPlatform`。进程启动与停止由宿主 RunWorker 管理 |
| **任务进度**<br>队列和详情显示进度、剩余数量及状态，断线回退定时刷新 | Execution.Progress 持久化已处理和总数，JobEvents 以 SSE 通知变更序号<br>`TestJobPlatform`、`TestJobStreamPolicyChange`。总数未知时只显示已处理数量 |
| **任务控制**<br>勾选任务后操作，成功任务可复制参数再次提交 | ControlJobs 按版本批量暂停、恢复、取消、重试，任一冲突时整批回滚<br>`TestControls`、`TestJobPlatform`。重试保留原任务 ID，再次提交使用新幂等键 |
| **失败重试**<br>编辑表单及任务队列中的重新执行 | `jobs/control.go` 按最大次数、重试间隔和固定或指数退避调度，保留每次结果<br>`TestJobDatabase`、`TestJobUpgradeAndTimeouts`。自动重试最多 20 次 |
| **超时管理**<br>任务编辑器 → 等待超时后、执行超时后，执行记录显示等待超时次数 | `jobs/worker.go` 分开处理等待与执行超时，均可选择终止或共享剩余次数退避重试<br>`TestJobUpgradeAndTimeouts`、`TestControls`。执行方法必须响应上下文取消 |
| **任务幂等**<br>SDK 按稳定幂等键提交，页面保留同次提交的幂等键 | 请求指纹、唯一键和租约防止重复提交与过期写入。Execution.Once 在同库事务内去重业务结果<br>`TestJobDatabase`、`TestJobRoutingOrder`。外部副作用仍需下游幂等 |
| **任务恢复**<br>重新启动 Worker，执行记录查看中断和接管节点 | 持久化队列、尝试记录、租约与进度，旧执行器失效后可继续领取<br>`TestJobDatabase`。恢复从方法入口继续，检查点由业务读取 |
| **任务结果**<br>执行记录 → 执行结果、下载产物、有效期与历史尝试 | Result 提供摘要与文件引用，JobDetail 隐藏到期结果，后台清除过期引用<br>`TestJobDatabase` 覆盖结果到期。下载仍需文件权限，未逐一验证自定义产物 |
| **任务监控**<br>任务中心摘要和运行监控 → 任务队列，在规则中配置阈值 | JobOverview 汇总积压、成功率、平均耗时，监控采集最长排队时间、最近失败和在线节点<br>`TestObservationPlatform` 验证共享队列多节点告警去重，需启用 observability |

## 5.3 事件订阅

| 功能与入口 | 实现、验证与限制 |
| --- | --- |
| **事件注册**<br>事件订阅 → 事件目录 → 事件数据结构 | `platform/events.go` 登记业务类型，插件可声明 Definition。EventDirectory 返回来源、版本、订阅和固定字段结构<br>`TestEventLifecycle`、`TestOperationsEventJobs`。版本和类型随代码发布，正文只含资源引用 |
| **事件发布与订阅**<br>外部订阅、任务订阅，插件用 Listener 注册 | Call.Emit、BeforeCommit、ConsumeTx、Deliver、HTTPS 回调和 SaveEventJob 支持模块间同步与异步处理<br>`TestEventLifecycle`、`TestOperationsBrowser`。外部地址与密钥由部署端配置 |
| **事务事件**<br>处理记录按业务编号或请求编号定位 | 业务事务内保存事件、消费者和发件箱，提交后由 Worker 投递，写入失败共同回滚<br>`TestEventLifecycle` 验证同步拦截回滚，`TestOperationsEventJobs` 验证异步事务回滚 |
| **事件持久化**<br>处理记录 → 详情 → 各次尝试、耗时、状态及任务链接 | kit_events、kit_event_deliveries、kit_event_origins、kit_event_attempts 持久化事件和处理轨迹<br>`TestOperationsEventJobs`。历史版本未存的逐次数据不补造 |
| **事件重试**<br>状态筛选投递失败 → 重试，需近期登录 | 发件箱失败退避，连续失败五次隔离，RetryDelivery 重启原投递并审计<br>`TestEventLifecycle` 验证隔离、重复补偿冲突、原事件重投、停用旧版订阅和目标配置缺失后恢复 |
| **事件去重**<br>接收端校验 Idempotency-Key 和 events.Verify | 事件与消费者唯一约束。ConsumeTx 将本地副作用与消费完成原子提交，任务使用交付编号幂等<br>`TestOperationsEventJobs`、`TestSignedWebhook`。独立外部系统仍须记录去重键 |
| **事件追踪**<br>详情跳转关联任务与调用链路，支持 `#/events?id=<事件编号>` | EventHistory 可按事件、来源、接收方、资源、请求、状态筛选，EventAttempts 分页返回每次结果<br>`TestOperationsEventJobs`、`TestOperationsBrowser`。追踪依赖启用监控，日志不保存接收端正文 |

## 7.2 系统监控

| 功能与入口 | 实现、验证与限制 |
| --- | --- |
| **服务器监控**<br>服务概览选择服务器，点指标值看趋势 | `monitor/system.go` 采集 CPU、内存、数据卷、网络、负载与开机时长，MetricHistory 返回本机 15 分钟内最多 90 个样本<br>`TestHostAndConnections`、`TestObservationTrendsAndBoundedProbes`、`TestOperationsBrowser`。速率需要两次采样，受限指标留空 |
| **应用运行监控**<br>服务概览按指标分类查看当前值和历史值 | 进程资源、线程数、Go 运行时内存、协程、垃圾回收和运行时长<br>`TestHostAndConnections`、`TestObservationPlatform`。重启后不保留本机趋势 |
| **服务健康检查**<br>服务概览的检查结果、异常提示和系统自检 | MonitorCheck 检查应用、数据库、缓存和存储，RegisterHealthCheck 注册最多 16 个受信任的依赖检查，共享 1 秒预算<br>`TestObservationPlatform`、`TestObservationTrendsAndBoundedProbes`。检查函数须遵守上下文取消，第三方服务由部署方注册 |
| **API 性能监控**<br>接口与连接 → 近五分钟调用排行，服务概览查看接口汇总 | `monitor/traffic.go` 汇总近 60 秒 QPS 和五分钟调用量、耗时、P95、P99、4xx、5xx、错误率及前 20 项排行<br>`TestHostAndConnections` 覆盖排行、过期和长连接排除。百分位为直方图估计 |
| **数据库监控**<br>服务概览选择数据库 | storage.QueryStats 和连接池统计提供累计执行耗时、慢查询、连接异常和池占用<br>`TestObservationPlatform` 验证驱动采样。慢查询从 500 毫秒计，查询返回后的结果遍历不计入。不导出 SQL |
| **缓存监控**<br>服务概览选择缓存，可按指标配置阈值 | 缓存客户端计量连接、命中率、操作延迟和 Redis 实例内存<br>`TestObservationPlatform` 使用本地缓存。`TestObservationRedis` 需独立回环 Redis，缺少 INFO 权限时内存留空 |
| **长连接监控**<br>接口与连接 → 长连接，消息和任务订阅接入 | TrackConnection 记录 SSE 和 WebSocket 在线数、时长、断开分类与携带恢复标记的重连<br>`TestHostAndConnections`、`TestJobStreamPolicyChange`。无恢复标记的客户端按新连接统计 |
| **多实例监控**<br>服务概览 → 服务实例，可比对状态、版本、摘要和最近心跳 | 按节点写入心跳和实际启动版本、配置摘要，超过 45 秒标离线，查询近 24 小时最多 256 个实例<br>`TestObservationPlatform` 使用隔离实例。摘要仅能反映被采集配置的差异，未做多机部署 |
| **指标采集**<br>服务概览显示抓取路径或未启用 | 配置独立令牌后启用 `GET /v1/observability/metrics`，输出固定名称和类型的 Prometheus 文本指标<br>`TestObservationPlatform` 验证鉴权、格式及脱敏。未连接生产采集器 |
| **全链路追踪**<br>调用链路按编号检索，可从任务、事件、支付跳转 | 复用 W3C Traceparent、网关 Trace ID，串联 HTTP、事件、异步任务和支付调用，按需导出 OpenTelemetry OTLP/HTTP JSON<br>`TestOTLP`、`TestOperationsEventJobs`、`TestOperationsBrowser`。保留本地最近 512 条，模拟接收器验证父子 Span、采样和部分拒收 |

## 7.3 告警与故障

| 功能与入口 | 实现、验证与限制 |
| --- | --- |
| **告警规则**<br>规则与静默 → 新建规则、编辑与停用 | SaveAlertRule 配置指标、比较符、阈值、持续时间和等级，区分节点与共享指标，缺测时清除未触发计时<br>`TestObservationPlatform`、`TestObservationMissingSample`、`TestOperationsBrowser`。Worker 每十秒评估 |
| **告警事件**<br>告警事件按状态、等级、规则、节点筛选，`#/observability?alert=<id>` 直达历史 | 持续超限去重，记录触发、恢复、确认、关闭和处理历史。缺测不自动恢复<br>`TestObservationPlatform`、`TestObservationMissingSample`、`TestOperationsBrowser`。手动关闭后待指标恢复才可再次触发 |
| **告警通知**<br>编辑规则选择可用渠道和接收人，消息直达告警历史 | 按各等级规则配置渠道和最多 20 位接收人，经 announceAlert 事务写入消息中心，触发与恢复独立去重<br>`TestObservationPlatform`、`TestOperationsBrowser` 验证站内信和告警详情链接。需启用 messages 并具有发送权限，外部送达受用户订阅与渠道配置约束 |
| **告警静默**<br>规则与静默 → 维护窗口 | SaveAlertMute 配置全局或指定规则的起止时间，窗口内保留事件，过期后为仍活动且未通知的事件补发<br>`TestObservationPlatform` 验证到期补发一次，`TestOperationsBrowser` 覆盖窗口录入 |
| **故障管理**<br>故障管理按状态、告警和负责人筛选，`#/observability?incident=<id>` 查看历史 | 登记故障、指定具备处理权限的负责人、关联告警，按版本更新处理进度、解决方案和复盘<br>`TestObservationPlatform`、`TestOperationsBrowser`。解决和复盘均校验必要说明 |
| **系统自检**<br>运行监控与告警 → 系统自检 | MonitorCheck 检查运行配置、数据库、缓存、依赖和本地文件写入、读回比对与清理<br>`TestObservationPlatform`、`TestOperationsBrowser`。文件检查结果最多缓存五分钟，对象存储需使用节点检查或注册探针 |
| **诊断信息导出**<br>运行监控与告警 → 导出诊断 | MonitorDiagnostics 输出脱敏系统指标、检查结果、版本及近 24 小时最多 50 类聚合服务端异常<br>`TestObservationPlatform` 验证脱敏，`TestOperationsBrowser` 验证下载。异常汇总依赖 gateway，不含原始日志 |

## 支付专项

通过 `payment.Provider` 和 `platform/payment.go` 接入。`TestMerchantGatewayAllChannels` 在回环环境覆盖九个渠道的签名、收款、通知去重、查询、关单和退款。直连使用模拟响应。产品和商户配置见[支付指南](payments.md#各渠道接入条件)。

| 功能与入口 | 实现、验证与限制 |
| --- | --- |
| **统一能力**<br>支付管理 → 支付渠道、收款设置、新建订单、查单、关单、退款、详情和链路 | 订单参数校验、渠道查单、验签后核对原单与金额币种、已确认收退款流水幂等、活动记录和渠道限额<br>`TestPaymentDatabase`、`TestPaymentPlatform`、`TestNoStateRegression`。支持两位小数币种和原路全额退款，未涵盖分账和部分退款 |
| **支付宝**<br>选 alipay，展示订单码 | `payment/alipay.go` 当面付二维码，RSA2 应答与通知校验，查询原单和退款结果，可关单<br>`TestDirectRSA`。退款申请受理后待渠道查到明确成功才记账 |
| **微信支付**<br>选 wechat_pay，展示扫码链接 | `payment/wechat.go` 普通商户 API v3 Native，验证签名并解密通知，支持关单与退款查询<br>`TestDirectRSA`。官方正式端点未调用 |
| **QQ 钱包**<br>选 qq_wallet，创建时提供付款端 IPv4 | `payment/qq.go` 服务商 NATIVE，签名校验和双向 TLS 退款，支持查单、关单和退款查询<br>`TestDirectWallets`。生产证书、操作员和子商户授权须由商户验证 |
| **银联**<br>选 unionpay，按入网协议配置交易端点 | `payment/unionpay.go` 5.1.0 普通商户主扫二维码，签名校验、原交易查询和退款<br>`TestDirectRSA`。直连无主动关单，入网参数和证书需商户确认 |
| **京东支付**<br>选 jd_pay，渠道页显示配置格式、回调路径和可用性 | `payment/merchant.go` 受信商户网关验证请求、签名应答与通知，五种操作由部署方接入签约产品<br>`TestMerchantGatewayAllChannels`、`TestOperationsBrowser` 跑通模拟商户双端。未取得可核实的签约协议，不提供京东原生直连 |
| **PayPal**<br>选 paypal，跳转收银台后查询 | `payment/paypal.go` Orders v2，买家批准后捕获，服务端校验通知与退款<br>`TestDirectPayPal`。直连无主动关单，未验证真实买家批准 |
| **抖音支付**<br>选 douyin_pay，返回给小程序使用的收银台参数 | `payment/douyin.go` 生活服务自营小程序担保支付 v1，验签和原单退款<br>`TestDirectWallets`。直连无主动关单，未调用真机小程序，新交易系统需商户网关 |
| **Stripe**<br>选 stripe，跳转收银台 | `payment/stripe.go` Checkout Session，回调签名校验、查单、过期关闭和全额退款<br>`TestDirectStripe`。未向外部服务提交测试或正式订单 |
| **万里汇**<br>选 worldfirst，提供平台买家编号后打开跳转地址 | `payment/worldfirst.go` 收银台支付，按 payToId 核对订单与退款，校验平台签名<br>`TestDirectRSA`。直连限单笔单收款人，无主动关单 |

## 复核方式

在 `server` 目录运行以下命令。浏览器测试需要已经安装项目锁定的前端依赖、完成 `web` 构建并可启动 Chrome，使用隔离站点和本机 Worker。未指定 `YISURKIT_OPERATIONS_TEST_WEB` 时该测试会跳过。

```sh
go test -race ./pkg/jobs ./pkg/events ./pkg/payment ./pkg/monitor -count=1
go test -race ./pkg/platform -run '^Test(Observation|Operations|Payment|Job|Event)' -count=1
PLAYWRIGHT_CHANNEL=chrome YISURKIT_OPERATIONS_TEST_WEB="$(cd ../web && pwd)" go test ./pkg/platform -run '^TestOperationsBrowser$' -count=1
```

浏览器测试在桌面与 390 像素宽度下验证任务改派、订阅、追踪、通知、告警、故障复盘、诊断导出和模拟京东支付。数据库和 Redis 测试需单独配置隔离实例。
