# YiSurKit 文档

[本地启动](../README.md#快速开始) · [导出项目](plugins.md#导出项目) · [示例代码](../examples) · [贡献指南](../CONTRIBUTING.md)

## 开始开发

只试一个接口时，在仓库根目录执行 `(cd server && go run ../examples/minimal/main.go)`，访问 [示例接口](http://127.0.0.1:8080/v1/hello/world)。

| 目标 | 从这里开始 |
| --- | --- |
| 写一个 HTTP 接口 | [最小示例](../examples/minimal/main.go) · [服务启动与调用](services.md) |
| 搭建管理后台 | [选择模块](plugins.md#选择模块) · [配置菜单与角色](system.md#导航与权限) |
| 从数据表生成页面 | [代码生成器](generator.md) · [表单与报表](designer.md) |
| 扩展现有项目 | [编写插件](plugins.md#新增一个业务插件) · [嵌入 Go 服务](system.md#嵌入已有-go-项目) · [Gin 与 GORM](../examples/gin-gorm) |
| 调用接口 | [OpenAPI](../server/docs/openapi.json) · [Go SDK](../server/pkg/sdk) · [TypeScript SDK](../sdk/typescript) |

## 按功能查找

| 领域 | 使用指南 |
| --- | --- |
| 登录 | [账号与会话](federation.md) · [第三方与企业登录](providers.md) · [为外部应用提供 SSO](sso.md) |
| 权限 | [组织与授权](governance.md#组织和权限) · [接口限额与跨域](gateway.md) |
| 数据与文件 | [数据库与缓存](infrastructure.md) · [只读数据源](datasources.md) · [对象存储](oxs.md) · [导入导出](exchange.md) |
| 日常业务 | [文章与工单](governance.md#文章工单与回收站) · [审批](workflow.md) · [消息](messages.md) · [支付](payments.md) |
| 后台任务 | [任务调度](jobs.md) · [事件订阅](events.md) · [事务消息与队列](outbox.md) |
| 部署与维护 | [正式部署](system.md#正式部署) · [监控告警](observability.md) · [审计](auditplus.md) · [备份与恢复](maintenance.md) |

## 检查项目

- [运行测试](acceptance.md) — 选择检查命令，区分本机模拟与外部服务验证。
- [逐项核对](checklist.md) — 按功能查找页面、接口、测试用例和使用限制。
