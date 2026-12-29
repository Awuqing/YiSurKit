# 事件订阅与任务联动

独立服务启用 `events` 后，主管理员在「事件订阅」查看事件目录、接收端、订阅配置与逐次处理日志。程序须运行 `s.RunWorker(ctx)` 才会处理事务提交后的交付。未启用任务或外部回调时，事件仍可保留在数据库供查询。

## 发布及内部订阅

框架只发布 `server/pkg/platform/events.go` 明确列出的已启用操作及工作流状态事件。插件在 `platform.Plugin.Events` 声明 `events.Definition{Name, Title, Version}`，在自己的业务事务中调用 `call.Emit(tx, "ShipmentCreated", shipmentID)`。同名事件、与现有操作冲突的事件、未声明的事件及非所有者发布均会被拒绝。新版本由代码部署。界面不接受脚本。

所有类型共享固定的引用结构。接收方用自身权限读取对应业务资源。事件体不包含请求正文、登录凭据和收款信息。

| 字段 | 含义 |
| --- | --- |
| `id` | 事件编号，接收端的去重依据 |
| `name`、`version` | 事件类型与正整数版本 |
| `resourceId` | 业务资源标识，可为空 |
| `requestId` | 来源请求编号 |
| `createdAt` | 发生时间，Unix 秒 |

`platform.Plugin.Listeners` 可配置多项 `events.Listener`，同一插件每个事件只登记一次。同步处理和一种异步处理可以共存。

- `BeforeCommit(ctx, tx, event)` 按插件依赖顺序在原事务内调用。返回错误时，业务修改、事件与待投递记录全部回滚。因此失败的同步事件不会出现在已提交历史中。
- `ConsumeTx(ctx, tx, event)` 在原事务提交后执行。处理函数使用传入的本地事务，业务变更与消费完成记录共同提交。执行失败可重试，已完成的重复投递会跳过处理函数。不要在该事务内调用外部服务或另开事务。
- `Deliver(ctx, event)` 在原事务提交后执行，适合需要独立处理的订阅。处理函数可能在确认前中断，调用方必须按事件编号和消费者标识幂等。与 `ConsumeTx` 互斥。

## 任务订阅

启用 `jobs`，在「任务订阅 → 绑定任务」选择事件、已注册方法及其参数。保存需要主管理员近期登录，且具备任务的读取、管理和执行能力。订阅限定当前版本，修改或停用会跳过尚未处理的旧版投递。历史任务和已经提交的排队记录不受影响。规则在程序升级后引用不到事件时仍可停用。

任务创建与事件消费状态在同一事务提交，每个交付编号对应一个任务幂等键。消费记录显示成功意味着任务已入队。请从「处理记录 → 详情 → 查看关联任务」继续检查任务执行与失败重试。任务可通过 `x.Job().EventID`、`EventVersion`、`EventResource` 读取上下文，参见 [任务中心](jobs.md)。

## 外部订阅

服务端通过 `Config.Webhooks`，或 `YISURKIT_WEBHOOKS` 及各目标的 `YISURKIT_WEBHOOK_<大写标识>_URL`、`YISURKIT_WEBHOOK_<大写标识>_SECRET` 登记目标。地址必须为预先核准的 HTTPS URL，不带用户信息、查询串或片段。每个目标使用独立、至少 32 字节的随机密钥。界面只显示标识，启用或停用要求近期登录。不得向公共网页粘贴密钥。

请求为 POST，正文是原始 JSON 事件，`Idempotency-Key` 等于事件编号，`X-Kit-Timestamp` 是 Unix 秒，`X-Kit-Signature` 为 `v1=` 加小写十六进制 HMAC-SHA256。签名输入把 `v1.`、时间戳、一个英文句点与原始正文连接。建议在接收端使用 `events.Verify(r.Header, raw, secret, time.Now())` 校验签名、唯一请求头、编号与五分钟时效，再将去重与业务写入同库提交。接收端应对已确认的重复事件返回 2xx，网络侧超时时间为 8 秒，不跟随重定向。追踪头用于排障，不可用作授权依据。

## 隔离和补偿

数据库发件箱按事件与消费者唯一建档，租约 30 秒，每次失败后按 10 秒间隔重试。连续失败 5 次进入 `dead`。修复依赖后，在「处理记录」选择「投递失败 → 重试」复用原交付编号。人工补偿和后续尝试均保留。停用订阅后，尚未处理的旧版投递在消费时记为 `skipped`，已发出的网络请求无法撤回。订阅仍启用但某个节点缺少回调目标时，保留该交付并记录 `unavailable`。恢复部署配置后可以继续重试，已隔离的交付需要人工补偿。

使用 `GET /v1/events/directory` 查看启用模块的目录和固定字段。通过 `GET /v1/events/deliveries` 按事件、编号、资源、请求、接收方、模块或状态筛选。选中一条投递后，`GET /v1/events/deliveries/{id}/attempts` 分页返回尝试号、固定结果类型、耗时、HTTP 状态和关联任务号。不会保存插件错误原文或响应体。升级前只有汇总数据的记录不补造来源和逐次历史。

在 `server` 下运行 `go test -race ./pkg/events` 和 `go test ./pkg/platform -run 'Test(EventLifecycle|OperationsEventJobs)' -count=1`。默认使用隔离 SQLite 和回环 HTTPS。外部联调分别使用 `YISURKIT_EVENTS_TEST`、`YISURKIT_OPERATIONS_TEST` 前缀加 `_DRIVER` 和 `_DSN`，每项各分配一个独立空库。
