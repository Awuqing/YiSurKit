# YiSurKit

[简体中文](README.md) · [Contributing](CONTRIBUTING.md) · [Apache License 2.0](LICENSE)

YiSurKit is a modular Go framework. Start with a single HTTP handler or build an application with a React admin UI, role-based permissions, nested menus and a visual code generator. The default setup runs as one system with SQLite. MySQL and PostgreSQL are also supported.

## Run an example

With Go 1.23 or later, clone the repository and run the minimal example.

```sh
git clone https://github.com/Awuqing/YiSurKit.git
cd YiSurKit
(cd server && go run ../examples/minimal/main.go)
```

Open [the example endpoint](http://127.0.0.1:8080/v1/hello/world) or check [readiness](http://127.0.0.1:8080/readyz). Stop the example with Ctrl+C.

## Try the admin UI

Install Make, Node.js 22.12 or later and npm. Run `make dev` at the repository root, open [the local UI](http://127.0.0.1:9088/) and request a code for the initial test administrator `19900000001`. Local mode returns a test code and allows the generator to write to your project. Keep this service on the loopback interface.

![A sample purchase request in the form designer](docs/images/designer.png)

## Start a project

Choose a preset. The `minimal` and `service` projects use only the Go standard library.

| Preset | Contents |
| --- | --- |
| `minimal` | HTTP, request validation, lifecycle and health checks |
| `service` | Discovery, timeouts, circuit breakers, mutual TLS, metrics and queue interfaces |
| `system` | Admin UI, modular backend, OpenAPI, Go and TypeScript clients, code generation |

For a backend with just the core administration modules, run the following commands from the repository root. The destination directory must be new and outside the repository.

```sh
make build
./server/bin/kit export -source . -preset system -modules core -module example.org/portal -out ../portal
cd ../portal
make dev
```

For an existing Go application, see the [minimal handler](examples/minimal/main.go), the [Gin and GORM example](examples/gin-gorm) and the [module guide](docs/plugins.md). The detailed guides and [verification notes](docs/acceptance.md) are in Chinese.

Copyright 2026 Awuqing · [NOTICE](NOTICE)
