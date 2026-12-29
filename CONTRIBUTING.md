# 参与 YiSurKit

[开发文档](docs/README.md) · [行为准则](https://github.com/Awuqing/YiSurKit/blob/main/CODE_OF_CONDUCT.md) · [安全反馈](https://github.com/Awuqing/YiSurKit/security/advisories/new)

## 选择入口

| 想做什么 | 从这里开始 |
| --- | --- |
| 询问用法或讨论设计 | [讨论区](https://github.com/Awuqing/YiSurKit/discussions) |
| 报告问题或提出建议 | 先[搜索已有问题](https://github.com/Awuqing/YiSurKit/issues)，再[选择模板](https://github.com/Awuqing/YiSurKit/issues/new/choose) |
| 第一次参与 | [适合新手的任务](https://github.com/Awuqing/YiSurKit/issues?q=is%3Aissue%20is%3Aopen%20label%3A%22good%20first%20issue%22)，也可以直接修正文档与示例 |
| 添加业务能力 | 说明通用场景和最小可用范围。项目特有的逻辑适合写成[业务插件](docs/plugins.md) |

涉及安全的问题请私下报告。公开内容仅使用虚构数据，请移除密钥、令牌、连接串和个人信息。

## 提交改动

1. Fork 仓库，从最新 `main` 创建分支。修复问题时先记录复现步骤和期望结果。
2. 每次提交聚焦一个改动，例如 `fix(menu): 拒绝重复的页面地址`。Go 代码使用 `gofmt`。
3. 运行相关检查，提交 Pull Request 到 `Awuqing/YiSurKit:main`，说明动机、结果和迁移要求。外部渠道请注明使用模拟、沙箱还是真实环境。

## 选择检查

| 修改内容 | 检查方式 |
| --- | --- |
| Go 服务 | 在 `server` 下测试受影响的包，例如 `go test ./pkg/access` |
| 接口定义 | 根目录执行 `make generate` 和 `make check`，核对 OpenAPI、Go 与 TypeScript 客户端 |
| 管理端或 SDK | 在 `web` 或 `sdk/typescript` 下按锁文件安装依赖，再执行 `npm run build` |
| 模板源码 | 更新[导出清单](server/internal/project/sources.txt)，在 `server` 下执行 `go test ./internal/project` |
| 文档站 | 修改对应的 Markdown，在上游仓库的 `site` 下执行 `npm ci`、`npm run build` 和 `npm run check` |

[自动检查](docs/acceptance.md#持续集成)会在 Pull Request 中显示结果。文档合入 `main` 并通过检查后自动上线。只提交源文件，请勿提交运行数据、本机配置、依赖目录和网站构建产物。

## 如何阅读早期提交

YiSurKit 在建立独立仓库前已有多个开发快照。带 `Reconstructed-from` 标记的提交由这些快照按功能整理，Go 模块路径已统一。提交时间记录整理时间，快照编号用于标明来源。一个快照可能拆成多个提交，部分中间提交需要后续的模块或生成文件才能编译。

要查看某个文件的演进，可以使用 `git log --follow -p -- server/pkg/storage/application.go`。要构建完整项目，请从 `main` 分支开始。
