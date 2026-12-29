# 数据源、数据集和缓存

[文档目录](README.md) · [按别名连接](#按别名连接) · [脱敏与查询](#脱敏与查询) · [查询与缓存](#查询与缓存) · [增加只读驱动](#增加只读驱动)

启用 `datasources` 后，在「配置与资源 → 数据源与缓存」管理外部只读连接。站点所有者配置连接、授权和缓存。普通账号需要 `datasources.read` 以及数据集的主角色授权。应用表和迁移仍使用[系统库](infrastructure.md)。

## 按别名连接

以连接别名 `sales` 为例，部署时在服务进程环境中提供下列变量，使用独立的最小只读账号。更新环境后重启服务。

| 环境变量 | 含义 |
| --- | --- |
| `YISURKIT_SOURCE_SALES_DRIVER` | `sqlite`、`mysql` 或 `postgres`，必须与页面所选类型一致 |
| `YISURKIT_SOURCE_SALES_DSN` | SQLite 已存在的数据库文件绝对路径，或 MySQL、PostgreSQL 驱动原生连接串。请通过部署环境注入凭据 |
| `YISURKIT_SOURCE_SALES_TABLES` | 例如 `orders:id,item,price,owner_id;warehouses:id,name`。仅列出的表和字段可以被授权 |

1. 在「数据源」添加别名、显示名称和连接池参数，设置允许使用该连接的角色，点击「测试连接」查看清单。启用并保存后，可查看连接状态、当前占用、空闲连接、累计等待次数及耗时。连接测试使用独立临时池，不修改正在使用的池。
2. 在「数据集」选择连接、普通表和要公开的列，设置列名、筛选开关、数据集角色和字段可见角色。登录账号的主角色需要同时满足连接和数据集授权。连接或数据集的空角色列表仅限系统所有者，字段空列表继承数据集授权。
3. 需要按当前账号限制记录时，指定存储系统用户 ID 的列，将对所有人执行精确匹配，包括系统所有者。该列无需作为公开字段。未选时有权使用数据集的用户能读取全部行，请先确认数据范围。
4. 点击「预览数据」查看授权投影。筛选仅接受明确开放的字段，参数采用等值匹配，多字段按且组合。所有数值以文本展示，空串与数据库 NULL 区分。预览每次最多 100 行，起始偏移最多 10000 行。单值最多 4096 字符，结果内容合计约 2 MiB，超过限制会提示缩小范围。
5. 开启「允许表单与报表使用」后，授权设计者可将数据集用于[表单与报表](designer.md)。表单选项需要可见、非空、唯一的 `id` 及显示列，树形或级联选项可在「上级关联列」选择可见的父编号列。报表导出还要单独开启「允许报表导出」。运行和导出时会按访问者权限再次取数。

### 数据集限制

别名、数据集标识、物理表名和列名均以小写字母开头，只允许小写字母、数字和下划线。

| 范围 | 上限 |
| --- | --- |
| 标识长度 | 别名和数据集标识 40 个字符，物理表名和列名 63 个字符 |
| 每个系统 | 16 个连接、128 个数据集 |
| 每个连接 | 32 张表，每张表的清单最多 64 列 |
| 每个数据集 | 24 列 |

仅限当前库或模式中的普通表和常见文字、日期、数字等标量列。系统表、明显的凭据字段、视图、生成列和二进制列不可选。SQLite 使用只读模式，文件不存在时不会创建。MySQL 禁用多语句和任意本地文件访问。

### 脱敏与查询

编辑数据集时可以逐列选择原值、手机号、邮箱、证件号、姓名或全部遮盖。保存后，字段的筛选入口关闭，接口也拒绝用原值筛选遮盖列。字段可见范围仍然生效。返回结果、报表和查询缓存使用同一投影。配置变更会切换数据集版本。标识列、排序键和数值指标需要保持原有语义时，请让数据源提供单独的展示列。

在「查询趋势」选择数据集、时间范围和耗时门槛。近 24 小时按小时统计，7、30、90 天按 UTC 日汇总。可查看用量、耗时、失败次数、调用入口与请求编号。下方系统库明细仅显示当前实例最近 100 次耗时至少 500 ms 的调用，不展示 SQL 和实参。

### 编号规则

管理员新建规则时填写标识、名称、前缀和最小位数，按需加入 UTC 日期。预览不会占用号码。「分配编号」会消耗一个编号，重试同一次请求要复用原幂等键。第一次发号后只能改名称和启停状态，变更格式需新建规则。不同规则的计数器独立，需要跨业务唯一的完整字符串时请选择不同前缀。

业务插件可在写入事务中调用 `Services.NextNumber(ctx,tx,key)`，直接使用规则标识。系统为可视化规则保留 `ui_` 前缀。编号与业务写入一起提交或回滚。

## 查询与缓存

- 系统所有者可查看近 24 小时命中次数占全部查询的比例、失败次数和耗时至少 500 ms 的调用数，以及最近 100 次访问的来源、用途、状态、行数和总耗时。查询记录保留调用人 ID，不记录筛选值、结果或连接串。连接健康只验证连接状态，字段结构以测试连接和实际查询为准。
- 缓存沿用系统的进程内缓存或 Redis。每个数据集可配置 0 至 3600 秒，默认 0 表示关闭。仅无筛选首屏和设计器能一次读完的未筛选结果可以缓存，跨页报表和导出重新读取。单条结果编码超过 192 KiB 或本地缓存值占用接近 4 MiB 时跳过写入。缓存内容加密，按账号、角色、用途、字段和数据源版本隔离。外部表变更后可短暂读取旧值，强时效场景请关闭缓存。
- 连接或数据集更新会切换缓存版本。清理操作只接受页面列出的完整数据集前缀，如 `dataset:products:`，操作先在系统库中切换版本，之后最多立即回收 256 个受管键，其余旧副本到期后释放。不会扫描共享 Redis、清空整库、删除其他数据集或登录限流键。
- 条目数和大小来自尚未过期的当前版本索引。进程重启或缓存驱逐时，索引和实际占用可能短暂不同。本地内存统计仅含值大小，Redis 内存统计为整个实例的分配量，无相应权限时显示缺失。

## 应用接入

业务随机 ID 可用 `identity.ID()`。有编号格式要求时，可在业务事务中调用 `datasources.NextNumber(ctx, tx, storage.DialectFor(db), rule, now)`，`NumberRule` 支持独立标识、固定前缀、UTC 日期和最小数字宽度。日期改变不重置计数。模块已通过版本化迁移安装 `kit_source_sequences`，单独使用时可在自己的迁移清单中加入一次 `datasources.SequenceSchema`。事务回滚会撤销本次分配，请在提交后再发布编号。

### 使用缓存租约

`cache.Client.Acquire(ctx, key, ttl)` 返回租约、是否取得和错误。争用时立即返回，期限支持 1 毫秒到 24 小时。持有者在到期前调用 `Renew`，完成时调用 `Release`。收到 `cache.ErrLeaseLost` 或通信异常时停止依赖该租约。进程内缓存只协调同一客户端，跨进程请使用同一 Redis 实例和隔离前缀。重要业务仍需数据库唯一约束或版本条件更新。

## 增加只读驱动

系统主库仍由 [SQLite、MySQL 或 PostgreSQL](system.md) 管理。附加连接用于授权数据集，不会自动获得生成业务表、执行任意 SQL 或写入的能力。数据库驱动位于独立的 [extensions/drivers](../extensions/drivers) 模块，默认构建不引入这些依赖。

在要使用附加驱动的 `system` 项目中，进入 `server` 执行以下命令。

```sh
go mod edit -require=github.com/Awuqing/YiSurKit/extensions/drivers@v0.0.0 -replace=github.com/Awuqing/YiSurKit/extensions/drivers=../extensions/drivers
```

创建 `server/internal/assembly/sources.go`，只保留需要的驱动。以下示例加入 SQL Server、Oracle 和 MongoDB。

```go
package assembly

import (
    _ "github.com/microsoft/go-mssqldb"
    _ "github.com/sijms/go-ora/v2"
    "github.com/Awuqing/YiSurKit/extensions/drivers/mongosource"
    "github.com/Awuqing/YiSurKit/extensions/drivers/sqlsource"
)

func init() {
    SourceProviders = append(SourceProviders, sqlsource.Installed()...)
    SourceProviders = append(SourceProviders, mongosource.Provider())
}
```

在 `server` 执行 `go mod tidy`，检查模块变更并重新构建。自有宿主也可通过 `platform.Config.SourceProviders` 注册适配器。列表只展示本进程已装配的驱动，仍需配置连接别名和字段白名单。

| `DRIVER` | 数据范围与限制 |
| --- | --- |
| `sqlserver` | 使用 go-mssqldb，读取 `dbo` 下的普通表。元数据查询使用 SQL Server 2016 起的隐藏列标志 |
| `oracle` | 使用 go-ora，读取当前用户拥有的普通表。分页使用 `OFFSET / FETCH`，需支持该语法的数据库 |
| `dm`、`kingbase` | 提供 SQL 方言和字段检查。项目需要自行引入兼容的厂商驱动，注册的 `database/sql` 名称分别为 `dm`、`kingbase`。请先在目标版本验证元数据视图及分页 |
| `mongodb` | DSN 包含业务库名，例如 `mongodb://127.0.0.1:27017/sales`。`TABLES` 填集合和字段清单。使用主节点、只读投影和等值过滤。标量转成字符串，保留空值，不展开数组、子文档或抽样推断其他账号字段 |

MongoDB 将最大连接数映射到连接池上限，最低空闲连接为 0，连接期限用于限制空闲时长。自定义驱动须使用 [Provider](../server/pkg/datasources/provider.go) 约定。框架统一复核所选列、记录范围、筛选条件及结果大小，驱动端仍需在取数时执行投影和筛选。

## 验证

在 `server` 目录执行

```sh
go test ./pkg/datasources ./pkg/cache ./pkg/platform -run '^(TestReadOnlySource|TestNumberRule|TestLeaseLocal|TestLeaseRedis|TestSourceLifecycle)$'
```

默认使用临时 SQLite 和内存。

- Redis 双客户端检查仅在隔离环境指定 `YISURKIT_LEASE_TEST_ADDR` 后运行。
- 用 `YISURKIT_SOURCE_TEST_DRIVER` 和 `YISURKIT_SOURCE_TEST_DSN` 指向独占空的 MySQL 或 PostgreSQL 库。验收会初始化应用和合成数据，再用另一个只读连接池验证。请勿指向已有业务库。

### 附加驱动

附加驱动进入 `extensions/drivers` 运行 `go test ./...`。提供 `YISURKIT_TEST_MONGOD` 指向本机可执行文件后，`TestLocalMongo` 会启动独立的本机测试实例并在结束时关闭。`YISURKIT_SQLSOURCE_TEST_POSTGRES` 仅验证 PostgreSQL 兼容查询分支，不能作为金仓实库的验证结果。
