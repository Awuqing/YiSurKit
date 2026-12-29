# 功能核对表

[文档目录](README.md) · [运行测试](acceptance.md) · [支付专项](checklist-operations.md#支付专项)

按功能跳到对应小节。左栏是操作入口，右栏是实现、测试用例和限制。

| 领域 | 核对项目 |
| --- | --- |
| 权限与访问 | [账号与会话](checklist-identity.md#11-账号与会话) · [权限控制](checklist-system.md#12-权限控制) · [应用与接口](checklist-system.md#13-应用与接口) · [登录安全](checklist-identity.md#14-登录安全) |
| 账号与系统 | [用户与组织](checklist-system.md#21-用户与组织) · [系统配置](checklist-system.md#23-系统配置) · [语言与外观](checklist-system.md#24-语言与外观) |
| 基础设施 | [网关与请求](checklist-system.md#31-网关与请求) · [数据库与数据源](checklist-system.md#32-数据库与数据源) · [缓存与队列](checklist-system.md#33-缓存与队列) · [存储策略](checklist-tools.md#34-存储策略) |
| 文件与数据 | [媒体库](checklist-tools.md#41-媒体库) · [文件与授权](checklist-tools.md#42-文件与授权) · [数据交换](checklist-tools.md#43-数据交换) · [数据留存](checklist-system.md#44-数据留存) |
| 任务与审批 | [定时任务](checklist-operations.md#51-定时任务) · [异步任务](checklist-operations.md#52-异步任务) · [事件订阅](checklist-operations.md#53-事件订阅) · [审批流程](checklist-identity.md#54-审批流程) |
| 消息 | [收件箱](checklist-identity.md#61-收件箱) · [通知渠道](checklist-identity.md#62-通知渠道) · [模板与偏好](checklist-identity.md#63-模板与偏好) · [投递与回执](checklist-identity.md#64-投递与回执) |
| 运维 | [日志与审计](checklist-identity.md#71-日志与审计) · [系统监控](checklist-operations.md#72-系统监控) · [告警与故障](checklist-operations.md#73-告警与故障) · [备份与升级](checklist-identity.md#74-备份与升级) |
| 开发工具 | [代码生成](checklist-tools.md#81-代码生成) · [表单设计](checklist-tools.md#82-表单设计) · [报表与工作台](checklist-tools.md#83-报表与工作台) · [模块与插件](checklist-system.md#84-模块与插件) |

## 核对范围

单系统共 31 节、242 项。支付单列九个渠道，多租户相关的 8 项暂缓。

| 清单 | 项数 |
| --- | ---: |
| [账号、审批、消息与运维](checklist-identity.md) | 68 |
| [权限、组织、基础设施与模块](checklist-system.md) | 76 |
| [文件、数据交换与开发工具](checklist-tools.md) | 57 |
| [任务、事件与监控](checklist-operations.md) | 41 |

文章、工单和回收站另见[日常业务](governance.md#文章工单与回收站)，对应 [platform.spec.ts](../web/e2e/platform.spec.ts) 和 [retention.spec.ts](../web/e2e/retention.spec.ts)。外部服务另按[接入条件](acceptance.md#外部接入边界)验证。
