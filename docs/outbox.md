# 随业务事务投递事件

[文档目录](README.md) · [运行示例](#运行示例) · [接入](#接入) · [批量领取与恢复](#批量领取与恢复) · [跨进程和跨队列投递](#跨进程和跨队列投递)

业务写入和待投递事件共用一个 SQL 事务。提交后，消费者在事务外调用接收端，再单独确认。进程中断后，其他消费者可在租约过期后接管。

| 需求 | 选择 |
| --- | --- |
| 业务写入与消息一起提交 | 引入 `github.com/Awuqing/YiSurKit/server/pkg/outbox`，无需管理后台或额外消息服务 |
| 通过多进程或 Redis 转发 | 使用[队列接口](#跨进程和跨队列投递) |
| 在管理后台配置回调或任务 | 参见[事件订阅](events.md) |

## 运行示例

在 `server` 目录执行，临时文件使用本机已配置的 `TMPDIR`。

```sh
go run ../examples/outbox/main.go
go test -race ./pkg/outbox
```

[示例](../examples/outbox/main.go) 创建独立的临时 SQLite 库，把笔记和事件一起提交，使用 `app.Worker` 启动消费者。接收端用唯一键防止重复写入。输出 `note-42 sent` 后退出并清理本次临时目录。常驻进程请将数据库放到持久化存储中，由宿主控制停机。

## 接入

### 初始化队列

启动时对同一个 `*sql.DB` 调用 `Open`。它通过 [storage.Migrate](infrastructure.md) 安装 `kit.outbox` 迁移，创建 `kit_outbox` 表和领取索引。按主题复用返回的 `Queue`，不要在业务事务内重新建池或执行迁移。下面的片段假定已准备好 SQLite 业务表 `notes`。

```go
q, err := outbox.Open(ctx, db, "notes.created", outbox.Options{})
if err != nil {
    return err
}
err = storage.Write(ctx, db, func(tx *sql.Tx) error {
    if _, err := tx.ExecContext(ctx, "INSERT INTO notes VALUES(?,?)", id, body); err != nil {
        return err
    }
    return q.Enqueue(ctx, tx, id, []byte(body))
})
if err != nil {
    return err
}
```

- `Enqueue` 只操作传入的 `*sql.Tx`。业务应传入同库事务，向上传递入队和提交错误。`storage.Write` 在回调失败或取消时回滚。
- 以主题和消息键共同去重。两者按字节区分大小写，分别为 1 至 191 字节有效 UTF-8，不含首尾空白和空字符。使用稳定的业务事件编号。多次更新同一对象时建议把版本号纳入键。
- 同键、相同字节内容再次提交会保留原进度，已发送、已取消及死信也不会重新激活。同键、不同内容返回 `ErrConflict`。业务表本身也需要约束重复操作。单条载荷上限 256 KiB，大对象可只传对象引用和版本。载荷以明文存库，避免传递密钥和不必要的个人信息。

### 启动消费者

给 [应用生命周期](services.md) 注册消费者，或单独运行 `q.Run(ctx, deliver)`。`deliver` 由业务提供，签名为 `func(context.Context, outbox.Message) error`。

```go
service.Worker(func(ctx context.Context) error {
    return q.Run(ctx, deliver)
})
```

每个 `Run` 串行处理一次领取的一条消息。注册多个 worker 或运行多个进程即可并发消费。同一主题的消费者采用一致的策略。连接池由宿主持有，等 worker 停机后再关闭。数据库读写失败会使 `Run` 返回错误，交给宿主处理。配合 `app.Worker` 时，后台任务提前退出会停止应用。

| 选项 | 默认值 | 用途 |
| --- | --- | --- |
| `Lease` | 30 秒 | 单次领取期限。`Run` 为写回状态预留五分之一的时间。 |
| `PollInterval` | 1 秒 | 空队列或丢失租约后再次检查的间隔。 |
| `RetryDelay` | 5 秒 | 记录失败后到下次可领取的间隔。 |
| `MaxFailures` | 5 | 累计失败达到此值时进入死信，范围 1 至 1,000,000。 |

选项为零时采用默认值，非零时间至少 1 毫秒。所有进程使用本机时间，需保持时钟同步。租期应覆盖数据库等待、网络超时及结果写回。处理函数要传递并遵守收到的上下文。返回 `nil` 表示副作用已完成。返回错误或 panic 会记录一次失败，原始错误和 panic 内容不写入表。宿主取消时，`Run` 使用独立的 3 秒超时尝试确认已成功的消息或交还未完成的消息，随后返回上下文错误。强制中断由租约到期兜底。

## 批量领取与恢复

如需对接自有调度器，在业务提交后调用 `items, err := q.Claim(ctx, limit)`，每批 1 到 100 条。领取事务提交后才返回，按可用时间和消息键排序。多个消费者的实际完成顺序不受保证。只领取可以及时处理的数量，批内各项共享截止时间 `LeaseUntil`，持有凭据各自独立。

| 操作 | 结果 |
| --- | --- |
| `q.Ack(ctx, item)` | 成功确认，状态变为 `sent`。 |
| `q.Fail(ctx, item)` | 失败次数加一，延迟重试或进入 `dead`。 |
| `q.Release(ctx, item)` | 立即交还，保留原失败次数。 |
| `q.Cancel(ctx, tx, key)` | 在业务事务内撤销无有效租约的待投递消息，状态变为 `canceled`。其他情况返回 `ErrNotPending`。 |

前三项均使用原样返回的 `Delivery`，在锁内复核主题、键、持有凭据和期限。失效时返回 `ErrLeaseLost`，旧 worker 应停止继续写回。手动停机时，使用有独立超时的上下文归还未处理消息。取消和租约到期均不增加失败次数，也无法撤销接收端已完成的操作。

### 重复投递和积压

这里采用**至少一次投递**。对端成功但确认丢失时，消息可能再次送达。接收端应把主题与键的去重记录和实际副作用放在同一事务内，或使用对端原生幂等接口。持续失败会进入死信，需要人工处理。

可按以下查询观察积压和死信，`ready_at` 与 `updated_at` 均为 Unix 毫秒。`pending` 包含延迟重试及正在处理的记录，持有期间 `ready_at` 表示租约期限。

```sql
SELECT topic, state, COUNT(*) AS total, MIN(ready_at) AS earliest
FROM kit_outbox
GROUP BY topic, state;
```

包内不自动清理终态或重放死信。保留记录才能继续按原键去重。清理前先确认生产端重试和对账窗口，人工重投前核对接收端是否已完成。

## 跨进程和跨队列投递

[queue](../server/pkg/queue/README.md) 使用标准库，`service` 和 `system` 项目均包含公共接口。完整项目中，`*outbox.Queue` 和 `*redisqueue.Queue` 都实现 `queue.Broker`。

单独发布用 `Publish`，业务写入要求一起提交时使用 SQL 的 `Enqueue`。可以直接在 SQL 队列消费，也可以在提交后将消息转发给 Redis。

```go
// db、worker 和 client 由应用创建并管理。不同环境使用不同的主题。
local, err := outbox.Open(ctx, db, "shop.notifications", outbox.Options{})
if err != nil { return err }
remote, err := redisqueue.New(client, "shop.notifications", redisqueue.Options{})
if err != nil { return err }
worker.Worker(func(ctx context.Context) error {
    return local.Run(ctx, queue.Forward(remote))
})
worker.Worker(func(ctx context.Context) error {
    return queue.Run(ctx, remote, 250*time.Millisecond, handle)
})
```

`worker` 是 `*app.App`，`client` 是已配置的 go-redis/v9 客户端，`handle` 的类型为 `func(context.Context, queue.Message) error`。每个消费者一次领取一条。队列空闲时按给定间隔查询。业务方法遵守截止时间，按消息键去重。转发与确认发生在不同存储中，进程中断可能重复投递。

### Redis 运行条件

- 每个主题的键使用同一哈希槽，通过脚本原子完成发布、领取、超时接管、确认和隔离。队列期限由 Redis 服务器时钟计算。连接使用明确的读写超时，建议设置 `MaxRetries: -1`，避免网络结果未知时自动重试领取。
- 默认租约 30 秒，重试间隔 5 秒，失败 5 次隔离。待处理、领取中与隔离的消息合计上限默认 10000。达到上限时返回 `redisqueue.ErrFull`。`Dead(ctx, limit)` 最多列出 100 个待核查的键。人工确认后可用 `RetryDead(ctx, key)` 恢复。不要把敏感信息放进消息键。
- 完成后删除正文，默认保留键的摘要 24 小时。在后续发布时限量清理过期摘要。超过窗口后同一键可再次入队。请按业务重放窗口设置 `Retention`，消费者另行保留幂等凭据。
- 使用专用容量和禁止淘汰的 Redis 部署，按要求配置持久化、复制、访问权限和告警。Redis 重启或故障转移的可靠性取决于部署。要求与业务数据原子提交时保留 SQL 事务消息。

## 验证范围

- `go test -race ./pkg/queue/... ./pkg/outbox ./pkg/redisqueue` 默认验证通用消费者、本地 SQLite、消息校验、事务回滚、并发与租约。额外设置 `YISURKIT_QUEUE_TEST_ADDR` 指向专用 Redis 地址可验证两客户端并发、消息去重、隔离和过期接管。
- `TestBroker` 可通过 `YISURKIT_QUEUE_TEST_DRIVER` 和 `YISURKIT_QUEUE_TEST_DSN` 使用专用 MySQL 或 PostgreSQL 空库。每个实例会建立队列表并留下测试主题。请勿连接业务库。多实例测试与实际集群的网络分区、容灾和吞吐验收需要分别进行。
