# YiSurKit

用 Go 写一个接口，或者启动带权限、菜单和运维页面的管理后台。小项目可以只导出标准库入口。服务拆分时按需引入实例发现、限流、观测、服务间鉴权和可靠投递。

## 选择起点

| 项目类型 | 预设 | 交付内容 |
| --- | --- | --- |
| Webhook、单个接口、小工具 | `minimal` | Go 标准库、HTTP、参数校验、生命周期、存活与就绪检查 |
| 独立服务、网关和多实例 | `service` | 精简入口、服务发现、客户端超时与熔断、双向 TLS、指标和示例，仍仅需 Go 标准库 |
| 管理后台或模块化单体 | `system` | 全部基础包、系统服务、React 管理端、OpenAPI、Go 和 TypeScript 客户端、代码生成器 |

在本目录执行。Go 版本至少为 1.23，导出命令使用编译好的工具和同版本的源码清单。下面三个输出目录必须尚不存在。

```sh
make build
./server/bin/kit export -source . -preset minimal -module example.org/hello -out ../hello
./server/bin/kit export -source . -preset service -module example.org/inventory -out ../inventory
./server/bin/kit export -source . -preset system -module github.com/Awuqing/YiSurKit/server -out ../portal

cd ../hello/server
go run ./cmd/api
```

访问 [示例接口](http://127.0.0.1:8080/v1/hello/world)、[存活探针](http://127.0.0.1:8080/livez) 和 [就绪探针](http://127.0.0.1:8080/readyz)。已有 Go 项目也可以只引入所需的 `pkg` 包。导出过程使用[明确的文件清单](server/internal/project/sources.txt)，不会遍历复制工作目录、数据库、密钥、依赖或构建产物。

## 运行管理后台

在本目录或导出的完整项目根目录执行。Web 需要 Node.js 22.12 以上版本和 npm。只在首次启动且没有 Web 依赖目录时按锁文件执行 `npm ci`。

```sh
make dev
```

`make dev` 会构建前后端，用 `-local -project . -data ./data/dev -web ./web/dist` 启动。初始管理员可在本机将生成的代码写到项目内。可用 `make dev DEV_ADDR=127.0.0.1:9090 DEV_DATA=./data/demo` 更换本机端口和数据目录。只想体验后台时，请先在 `web` 安装依赖，再执行 `make build web` 和 `./server/bin/kit serve -local -data ./data/dev -web ./web/dist`。

打开 [本地管理端](http://127.0.0.1:9088/)，用初始管理员手机号 `19900000001` 获取本地验证码。可以通过 `YISURKIT_ADMIN_PHONE` 在新库初始化前指定测试号码。只运行 API 时省去 Web 安装与构建，启动时省去 `-web`。本地模式只允许回环 IP，使用独立数据库、进程内缓存和本地文件。不要将该端口转发到公网。

- 在「组织与权限」中维护部门、角色、用户和多级菜单。先创建角色并选择数据范围，再为用户分配部门和角色。权限变更后，受影响的用户需要重新登录。
- 在「配置与资源」中管理字典、参数和私有文件。在「监控与日志」中查看运行指标、任务执行记录、操作和登录日志。
- 在「代码生成」选择已有表、示例或空白，调整字段，选择菜单目录和角色，点击「生成并接入」后直接使用新页面。默认复制结构到新空表。选择「读写原表」后，页面上的增删改将直接影响原表。详见[生成器](docs/generator.md)。

## 按规模组合

| 需要 | 入口 | 运行边界 |
| --- | --- | --- |
| HTTP 与生命周期 | [app](server/pkg/app)、[httpkit](server/pkg/httpkit) | 可注入标准库处理器和中间件，启动失败回滚、优雅停机、并发上限均按应用或入口设置 |
| 组织、身份、权限 | [identity](server/pkg/identity)、[access](server/pkg/access)、[platform](server/pkg/platform) | 会话、Casbin 权限和数据范围共用当前身份，系统模块可独立部署或嵌入 |
| SQL、缓存与文件 | [基础设施](docs/infrastructure.md) | 系统表、业务连接与[代码生成器](docs/generator.md)均支持 SQLite、MySQL 和 PostgreSQL。可选 Redis、本地文件、S3、OSS、COS |
| 进程间调用 | [服务调用](docs/services.md) | 静态或 DNS 发现、超时、只读请求重试、熔断、mTLS 和授权服务 |
| 指标和追踪 | [可观测性](docs/observability.md) | 显式注册低基数路由、Prometheus 拉取、结构化日志和请求链路 |
| 异步处理 | [事务消息](docs/outbox.md) | 与业务数据在同一事务写入，多个 worker 凭租约领取。至少一次投递，消费者负责去重 |
| 扩展后台 | [系统模块与菜单](docs/system.md) | 宿主注入数据库、会话、权限、菜单和页面，复用系统接口和 UI |

拆分服务时，推荐让一个身份服务管理系统表。每个业务服务使用独立连接池和迁移，通过受信的内部接口核验主体和资源归属。不要让多个主机同时写入共享网络盘上的 SQLite 文件。多实例业务能力与身份库的高可用需要分别设计。

## 部署边界

正式模式省去 `-local`。通过运行环境注入初始管理员手机号、至少 32 字节的随机 `YISURKIT_SECRET`、证书和私钥路径 `YISURKIT_TLS_CERT`、`YISURKIT_TLS_KEY`，以及 HTTPS 短信网关 `YISURKIT_SMS_URL`、`YISURKIT_SMS_TOKEN`。网关契约见 [notify](server/pkg/notify)。同一个数据库应保持运行模式、密钥和初始管理员身份稳定。启动前检查持久目录、备份、证书和网关可用性。

`-addr` 默认 `127.0.0.1:9088`，`-max-inflight` 默认为 256。首次运行默认使用独立的 SQLite 文件。已有 MySQL 或 PostgreSQL 空库时，按[系统配置](docs/system.md)设置 `YISURKIT_SQL_DRIVER` 和 `YISURKIT_SQL_DSN`。缓存和文件服务见[基础设施](docs/infrastructure.md)。部署前根据并发预算、存储和网络确定限制，独立保护内部指标和管理端口。

## 验证与二次开发

- `make check test` 检查 [OpenAPI](server/docs/openapi.json)、[Go SDK](server/pkg/sdk)、[TypeScript SDK](sdk/typescript) 与服务声明，并执行 Go 检查和测试。修改系统接口后运行 `make generate`。
- 在 `web` 和 `sdk/typescript` 分别执行 `npm ci`，为 Playwright 准备 Chromium，或通过 `PLAYWRIGHT_CHANNEL=chrome` 使用已安装的 Chrome。执行 `make verify` 联调本机服务、SDK、管理端和可视化生成器。
- 在 `server` 执行 `go test -race ./...` 检查并发行为。`go run ../examples/cluster/main.go`、`go run ../examples/serviceauth/main.go`、`go run ../examples/telemetry/main.go`、`go run ../examples/outbox/main.go` 分别演示多实例、独立授权决策、跨进程观测和事务投递。
- 新增需要随模板发布的源文件时，更新 `server/internal/project/sources.txt`，保持私有业务、测试数据和运行凭据在分发清单外。
