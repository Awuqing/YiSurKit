# 从一个 HTTP 入口到多实例调用

只写一个接口时，用 `pkg/app` 和标准库处理器即可。精简导出只需保留 `pkg/cluster/headers.go` 用于请求追踪，无需部署注册中心、数据库或 Redis。

| 需要做什么 | 从这里开始 |
| --- | --- |
| 启动 HTTP 接口，管理后台任务 | [单个服务](#单个服务) · [健康检查和并发上限](#健康检查和并发上限) |
| 在多个实例间分配请求 | [实例发现与调用](#实例发现与调用) · [失败与恢复](#失败并发和恢复) |
| 拆分已有后台 | [跨服务授权](#多个业务服务共用登录权限和数据范围) · [运行监控](observability.md) |

## 单个服务

下面的函数使用 `github.com/Awuqing/YiSurKit/server/pkg/app`、`context` 和 `net/http`。示例只监听回环。对外服务应在可信网关或入口上配置 TLS。

```go
func run(ctx context.Context) error {
    service := app.New()
    service.HTTP(app.Endpoint{
        Name: "api", Address: "127.0.0.1:8080",
        Probes: true, MaxInflight: 32,
        Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
            w.WriteHeader(http.StatusNoContent)
        }),
    })
    return service.Run(ctx)
}
```

### 启动和停机

- `Run` 等价于 `Start` 后等待 `Wait`。使用端口 0 时，启动成功后可用 `Address(name)` 查询实际监听地址。每个 `App` 只有一次生命周期。`Close` 取消运行并等待终态，可和 `Start` 并发并可重复调用。启动前调用 `Close` 也会终结当前实例。
- 用 `Use` 在启动前登记实现 `Name`、`Init`、`Stop` 的模块。`Init` 中仍可登记 `HTTP`、`Worker` 和 `Check`。所有模块初始化完成后，配置冻结，不再接受新登记。多个入口各自设置地址、处理器、TLS、超时和并发上限。所有端口都监听成功后才启动服务。若初始化或监听失败，关闭已取得的监听器，再逆序调用所有已进入 `Init` 的模块的 `Stop`。因此清理代码需要能处理只初始化了一部分的资源。
- `Worker` 面向常驻任务，正常停机时应观察 `ctx.Done()`，完成清理并返回 `nil` 或对应的上下文错误。提前退出、返回异常或 panic 会停止应用。任务和模块的错误通过 `Wait` 或 `Close` 返回，使用 `errors.Is` 检查。应用回调中如需请求退出，请取消父上下文，避免在回调内等待自身关闭。
- 停机先取消后台任务并停止接收新连接，等待存量请求、探针和任务收尾。超时会强制关闭 HTTP 连接，再按逆序清理模块。`ShutdownTimeout` 为等待请求与任务、清理模块两个阶段分别设置预算，默认每阶段 15 秒。应用自定义的初始化、探针、任务和清理函数都应遵守上下文，Go 无法强制终止不响应取消的函数。主动接管的长连接需由业务关闭。
### 健康检查和并发上限

打开 `Probes` 后，以下接口支持 GET 和 HEAD，共享 2 秒预算。未就绪时返回 503，不暴露错误详情。

| 路径 | 检查项 |
| --- | --- |
| `/livez` | 进程存活 |
| `/readyz` | 应用状态与 `Check` 登记的依赖 |

当 `MaxInflight` 大于零时，超出上限的业务请求立即返回 503 和 `Retry-After: 1`。健康检查不占用业务配额。

## 实例发现与调用

下列调用使用完整的 `github.com/Awuqing/YiSurKit/server/pkg/cluster`。每个下游服务共享一个客户端，在应用停机时关闭。此处 `ctx` 可直接使用来自 `app` 的请求上下文。应按业务约束检查状态码、限制响应大小并关闭响应体。

```go
catalog, err := cluster.New(cluster.Options{
    Discovery: cluster.Static("https://a.example.test", "https://b.example.test"),
    Timeout: 3 * time.Second, MaxInFlight: 64,
})
if err != nil {
    return err
}
defer catalog.Close()

req, err := http.NewRequestWithContext(ctx, http.MethodGet, "/items?limit=4", nil)
if err != nil {
    return err
}
resp, err := catalog.Do(req)
if err != nil {
    return err
}
defer resp.Body.Close()
if resp.StatusCode != http.StatusOK {
    return fmt.Errorf("目录服务返回 HTTP %d", resp.StatusCode)
}
return decodeItems(io.LimitReader(resp.Body, 1<<20))
```

`decodeItems` 由业务实现。地址来自可信部署配置，禁止使用请求中的 URL 或 Host 选择服务。客户端只接受以单个斜线开头的服务内路径，拒绝外部 URL，不自动跟随跳转，不读取环境代理。实例根地址不能包含凭据、路径、查询或片段，单个快照只能使用一种协议。

| 发现方式 | 用法和适用场景 |
| --- | --- |
| 静态 | `cluster.Static(a, b)` 复制地址并去重。无需刷新。 |
| Kubernetes DNS | `cluster.DNS{Name: "catalog.work.svc.cluster.local", Port: 8443}` 默认使用 HTTPS。连接按解析的 IP 分池，Host 和默认证书校验名称沿用服务名。普通 Service 可能只返回一个虚拟 IP，要按 Pod 轮询需使用可返回各端点地址的无头服务。 |
| 自定义 | 实现 `Resolve(context.Context) ([]string, error)` 或使用 `cluster.DiscoveryFunc`。实现须遵守请求上下文并返回可信根地址。 |

动态发现默认每 15 秒在下一次调用时刷新，`RefreshInterval` 可调整。并发刷新会合并。失败或空快照返回 `ErrDiscovery`，最多短暂缓存 1 秒，期间不使用过期地址。地址未变的实例保留统计和熔断状态。单次发现最多接收 4096 个地址。

### 请求号与 TLS

`app` 默认重建来自公网的请求号，使用 16 字节随机值编码为 22 个无填充 Base64URL 字符。只有已经验证上游身份并保证请求号可信的入口才应启用 `TrustRequestID`。`app.RequestID(r.Context())` 与业务处理器的请求头、响应头保持一致。

没有使用 `app` 时，可在可信入口调用 `cluster.WithHeaders(ctx, h)`，使用 `cluster.Headers(ctx)` 获取副本。自动传递只包含单个合法 `X-Request-ID` 和 W3C 00 版 `traceparent`。请求号只允许 1 至 128 个 ASCII 字母、数字、点、连字符和下划线，追踪标记要求小写十六进制且两个标识均非全零。重复或非法字段会被忽略。默认只传递标记。为入口启用 [Observer](observability.md) 后，每次调用会建立新的 span 并向下游传递父子关系。

新建的出站请求还可显式设置 `Accept`、`Content-Type`、`Content-Encoding`、`If-Match`、`If-None-Match`、`If-Modified-Since`、`If-Unmodified-Since`、`Idempotency-Key` 和 `Range`。Cookie、Authorization、转发头及其它自定义头不会自动跨服务发送。服务间身份可使用 mTLS。

### 客户端证书

将可信证书池和由 `tls.LoadX509KeyPair` 加载的客户端证书放入 `cluster.Options.TLSConfig` 的 `RootCAs` 和 `Certificates`。配置 TLS 后只允许 HTTPS，最低 TLS 1.2，拒绝跳过证书校验。`app.Endpoint.TLS` 可通过 `ClientAuth: tls.RequireAndVerifyClientCert` 和 `ClientCAs` 验证客户端。证书与私钥由部署系统提供，不放入项目或日志。

### 失败、并发和恢复

- `Timeout` 默认 5 秒，覆盖发现、重试和读取响应体，并尊重更短的父上下文期限。`MaxInFlight` 默认 64，达到上限返回 `ErrBusy`。并发名额在读完响应、关闭响应体或超时时释放。`Close` 取消在途请求并关闭空闲连接，新请求返回 `ErrClosed`。
- 只有无请求体的 GET、HEAD 使用共享 HTTP/1.1 连接池。遇到传输失败或 HTTP 502、503、504，默认最多换另一个实例一次。`DisableRetry` 关闭客户端的跨实例重试。已经交给调用方的响应体不会重读。最后收到的 HTTP 状态由业务处理。
- 写操作以及有请求体的读取使用新连接，避免复用连接时标准库因 `Idempotency-Key` 自动重放。即使写入后断线，也不会换实例重发。`ErrTransport` 不能证明写入未发生，业务需要用幂等标识或查单确认结果。
- 每个实例单独计数，默认连续 3 次传输失败、响应读取失败或 5xx 后进入 `open`。15 秒后为 `half_open`，最多只允许一个探测请求。成功恢复 `ready`，失败再次熔断。`FailureThreshold`、`OpenFor` 可调。调用方主动取消不计入熔断。没有可用实例时返回 `ErrUnavailable`。
- `Stats()` 返回发现状态、并发、请求、拒绝、最终失败、尝试、重试、发现失败计数及各实例状态。它不会主动发送探测。起初动态发现可能处于 `pending`，刷新中为 `refreshing`，失效和失败分别为 `expired` 与 `failed`。实例列表保留上次快照，需结合发现状态读取。实例地址属于内部信息，监控接口应限制访问。

## 本机验证

在 `server` 目录执行以下命令。示例会在随机回环端口启动一个前端和 A、B 两个后端，验证请求号、链路标记及 Cookie 隔离。四次请求按 A、B、A、B 返回，随后自动退出。

```sh
go run ../examples/cluster/main.go
go test -race ./pkg/app ./pkg/cluster
```

测试包括本机双端口 TLS、双向证书握手、内存 DNS 应答、只读重试、写入回执丢失、熔断恢复、模块回滚、过载与并发关停。未连接实际 Kubernetes、注册中心、云服务或生产网络。

## 多个业务服务共用登录、权限和数据范围

`pkg/serviceauth` 是完整 Kit 的可选组件。单体应用可继续在本地使用 `identity.Store` 与 `access.Engine`。精简项目不需要导入该包。拆分业务服务时，只让持有身份库的授权服务查询角色和部门，业务服务不需要复制登录表、账号密钥或 Casbin 策略。

完整 Kit 中的 `examples/serviceauth/main.go` 用三个独立 HTTPS 监听端口模拟网关、订单服务与授权服务。该示例需要完整的身份、数据库和策略模块，轻量服务模板未包含这些依赖。请在完整 Kit 的 `server` 目录执行下面的命令。

```sh
go run ../examples/serviceauth/main.go
go test -race ./pkg/identity ./pkg/serviceauth
```

示例使用临时 SQLite、一次性测试证书和模拟订单归属，结束后自动关闭。本人订单返回 204，他人订单返回 403。移除角色权限后，原会话读取本人订单也返回 403。注销后再次使用原 Cookie 返回 401。测试还会核对受信 CA 签发但未配置的服务、同名外部证书、未持证客户端、超时和部门变更。

### 调用链与信任边界

1. 网关先通过现有 `store.Authenticate(ctx, token)` 校验用户会话。`serviceauth.FromSession(login)` 从已验证会话提取 `userId` 和 `sessionId`，两者均为 16 字节随机编号编码成的 22 个 Base64URL 字符。它只提取引用，不执行认证。不得把浏览器提交的主体、权限、角色或归属用户原样传向内部。
2. 网关通过 `serviceauth.Dial` 创建内部客户端，向订单服务发送显式构造的查询对象，只包含主体引用与必要的业务参数。订单服务用 `serviceauth.Server.Endpoint` 在专用端口仅接受网关证书。`serviceauth.Caller(ctx)` 可取得该连接已认证的服务名。禁止转发 Cookie、CSRF、原始令牌、手机号和整份请求头。追踪字段由 `app` 与 `cluster` 按上述规则传递。
3. 订单服务从自身业务库取得记录的实际归属用户。操作权限固定在业务处理器中。调用 `checks.Check(ctx, subject, "orders.read", ownerID)`，仅返回 `nil` 时继续。列表使用 `Filter` 一次检查 1 至 128 个归属用户 ID，返回排序去重后的允许集合。只返回集合内的数据，不能把空集合解释为不受限制。分页和总数也应依据可见数据计算。
4. 身份库所在进程使用现有 `identity.Store` 和 `access.Engine` 注册决策端口。只有通过调用方白名单的请求才能进入决策。每次都在同一 SQLite 只读事务中按用户与会话记录 ID 核对归属、有效期和账户状态，再加载当前角色、Casbin 权限与部门范围。`Principal.Scope` 的 SQL 只在授权服务内部执行。响应不包含登录凭据、角色、部门树或 SQL。

### 授权调用示例

以下示意复用现有实例。`serverKeyPair` 和 `ordersClientKeyPair` 分别为独立的服务端与调用方证书，`callerCAs` 和 `authorityCAs` 来自受信部署配置。

```go
// 身份库所在进程
endpoint, err := (serviceauth.Server{
    Name: "authorization", Address: "127.0.0.1:8443",
    Certificate: serverKeyPair, ClientCAs: callerCAs,
}).Decisions(store, engine, map[string][]string{
    "orders.internal.test": {"orders.read"},
    "files.internal.test":  {"files"},
})
if err != nil {
    return err
}
runtime.HTTP(endpoint)

// 订单服务进程
checks, err := serviceauth.NewClient(cluster.Options{
    Discovery: cluster.Static("https://127.0.0.1:8443"),
    TLSConfig: &tls.Config{
        ServerName: "authorization.internal.test",
        RootCAs: authorityCAs,
        Certificates: []tls.Certificate{ordersClientKeyPair},
    },
    Timeout: time.Second,
})
if err != nil {
    return err
}
defer checks.Close()
```

### 部署与失败处理

- 使用独立内部入口和最小网络访问范围。`Server.Endpoint` 与 `Server.Decisions` 要求 TLS 1.3 和双向证书校验。客户端需显式指定服务端信任根。客户端证书只能具有 `ClientAuth` 用途及一个明确的小写 DNS SAN，不接受通配符、额外别名、CA 证书或 CN 回退。白名单按完整服务名匹配，每个服务独立配置可查询的权限键，不接受通配权限。部署配置变更时重新创建入口。
- 主体引用属于内部关联数据，不能作为公开登录凭据。服务证书授权该服务在白名单内为收到的主体发起查询，因此应保护私钥、隔离内部端口、限制引用来源，不记录请求体，不向终端返回引用。`LookupReference` 不能替代浏览器认证。
- 客户端和服务端默认各设 2 秒预算，服务端默认最多 64 个在途业务请求。调用方可按链路层级逐步收紧时间。`ErrDenied` 表示操作或数据权限不足，认证异常、传输失败、决策不可用、超时或取消均不得放行。登录过期由网关处理。内部决策 POST 不自动重放，不缓存允许结果。
- 权限、部门、账号状态与会话变更在下一次决策时生效。已经完成的远程决策无法与另一个数据库的写入构成同一事务。写操作应在执行前重新核验，并在业务更新中绑定已核对的归属和记录版本。若必须保证严格原子性，应将校验与变更安排在同一事务边界内。
