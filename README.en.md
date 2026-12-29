# YiSurKit

Build HTTP services in Go or start with a React admin panel that includes role-based access, nested menus and a visual code generator.

[简体中文](README.md) · [Guides in Chinese](docs/README.md) · [Examples](examples) · [Contributing](CONTRIBUTING.md)

## Quick start

Install Go 1.23+, Make, Node.js 22.12+ and npm. The admin panel uses SQLite by default.

```sh
git clone https://github.com/Awuqing/YiSurKit.git
cd YiSurKit
make dev
```

Open the [local admin panel](http://127.0.0.1:9088/) and request a test code for `19900000001`. Development mode lets the initial administrator write generated code to the project. Keep the port private.

| [Nested menus](docs/system.md#导航与权限) | [Form designer](docs/designer.md#创建表单) |
| --- | --- |
| [![Menu hierarchy and access rules](docs/images/menus.png)](docs/images/menus.png) | [![Fields and validation for a purchase request](docs/images/designer.png)](docs/images/designer.png) |

## Choose a preset

| Preset | Use it for |
| --- | --- |
| `minimal` | [One endpoint](examples/minimal/main.go) with validation and health checks |
| `service` | [Independent services](docs/services.md) with discovery, timeouts, circuit breakers and metrics |
| `system` | [An admin application](docs/system.md) with selectable modules and SQLite, MySQL or PostgreSQL |

[Export a project](docs/plugins.md#导出项目) with `minimal` or `service` for a Go standard library build. In an existing Go module, use [app](server/pkg/app) and [httpkit](server/pkg/httpkit) directly.

```sh
go get github.com/Awuqing/YiSurKit/server@main
```

[Code generation](docs/generator.md) · [Plugins](docs/plugins.md#新增一个业务插件) · [Gin and GORM](examples/gin-gorm) · [Deployment](docs/system.md#正式部署)

---

Copyright 2026 Awuqing · [Apache License 2.0](LICENSE) · [NOTICE](NOTICE)
