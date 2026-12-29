# YiSurKit

YiSurKit 是一个模块化 Go 开发框架。可以先写一个 HTTP 接口，按需加入服务调用、队列和监控，也可以直接启动带账号、角色、多级菜单和代码生成器的 React 管理端。默认使用单系统和 SQLite。

[English](README.en.md) · [快速组装项目](docs/plugins.md) · [系统与权限](docs/system.md) · [代码生成](docs/generator.md) · [功能与验证范围](docs/acceptance.md) · [逐项验收](docs/checklist.md) · [参与开发](CONTRIBUTING.md)

## 本地体验

准备 Go 1.23 及以上版本。运行管理端还需 Make、Node.js 22.12 及以上版本和 npm。

```sh
git clone https://github.com/Awuqing/YiSurKit.git
cd YiSurKit
make dev
```

打开 [本地管理端](http://127.0.0.1:9088/)，输入初始管理员手机号 `19900000001`，点击获取验证码。本地模式会返回测试验证码。按 Ctrl+C 停止服务。请勿将本地开发端口暴露到公网。

只想运行一个 Go 接口，可以在仓库根目录执行 `(cd server && go run ../examples/minimal/main.go)`，然后访问 [示例接口](http://127.0.0.1:8080/v1/hello/world)。已有 Go 项目可在自己的模块目录中运行 `go get github.com/Awuqing/YiSurKit/server@main`，按需引入 [app](server/pkg/app) 和 [httpkit](server/pkg/httpkit)。

<details>
<summary>查看表单设计和多级菜单的实际界面</summary>

在表单设计器里配置采购申请的字段、布局和校验规则。

![采购申请表单，右侧展示数量字段的属性](docs/images/designer.png)

在菜单管理中展开目录，配置子菜单和访问权限。

![组织与权限目录下的用户、角色、部门和岗位菜单](docs/images/menus.png)

</details>

## 选择起点

| 项目类型 | 预设 | 交付内容 |
| --- | --- | --- |
| Webhook、单个接口、小工具 | `minimal` | Go 标准库、HTTP、参数校验、生命周期、存活与就绪检查 |
| 独立服务、网关和多实例 | `service` | 精简入口、服务发现、客户端超时与熔断、双向 TLS、队列接口、指标和示例，仍仅需 Go 标准库 |
| 管理后台或模块化单体 | `system` | 全部基础包、系统服务、React 管理端、OpenAPI、Go 和 TypeScript 客户端、代码生成器 |

从仓库根目录导出独立项目。导出工具需与源码版本一致，输出目录应在仓库外且尚不存在。

```sh
make build
./server/bin/kit export -source . -preset minimal -module example.org/hello -out ../hello
./server/bin/kit export -source . -preset service -module example.org/inventory -out ../inventory
./server/bin/kit export -source . -preset system -module example.org/portal -out ../portal

cd ../hello/server
go run ./cmd/api
```

访问 [示例接口](http://127.0.0.1:8080/v1/hello/world)、[存活探针](http://127.0.0.1:8080/livez) 和 [就绪探针](http://127.0.0.1:8080/readyz)。已有 Go 项目也可以只引入所需的 `pkg` 包。导出过程使用[明确的文件清单](server/internal/project/sources.txt)，不会遍历复制工作目录、数据库、密钥、依赖或构建产物。

## 运行管理后台

在仓库或完整项目根目录运行 `make dev` 时，缺少构建工具或 Swagger 资源会自动按锁文件执行 `npm ci`。如果依赖目录是符号链接，请先在链接目标准备好依赖。

`make dev` 会构建前后端，用 `-local -project . -data ./data/dev -web ./web/dist` 启动。初始管理员可在本机接入生成的代码、保存启动模块。可用 `make dev DEV_ADDR=127.0.0.1:9090 DEV_DATA=./data/demo` 更换本机端口和数据目录。只想体验后台时，请先在 `web` 安装依赖，再执行 `make build web` 和 `./server/bin/kit serve -local -data ./data/dev -web ./web/dist`。

可以通过 `YISURKIT_ADMIN_PHONE` 在新库初始化前指定测试号码。只运行 API 时省去 Web 安装与构建，启动时省去 `-web`。本地模式只允许回环 IP，使用独立数据库、进程内缓存和本地文件。不要将该端口转发到公网。

- 在「组织与权限」中维护部门、角色、用户和多级菜单。先创建角色并选择数据范围，再为用户分配部门和角色。权限变更后，受影响的用户需要重新登录。
- 在「配置与资源」中管理字典、参数和私有文件。在「监控与日志」中查看运行指标、任务执行记录、操作和登录日志。
- 在「代码生成」选择已有表、示例或空白，调整字段，选择菜单目录和角色，点击「生成并接入」后直接使用新页面。默认复制结构到新空表。选择「读写原表」后，页面上的增删改将直接影响原表。详见[生成器](docs/generator.md)。

## 按需启用模块

上游示例默认展示单系统可用的全部模块。新项目可以从 `core` 开始。用 `make dev` 运行后，初始管理员可以从右上角「账号菜单 → 启动模块」选择功能，点击「保存为项目默认」，重新运行 `make dev` 即可生效。启动参数和环境变量优先于项目默认值。可选模块未启用时，不为它注册接口、启动任务或初始化业务表。已安装模块的数据会保留。

```sh
./server/bin/kit modules -modules organization,gateway,articles
./server/bin/kit export -source . -preset system -modules core -module example.org/backoffice -out ../backoffice
cd ../backoffice
YISURKIT_MODULES=organization,gateway,articles make dev
```

在开发环境可以用 `make watch` 监听 Go 源码变动，需要本地已有 Air。用 `kit plugin` 生成需要自己编写逻辑的业务模块。已有业务表则可用可视化生成器。[模块组合与插件开发](docs/plugins.md)提供从创建到启动的完整示例。

## 按规模组合

| 需要 | 入口 | 运行边界 |
| --- | --- | --- |
| HTTP 与生命周期 | [app](server/pkg/app)、[httpkit](server/pkg/httpkit) | 可注入标准库处理器和中间件，启动失败回滚、优雅停机、并发上限均按应用或入口设置 |
| 组织、身份、权限 | [identity](server/pkg/identity)、[access](server/pkg/access)、[platform](server/pkg/platform) | 会话、Casbin 权限和数据范围共用当前身份，系统模块可独立部署或嵌入 |
| SQL、缓存与文件 | [基础设施](docs/infrastructure.md) | 系统表、业务连接与[代码生成器](docs/generator.md)均支持 SQLite、MySQL 和 PostgreSQL。可选 Redis、本地文件、S3、OSS、COS |
| 进程间调用 | [服务调用](docs/services.md) | 静态或 DNS 发现、超时、只读请求重试、熔断、mTLS 和授权服务 |
| 指标和追踪 | [可观测性](docs/observability.md) | 显式注册低基数路由、Prometheus 拉取、结构化日志和请求链路 |
| 异步处理 | [事务消息](docs/outbox.md) | SQL 事务消息、Redis 队列和第三方适配接口。多个消费者凭租约领取，按消息键去重 |
| 业务模块 | [插件开发](docs/plugins.md)、[Gin 与 GORM 示例](examples/gin-gorm) | 注册业务接口、事务、权限、菜单和事件。按项目选择路由与数据访问方式 |
| 账号与业务 | [统一认证](docs/federation.md)、[业务与治理](docs/governance.md) | 登录、授权、工作交接、API 凭据、文章、工单与回收站 |
| 扩展后台 | [系统模块与菜单](docs/system.md)、[嵌入接口](docs/system.md#宿主可直接调用的能力) | 宿主注入数据库、会话、权限、菜单和页面，复用系统接口和 UI |

拆分服务时，推荐让一个身份服务管理系统表。每个业务服务使用独立连接池和迁移，通过受信的内部接口核验主体和资源归属。不要让多个主机同时写入共享网络盘上的 SQLite 文件。多实例业务能力与身份库的高可用需要分别设计。

## 部署边界

正式模式省去 `-local`。通过运行环境注入初始管理员手机号、至少 32 字节的随机 `YISURKIT_SECRET`、证书和私钥路径 `YISURKIT_TLS_CERT`、`YISURKIT_TLS_KEY`，以及 HTTPS 短信网关 `YISURKIT_SMS_URL`、`YISURKIT_SMS_TOKEN`。网关契约见 [notify](server/pkg/notify)。同一个数据库应保持运行模式、密钥和初始管理员身份稳定。启动前检查持久目录、备份、证书和网关可用性。

`-addr` 默认 `127.0.0.1:9088`，`-max-inflight` 默认为 256，实时订阅使用独立的 `-max-streams`，默认 1024。首次运行默认使用独立的 SQLite 文件。已有 MySQL 或 PostgreSQL 空库时，按[系统配置](docs/system.md)设置 `YISURKIT_SQL_DRIVER` 和 `YISURKIT_SQL_DSN`。缓存和文件服务见[基础设施](docs/infrastructure.md)。部署前根据并发预算、存储和网络确定限制，独立保护内部指标和管理端口。

## 验证与二次开发

- `make check test` 检查 [OpenAPI](server/docs/openapi.json)、[Go SDK](server/pkg/sdk)、[TypeScript SDK](sdk/typescript) 与服务声明，并执行 Go 检查和测试。修改系统接口后运行 `make generate`。
- 在 `web` 和 `sdk/typescript` 分别执行 `npm ci`，为 Playwright 准备 Chromium，或通过 `PLAYWRIGHT_CHANNEL=chrome` 使用已安装的 Chrome。执行 `make verify` 联调本机服务、SDK、管理端和可视化生成器。
- 在 `server` 执行 `go test -race ./...` 检查并发行为。`go run ../examples/cluster/main.go`、`go run ../examples/serviceauth/main.go`、`go run ../examples/telemetry/main.go`、`go run ../examples/outbox/main.go` 分别演示多实例、独立授权决策、跨进程观测和事务投递。
- `make verify-features` 在本机实际浏览器中检查第三方登录、单点登录、动态口令、审批、消息、备份、审计和运维。依赖准备和外部服务边界见[验收说明](docs/acceptance.md)。
- 新增需要随模板发布的源文件时，更新 `server/internal/project/sources.txt`，保持私有业务、测试数据和运行凭据在分发清单外。

## 许可证

Copyright 2026 Awuqing · [Apache License 2.0](LICENSE) · [版权声明](NOTICE)
