# 参与 YiSurKit

## 从哪里开始

- 修复问题时，说明复现步骤、期望结果、实际结果和受影响的版本。涉及数据库时请注明驱动。
- 增加通用能力时，先说明最小使用场景。只用于某个项目的逻辑适合写成[业务插件](docs/plugins.md)。
- 公开讨论和示例只使用虚构数据。请勿在 Issue、日志、截图或提交中放入令牌、私钥、真实连接地址和个人资料。

## 提交一个改动

1. 从 `main` 创建分支。尽量让每条提交说明一个可以独立审阅的改动，例如 `fix(menu): 拒绝重复的页面地址`。相关测试可以与修复一起提交。
2. Go 代码使用 `gofmt`。修改接口声明后，在根目录运行 `make generate` 和 `make check`，检查 OpenAPI、Go 客户端和 TypeScript 类型的变化。
3. 运行受影响包的测试。例如在 `server` 目录运行 `go test ./pkg/access`。修改管理端或 TypeScript SDK 时，在相应目录按锁文件安装依赖并运行 `npm run build`。
4. 新增需随项目导出的文件时，更新[源码清单](server/internal/project/sources.txt)，并在 `server` 中运行 `go test ./internal/project`。运行数据、本机配置和构建产物应留在清单外。
5. 在合并请求中说明改动原因、验证结果，以及使用者是否需要迁移数据或更新配置。涉及真实外部服务时，请标明验证环境。

## 如何阅读早期提交

YiSurKit 在建立独立仓库前已有多个开发快照。带 `Reconstructed-from` 标记的提交由这些快照按功能整理，Go 模块路径已统一。提交时间记录整理时间，快照编号用于标明来源。一个快照可能拆成多个提交，部分中间提交需要后续的模块或生成文件才能编译。

要查看某个文件的演进，可以使用 `git log --follow -p -- server/pkg/storage/application.go`。要构建完整项目，请从 `main` 分支开始。
