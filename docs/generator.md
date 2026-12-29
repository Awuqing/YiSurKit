# 可视化代码生成器

从字段定义生成一个可以独立审阅和测试的增删改查模块。生成器只做预览和下载，服务端不会写入项目、执行 ZIP 内的代码或在运行库中创建模块表。下面以 `sample_items` 为例。

## 从页面开始

1. 用具有 `generator` 权限的账号进入「代码生成」。选择「示例」直接试用，或切换到「空白」手工录入。配置过允许导入表时，清单中还会列出表名。切换来源前会确认是否丢弃已修改的内容。
2. 编辑模块、标题和字段。移除最后一行前需要先添加替代行。表结构导入失败时可继续手工配置。
3. 选择「预览代码」，在文件列表查看服务端、迁移、权限、前端和测试。可复制当前文件。选择「下载 ZIP」会按这次预览的字段模型重新生成归档，并记录下载审计。下载失败可在当前预览中重试。

页面从 `web/src/generator/index.tsx` 命名导出 `Generator`，语言为 `zh-CN` 或 `en-US`。同一个组件可挂在不同系统的页面白名单中。它通过三个回调访问宿主，运行时只依赖 React 和 Ant Design。类型来自 SDK 生成的 `Spec`、`Field`、`Templates`、`Result`、`Archive`。宿主负责登录、语言、主题和权限，代码生成器不持久化会话、字段草稿或下载数据。

```tsx
import { Generator } from './generator';
import type { Client, Session } from '../../sdk/typescript/src/generated';

export function GeneratorPage({ client, session, lang }: {
  client: Client;
  session: Session;
  lang: 'zh-CN' | 'en-US';
}) {
  if (!session.role.permissions.includes('generator')) return null;
  return <Generator
    lang={lang}
    templates={() => client.templates()}
    preview={(spec) => client.preview(spec)}
    archive={(spec) => client.archive(spec)}
  />;
}
```

## 定义字段

填写英文模块名、页面标题和 1 至 32 个业务字段。模块名和字段名最长 40 个字符，使用小写英文和数字，单词用下划线连接，每段以字母开头。标题和字段标签使用可见文字，不在首尾留空格。模块标题最长 80 个字符，字段标签最长 60 个字符。

| 类型 | 接口值 | 约束 |
| --- | --- | --- |
| `text` | 字符串 | 1 到 4096 个字符的长度上限，未设置时使用 255。必填项不得为空白 |
| `integer` | 整数 | 绝对值不超过 9007199254740991 |
| `decimal` | 浮点数 | 绝对值同整数，需要精确小数时建议用整数最小单位 |
| `boolean` | 布尔值 | false 与未填写分开处理 |
| `date` | 日期字符串 | YYYY-MM-DD，如 `2026-10-15` |

可选字段允许 null。勾选「不重复」会在新表添加独立的单列唯一约束。勾选「可搜索」后，该列参与关键词子串查询。字段标识 `display_name` 会映射为 JSON 的 `displayName`，数据库列为 `f_display_name`。主键、版本号与创建和更新时间由系统维护，不需要重复填写。

预览与下载接受同一份 JSON。示例可以直接交给 `codegen.Preview` 或管理页面使用的预览接口。

```json
{
  "name": "sample_items",
  "title": "物品目录",
  "fields": [
    {
      "name": "display_name",
      "label": "物品名称",
      "kind": "text",
      "maxLength": 80,
      "required": true,
      "unique": true,
      "searchable": true
    },
    {
      "name": "quantity",
      "label": "数量",
      "kind": "integer",
      "required": true,
      "unique": false,
      "searchable": false
    }
  ]
}
```

## 可选的表结构导入

允许清单由服务端提供，默认为空。在服务入口调用 `platform.Open` 前将已授权的现有普通表名写入 `cfg.InspectTables = []string{"sample_items"}`。`codegen.Inspect(ctx, db, []string{"sample_items"})` 只读取当前 SQLite 主库的已允许普通表的列定义及单列唯一索引信息，不读取数据行、默认值表达式或凭据。禁止将浏览器提供的表名直接作为这个参数。系统表、生成表、视图和未支持的列类型不能导入。导入会跳过原主键和约定的系统字段，联合唯一约束需自行处理。

表结构只是编辑起点。模块使用新的 `gen_sample_items` 表，既不会修改旧表，也不会搬入旧数据。避免把已有表的重命名或数据迁移交给生成器。

## 请求与交付

| 请求 | 输入和输出 |
| --- | --- |
| `GET /v1/generator/templates` | 返回 `{items: Spec[]}`，未允许导入时为空列表 |
| `POST /v1/generator/preview` | 直接提交字段模型。返回 `filename`、`route`、`permissions` 和 `files`，每份文件包含 `path` 和 `content` |
| `POST /v1/generator/archive` | 再次提交字段模型，返回 `filename` 与标准 Base64 编码的 ZIP 数据 `data` |

以上操作由宿主校验会话和生成权限，写请求沿用宿主的 CSRF 保护。服务端只接受结构化模型，模块标识、字段标识和类型通过固定规则校验。没有自定义模板、指定落盘目录、执行 SQL 或访问远端的入口。固定输入的预览和归档内容一致。导出后仍应按源码变更流程审查。

## 接入生成模块

1. 在空目录解压，先查看 `server/generated/sample_items/README.md`、`spec.json`、`menu.json`、`openapi.json` 与 `migration.sql`。确认没有同名包、路由或表，再把生成物按目录放入测试项目副本。
2. 在服务入口的导入区增加 `gensampleItems "github.com/Awuqing/YiSurKit/server/generated/sample_items"`，在 `platform.Open` 前执行 `cfg.Extensions = append(cfg.Extensions, gensampleItems.Extension())`。仅注册已审阅的扩展。
3. 从 `server` 执行 `go test ./generated/sample_items`。随包测试用独立临时 SQLite 和进程内 HTTP 调用覆盖迁移、授权拒绝、分页、增删改查和过期版本冲突。请保留 `migration.sql`，编译时通过 `go:embed` 引用。当前模板针对 SQLite，不应直接在其他数据库执行。
4. 将 `web/src/generated/sample_items` 放在相同目录。独立管理端的 [Generated.tsx](../web/src/Generated.tsx) 会在构建时发现 `generated/*/index.tsx`，按 `generated.sample_items` 匹配本地组件，向页面传入同源请求函数、权限检查函数和当前语言。自定义宿主可按压缩包内说明注册静态映射。生成的页面自带表单、分页、条件搜索、编辑和删除确认。窄屏直接显示每条记录的操作。客户端还可使用 `client(request).list()`、`detail(id)`、`create(input)`、`update(id,revision,input)` 和 `remove(id,revision)`。在 `web` 下运行 `npm run build` 验证页面。
5. 在隔离的新数据目录启动测试服务，按需为角色授权。`generated.sample_items.read` 控制菜单与读取，`generated.sample_items.create`、`generated.sample_items.update` 和 `generated.sample_items.delete` 分别控制创建、修改和删除。
6. 审核迁移并备份数据后，按项目的发布流程决定是否启用。初始迁移有摘要校验，不要改写已应用的版本，结构调整应追加迁移。

生成的接口以 `/v1/generated/sample_items` 为前缀。列表支持 `offset`、`limit`，有可检索字段时支持 `q`。创建请求只带业务字段。更新为完整替换，省略可选字段会清空。更新和删除都必须带 `?revision=当前版本`，收到冲突后重新读取并核对数据。每个模块另附 OpenAPI 3.1 契约与权限标记。

### 数据范围

生成模块通过 `platform.Scope(r)` 取得已登录账号、部门和范围。创建时保存 `owner_id` 与 `unit_key`，普通操作无法改写。调岗不会搬迁已有记录。详情、列表、计数、更新和删除共用范围过滤。超出范围的单条记录按不存在处理。字段唯一约束按整张表生效。

| 角色范围 | 可操作的记录 |
| --- | --- |
| `self` | 本人创建 |
| `unit` | 归属当前启用部门 |
| `tree` | 当前启用部门及沿启用节点可达的全部下级 |
| `all` | 全部 |

部门或部门树角色尚未分配部门时按本人处理。缺失身份或范围值不受支持时拒绝访问。

## 验证生成器

从 `server` 执行 `go test -count=1 ./pkg/codegen`。测试只编译固定的内置样例。它在临时目录解开 ZIP 中的 CRUD、迁移和测试文件，使用现有 `pkg/storage` 运行混合字段、单个布尔字段和 32 字段宽表三个样例。请预先准备本项目的 Go 依赖。子测试禁用远程依赖下载。

在宿主的 Playwright 测试中，登录临时管理员并进入中文的「代码生成」后调用以下函数，再从 `web` 执行 `npm run e2e`。它检查非法标识、重复字段、类型切换、替换确认、预览内容、下载文件名与 ZIP 字节，不会执行下载内容。可选参数 `table` 仅在服务端已允许该表时传入。

```ts
import { verifyGenerator } from '../src/generator/acceptance.mjs';

await verifyGenerator(page);
// 或在有元数据的独立用例中执行
// await verifyGenerator(page, { table: 'sample_items' });
```
