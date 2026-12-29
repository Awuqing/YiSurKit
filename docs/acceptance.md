# 测试与验收

[文档目录](README.md) · [功能核对表](checklist.md) · [外部接入边界](#外部接入边界)

## 选择检查命令

| 改动 | 在项目根目录执行 |
| --- | --- |
| 接口或数据类型 | `make generate` 更新 OpenAPI 和 SDK，`make check` 核对生成结果并运行 Go 静态检查 |
| Go 服务 | `make test`，或进入 `server` 测试受影响的包 |
| 管理端或 TypeScript SDK | `make web` 或 `make sdk` |
| 前后端联调 | `make verify` 检查接口、SDK、浏览器流程和 Go 测试 |
| 可选模块 | `make verify-features` 运行需要浏览器的扩展用例 |

## 持续集成

[GitHub Actions](https://github.com/Awuqing/YiSurKit/actions/workflows/ci.yml) 对面向 `main` 的 Pull Request 和推送到 `main` 的提交运行四组检查。

| 检查 | 覆盖范围 |
| --- | --- |
| Go、OpenAPI 与 SDK | 格式、生成文件、静态检查、SQLite、项目导出、TypeScript 客户端联调、Gin 示例和扩展驱动 |
| Web 与 Chromium | 管理端构建、页面操作、插件和生成模块重建、可选模块浏览器测试 |
| MySQL、PostgreSQL 与 Redis | 在临时服务中验证系统表、迁移、代码生成、缓存租约、队列和监控。每个 SQL 用例使用独立空库 |
| 官网与文档 | 静态构建、页面清单、内部链接、搜索索引和站点地图 |

Pull Request 只做检查。主仓库 `main` 的最新提交通过全部检查后，GitHub Pages 自动更新[官网和文档](https://awuqing.github.io/YiSurKit/)。

## 在独立项目复核

从完整项目根目录开始。首次使用先安装依赖，准备 Playwright 的 Chromium，或设置 `PLAYWRIGHT_CHANNEL=chrome` 使用本机 Chrome。

```sh
(cd web && npm ci)
(cd sdk/typescript && npm ci)
make verify
make verify-features
```

- `make verify` 会导出独立项目，检查权限、菜单、生成器接入、插件安装与重新编译。页面用例覆盖关联数据、表单联动、报表筛选和订阅。
- `make verify-features` 覆盖第三方登录、SSO、动态口令、审批、通知、审计、维护与运维。用例使用本机签名回调、测试目录和模拟商户。
- 浏览器用例自行启动临时服务并指定数据库和模块。自定义插件和原表映射请在业务项目中另行验证。

需要检查并发行为、Gin 示例或扩展驱动时，按改动选择相应命令。

```sh
(cd server && go test -mod=readonly -race ./...)
(cd examples/gin-gorm && go test -mod=readonly ./...)
(cd extensions/drivers && go test -mod=readonly ./...)
```

## 外部接入边界

> 实库测试会建表并写入样例数据。请显式选择可丢弃的专用空库，勿使用业务库或生产凭据。

| 领域 | 还需验证 |
| --- | --- |
| [系统库](system.md#验证数据库适配)与[缓存](infrastructure.md) | 默认使用本机文件和 SQLite。MySQL、PostgreSQL 与 Redis 分别通过测试变量启用 |
| [扩展数据源](datasources.md) | SQL Server、Oracle、达梦、金仓和 MongoDB 为可选只读连接。需验证目标库及相应驱动，达梦和金仓还需厂商驱动 |
| [第三方登录](providers.md) · [SSO](sso.md) | 飞书、钉钉、企业微信和 GitHub 分别登记应用。接收方需验证统一退出事件和会话到期清理 |
| [消息通知](messages.md) | 核对真实渠道的模板、收件设备、送达与回执。浏览器的移动宽度用例只验证布局 |
| [支付](payments.md#各渠道接入条件) | 八个指定产品可直连，京东支付走商户网关。九个渠道均支持网关模式。商户侧需复核验签、查单和退款 |
| [存储](oxs.md) | 本机 MinIO 的 HTTPS 测试覆盖 MinIO 和 S3 驱动。上线前核对桶权限、外部地址、生命周期及费用。[文件扫描](oxs.md#可选恶意文件扫描)还取决于本机引擎和特征库 |

容量评估需使用实际请求分布，并考虑慢查询、任务耗时和外部限额。功能测试与竞态检查无法给出生产吞吐量。
