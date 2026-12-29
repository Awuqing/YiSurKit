# 可视化代码生成器

[文档目录](README.md) · [保存方式](#如何选择保存方式) · [关联数据](#查看和录入关联数据) · [增量更新](#更新已接入模块) · [发布](#生成物与发布) · [接口](#接口与权限)

## 在本机生成

在完整项目根目录执行 `make dev`，用[初始管理员](../README.md#快速开始)登录，打开「代码生成」。生成器支持 SQLite、MySQL 和 PostgreSQL。

1. **选表。** 从已有表、示例或空白开始。核对自动识别的字段、约束和标题。MySQL 和 PostgreSQL 会读取简短的表、列注释。
2. **选保存方式。** 初次试用保留「复制结构」。只有需要管理现有记录时才选「读写原表」。
3. **配页面。** 调整字段、控件和顺序，选择菜单目录，默认放在顶级。可按角色授予查看、新增、编辑和删除权限。
4. **接入。** 点「预览代码」核对文件，再点「生成并接入」。系统写入 Go 接口、React 页面、客户端和测试，注册菜单、路由与权限。新页面可立即使用，授权变更后相关用户需重新登录。

### 如何选择保存方式

| 项目 | 复制结构 | 读写原表 |
| --- | --- | --- |
| 保存位置 | 新空表 `gen_模块名`，原数据保留在原处 | 已选表，直接读取原有记录，增删改也写入此表 |
| 表结构 | 按编辑后的字段生成三套迁移，启动时自动选择 | 复核表结构，不执行建表、改表或数据搬迁 |
| 字段 | 可增删和调整类型、必填、长度及唯一约束 | 锁定结构，可调整标签、顺序、多行输入、搜索和列表显示。可移除并恢复可选字段 |
| 权限范围 | 本人、本部门、部门及下级、全部 | 仅允许全部数据范围，接口也会校验 |
| 更新冲突 | 校验系统维护的记录版本号 | 写事务内重新读取记录，核对当前可编辑字段的版本值 |

> **读写原表会直接改动已有数据，删除操作也会删除原记录。** 请在隔离的开发库中核对外键、触发器、默认值和业务约束。

原表需有单个自增整数主键 `id`。SQLite 使用可自动分配的 `INTEGER PRIMARY KEY`，MySQL 使用 `AUTO_INCREMENT`，PostgreSQL 使用 identity 或 serial。复合主键、自定义主键或有精度损失风险的列会限制写入。类型或长度不受支持时，接口拒绝请求。

## 数据表从哪里来

生成器读取[系统数据库](system.md#选择系统数据库)，默认是 `data/dev/kit.db`。外部库首次安装完成后，再放入业务表结构并刷新「数据来源」。

| 场景 | 可用范围 |
| --- | --- |
| 本机独立服务 | 回环监听、`-local -project .` 且站点所有者有生成权限时，可自动找表、写入源码。用 `YISURKIT_INSPECT_TABLES=books,products` 限定最多 32 张表 |
| 正式服务、嵌入项目或未指定源码目录 | 仅开放明确允许的表模板、预览和 ZIP 下载。宿主用 `codegen.ParseInspectTables` 设置 `platform.Config.InspectTables` |
| 表名搜索 | 在 SQLite `main`、MySQL 当前库或 PostgreSQL `current_schema()` 中查找。每次扫描最多 128 个候选，展示前 32 张，精确匹配优先 |

系统表、生成表、视图和识别出敏感字段的表会被过滤。敏感业务请另设允许清单。选表仅读取结构和约束，跳过主键、生成列和约定的系统列，不读取业务记录或默认表达式。

## 选表和数据库脚本

选表后可查看主键、可见列的普通与唯一索引，以及单列外键。联合索引保留列序，隐藏物理索引名。生成器只推断完整且有效的单列唯一约束，排除表达式、部分、前缀和含不可用字段的索引。新表的数值精度、排序规则、其他索引、外键和触发器需另行核对。

启用 `generator_tools` 后，在本机新建或复制表，打开「数据库脚本」预览并下载 SQL。

- **项目迁移**使用 SQLite、MySQL、PostgreSQL 的实际生成模板。
- **离线建表**支持 [SQL Server](https://learn.microsoft.com/en-us/sql/t-sql/statements/create-index-transact-sql)、[Oracle 19c](https://docs.oracle.com/en/database/oracle/oracle-database/19/sqlrf/CREATE-TABLE.html)、[达梦 DM8](https://eco.dameng.com/document/dm/zh-cn/pm/example-description.html)、[金仓 KingbaseES V8](https://help.kingbase.com.cn/v8/development/sql-plsql/sql/datatype.html) 的 PostgreSQL 兼容模式和 [openGauss](https://docs.opengauss.org/en/docs/6.0.0/docs/SQLReference/numeric-types.html)。

五种离线方言只生成文件，唯一文本字段最长 448 字符。它们不连接目标库，也不支持原表读写或增量更新。尚未实库验收，请在目标环境检查字符集、空字符串、标识符和索引长度。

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

在本机启用 `generator_tools`，从「数据来源 → 已接入」选择模块，修改字段、菜单或授权后预览差异。`core` 支持首次接入、预览和下载。

1. **改字段。** 模块标识和保存方式固定。自建表可改标题、展示和搜索，只能在末尾追加可空且不唯一的列。原表重新核对元数据后，只能调整可用字段及其呈现。
2. **看差异。** 对照新增、修改和冲突文件。同一模型的代码、协议和迁移一起更新，说明和权限测试可单选。文件指纹变化后重新预览。
3. **保留手写代码。** 写在 Go、TS 或 TSX 文件末尾唯一一组 `// kit:keep begin` 与 `// kit:keep end` 之间。预览隐藏手写内容，标记外有修改时需先手动合并。
4. **应用变更。** 新列的迁移名为 `generated.模块名.column.列名`，初始脚本和摘要保留。若后续写入菜单或审计失败，请按相同结构重试，勿手工删列。
5. **重新打开。** 即时加载的模块直接生效。已编译的模块需重建 Go 和 Web 后重启。历史只保存成功记录，复制历史只会创建新草稿。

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

<details>
<summary>在订单中维护商品明细和收货人</summary>

1. 先生成「联系人」「订单明细」「订单联系人」。在明细和中间表用整数列记录所属订单编号。
2. 生成「订单」时，为采购员选择「子表查主表」并启用「在表单中选择记录」。录入时可搜索联系人或输入 `#编号` 定位。只有可检索的文本字段能做关键词搜索，列表隐藏字段不用作显示名称。
3. 为商品配置「一对多」并开启「在详情中新增明细」。打开订单详情，点「新增明细」，所属订单会自动填好。需要明细模块的查看和新增权限。
4. 为收货人配置「多对多」并开启「在详情中添加关联」。选择联系人后写入中间表，此处需要中间表的查看、添加权限和联系人的查看权限。已出现在详情中的收货人不能重复选择。

5. 从明细或中间表直接录入时，列表的 `references` 提供字段和可选模块。权限不足时隐藏目标名称。写入前按当前身份复核非空关联编号，记录不存在或不可见时返回 `422 reference_unavailable`。

</details>

每次只写一条记录，不自动建立外键、修改主记录或级联删除。请用数据库约束保证并发唯一性或限制删除。

每次读取都校验主记录、目标模块及中间模块的查看权限和数据范围。关联只返回可见列，结果上限为 500 行和 2 MiB。没有权限的用户不能通过关联扩大可读范围。

## 生成物与发布

以模块 `books` 为例，生成器只在下列位置写入文件。页面只接受结构化模板和纯文本参数，不接受任意路径、SQL 或脚本。

| 位置 | 内容 |
| --- | --- |
| `server/generated/books/` | Go 类型、扩展入口、CRUD 测试和各动作权限测试、`spec.json`、`menu.json`、`openapi.json`、说明，以及新表所需的迁移 |
| `server/cmd/kit/kit_generated_books_module.go` | 随服务编译的独立注册文件，无需修改入口 |
| `web/src/generated/books/` | 页面及有类型的 TypeScript 客户端 |

本机通过[资源接口](../server/pkg/codegen/resource.go)和[页面组件](../web/src/modules/Resource.tsx)即时加载。带 `-project` 的旧程序重启时可从完整注册文件和 `spec.json` 恢复。构建后，后端使用已编译扩展，管理端通过 [Generated.tsx](../web/src/Generated.tsx) 查找打包页面。

若选择下载 ZIP，请在同版本、相同 Go 模块名的项目副本中按目录放置生成物。使用自定义入口时，将生成包的 `Extension()` 加入 `platform.Config.Extensions`，与自动注册二选一。共用生成页面的宿主可以只传入 `templates`、`preview` 和 `archive` 三个回调，见 [Generator](../web/src/generator/index.tsx)。

```sh
(cd server && go test ./generated/...)
make build web
```

部署前审核二进制和 Web 构建产物。读写原表时，目标库必须已有对应表。内置菜单目录随代码发布，自定义目录和角色需按站点确认。`kit export` 不包含私有业务模块。

### 如果接入失败

- 同名模块、文件、路由或未纳入迁移管理的同名表会阻止接入，不覆盖现有代码。项目需允许创建普通目录和同目录硬链接。检查项目位置、权限和版本后再试。
- 角色或目录已变化时，刷新并重新选择。角色授权、菜单和操作日志在同一个事务中保存。中途失败会撤回本次写入且未被修改的源码，保留开发者改动。
- 文件系统和数据库没有共享事务。建表成功后若菜单写入失败，会保留已建的表和迁移记录。按相同表结构重试会核对迁移摘要。不要改写已执行的迁移，也不要直接删除表。后续结构调整请追加迁移。

## 接口与权限

启用 `gateway` 后，在「接口管理」或 `/v1/docs/openapi.json` 查看实时接口、参数和权限。`generated.<模块>.Input` 表示写入表单，`generated.<模块>.Record` 表示读取结果。配置关联后才有 `generated.<模块>.RELATED`，可独立查看日志和设置访问规则。未声明 `Extension.Describe` 的旧模块只显示基本路由。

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

<details>
<summary>请求示例 · 在「配置与资源」下新增图书目录</summary>

读写原表时，在 `spec` 中添加 `"table": "books"` 并对齐字段约束。`grants` 使用工作区返回的角色编号和修订号，如 `{"role":"librarian","revision":1,"actions":["read"]}`。写请求沿用站点会话和 CSRF 校验。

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

</details>

图书目录的菜单地址为 `/generated/books`，接口前缀为 `/v1/generated/books`。服务端逐项校验权限，权限名由 `generated.books.` 加下表的动作组成，例如 `generated.books.read`。

| 操作 | 请求 | 权限 |
| --- | --- | --- |
| 列表、字段、详情 | `GET` 列表支持 `offset`、`limit` 和可选的 `q`，`GET /schema` 和 `GET /{id}` 读取字段和详情 | `read` |
| 新增 | `POST` | `create` |
| 完整替换 | `PUT /{id}?revision=当前版本` | `update` |
| 删除 | `DELETE /{id}?revision=当前版本` | `delete` |

版本冲突后重新读取记录再核对。

## 验收

按[联调步骤](acceptance.md#在独立项目复核)运行 `make verify`。默认用隔离的 SQLite 验证选表、原表读写、复制结构、菜单与角色，以及重新编译后的页面。已有业务模块时，另导出基础项目做空库验收。

切换 MySQL 或 PostgreSQL 的浏览器验收见[系统数据库验证](system.md#验证数据库适配)。在 `server` 目录执行 `go test -count=1 -race ./pkg/codegen ./pkg/platform` 可单独检查后端。外部测试库须为各用例提供不同的独占空库，驱动为 `mysql` 或 `postgres`。测试完成后保留外部库供核对。

| 用例 | 测试环境变量 |
| --- | --- |
| `TestTablesAndBinding` | `YISURKIT_TABLES_TEST_DRIVER`、`YISURKIT_TABLES_TEST_DSN` |
| `TestDatabaseGeneration` | `YISURKIT_CODEGEN_TEST_DRIVER`、`YISURKIT_CODEGEN_TEST_DSN` |
| `TestApplyModuleDatabase` | `YISURKIT_APPLY_TEST_DRIVER`、`YISURKIT_APPLY_TEST_DSN` |
| `TestGeneratorRevision` | `YISURKIT_DELTA_TEST_DRIVER`、`YISURKIT_DELTA_TEST_DSN` |
