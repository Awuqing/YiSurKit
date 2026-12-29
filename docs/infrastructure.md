# 数据库、缓存与文件存储

[文档目录](README.md) · [环境配置](#环境配置) · [SQL 与迁移](#sql-连接事务和迁移) · [缓存与限流](#缓存限流和运行指标) · [私有小文件](#私有小文件)

按需要单独引入包即可。只接入一项能力时，直接使用对应的本地入口。

| 能力 | 本地入口 | 扩展使用 |
| --- | --- | --- |
| 数据库 | `storage.Open(ctx, path)` | [系统数据库](system.md) · [只读数据源](datasources.md) |
| 缓存 | `cache.NewLocal()` | [接入已有缓存](#接入已有缓存) |
| 文件 | `blob.NewLocal(dir)` | [多节点和媒体库](oxs.md) |

## 环境配置

需要按部署环境切换后端时，用 `pkg/infra` 一次读取受信任的进程环境。解析阶段不会创建文件或访问网络。环境前缀、目录、连接串和云端地址不可来自 HTTP 请求。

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

同一进程可以为不同部署选择不同前缀。下表省略示例前缀 `YISURKIT_`。配置由进程注入，口令、访问密钥和完整连接串不应写入源码或日志。

`FromEnv` 不读取宿主原有的 `DB` 变量。只接入数据库时可用 `infra.DatabaseFromEnv(prefix, sqlitePath)`，第二个参数是未设置 `SQL_DSN` 时的 SQLite 文件。

| 变量 | 含义及默认行为 |
| --- | --- |
| `SQL_DRIVER`、`SQL_DSN` | 默认 `sqlite` 和数据目录下的 `kit.db`。`mysql`、`postgres` 或 `postgresql` 必须提供原生 DSN。 |
| `REDIS_ADDR` | 空值使用进程内存，设置后为单个 `host:port`，IPv6 使用方括号。 |
| `REDIS_USERNAME`、`REDIS_PASSWORD`、`REDIS_DB`、`REDIS_TLS` | 可选 ACL 用户和口令，库编号默认 0，TLS 默认关闭。启用 TLS 时校验服务器名称和证书链。 |
| `REDIS_PREFIX` | 默认由环境前缀去除末尾下划线、转小写。共享 Redis 时为不同环境和服务配置不同前缀。 |
| `BLOB_DRIVER`、`BLOB_DIR` | 默认 `local` 和数据目录下的 `files`。可选 `s3`、`oss`、`cos`。为兼容旧部署，仅在未指定驱动且配置了 `S3_ENDPOINT` 时自动选择 S3。 |
| `S3_REGION`、`S3_BUCKET`、`S3_ACCESS_KEY`、`S3_SECRET_KEY`、`S3_ENDPOINT` | 选择 S3 后使用。前四项必填，最后一项可指定兼容服务。OSS 和 COS 分别将这一组变量的 `S3_` 替换为 `OSS_`、`COS_`。 |

## SQL 连接、事务和迁移

`storage.Options` 可调整连接数、空闲连接数、连接寿命、空闲期限与连接超时。默认最大连接数 6，启动时探活，默认超时 5 秒。

MySQL 使用 go-sql-driver/mysql 的 DSN，PostgreSQL 使用 lib/pq 的 URL 或键值参数。注意驱动的显式超时和 TLS 设置。远程数据库应按部署要求启用证书和主机名校验。连接失败不会切换数据库。

- `storage.Open` 使用 SQLite 文件、WAL、外键、5 秒忙等待和立即写事务。已自备 SQLite DSN 和池配置的宿主可用 `sql.OpenDB(storage.OpenSQLiteConnector(dsn))`。连接器保护查询返回行集时的取消交接，以免复用连接继续读到旧 WAL 快照。驱动取得首批结果前可能延迟响应取消，仍须关闭行集。
- 已有原生 SQL 的业务可用 `storage.OpenWithOptions(ctx, opts)`。安装系统表或挂载系统模块时使用 `storage.OpenApplication(ctx, opts)`，同一个池可服务多个模块。PostgreSQL 可用问号参数，在驱动执行时按顺序转成 `$1` 等编号，引号和注释里的问号保持原样。同时使用 JSON 问号运算符时写成 `??`。一条查询只用一种参数写法。`storage.PageApplication` 兼容连接池与事务。
- MySQL 应用连接须指定数据库名并关闭 `multiStatements`。应用池会为每个新连接开启自动提交与外键检查，使用读已提交隔离级别，启用双引号标识符、`||` 拼接和严格写入。更新计数包含匹配后值未变化的行。原生连接不改这些选项。
- `storage.Write(ctx, db, fn)` 使用默认事务参数。`storage.Transaction(ctx, db, opts, fn)` 接受 `*sql.TxOptions`。回调内只通过传入的 `*sql.Tx` 访问该事务，错误、取消和 panic 触发回滚。调用方处理提交错误。
- `storage.DialectOf(db)` 判断驱动。`d.Placeholder(1)` 对 PostgreSQL 返回 `$1`，其他两种返回 `?`。`d.Identifier` 只引用单个简单名称，动态排序等仍须业务白名单。`d.Paginate(sql, args, current, pageSize)` 为已稳定排序的查询追加参数化分页，页码从 1 开始。`storage.List` 和 `storage.Page` 可使用连接池或事务和行解析函数，后者接收总数查询、列表查询、limit 与 offset。需要一致快照时由调用方选择合适的事务隔离级别。
- `storage.Migrate(ctx, db, module, steps...)` 接收从 1 连续递增的 `storage.Migration{Version, SQL}`，在 `kit_migrations` 核对历史摘要、版本缺口和降级。SQLite 与 PostgreSQL 用事务执行，PostgreSQL 还使用事务级咨询锁。MySQL 将每步中的普通 SQL 按语句执行，可含字符串与注释中的分号。请勿把客户端 `DELIMITER` 命令或多语句存储过程放入脚本。DDL 可隐式提交，执行前记录空摘要，成功后写入正式摘要。失败或中途断开会保留未完成记录，需人工核查实际结构和备份后再修复，不能自动重复执行。

- 空库检查、建表和初始化放在同一个 `storage.WithSchemaLock(ctx, db, fn)` 回调中。MySQL 和 PostgreSQL 使用独立会话持有锁，允许业务池容量为 1。SQLite 在立即写事务中安装。并发新增可用 `storage.IsUniqueViolation(err)` 识别主键或唯一约束冲突，外键、检查约束和连接错误需分别处理。

[内置系统表](system.md)和[代码生成器](generator.md)提供三套 SQL。自定义模块应针对目标库选择迁移，按实际数据复核字段、索引、排序及事务边界。切换配置前先完成数据迁移并验证恢复流程。

### 跨服务方法的事务

同一进程内的业务方法可用 `storage.Within(ctx,db,fn)`。在回调里将新的上下文传给下层，复用同一连接池和事务。插件可用 `Call.WriteContext` 将授权复核、业务写入和审计放到同一事务。按调用顺序使用回调中的数据库事务，不要把它交给其他协程或另一套连接池。任一嵌套写入失败都会标记整个事务只能回滚。

`storage.AfterCommit(ctx,hook)` 在最外层提交成功后按登记顺序执行。遇到 `*storage.CommittedError` 时数据已提交，应处理失败的后续动作，避免重复写业务记录。需要跨实例重试或在进程重启后继续处理时，将[事务消息](outbox.md)和业务数据一起写入。

## 缓存、限流和运行指标

`Get(ctx, key)` 返回值、命中标记和错误。`Set(ctx, key, value, ttl)`、`Delete(ctx, key)` 只影响缓存。键最长 4096 字节，值最多 1 MiB，有效期至少 1 毫秒，按毫秒截断。限流与缓存使用独立命名空间，键经 SHA-256 摘要处理，值仍应视为可被存储管理员读取。

`Allow(ctx, key, limit, window)` 从首次放行起计算固定窗口，拒绝不会延长窗口。限流键应包含用途、租户、可信主体及必要的策略版本。同一键对应的窗口和阈值应保持一致。

| 返回 | 调用方行为 |
| --- | --- |
| `true, nil` | 允许执行 |
| `false, nil` | 已超限，可返回 HTTP 429 |
| `false, err` | 后端不可用、上下文取消或本地容量不足，应拒绝本次受保护操作，服务不可用时可返回 HTTP 503 |

### 本地缓存和 Redis

- 本地缓存默认最多 8192 个键、16 MiB 值数据。满载时拒绝新键，保留仍有效的限流记录。每个进程独立计数，重启后清空。
- 多副本共享计数时，使用相同的 Redis 和命名空间。允许 `PING`、`GET`、`SET`、`DEL`、`EVAL` 和脚本内的 `INCR`，选择合适的 ACL、容量和不驱逐策略。
- 启动探活失败会报错。运行中服务不可用时不切回本地，也不自动重试结果不确定的计数。

`Stats(ctx)` 执行探活，提供后端类型、健康、探活延迟、当前进程命中与未命中、写入与删除、放行、超限和错误累计值，以及连接池总数、空闲数。本地返回存活键数，Redis 使用 `entries=-1`，不会扫描共享库。监控端点应限制访问，控制采集频率。

### 接入已有缓存

应用可以将实现 [cache.Backend](../server/pkg/cache/backend.go) 的驱动交给 `cache.OpenBackend(ctx, "shared", driver, cache.Options{Prefix: "portal", Timeout: 2*time.Second})`，把返回的客户端传给 `platform.Config.Cache`。仅在当前实例生效，无全局注册。名称由小写字母开头，最多 32 位，可带数字、下划线及短横线，`local` 和 `redis` 已保留。自定义驱动负责连接配置，公共入口只接收前缀与超时。

- 业务键在进入驱动前统一按用途隔离并摘要。调用方可复用读写缓冲。驱动必须处理并发、上下文取消及过期，缓存未命中返回 `nil, false, nil`。
- 限流首次允许时固定窗口。争用、计数和过期在后端原子执行。续期或释放时核对本次持有者和剩余时间，不能通过分开的读写判断所有权。释放时 `ttl=0`。
- 配置校验通过后由客户端管理驱动生命周期。连通性检查失败会关闭驱动，运行故障返回错误，限流失败时拒绝请求。驱动内部错误不直接返回前端。命中、写入、限流和错误指标由客户端统一统计。未提供的容量和连接数不作推断。

## 私有小文件

`blob.Store` 提供 `Put`、`Get`、`Delete`。对象键由服务端随机生成，使用 16 至 96 个字母、数字、下划线或连字符。读写上限 4 MiB。访问控制及文件元数据由业务管理。

- 本地目录应由服务账号独占，文件系统需支持同目录硬链接。先写私有临时文件，再原子发布，已存在的键不会被覆盖。
- 三种云端驱动都使用各自 Go SDK 签名，对象路径为 `files/<key>`，桶应保持私有并只授予该前缀的读、写和删除权限。显式 endpoint 必须是 HTTPS 根地址，不含凭据、路径、查询和片段。请求不跟随重定向。
- S3 默认使用 `https://s3.<region>.amazonaws.com` 和路径式桶名，写入携带 `If-None-Match: *`。阿里云 OSS 默认使用 `https://oss-<region>.aliyuncs.com` 和 V4 签名。腾讯云 COS 桶名必须包含数字 APPID 后缀，默认地址为 `https://<bucket>.cos.<region>.myqcloud.com`，自定义地址也应以完整桶名开头。OSS、COS 写入发送各自的禁止覆盖请求头。上线前须核对服务兼容性、桶版本控制与条件写配置。
- 构造云端客户端只校验配置。网络、签名或桶权限问题在实际请求时返回 `blob.ErrRemote`，不暴露上游响应，不切换存储。写入结果不明确时，应核对既有对象及业务状态。

## 本地验收范围

在 `server` 目录执行

```sh
go test -race ./pkg/storage ./pkg/cache ./pkg/blob ./pkg/infra
```

默认使用临时 SQLite、内存 Redis 协议服务和拦截式对象存储请求。生产 Redis、云端凭据和桶策略需要另验。

MySQL 和 PostgreSQL 可以各提供一个空库，分别将 `YISURKIT_STORAGE_TEST_DRIVER` 设为 `mysql` 或 `postgres`，通过 `YISURKIT_STORAGE_TEST_DSN` 注入测试连接串。运行 `go test -race -count=1 ./pkg/storage` 可核对单连接池并发安装、锁取消、问号参数、分页、唯一约束与失败迁移。测试会故意执行失败迁移，需要专用空库。执行后不会自动删库。
