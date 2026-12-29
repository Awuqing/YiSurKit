# 可视化代码生成器

选择业务表，调整字段和权限，点击「生成并接入」。YiSurKit 会把 Go 接口、React 页面、客户端和测试写入项目，接入菜单、路由与权限，直接打开新页面。支持 SQLite、MySQL 和 PostgreSQL。

## 在本机生成

在完整项目或通过 `kit export -preset system` 导出的项目根目录运行。首次运行会在缺少 `web/node_modules` 时按锁文件安装依赖。

```sh
make dev
```

1. 打开[本地管理端](http://127.0.0.1:9088/)，用初始管理员登录。默认手机号是 `19900000001`。进入「代码生成」。
2. 在「数据来源」选表。也可以从示例或空白开始。系统会填入模块名、标题、字段及识别出的约束，切换来源前会提示保留或放弃修改。MySQL、PostgreSQL 中适合作标题的简短表注释和列注释会填入页面标题及字段显示名称，请在接入前确认。
3. 选择保存方式。初次试用建议保留「复制结构」。只有明确需要管理已有记录时才选「读写原表」。
4. 按需要修改字段名称、显示名称、顺序、控件、字数和勾选项。选择菜单目录，默认为顶级。可以直接用管理员试用，也可以为自定义角色添加查看、新增、编辑和删除权限。
5. 点击「生成并接入」，或先从「预览代码」核对文件再接入。新页面可立即查询和编辑。接入成功后可从菜单再次进入。被授权角色的原会话会失效，用户重新登录后可见新入口。

### 如何选择保存方式

| 项目 | 复制结构 | 读写原表 |
| --- | --- | --- |
| 保存位置 | 新空表 `gen_模块名`，原数据保留在原处 | 已选表，直接读取原有记录，增删改也写入此表 |
| 表结构 | 按编辑后的字段生成三套迁移，启动时自动选择 | 复核表结构，不执行建表、改表或数据搬迁 |
| 字段 | 可增删和调整类型、必填、长度及唯一约束 | 锁定结构，可调整标签、顺序、多行输入、搜索和列表显示。可移除并恢复可选字段 |
| 权限范围 | 本人、本部门、部门及下级、全部 | 仅允许全部数据范围，接口也会校验 |
| 更新冲突 | 校验系统维护的记录版本号 | 写事务内重新读取记录，核对当前可编辑字段的版本值 |

「读写原表」要求单个自增整数主键 `id`。SQLite 使用可自动分配的 `INTEGER PRIMARY KEY`，MySQL 使用 `AUTO_INCREMENT`，PostgreSQL 使用 identity 或 serial。复合主键、自定义主键、精度可能受损的数值列等会限制原表写入，页面会显示原因。请用隔离的开发库，核对外键、触发器、默认值、历史数据和原有业务约束。直接删除会删除原表记录。数据超出支持的类型或长度时，接口会拒绝处理，不会自动截断。

## 数据表从哪里来

`make dev` 准备好 Web 依赖后，会先执行 `make build web`，再执行下面的命令。

```sh
./server/bin/kit serve -local -data ./data/dev -project . -web ./web/dist
```

- 生成器使用[当前系统库](system.md)。默认 SQLite 文件是 `data/dev/kit.db`。要使用 MySQL 或 PostgreSQL，在启动前通过环境注入 `YISURKIT_SQL_DRIVER` 和 `YISURKIT_SQL_DSN`。独立服务首次安装需要专用空库。初始化后可以将业务表结构放入开发库，再点数据来源右侧的刷新按钮。已有 Kit 站点沿用原库和原初始管理员。
- 只有独立服务、本机回环监听、显式指定 `-project`，并以具备生成权限的站点所有者登录，才开放自动发现和写入源码。请勿把本机测试端口转发到公网。正式服务、嵌入式宿主及没有指定项目的服务保留模板、预览和 ZIP 下载。
- 本机接入时默认查找当前库的普通业务表。设置 `YISURKIT_INSPECT_TABLES=books,products` 可限制可选表，最多 32 张。其他模式默认不列出表，只显示服务端明确允许的模板。宿主可通过 `codegen.ParseInspectTables` 配置 `platform.Config.InspectTables`。
- 自动发现只看 SQLite `main`、MySQL 当前数据库或 PostgreSQL `current_schema()`。按表名搜索，单次扫描最多 128 个候选，最多展示 32 张。表较多时输入更完整的表名，精确匹配优先。系统表、生成表、视图和含已识别敏感字段的表会被过滤。筛选依据名称和结构，涉及敏感业务时请另设允许清单。
- 选表只读取结构和约束，不取业务记录和默认表达式。跳过主键、生成列及约定的系统列。只识别有效的单列唯一索引。固定精度、联合索引、排序规则、外键和触发器不会复制到新表。

## 字段与显示

每个模块可定义 1 至 32 个业务字段，至少一个在列表显示。模块名、字段名最多 40 个字符，使用小写字母和数字，单词间用下划线，每段以字母开头。标题最多 80 个可见字符，字段显示名最多 60 个，首尾不留空格。

| 控件 | 数据 | 规则 |
| --- | --- | --- |
| 文本、多行文本 | `text` | 最多 1 至 4096 个字符。默认 255，读写原表时无长度声明的文本默认 4096 |
| 整数 | `integer` | 绝对值不超过 9007199254740991 |
| 小数 | `decimal` | 双精度，绝对值上限同整数。精确金额建议按最小单位使用整数 |
| 是或否 | `boolean` | 区分「否」和未填写 |
| 日期 | `date` | `YYYY-MM-DD` |

可选字段允许空值。必填文本不能全是空白。「搜索」勾选的字段参与关键词查找，`%` 和 `_` 按字面匹配。关闭「列表」只改变页面展示，仍可在详情、编辑和接口响应中看到该字段。若要排除原表的某个可选字段，请在生成前移除该行。

例如 `book_name` 对应 JSON 属性 `bookName`。复制结构时列名为 `f_book_name`，读写原表时沿用 `book_name`。新表还保存记录归属、版本和时间。记录归属取创建时的账号和部门，调岗不会迁移历史记录。数据范围过滤同时用于列表、总数、详情、更新和删除。唯一约束按整表生效。

## 生成物与发布

以模块 `books` 为例，生成器只在下列位置新增文件。页面不接受路径、SQL、脚本或自定义模板。

| 位置 | 内容 |
| --- | --- |
| `server/generated/books/` | Go 类型、扩展入口、测试、`spec.json`、`menu.json`、`openapi.json`、说明，以及新表所需的迁移 |
| `server/cmd/kit/kit_generated_books_module.go` | 随服务编译的独立注册文件，无需修改入口 |
| `web/src/generated/books/` | 页面及有类型的 TypeScript 客户端 |

本机运行时用同一套 [Go 处理逻辑](../server/pkg/codegen/resource.go) 和 [React 组件](../web/src/modules/Resource.tsx) 提供即时访问，浏览器仅按字段定义渲染本地控件。带 `-project` 的旧二进制重启时，可从完整注册文件和 `spec.json` 恢复。重新构建后，服务使用编译进程序的扩展，管理端通过 [Generated.tsx](../web/src/Generated.tsx) 发现已打包页面。手动修改业务源码后请重新构建。

若选择下载 ZIP，请在同版本、相同 Go 模块名的项目副本中按目录放置生成物。使用自定义入口时，将生成包的 `Extension()` 加入 `platform.Config.Extensions`，与自动注册二选一。共用生成页面的宿主可以只传入 `templates`、`preview` 和 `archive` 三个回调，见 [Generator](../web/src/generator/index.tsx)。

```sh
(cd server && go test ./generated/...)
make build web
```

正式运行时使用审核过的二进制和 Web 构建产物。目标库须已具备被直接读写的原表。生成的内置目录选择随代码发布，自定义菜单目录和角色分配属于当前站点，需在其他站点单独确认。导出新的基础脚手架时，`kit export` 只复制框架清单，不会带上这些私有业务模块。

### 如果接入失败

- 同名模块、文件、路由或未纳入迁移管理的同名表会阻止接入，不覆盖现有代码。项目需允许创建普通目录和同目录硬链接。检查项目位置、权限和版本后再试。
- 角色或目录已变化时，刷新并重新选择。角色授权、菜单和操作日志在同一个事务中保存。中途失败会撤回本次写入且未被修改的源码，保留开发者改动。
- 文件系统和数据库没有共享事务。建表成功后若菜单写入失败，会保留已建的表和迁移记录。按相同表结构重试会核对迁移摘要。不要改写已执行的迁移，也不要直接删除表。后续结构调整请追加迁移。

## 接口与权限

| 接口 | 用途 |
| --- | --- |
| `GET /v1/generator/templates` | 可导入的表结构模板 |
| `GET /v1/generator/workspace?search=book` | 独立服务的接入选项、表、目录、角色及已有模块。未配置项目时返回 `enabled: false` |
| `POST /v1/generator/preview` | 传入字段模型，返回文件清单、预览、接口路径和权限 |
| `POST /v1/generator/archive` | 同一模型生成 Base64 编码的 ZIP，记录下载审计 |
| `POST /v1/generator/apply` | 提交 `spec` 和可选角色分配 `grants`，返回 `path`、`route` 和 `permissions` |

以下示例在「配置与资源」下新增独立空表模块。若要读写原表，在 `spec` 中加入 `"table": "books"`，字段约束须与原表相符。`grants` 使用工作区返回的自定义角色编号与当前修订号，如 `{"role":"librarian","revision":1,"actions":["read"]}`。所有写请求沿用站点会话和 CSRF 校验。

```json
{
  "spec": {
    "name": "books",
    "title": "图书目录",
    "parent": "kit_resources",
    "fields": [
      {"name": "book_name", "label": "书名", "kind": "text", "maxLength": 72, "required": true, "searchable": true, "unique": true},
      {"name": "notes", "label": "备注", "kind": "text", "multiline": true, "hidden": true, "required": false, "searchable": true, "unique": false}
    ]
  },
  "grants": []
}
```

菜单指向 `/generated/books`。接口前缀为 `/v1/generated/books`，列表接受 `offset`、`limit`，有搜索字段时接受 `q`。`GET /schema` 返回页面所需字段，`GET /{id}` 读取单条记录。新增用 `POST`，完整替换用 `PUT /{id}?revision=当前版本`，删除用 `DELETE /{id}?revision=当前版本`。版本冲突后重新读取再核对。`generated.books.read` 控制入口与读取，`create`、`update`、`delete` 分别控制写入动作，服务端独立校验。

## 验收

准备好 Web、TypeScript SDK 的 npm 依赖和 Playwright 浏览器，执行 `make verify`。已有 Chrome 可使用 `PLAYWRIGHT_CHANNEL=chrome make verify`。默认用独立 SQLite。浏览器验收从导出的临时项目中选表，核对菜单和角色，读写原表、创建独立表，编译前后端并重启复查。已有业务模块的项目会额外导出基础脚手架用于空库验收，项目自身的前端构建和 Go 测试仍会运行。

切换 MySQL 或 PostgreSQL 的浏览器验收见[系统数据库验证](system.md#验证数据库适配)。在 `server` 目录执行 `go test -count=1 -race ./pkg/codegen ./pkg/platform` 可单独检查后端。外部测试库须为各用例提供不同的独占空库，驱动为 `mysql` 或 `postgres`。测试完成后保留外部库供核对。

| 用例 | 测试环境变量 |
| --- | --- |
| `TestTablesAndBinding` | `YISURKIT_TABLES_TEST_DRIVER`、`YISURKIT_TABLES_TEST_DSN` |
| `TestDatabaseGeneration` | `YISURKIT_CODEGEN_TEST_DRIVER`、`YISURKIT_CODEGEN_TEST_DSN` |
| `TestApplyModuleDatabase` | `YISURKIT_APPLY_TEST_DRIVER`、`YISURKIT_APPLY_TEST_DSN` |
