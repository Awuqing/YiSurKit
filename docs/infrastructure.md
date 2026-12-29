# 基础设施

小服务可以只调用 `storage.Open(ctx, path)`、`blob.NewLocal(dir)` 或 `cache.NewLocal()`。每个包都能独立使用。需要按部署环境选择后端时，用 `pkg/infra` 一次读取受信任的进程环境。解析阶段不创建文件、不访问网络。不要把 HTTP 参数传成环境前缀、目录、连接串或云端地址。

```go
cfg, err := infra.FromEnv("YISURKIT_", dataDir)
if err != nil {
    return err
}
db, err := cfg.Database.Open(ctx)
if err != nil {
    return err
}
defer db.Close()
files, err := cfg.Files.Open()
if err != nil {
    return err
}
c, err := cfg.Cache.Open(ctx)
if err != nil {
    return err
}
defer c.Close()
return serve(ctx, db, files, c) // 应用自行提供服务入口
```

同一进程可以为不同部署选择不同前缀。下表省略示例前缀 `YISURKIT_`。配置由进程注入，口令、访问密钥和完整连接串不应写入源码或日志。`FromEnv` 不读取宿主原有的 `DB` 变量。

| 变量 | 含义及默认行为 |
| --- | --- |
| `SQL_DRIVER`、`SQL_DSN` | 默认 `sqlite` 和数据目录下的 `kit.db`。`mysql`、`postgres` 或 `postgresql` 必须提供原生 DSN。 |
| `REDIS_ADDR` | 空值使用进程内存，设置后为单个 `host:port`，IPv6 使用方括号。 |
| `REDIS_USERNAME`、`REDIS_PASSWORD`、`REDIS_DB`、`REDIS_TLS` | 可选 ACL 用户和口令，库编号默认 0，TLS 默认关闭。启用 TLS 时校验服务器名称和证书链。 |
| `REDIS_PREFIX` | 默认由环境前缀去除末尾下划线、转小写。共享 Redis 时为不同环境和服务配置不同前缀。 |
| `BLOB_DRIVER`、`BLOB_DIR` | 默认 `local` 和数据目录下的 `files`。可选 `s3`、`oss`、`cos`。为兼容旧部署，仅在未指定驱动且配置了 `S3_ENDPOINT` 时自动选择 S3。 |
| `S3_REGION`、`S3_BUCKET`、`S3_ACCESS_KEY`、`S3_SECRET_KEY`、`S3_ENDPOINT` | 选择 S3 后使用。前四项必填，最后一项可指定兼容服务。OSS 和 COS 分别将这一组变量的 `S3_` 替换为 `OSS_`、`COS_`。 |

## SQL 连接、事务和迁移

`storage.Options` 可调整连接数、空闲连接数、连接寿命、空闲期限与连接超时。默认最大连接数 6，启动时探活，默认超时 5 秒。MySQL 使用 go-sql-driver/mysql 的 DSN，PostgreSQL 使用 lib/pq 的 URL 或键值参数。注意驱动的显式超时和 TLS 设置。远程数据库应按部署要求启用证书和主机名校验。连接失败不会切换数据库。

- `storage.Open` 使用 SQLite 文件、WAL、外键、5 秒忙等待和立即写事务。已自备 SQLite DSN 和池配置的宿主可用 `sql.OpenDB(storage.OpenSQLiteConnector(dsn))`。连接器保护查询返回行集时的取消交接，以免复用连接继续读到旧 WAL 快照。驱动取得首批结果前可能延迟响应取消，仍须关闭行集。
- `storage.Write(ctx, db, fn)` 使用默认事务参数。`storage.Transaction(ctx, db, opts, fn)` 接受 `*sql.TxOptions`。回调内只通过传入的 `*sql.Tx` 访问该事务，错误、取消和 panic 触发回滚。调用方处理提交错误。
- `storage.DialectOf(db)` 判断驱动。`d.Placeholder(1)` 对 PostgreSQL 返回 `$1`，其他两种返回 `?`。`d.Identifier` 只引用单个简单名称，动态排序等仍须业务白名单。`d.Paginate(sql, args, current, pageSize)` 为已稳定排序的查询追加参数化分页，页码从 1 开始。`storage.List` 和 `storage.Page` 可使用连接池或事务和行解析函数，后者接收总数查询、列表查询、limit 与 offset。需要一致快照时由调用方选择合适的事务隔离级别。
- `storage.Migrate(ctx, db, module, steps...)` 接收从 1 连续递增的 `storage.Migration{Version, SQL}`，在 `kit_migrations` 核对历史摘要、版本缺口和降级。SQLite 与 PostgreSQL 用事务执行，PostgreSQL 还使用事务级咨询锁。MySQL 应保持自动提交并为每步提供一条兼容语句。DDL 可隐式提交，执行前记录空摘要，成功后写入正式摘要。失败或中途断开会保留未完成记录，需人工核查实际结构和备份后再修复，不能自动重复执行。

这里提供连接、查询和迁移工具。平台内置表、业务 SQL 和迁移仍按 SQLite 验证。接入其他引擎的应用需提供对应 SQL，检查隔离级别、约束、锁与错误码，并对目标版本做集成测试。

## 缓存、限流和运行指标

`Get(ctx, key)` 返回值、命中标记和错误。`Set(ctx, key, value, ttl)`、`Delete(ctx, key)` 只影响缓存。键最长 4096 字节，值最多 1 MiB，有效期至少 1 毫秒，按毫秒截断。限流与缓存使用独立命名空间，键经 SHA-256 摘要处理，值仍应视为可被存储管理员读取。

`Allow(ctx, key, limit, window)` 从首次放行起计算固定窗口，拒绝不会延长窗口。限流键应包含用途、租户、可信主体及必要的策略版本。同一键对应的窗口和阈值应保持一致。

| 返回 | 调用方行为 |
| --- | --- |
| `true, nil` | 允许执行 |
| `false, nil` | 已超限，可返回 HTTP 429 |
| `false, err` | 后端不可用、上下文取消或本地容量不足，应拒绝本次受保护操作，服务不可用时可返回 HTTP 503 |

未启用 Redis 时，默认本地共享上限为 8192 个键和 16 MiB 值数据。满载会拒绝新键，避免挤掉仍有效的限流记录。多个进程各自计数，重启后清空。多副本共享计数时，配置同一 Redis 与命名空间并确保允许 `PING`、`GET`、`SET`、`DEL`、`EVAL` 和脚本里的 `INCR`。选择合适的 ACL、容量及不驱逐策略。启动探活失败会报错。运行中失败不切回本地，也不自动重试结果不确定的计数。

`Stats(ctx)` 执行探活，提供后端类型、健康、探活延迟、当前进程命中与未命中、写入与删除、放行、超限和错误累计值，以及连接池总数、空闲数。本地返回存活键数，Redis 使用 `entries=-1`，不会扫描共享库。监控端点应限制访问，控制采集频率。

## 私有小文件

`blob.Store` 提供 `Put`、`Get`、`Delete`。对象键由服务端随机生成，使用 16 至 96 个字母、数字、下划线或连字符。读写上限 4 MiB。访问控制及文件元数据由业务管理。

- 本地目录应由服务账号独占，文件系统需支持同目录硬链接。先写私有临时文件，再原子发布，已存在的键不会被覆盖。
- 三种云端驱动都使用各自 Go SDK 签名，对象路径为 `files/<key>`，桶应保持私有并只授予该前缀的读、写和删除权限。显式 endpoint 必须是 HTTPS 根地址，不含凭据、路径、查询和片段。请求不跟随重定向。
- S3 默认使用 `https://s3.<region>.amazonaws.com` 和路径式桶名，写入携带 `If-None-Match: *`。阿里云 OSS 默认使用 `https://oss-<region>.aliyuncs.com` 和 V4 签名。腾讯云 COS 桶名必须包含数字 APPID 后缀，默认地址为 `https://<bucket>.cos.<region>.myqcloud.com`，自定义地址也应以完整桶名开头。OSS、COS 写入发送各自的禁止覆盖请求头。上线前须核对服务兼容性、桶版本控制与条件写配置。
- 构造云端客户端只校验配置。网络、签名或桶权限问题在实际请求时返回 `blob.ErrRemote`，不暴露上游响应，不切换存储。写入结果不明确时，应核对既有对象及业务状态。

## 本地验收范围

在 `server` 下运行 `go test -race ./pkg/storage ./pkg/cache ./pkg/blob ./pkg/infra`。测试使用临时 SQLite、真实 SQL 驱动构造、内存 RESP 对端和三家真实 SDK 的拦截式 HTTP 传输。它们能核对取消、迁移记录、防重、限流、命令、签名头和错误边界。没有连接实际 MySQL、PostgreSQL、Redis 或云桶，不能据此判断真实数据库方言、Lua 执行、云端鉴权或桶策略已经验收。
