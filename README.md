# YiSurKit

用 Go 开发 HTTP 服务，或直接搭建带角色权限、多级菜单和可视化代码生成器的 React 管理后台。

[English](README.en.md) · [使用文档](docs/README.md) · [示例](examples) · [参与开发](CONTRIBUTING.md)

## 快速开始

准备 Go 1.23+、Make、Node.js 22.12+ 和 npm。管理后台默认使用 SQLite。

```sh
git clone https://github.com/Awuqing/YiSurKit.git
cd YiSurKit
make dev
```

打开 [本地后台](http://127.0.0.1:9088/)，输入 `19900000001` 获取测试验证码。开发模式允许初始管理员向项目写入代码，请勿将端口开放到公网。

| [多级菜单](docs/system.md#导航与权限) | [表单设计](docs/designer.md#创建表单) |
| --- | --- |
| [![配置菜单层级和访问权限](docs/images/menus.png)](docs/images/menus.png) | [![设置采购申请字段和校验规则](docs/images/designer.png)](docs/images/designer.png) |

## 选择起点

| 预设 | 适用场景 |
| --- | --- |
| `minimal` | [单个接口](examples/minimal/main.go)，含请求校验和健康检查 |
| `service` | [独立服务](docs/services.md)，含服务发现、超时、熔断和指标 |
| `system` | [管理后台](docs/system.md)，可按需启用模块，支持 SQLite、MySQL 和 PostgreSQL |

[导出独立项目](docs/plugins.md#导出项目)时，`minimal` 和 `service` 只依赖 Go 标准库。已有 Go 项目可以直接引入 [app](server/pkg/app) 和 [httpkit](server/pkg/httpkit)。

```sh
go get github.com/Awuqing/YiSurKit/server@main
```

[从数据表生成页面](docs/generator.md) · [开发插件](docs/plugins.md#新增一个业务插件) · [接入 Gin 与 GORM](examples/gin-gorm) · [部署配置](docs/system.md#正式部署)

---

Copyright 2026 Awuqing · [Apache License 2.0](LICENSE) · [版权声明](NOTICE)
