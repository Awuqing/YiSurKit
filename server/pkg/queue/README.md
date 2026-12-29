# 消息队列适配

本包只需 Go 标准库。一个对象绑定一个主题。已有消息服务可以实现 `Publisher`、`Receiver` 两个小接口。需要人工重放时，实现 `RetryDead` 即可满足 `Broker`。完整系统提供 SQL 事务消息和 Redis 两种实现。

- `Publish(ctx, key, payload)` 使用稳定的业务事件编号。同一键同一内容按成功处理，同一键不同内容返回 `ErrConflict`。键为 1 到 191 字节的非空 UTF-8 字符串，消息体最多 256 KiB。
- `Receive(ctx)` 一次领取一条，空队列立即返回 `nil, nil`。每次领取产生一份独立的 `Receipt`，在 `HandleBy` 之前完成处理。过期后消息应能被其他实例接管。
- `Resolve(ctx, outcome)` 校验本次持有权和期限。`Ack` 确认成功，`Retry` 计入失败次数，`Release` 交还给其他消费者。旧持有者返回 `ErrLeaseLost`。业务执行与外部调用仍须按消息键去重。
- `queue.Run(ctx, receiver, interval, handler)` 启动一个消费者。`handler` 成功后确认，返回错误或出现 panic 时按本次失败处理。应用停机时交还未完成的消息。确认结果不明或后端不可用时返回错误，由宿主决定重启或退避。
- `queue.Forward(dst)` 将收到的消息原键投递给下游。仅在下游确认接受后才确认上游。可以在 `app.Worker` 中运行多个消费者，数量由数据库和接收服务承载能力决定。

新适配器可在专用空主题上调用 `queuetest.Check(t, first, second)`。传入同一主题的两个独立客户端，配置失败两次后隔离、重试延迟不超过一秒、租约至少五秒。测试包括重复、冲突、旧确认、并发和人工重放。
