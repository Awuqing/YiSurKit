# 事件订阅与任务联动

[文档目录](README.md) · [发布及内部订阅](#发布及内部订阅) · [任务订阅](#任务订阅) · [外部订阅](#外部订阅) · [隔离和补偿](#隔离和补偿)

启用 `events` 后，主管理员从「事件订阅」查看目录、接收端和处理日志。只查询事件时无需配置订阅。要投递已提交的事件，还需运行 `s.RunWorker(ctx)`。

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

用 `Config.Webhooks` 或环境变量登记回调目标。以 `orders` 为例。

| 环境变量 | 设置 |
| --- | --- |
| `YISURKIT_WEBHOOKS` | `orders`，多个目标用英文逗号分隔 |
| `YISURKIT_WEBHOOK_ORDERS_URL` | 已核准的 HTTPS 地址，不带账号、查询参数或片段 |
| `YISURKIT_WEBHOOK_ORDERS_SECRET` | 该目标专用的随机密钥，至少 32 字节 |

其他目标用大写标识替换 `ORDERS`。在「事件订阅」选择事件和目标。页面只显示标识，启停要求近期登录。请勿向公共网页粘贴密钥。

### 接收回调

请求使用 POST，正文为原始 JSON 事件。超时为 8 秒，不跟随重定向。

1. 保留原始正文，调用 `events.Verify(r.Header, raw, secret, time.Now())` 核对签名、唯一请求头、事件编号和五分钟时效。追踪头仅用于排障。
2. 按事件编号去重，将去重记录和业务修改放在同一个事务中提交。持久化成功或已确认的重复事件返回 2xx。

| 请求头 | 含义 |
| --- | --- |
| `Idempotency-Key` | 事件编号 |
| `X-Kit-Timestamp` | Unix 秒 |
| `X-Kit-Signature` | `v1=` 加小写十六进制 HMAC-SHA256。签名输入依次拼接 `v1.`、时间戳、英文句点和原始正文 |

## 隔离和补偿

[事务消息](outbox.md)按事件和消费者唯一登记，租约 30 秒，失败后间隔 10 秒重试。

| 投递状态 | 处理方法 |
| --- | --- |
| `dead` | 连续失败 5 次后隔离。修复后在「处理记录 → 投递失败 → 重试」复用原编号，保留每次尝试 |
| `skipped` | 订阅已停用，跳过待处理的旧版投递。已经发出的网络请求无法撤回 |
| `unavailable` | 订阅仍启用，当前节点缺少回调目标。恢复配置后继续重试，已隔离的投递需人工重试 |

### 查询处理记录

使用 `GET /v1/events/directory` 查看启用模块的目录和固定字段。通过 `GET /v1/events/deliveries` 按事件、编号、资源、请求、接收方、模块或状态筛选。选中一条投递后，`GET /v1/events/deliveries/{id}/attempts` 分页返回尝试号、固定结果类型、耗时、HTTP 状态和关联任务号。不会保存插件错误原文或响应体。升级前只有汇总数据的记录不补造来源和逐次历史。

## 本地验证

在 `server` 目录执行

```sh
go test -race ./pkg/events
go test ./pkg/platform -run 'Test(EventLifecycle|OperationsEventJobs)' -count=1
```

默认使用隔离 SQLite 和回环 HTTPS。外部联调分别使用 `YISURKIT_EVENTS_TEST`、`YISURKIT_OPERATIONS_TEST` 前缀加 `_DRIVER` 和 `_DSN`，每项各分配一个独立空库。
