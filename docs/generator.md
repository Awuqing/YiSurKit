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

## 选表和数据库脚本

选表后可查看主键、可见字段上的普通与唯一索引以及单列外键。联合索引保留列序，页面不公开物理索引名。表达式索引、部分索引、前缀索引或包含不可用字段的索引不能作为完整列的约束推断依据。复制结构只生成字段级约束与模块所需索引，原表的其他索引、触发器和外键需在目标库另行评估。

在本机开发模式启用 `generator_tools` 后，选择新建表或复制结构，打开「数据库脚本」可预览、下载一份建表 SQL。SQLite、MySQL、PostgreSQL 使用生成项目的实际迁移模板。另提供 [SQL Server](https://learn.microsoft.com/en-us/sql/t-sql/statements/create-index-transact-sql)、[Oracle 19c](https://docs.oracle.com/en/database/oracle/oracle-database/19/sqlrf/CREATE-TABLE.html)、[达梦 DM8](https://eco.dameng.com/document/dm/zh-cn/pm/example-description.html)、[人大金仓 KingbaseES V8](https://help.kingbase.com.cn/v8/development/sql-plsql/sql/datatype.html) 和 [openGauss](https://docs.opengauss.org/en/docs/6.0.0/docs/SQLReference/numeric-types.html) 离线建表脚本。人大金仓脚本面向 PostgreSQL 兼容模式。上述五种离线方言的唯一文本字段最长 448 字符。脚本不联网、不执行，这五种离线目标未接入生成模块的原表读写和增量更新，未做目标库实机验收。使用前应在目标环境验证字符集、空字符串、标识符及索引长度限制。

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

## 更新已接入模块

本机开发服务启用 `generator_tools` 后，在「数据来源」选择「已接入」下的模块，修改字段、菜单或授权，打开差异预览。仍需开启 `-local` 和 `-project`，并用具备生成权限的站点所有者登录。精简到 `-modules core` 时仍可首次接入、预览和下载。

1. 新表可以修改标题、显示名、搜索和展示方式，在末尾追加可空且不唯一的字段。已有字段的顺序、名称、类型、长度、必填和唯一约束保持不变。读写原表时仍会核对当前库元数据，只能调整可用字段及其呈现。模块标识和保存方式固定。
2. 比较页面列出本次新增、修改、未变动及冲突的文件，显示新旧模板差异。涉及同一模型的代码、协议和迁移一起更新。说明和独立权限测试可单选。不要在预览后手工修改受影响文件，文件指纹不一致时需重新预览。
3. 要保留手写实现，把代码放在生成的 Go、TS 或 TSX 文件末尾唯一一组 `// kit:keep begin` 与 `// kit:keep end` 之间。更新时保留区内原文。预览不返回本机手写内容。标记外有编辑的文件不会被覆盖，涉及必选变更时先手工合并。旧版未改动的模板可直接升级。
4. 增量迁移保留初始建表脚本及其摘要，每个新列分别登记为 `generated.模块名.column.列名`。若添加列后菜单或审计写入失败，服务撤回本次未被改动的源码，已加的列保留。按相同结构重试，不要手工删列。
5. 即时加载的模块更新后可直接打开。已编译的模块保留当前执行的实现，请重新构建 Go 和 Web 后重启。生成历史只记录成功的接入或增量操作，可从历史复制字段建立新草稿。复制不会回退数据库、重放授权或覆盖原项目。

### 管理生成模板

「模板管理」按分类保存字段预设和 README 纯文本说明。可用 `{{module}}`、`{{title}}`、`{{route}}` 和最多 12 个自定义参数。例如填写 `{{team}} 维护 {{title}}，接口位于 {{route}}`，指定 team 的默认值。可复制模板、保存新版本、选择最近 50 个版本之一并覆盖参数值。模板不携带原表绑定、关系、菜单目录或角色。保存之后仍可在编辑器调整新模块，再预览或接入。

勾选「生成为公开常量」会把该参数以字符串常量 `Kit_参数名` 写入 Go 的 `resource.go` 和前端的 `client.ts`，适合共用地区标识等非敏感值。参数只作为文本使用，不接受可执行模板。不要保存密钥、令牌或其他敏感信息，生成记录和下载包会保留这些公开值。

### 查看和录入关联数据

先接入目标模块，再对主模块添加关联，每个模块最多 6 项。查看已有表时会提示同一批可见表之间的单列外键。旧配置默认只查详情。新建关联时可在界面勾选录入选项，接口中对应 `editable`。

| 关系 | 填写示例 |
| --- | --- |
| 多对一 `parent` | 明细模块以本表可见整数列 `product_id` 连接商品 ID |
| 一对一 `one` | 以本表唯一的可见整数列连接目标 ID |
| 一对多 `many` | 商品模块选择明细模块及明细中的可见整数列 `product_id` |
| 多对多 `bridge` | 选择独立中间模块，以不同的可见整数列分别指向本表 ID 和目标 ID |

例如在「订单」维护商品明细和收货人。

1. 先生成「联系人」「订单明细」「订单联系人」。在明细和中间表用整数列记录所属订单编号。
2. 生成「订单」时，为采购员选择「子表查主表」并启用「在表单中选择记录」。录入时可搜索联系人或输入 `#编号` 定位。只有可检索的文本字段能做关键词搜索，列表隐藏字段不用作显示名称。
3. 为商品配置「一对多」并开启「在详情中新增明细」。打开订单详情，点「新增明细」，所属订单会自动填好。需要明细模块的查看和新增权限。
4. 为收货人配置「多对多」并开启「在详情中添加关联」。选择联系人后写入中间表，此处需要中间表的查看、添加权限和联系人的查看权限。已出现在详情中的收货人不能重复选择。
5. 直接从明细或中间表菜单录入时，也能使用主表声明的选项。平台从列表返回的 `references` 给出字段和可选模块，权限不足时隐藏目标名称。新增和修改都会在写入前以当前身份复核每个非空关联编号，找不到或不可见时返回 `422 reference_unavailable`。

每次只写对应模块的一条记录。不会自动建立外键、修改已有主记录或级联删除。需要保证并发下的唯一性或禁止删除被引用记录时，请按业务要求设置数据库约束。

每次读取都校验主记录、目标模块及中间模块的查看权限和数据范围。关联只返回可见列，结果上限为 500 行和 2 MiB。没有权限的用户不能通过关联扩大可读范围。

## 生成物与发布

以模块 `books` 为例，生成器只在下列位置写入文件。页面只接受结构化模板和纯文本参数，不接受任意路径、SQL 或脚本。

| 位置 | 内容 |
| --- | --- |
| `server/generated/books/` | Go 类型、扩展入口、CRUD 测试和各动作权限测试、`spec.json`、`menu.json`、`openapi.json`、说明，以及新表所需的迁移 |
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

启用 `gateway` 后，可在「接口管理」或 `/v1/docs/openapi.json` 查看当前模块的实际字段、参数、响应和所需权限。`generated.<模块>.Input` 与 `generated.<模块>.Record` 分别表示写入表单和读取结果。在线应用增量调整后会更新文档。关联接口只在配置了关系时出现，操作名为 `generated.<模块>.RELATED`，可独立查看日志和设置访问规则。历史版本生成且未声明 `Extension.Describe` 的模块仍能运行，只提供基本路由说明。

当前标准模板同时注册 `Extension.Report: codegen.ScanReport`，可作为[定时报表](designer.md#订阅报表)来源。它复用列表的数据范围，跳过隐藏字段和已删除行。若修改列表查询或增加业务过滤条件，请同步提供符合业务规则的 `ReportReader`，或移除 `Report` 关闭后台订阅。

| 接口 | 用途 |
| --- | --- |
| `GET /v1/generator/templates` | 可导入的表结构模板 |
| `POST /v1/generator/dialect` | 按当前定义生成可预览、下载的离线建表文件 |
| `GET /v1/generator/workspace?search=book` | 独立服务的接入选项、表、目录、角色及已有模块。未配置项目时返回 `enabled: false` |
| `POST /v1/generator/preview` | 传入字段模型，返回文件清单、预览、接口路径和权限 |
| `POST /v1/generator/archive` | 同一模型生成 Base64 编码的 ZIP，记录下载审计 |
| `POST /v1/generator/apply` | 提交 `spec` 和可选角色分配 `grants`，返回 `path`、`route` 和 `permissions` |
| `GET /v1/generator/modules/{key}` | 读取已接入的本机模块及编译状态 |
| `POST /v1/generator/compare`、`POST /v1/generator/revise` | 比较变更，再携带模型、指纹、文件清单及可选角色授权提交 |
| `GET /v1/generator/modules/{key}/history` | 分页查询成功的接入和更新记录 |
| `GET /v1/generator/patterns`、`GET /v1/generator/patterns/{key}` | 生成模板列表、版本列表 |
| `PUT /v1/generator/patterns/{key}`、`POST /v1/generator/patterns/{key}/compose` | 保存模板版本，或按指定版本及参数返回草稿 |
| `GET /v1/generated/{name}/{id}/related/{relation}` | 在当前会话的权限范围内读取关联详情 |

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
| `TestGeneratorRevision` | `YISURKIT_DELTA_TEST_DRIVER`、`YISURKIT_DELTA_TEST_DSN` |
