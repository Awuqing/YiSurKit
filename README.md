<h1 align="center"><img src="docs/images/yisurkit.svg" width="34" height="34" alt="" align="absmiddle"> YiSurKit</h1>

<p align="center"><a href="https://github.com/Awuqing/YiSurKit/actions/workflows/ci.yml"><img src="https://github.com/Awuqing/YiSurKit/actions/workflows/ci.yml/badge.svg?branch=main&amp;event=push" alt="主分支持续集成状态"></a></p>

<p align="center">模块化 Go 开发框架与 React 管理后台。内置角色权限、多级菜单和可视化代码生成器。</p>

<p align="center">
  <a href="https://awuqing.github.io/YiSurKit/">官网</a> ·
  <a href="https://awuqing.github.io/YiSurKit/docs/">在线文档</a> ·
  <a href="examples">示例</a> ·
  <a href="README.en.md">English</a>
</p>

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

[文档目录](docs/README.md) · [从数据表生成页面](docs/generator.md) · [开发插件](docs/plugins.md#新增一个业务插件) · [接入 Gin 与 GORM](examples/gin-gorm) · [部署配置](docs/system.md#正式部署)

## 社区

[使用问答](https://github.com/Awuqing/YiSurKit/discussions/categories/q-a) · [反馈问题](https://github.com/Awuqing/YiSurKit/issues/new/choose) · [贡献指南](CONTRIBUTING.md) · [私密安全报告](https://github.com/Awuqing/YiSurKit/security/advisories/new)

---

Copyright 2026 Awuqing · [Apache License 2.0](LICENSE) · [版权声明](NOTICE)
