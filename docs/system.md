# 系统模块与多级菜单

系统入口可以独立启动，也可以把同一套账号、权限、审计、任务和页面嵌入宿主。独立服务的契约见 [OpenAPI](../server/docs/openapi.json)。版本为 v1，默认以 `/v1` 开头。

独立部署默认使用一个系统库。用 `kit modules` 预览模块和依赖，按[模块组合](plugins.md)为新项目设置默认值。账户交接、注销、凭据和接口管理见[业务与治理](governance.md)。可选模块打开后，站点所有者可以在 `/v1/docs/openapi.json` 获取当前系统的实际接口，需启用 `gateway`。

## 选择系统数据库

独立服务的账号、会话、权限、菜单、配置、审计、文件元数据和任务使用同一个系统库。文件内容仍由文件存储保管。运行 `kit serve` 时保留 `-data` 目录，再按目标库设置环境变量。

| `YISURKIT_SQL_DRIVER` | `YISURKIT_SQL_DSN` | 首次启动 |
| --- | --- | --- |
| `sqlite` 或留空 | 文件路径，默认 `<data>/kit.db` | 使用原有 [SQLite 表结构](../server/pkg/platform/schema.sql)，安装和创建管理员在同一个事务内完成 |
| `mysql` | go-sql-driver/mysql 的原生 DSN，需指定数据库名 | 预先创建专用空库。使用 InnoDB、`utf8mb4_0900_bin` 和生成列，见[身份表](../server/pkg/platform/identity.mysql.sql)与[系统表](../server/pkg/platform/schema.mysql.sql) |
| `postgres` 或 `postgresql` | lib/pq 的连接 URL 或键值参数 | 预先创建专用空库或专用空 schema，确认 `current_schema()` 指向目标，见[身份表](../server/pkg/platform/identity.postgres.sql)与[系统表](../server/pkg/platform/schema.postgres.sql) |

- 连接串由部署环境注入。显式选择外部驱动后缺少连接串或连接失败会终止启动。`-local` 仍使用指定的 SQL 后端，会直接返回测试验证码，只能使用隔离的测试库，并保留回环监听、本地文件和缓存。
- 调用 Go API 时，使用 `cfg.DatabaseOptions = opts` 传入 `storage.Options`。原有 `Config.Database` 仍接受 SQLite 文件路径，两种配置只能选择一种。更换连接目标不会自动复制原库数据。
- 独立模式拒绝接管其他项目或宿主的数据库。首次创建外部库站点时可设置 `YISURKIT_SQL_REQUIRE_EMPTY=1`，遇到任何已有表就停止。常规重启留空或设为 `0`。MySQL、PostgreSQL 的首次安装、迁移检查和初始化在同一个数据库锁下执行，迁移版本与摘要记录在 `kit_migrations`。MySQL 中断后若出现未完成记录，请核对实际表结构和备份，再安排修复，避免盲目重放建表脚本。
- 后续启动沿用初始管理员手机号与相同的正式密钥，本地库与正式库分开。多副本共享同一套环境配置和文件存储，限流方式见[基础设施](infrastructure.md)。
- `YISURKIT_INSPECT_TABLES` 使用逗号分隔的业务表白名单。常规模式只提供清单中的表结构模板。本机用 `make dev` 启动时，初始管理员可选择当前库的业务表并生成代码。未配置清单时该开发入口自动查找可用表，配置后限于清单。详见[代码生成器](generator.md)。

## 导航与权限

在「组织与权限 → 菜单管理」点击「新建菜单」。选「目录」可以分组，点击「添加子菜单」可以继续分组或选择要打开的页面。选择页面后，可看到访问这个页面需要的权限。

新建菜单、角色和部门时，系统会自动生成编号。页面地址也会自动生成。需要指定编号、英文名称、排序或页面地址时，展开「更多设置」。自定义页面地址以 `/pages/` 开头，例如 `/pages/team/files`。新建项默认排在同级末尾。移动或重命名菜单不会改变已保存的地址。

- 同级按排序值、标识排序。层数包括页面，最多 16 层，实际工作流建议保持两到三层。移动目录时校验整个分支。叶子不能容纳子级，目录不能移动到自己或后代之下。
- 侧栏按当前页面展开祖先，点开同级目录会收起旧分支。键盘可用 Tab、方向键、Home 和 End 导航。移动端和桌面端使用同一份结构。管理表支持按名称、标识、路径检索，超过 20 条时默认折叠。
- 服务端按会话和实际权限裁剪整棵树，停用目录会隐藏全部下级，不返回空目录。菜单管理仍会显示这些下级并标注「上级已停用」。如果需要恢复其中一项，先启用上级或把它移到可用目录。前端只会加载本地已注册的组件。页面别名继承对应组件的权限。内置路由和权限由应用声明，后台不能用任意 URL 或脚本替代组件。
- 停用菜单控制入口和页面可见性。要撤销数据读写能力，应变更角色、权限或人员分配。API 对每次操作独立鉴权。管理员无法通过后台停用或移动菜单配置入口和它的上级。
- 同时编辑时提交 `revision`，冲突后重新读取。首次同步会把旧版未修改的默认条目放入新分组。管理员修改过的标题、排序、启用状态和归属会保留。应用仍可在发布时更新所绑定的组件、路径和权限。
- 扩展功能先向 `platform.Definition` 登记权限与页面。目录先于子项声明，`Parent` 指向上级 `Key`。工作区筛选可向 [menuTree](../web/src/system/Navigation.tsx) 传入页面谓词，筛选后自动移除空目录。宿主可提供链接、图标和点击后的收起逻辑。

## 身份和职责

独立模式在 `platform.Open` 打开专属数据库。首次用手机号和一次性验证码登录，可以在个人中心设置账号和密码。每次登录创建独立会话。浏览器使用 HttpOnly Cookie，写请求附带 `X-CSRF-Token`。管理操作按已验证的主体计算权限，初始管理员身份绑定初始化时的手机号与服务端密钥。普通角色不能授予 `owner`。

| 能力 | 权限和约束 |
| --- | --- |
| 账号、角色与菜单 | `users.read` 按数据范围查询用户。初始管理员分配角色、管理成员登录状态、维护角色与菜单 |
| 部门 | `units.read`、`units.write`。不能停用仍有成员或可用下级的部门 |
| 参数与字典 | `settings.read`、`settings.write`。普通配置值不适合作为秘密存储 |
| 文件 | `files`。上传、下载和删除都按服务端数据范围校验 |
| 日志与监控 | `audit.read`、`monitor.read`。登录日志与操作日志分开，可按请求编号查询。同时具备 `users.read` 时，可按操作人姓名或编号查询操作日志。可查看的账号、角色、部门和菜单显示当前名称，在「查看详情」中复制原编号 |
| 任务与开发 | `tasks`、`generator`。只能运行已注册任务。生成权限用于预览和下载。本机接入项目还需要站点所有者身份及 `-local -project` |

角色可选 `self`、`unit`、`tree`、`all` 四种范围，分别代表本人、本部门、部门及其下级、全局。带有 `Global` 标记的权限只允许分配给全局角色。列表、数量、详情、写入应使用同一范围约束。通过用户编号查询也保留范围。访问权限和角色变更会撤销受影响的旧会话。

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
