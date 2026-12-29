# 组装一个可独立交付的项目

只有一两个接口，选择 `minimal`。需要服务发现、调用超时和熔断，选择 `service`。需要账号、权限、菜单或页面，选择 `system`。三个项目都能在导出后独立编译，详细说明见[快速开始](../README.md)。

## 从基础后台开始

以下命令在 YiSurKit 根目录执行。输出目录放在源码之外。先检查模块清单，再创建新项目。

```sh
make build
./server/bin/kit modules -modules organization,auditplus
./server/bin/kit export -source . -preset system -modules core -module example.org/portal -out ../portal
cd ../portal
make dev
```

打开 [本机管理端](http://127.0.0.1:9088/)。默认管理员手机号为 `19900000001`，本机测试验证码自动填入。已有数据目录会沿用原身份。按 Ctrl+C 停止。

### 选择模块

| 设置 | 含义 |
| --- | --- |
| `core` | 只使用基础后台。含账号、会话、部门、角色、菜单、字典、参数、基础文件、审计、任务和代码生成 |
| `organization,gateway,articles` | 在核心上增加岗位与授权、接口与追踪、文章管理 |
| `all` | 开启当前单系统的所有可选模块和已编译的业务插件。外部支付、消息或云存储仍需分别配置 |

优先级由高到低为 `kit serve -modules`、环境变量 `YISURKIT_MODULES`、编译进程序的 [modules.txt](../server/internal/assembly/modules.txt)。`kit modules` 使用相同的解析规则，输出可以直接复用的配置。命令行会补齐依赖，例如 `auditplus` 会同时启用 `gateway`。配置错误时启动失败。调整运行时配置后重启服务，修改清单文件后重新编译。多副本使用相同清单。

### 在本机选择模块

1. 用 `make dev` 启动，初始管理员登录后打开右上角「账号菜单 → 启动模块」。精简版也有这个入口。启用了 `gateway` 时还可以从「接口管理 → 功能模块」进入。
2. 面板先显示项目默认选择。「当前配置」可以查看正在运行的组合，「仅基础后台」可以清空可选模块。勾选时会自动补齐依赖。「全选」对应 `all`，将来新加入的模块也会启用。逐项选择会保存明确的清单。
3. 点击「保存为项目默认」后重新运行 `make dev`。`make watch` 会监听清单改动并重新编译。若使用了 `-modules` 或 `YISURKIT_MODULES`，去掉覆盖值后才能看到项目默认效果。停用模块会保留业务数据。

预览和保存分别调用 `GET` 与 `PUT /v1/development/modules`。仅本机单系统的初始管理员可用。写入还需要 `-project` 指定项目，只更新 `server/internal/assembly/modules.txt`。两页同时保存或文件已被手工编辑时，过期的请求会被拒绝。重新打开面板核对最新内容。正式服务和嵌入式宿主不注册这两个开发接口。

### 在代码中装配

- 在代码中，`platform.Config.Modules` 为 `nil` 时启用全部可用模块，显式传入空切片 `[]string{}` 仅保留核心。直接传列表时检查完整依赖，不隐式启用其他模块。需要自动补齐时先调用 `platform.ModulePlan(profile, plugins)`。
- 导出按[源文件清单](../server/internal/project/sources.txt)复制框架并改写 Go 导入路径。未指定 `-modules` 时读取源码里的默认配置。若默认值含项目私有插件，请显式选择内置模块。运行数据、配置秘密、应用私有插件和生成的业务代码不随模板复制。`system` 保留可选模块源码，启动组合决定当前进程加载的能力。

## 限制可用模块

只有需要产品差异时才设置 `YISURKIT_MODULE_ACCESS` 或在宿主传入 `platform.Config.ModuleAccess`。下面的例子只允许仓储系统团队版年包运行网关、组织和工单。工单还需角色权限。

```sh
export YISURKIT_MODULE_ACCESS='{"product":"warehouse","edition":"team","plan":"annual","bundles":[{"product":"warehouse","edition":"team","plan":"annual","modules":["gateway","organization","tickets"],"byRole":["tickets"]}]}'
./server/bin/kit modules -modules all
```

- 三个值必须精确匹配一组清单。`all` 只选择已授权模块，`core` 仍然可用。显式请求未授权模块、重复的规则或遗漏依赖时拒绝启动。授权结果由受信任的部署环境或宿主提供，涉及签约时由宿主校验授权后传入。浏览器只能调整默认启动选择。
- `byRole` 可填写业务插件或 `articles`、`designer`、`exchange`、`payments`、`tickets`、`workflow`。在「角色管理」勾选「进入工单管理」等权限，用户仍需具备具体操作权限。菜单与受保护的接口都校验，临时授权按生效时间计算。支付通知等外部回调仍按原协议验证。没有设置 `byRole` 时沿用各功能原有权限。
- 在「接口管理 → 功能模块」查看部署组合、运行状态、依赖和变更记录。每次成功启动只记录本次发生变化的安装、升级、停用、启用和卸载。失败启动不会登记成成功，也不会逆转已生效的迁移。插件版本使用语义化版本号，已升级的模块不能用旧版程序启动。同一数据库的多个实例应采用一致的清单和版本。
- 以下示例使用无套餐限制的独立项目。运行前请在新终端操作，或在当前终端执行 `unset YISURKIT_MODULE_ACCESS`。

## 新增一个业务插件

在本机执行 `make dev` 后，从「账号菜单 → 启动模块 → 新建插件」填写名称和标识，预览文件并确认生成。重新构建后即可在启动模块中勾选。操作需要本机开发项目和初始管理员的浏览器会话。审计写入失败时会尝试撤回本次原样生成的文件。

也可以继续在 `portal` 根目录执行。预览不写文件。第二条命令生成可运行的个人便笺，已有同名文件时拒绝覆盖。

```sh
./server/bin/kit plugin -key work_notes -title 工作便笺 -preview
./server/bin/kit plugin -key work_notes -title 工作便笺
make build
./server/bin/kit modules -modules gateway,work_notes
YISURKIT_MODULES=gateway,work_notes make dev
```

登录后打开 [工作便笺](http://127.0.0.1:9088/#/plugins/work_notes)。同时打开两页，在第一页保存后再提交旧页面，旧版本会提示冲突。要保留选择，打开「启动模块」，选择「当前配置」并保存为项目默认。下次直接执行 `make dev`。

| 文件 | 修改内容 |
| --- | --- |
| `server/internal/plugins/work_notes/plugin.go` | 业务表、收发结构、处理函数、权限和菜单。读取和保存均按当前账号过滤 |
| `server/internal/assembly/plugin_work_notes.go` | 将插件加入服务和离线工具共用的清单 |
| `web/src/plugins/work_notes/index.tsx` | 管理端页面与操作入口。前端按组件名延迟加载 |

示例在 `/v1/plugins/work_notes/note` 上使用 `GET` 和 `PUT`，权限为 `work_notes.read` 和 `work_notes.write`。在接口管理内可查看当前站点的请求字段和响应。插件代码在编译时装配，安装前按应用代码审查。启动过程不从数据库或远程地址加载可执行代码。

### 停用和卸载

临时停用只需从启动清单取消勾选。卸载生成的插件时，先从项目显式选择列表中移除该插件，确认其他模块没有依赖它。使用已编入该插件的项目命令执行下列操作。

```sh
./server/bin/kit plugin -key work_notes -detach
make build
```

`-detach` 仅解除注册。前后端业务文件、数据库、权限历史和迁移全部保留。客户端页面依赖服务端菜单进入，服务端不再挂载该插件路由。若需恢复，运行 `./server/bin/kit plugin -key work_notes -attach`，重新构建并启用。手工改过的注册文件不会被覆盖。多实例请统一部署，并在启动后核对变更记录。

### 从示例继续扩展

1. [Plugin](../server/pkg/platform/plugins.go) 描述模块，`Requires` 声明依赖，`Compatible` 指定最低兼容版本。主版本相同且达到最低版本才能加载，`0.x` 还要求次版本相同。注册事件、监听器或消息模板会分别依赖 `events`、`messages`。循环依赖和重复的操作标识会阻止启动。
2. 用 `Schema` 按方言追加有序迁移。已应用的版本不改写。独立资源以插件标识命名，`Defaults`、`Templates` 的编号以插件名加下划线开头。初次写入后由管理员维护，重启保留修改。
3. `platform.Handle` 将请求和响应类型绑定到相对路径。处理函数接收 `platform.Call`，从 `Actor` 取当前账号，按资源归属筛选。敏感字段在返回前过滤。写操作用 `Call.Write`，业务数据与审计在同一事务提交。乐观锁或幂等键仍应按业务语义设计。
4. 在写入事务中用 `Call.Emit` 发布模块自己声明的事件。`BeforeCommit` 只执行本地事务逻辑。`Deliver` 在提交后执行，按事件 ID 去重。网络调用放在事务外。详见[事件订阅](governance.md#事件订阅)。
5. 资源启动、周期工作和关闭分别交给 `Start`、`Tick`、`Stop`。服务自己管理共享库、缓存和文件存储。插件释放自己申请的资源并响应上下文取消。
6. 客户端可用 `sdk.Plugin[T](ctx, client, "work_notes", "GET", "/note", nil)` 或 `client.plugin<T>("work_notes", "GET", "/note")` 调用。浏览器复用会话及请求保护，后台服务可使用单独授予范围的凭据。

## 和已有服务结合

- 已有 Gin 项目见[可运行示例](../examples/gin-gorm)。从该目录执行 `go test ./...` 或 `go run .`，状态页位于 [本机 9089](http://127.0.0.1:9089/sample/status)。示例让 Gin 管理外层路由，业务插件通过 GORM 使用系统连接池，写入显式加入本次请求的事务。依赖独立放在示例模块中。
- 已经有身份系统的程序见[宿主接入](system.md#嵌入已有-go-项目)。需要拆分服务时参考[服务调用](services.md)和[事务消息](outbox.md)。数据由所属服务管理。
- 可视化生成器适合结构明确的增删改查，插件适合有业务流程、外部调用和跨表事务的场景。两类代码分目录生成。详见[代码生成器](generator.md)。

## 开发与回归

运行 `make watch` 前准备 Air，示例配置见 [.air.toml](../.air.toml)。该命令先构建 Web，再在本机监听 Go、SQL、模板和模块清单的改动。修改前端可用 `make web` 更新静态文件。

修改内置接口后执行 `make generate`，在持续集成中使用 `make check` 校验类型、文档和代码。已有发布版本时，在 `server` 执行 `go run -mod=readonly ./cmd/kitgen -baseline /path/to/previous-openapi.json`，比较当前内置接口与上一版文档，不写入文件。运行时插件接口单独比较站点的 OpenAPI。验收命令见[验证范围](acceptance.md)。
