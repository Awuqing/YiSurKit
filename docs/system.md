# 系统部署与多级菜单

[文档目录](README.md) · [数据库](#选择系统数据库) · [菜单](#导航与权限) · [角色权限](#身份和职责) · [嵌入已有项目](#嵌入已有-go-项目)

## 本地运行

从[快速开始](../README.md#快速开始)启动后台。`make dev` 使用 `-local -project . -data ./data/dev -web ./web/dist`，初始管理员可写入生成代码、保存[启动模块](plugins.md#在本机选择模块)。

| 需要 | 操作 |
| --- | --- |
| 更换端口或数据目录 | `make dev DEV_ADDR=127.0.0.1:9090 DEV_DATA=./data/demo` |
| 只启动 API | `make build` 后执行 `./server/bin/kit serve -local -data ./data/dev` |
| 体验后台，关闭源码写入 | `make build dev-web` 后执行 `./server/bin/kit serve -local -data ./data/dev -web ./web/dist` |
| 更换初始管理员 | 初始化新库前设置 `YISURKIT_ADMIN_PHONE`，已有库沿用原账号 |

`make dev-web` 缺少构建工具或 Swagger 资源时会执行 `npm ci`。若依赖目录是符号链接，先在链接目标安装依赖。

> 本地模式直接返回测试验证码，仅允许回环 IP。它使用进程内缓存和本地文件，仍会写入指定的 SQL 库。请使用隔离的测试库。

## 正式部署

用 `make build dev-web` 构建服务和页面。通过部署环境注入以下变量，密钥与连接信息留在服务端。

| 环境变量 | 用途 |
| --- | --- |
| `YISURKIT_ADMIN_PHONE` | 初始管理员手机号 |
| `YISURKIT_SECRET` | 至少 32 字节的随机密钥 |
| `YISURKIT_TLS_CERT`、`YISURKIT_TLS_KEY` | 证书和私钥文件路径 |
| `YISURKIT_SMS_URL`、`YISURKIT_SMS_TOKEN` | [短信网关](../server/pkg/notify)的 HTTPS 地址与令牌 |

```sh
./server/bin/kit serve -data ./data/site -web ./web/dist
```

- 使用独立的持久目录和正式数据库，启动时省去 `-local` 和 `-project`。同一站点保持运行模式、管理员手机号和密钥一致。
- `-addr` 默认监听 `127.0.0.1:9088`。普通请求并发上限 `-max-inflight` 默认为 256，实时连接上限 `-max-streams` 默认为 1024。
- 上线前核对[备份恢复](maintenance.md)、证书和短信网关。多副本共享环境配置和文件存储，按需配置[缓存与限流](infrastructure.md)。

接口默认以 `/v1` 开头。查看[内置接口](../server/docs/openapi.json)，或启用 `gateway` 后由站点所有者访问 `/v1/docs/openapi.json` 获取当前站点的接口。

## 选择系统数据库

账号、会话、权限、菜单、配置、审计、任务和文件元数据共用系统库。文件内容由[存储服务](oxs.md)保管。各驱动都需保留 `-data` 目录。

| `YISURKIT_SQL_DRIVER` | `YISURKIT_SQL_DSN` | 首次启动 |
| --- | --- | --- |
| `sqlite` 或留空 | 文件路径，默认 `<data>/kit.db` | 使用原有 [SQLite 表结构](../server/pkg/platform/schema.sql)，安装和创建管理员在同一个事务内完成 |
| `mysql` | go-sql-driver/mysql 的原生 DSN，需指定数据库名 | 预先创建专用空库。使用 InnoDB、`utf8mb4_0900_bin` 和生成列，见[身份表](../server/pkg/platform/identity.mysql.sql)与[系统表](../server/pkg/platform/schema.mysql.sql) |
| `postgres` 或 `postgresql` | lib/pq 的连接 URL 或键值参数 | 预先创建专用空库或专用空 schema，确认 `current_schema()` 指向目标，见[身份表](../server/pkg/platform/identity.postgres.sql)与[系统表](../server/pkg/platform/schema.postgres.sql) |

1. 在部署环境配置连接串。外部驱动缺少连接串或无法连接时会停止启动。切换连接目标需要自行迁移数据。
2. 首次部署可设置 `YISURKIT_SQL_REQUIRE_EMPTY=1`，遇到已有表就停止。后续重启留空或设为 `0`。独立模式拒绝接管其他应用的库。
3. MySQL 和 PostgreSQL 在同一把数据库锁下安装并检查迁移，版本和摘要保存在 `kit_migrations`。若 MySQL 中断后有未完成记录，先核对表结构与备份，再决定如何修复。

通过 Go 接入时可向 `cfg.DatabaseOptions` 传入 `storage.Options`，或用 `Config.Database` 指定 SQLite 路径，二选一。要限制生成器可读取的表，参见[数据表来源](generator.md#数据表从哪里来)。

## 导航与权限

1. 打开「组织与权限 → 菜单管理」，点击「新建菜单」，选择「目录」。
2. 在目录旁点击「添加子菜单」，选择页面并确认所需权限。可继续添加子目录，建议保留两到三级，含页面最多 16 层。
3. 在「角色与权限」选择数据范围和操作权限，再为用户分配角色。权限变更会撤销受影响的旧会话。

> 停用菜单会隐藏入口。要撤销数据读写权限，请调整角色、授权或人员分配。服务端会独立检查每个请求。

| 操作 | 规则 |
| --- | --- |
| 设置名称和地址 | 编号及页面地址自动生成。「更多设置」可修改编号、英文名、排序和地址。自定义地址以 `/pages/` 开头，如 `/pages/team/files` |
| 移动或重命名 | 保留页面地址。新项排在末尾，同级按排序值和标识排列。页面不能有子项，目录不能移到自身或其下级 |
| 恢复隐藏页面 | 「上级已停用」时，启用上级或移到可用目录。系统隐藏无权限项和空目录，保护菜单管理入口及其上级 |
| 查找菜单 | 支持名称、标识和路径搜索，超过 20 项默认折叠。侧栏自动展开当前路径，支持 Tab、方向键、Home 和 End |

### 扩展导航

- 在 `platform.Definition` 登记权限与页面。先声明目录，子项的 `Parent` 指向上级 `Key`。别名沿用组件权限，后台只允许已注册组件。
- 宿主可向 [menuTree](../web/src/system/Navigation.tsx) 传入筛选条件，并提供链接、图标与收起逻辑。筛选自动移除空目录。
- 编辑时提交 `revision`，冲突后重新读取。首次同步把未修改的默认菜单放入新分组，保留管理员设置的标题、排序、状态和归属。应用发布可更新组件、路径和权限。

## 身份和职责

首次用手机号和验证码登录后，可在个人中心设置账号密码。每次登录创建独立会话，浏览器使用 HttpOnly Cookie，写请求附带 `X-CSRF-Token`。初始管理员身份绑定手机号和站点密钥，普通角色不能授予 `owner`。

| 能力 | 权限和约束 |
| --- | --- |
| 账号、角色与菜单 | `users.read` 按数据范围查询用户。初始管理员分配角色、管理成员登录状态、维护角色与菜单 |
| 部门 | `units.read`、`units.write`。不能停用仍有成员或可用下级的部门 |
| 参数与字典 | `settings.read`、`settings.write`。普通配置值不适合作为秘密存储 |
| 文件 | `files`。上传、下载和删除都按服务端数据范围校验 |
| 日志与监控 | `audit.read`、`monitor.read`。登录日志与操作日志分开，可按请求编号查询。同时具备 `users.read` 时，可按操作人姓名或编号查询操作日志。可查看的账号、角色、部门和菜单显示当前名称，在「查看详情」中复制原编号 |
| 任务与开发 | `tasks`、`generator`。只能运行已注册任务。生成权限用于预览和下载。本机接入项目还需要站点所有者身份及 `-local -project` |

角色数据范围可选本人（`self`）、本部门（`unit`）、本部门及下级（`tree`）或全局（`all`）。`Global` 权限仅分配给全局角色。列表、数量、详情和写入使用同一范围，指定用户编号也受限制。

## 嵌入已有 Go 项目

1. 宿主负责迁移 `users`、`challenges`、`sessions`、`idempotency` 和 `audit_logs` 五张共享表。请对照上表中的身份表定义检查字段、主键、唯一约束和排序列。已有数据先备份，显式编写增量迁移。
   - SQLite 沿用原有的首次安装事务，在事务中调用 `platform.Install(ctx, tx, mode, definition)`。后续启动用 `Attach` 同步注册项。
   - MySQL、PostgreSQL 使用 `storage.OpenApplication(ctx, opts)` 打开共享连接池。宿主在 `storage.WithSchemaLock(ctx, db, fn)` 的回调内先完成并提交共享表迁移，再调用 `platform.InstallDatabase(ctx, db, mode, definition)`。每次启动都要调用，系统会核对迁移、环境与宿主归属，并按需更新注册项。
   - `mode` 可选 `local` 或 `production`。嵌入模式由宿主管理初始管理员与密钥。
2. 创建同一数据库上的 `identity.Store` 与 `access.Engine`，向 `platform.Attach(ctx, db, cfg, host)` 提供 `Host.Identity`、`Policy`、`CookieName`、`Origin` 和可共享的 `Metrics`。按环境提供 `Config.Files` 与 `Cache`。身份配置与系统模块的运行模式应一致。
3. 遍历 `platform.Operations()`，只挂载 `platform.Embedded(op)` 返回真的操作。转发时把宿主前缀替换为 `/v1`，保留方法、上下文、来源校验、Cookie 和 CSRF。嵌入模式不注册第二套登录、退出、健康、用户资料和会话接口。接口直接返回对应对象或问题详情。
4. 宿主会话调用 `platform.Visible(ctx, db, actor.Allowed)` 获取可见菜单。注册 `srv.Ready` 作为依赖检查、`srv.RunWorker` 作为后台任务，宿主负责停机时关闭自己创建的缓存和数据库。
5. [web/embed.cjs](../web/embed.cjs) 可将共享系统页面、生成器、资源管理组件和 TypeScript SDK 放入宿主的构建目录。目标目录仅用于编译并加入忽略清单。宿主使用 React 19、Ant Design 6、对应图标和 dayjs，外层提供 `ConfigProvider` 和 `App`。组件支持通过 `users` 添加业务操作。传入 `labels`、`permissionNames` 和 `auditNames`，可以把应用的角色、权限和操作显示成用户熟悉的名称。
6. 在宿主创建 `new Client(location.origin, fetch, {prefix, csrf})`。`prefix` 为挂载的同源绝对路径，`csrf` 是每次写入前读取当前令牌的函数。将客户端、语言、用户编号、权限函数和菜单的 `component` 传入 `SystemPage`，在 `onMenusChanged` 中重新获取会话菜单并更新导航。

部署多个独立服务时，不在每个进程复制身份表。参考[服务间身份与授权](services.md)，只向受信服务传递主体引用，并在实际操作时核验会话、权限和业务记录归属。

## 宿主可直接调用的能力

| 需要 | 调用方式与边界 |
| --- | --- |
| 岗位待办 | [`access.Engine.PrimaryRecipients`](../server/pkg/access/recipients.go) 按主角色和权限返回可接收待办的启用账号编号。宿主按具体事项再过滤数据范围、本人回避和订阅。查看时仍需鉴权 |
| 收回业务分工 | 在启动前向 [`identity.Store.AccessChanged`](../server/pkg/identity/identity.go) 注册函数。[`access.Change`](../server/pkg/access/policy.go) 更换主角色或停用账号时，在写入权限并清除会话的同一事务调用它。传入操作者编号和目标用户编号，失败一起回滚。回调只使用传入的事务，外发通知可写入[事务消息](outbox.md) |
| 按用户查日志 | [`platform.ListUserAudits`](../server/pkg/platform/query.go) 在全局日志权限内合并本人操作和相关资源操作，保留姓名可见性。宿主用 `AuditResourceQuery` 声明静态查询，每条返回一个资源编号列，仅用一个占位符接收用户编号。客户端只能提交过滤值。前端可用 [`actionName`](../web/src/system/labels.ts) 合并应用和系统的名称 |
| 内容发布 | [`content.Publication.Next`](../server/pkg/content/article.go) 校验状态变化、权限和生效区间，保存新草稿保留公开版本。宿主以原修订号作并发条件，保存新修订和正文，再按公开修订和时间查询 |
| 多工作表导出 | [`exchange.WriteWorkbook`](../server/pkg/exchange/workbook.go) 接收命名工作表、标题、行和列格式。金额等精确数值以整数和小数位数表示，长数字保留为文本。单表文本批量导出可继续使用 `exchange.Write` |
| 文件归档 | [`maintenance.PublishArchive`、`VerifyArchive`、`CompletePair`](../server/pkg/maintenance/archive.go) 用于发布和验证密文、补齐缺失副本。由调用方提供可信摘要、受保护目录和已加密的内容。解密与恢复验证由备份模块或宿主执行 |

这些包随 `system` 模板导出。`minimal` 与 `service` 继续只依赖 Go 标准库。

## 验证数据库适配

在 `server` 目录运行 `go test -count=1 -race ./pkg/platform ./pkg/identity ./cmd/kit`。未指定测试连接时使用临时 SQLite 文件。外部数据库测试读取独立的环境变量，每次运行请提供新的空库。测试会写入模拟数据，并保留外部库供核对。

| 用例 | 驱动与连接串 | 验证内容 |
| --- | --- | --- |
| `TestSystemDatabase` | `YISURKIT_SYSTEM_TEST_DRIVER`、`YISURKIT_SYSTEM_TEST_DSN` | 独立启动、会话并发、幂等写入、部门范围、资源、生成器、重启与任务租约 |
| `TestHostedSystemDatabase` | `YISURKIT_HOST_TEST_DRIVER`、`YISURKIT_HOST_TEST_DSN` | 拒绝接管非空库、宿主共享表、重复安装与会话复用 |
| `TestApplyModuleDatabase` | `YISURKIT_APPLY_TEST_DRIVER`、`YISURKIT_APPLY_TEST_DSN` | 选表、并发接入、角色授权、原表读写、冲突和重启 |

各个用例分别使用各自的空库。浏览器测试会真实启动 `kit serve -local`，默认每个用例使用临时 SQLite。要验证 MySQL 或 PostgreSQL，给 `YISURKIT_E2E_SQL_DRIVER` 设置 `mysql` 或 `postgres`，并通过 `YISURKIT_E2E_SQL_DSN` 指定含一个 `{n}` 的连接串模板。测试使用编号 1 至 4，其中 4 用于选表、生成和重新构建。提前建好四个空库或 schema，再执行 `make e2e`。测试强制检查空库，重跑前需提供新库。常规运行的 `YISURKIT_SQL_DSN` 不会传给浏览器测试服务。
