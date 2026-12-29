# HTTP 指标与链路关联

单个服务和多个微服务都可以按入口启用观测。`app.Endpoint.Observer` 默认为 `nil`，保持原始响应写入器和现有请求号、链路头传递行为。需要指标时注入 `pkg/telemetry`。采集器使用 Go 标准库和 Kit 的 `app` 接口，不启动后台任务，不主动向外发送数据。

## 运行示例

在完整 Kit 的 `server` 目录执行以下命令。

```sh
go run ../examples/telemetry/main.go
go test -race ./pkg/app ./pkg/telemetry
```

示例启动网关和一个独立的库存子进程。每个进程都使用随机回环端口分别提供业务和指标接口。网关发起一次库存查询，随后校验两个指标端点各记录一次 HTTP 204，两个进程的 trace ID 和请求号摘要一致，下游的父 span 对应网关当前 span。校验结束后两个进程自动停止。该示例不需要 Prometheus 服务器或外部跟踪系统。

## 接入已有服务

以下代码使用 `github.com/Awuqing/YiSurKit/server/pkg/app`、`github.com/Awuqing/YiSurKit/server/pkg/telemetry` 和标准库 `net/http`。`ctx` 由宿主管理，`getProduct` 是已有处理器。

```go
stats := telemetry.New(nil)
mux := http.NewServeMux()
const pattern = "GET /products/{id}"
mux.HandleFunc(pattern, getProduct)

a := app.New()
a.HTTP(app.Endpoint{
    Name: "catalog", Address: "127.0.0.1:8080", Handler: mux,
    Probes: true, MaxInflight: 64,
    Observer: stats.Observer(map[string]string{pattern: "products.read"}),
})
a.HTTP(app.Endpoint{
    Name: "metrics", Address: "127.0.0.1:9090", Handler: stats,
})
return a.Run(ctx)
```

`telemetry.New(nil)` 只记录指标。要同时记录每次请求完成后的结构化日志，可使用 `telemetry.New(slog.New(slog.NewJSONHandler(os.Stdout, nil)))`。日志写入在回调内同步执行，输出端应能及时接收。采集器不会自行添加日志文件、轮转服务或远端代理。

指标入口仅支持 `GET /metrics` 和 `HEAD /metrics`，返回 Prometheus 文本格式 0.0.4。示例将指标端口绑定回环且不安装观测器，抓取本身不会增加业务流量。需要从其他主机拉取时，应配置受限网络与身份验证，例如在专用入口启用 mTLS。不要直接开放公网访问。

### 路由与数据保护

- 模板遵循 Go `http.ServeMux` 语法。在进入业务中间件和并发限制前匹配，便于同时统计在途与过载的请求。复用路由注册时的模板，若中间件改写 URL，提供改写前的入口模板。
- 指标和日志只使用映射后的短名，例中的任意商品编号都归入 `products.read`。未匹配的请求统一为 `unmatched`，探针使用 `livez` 与 `readyz`。这三个名称保留。配置在启动时固定，不会从请求路径、参数或 `r.Pattern` 动态创建标签。
- 启用观测时入口和路由短名使用 1 至 64 个 ASCII 字母、数字、点、连字符或下划线，以字母或数字开头。短名应描述业务动作，不要包含用户、租户、订单、主机或凭据。HTTP 方法使用标准方法白名单，其余合并到 `OTHER`。
- 采集器不读取或记录原始 URL、查询、请求与响应内容、IP、Cookie、认证字段、调用方自定义头、错误文本或 panic 内容。请求号、trace 和 span 不作指标标签。日志中的 `request_ref` 为请求号 SHA-256 摘要的前 12 字节，以十六进制表示。自定义日志处理器仍需自行保护其添加的字段。

## 指标

进程内累计值在重启后重置。指标固定使用 `endpoint`、`method` 和 `route` 三个标签。状态计数另含 `status`，耗时直方图的累计桶另含 `le`。每组标签首次出现后创建对应时间序列。

| 指标 | 含义 |
| --- | --- |
| `yisur_http_in_flight` | 当前正在处理的请求数 |
| `yisur_http_requests_total` | 按最终 HTTP 状态累计请求，未提交状态即劫持或中断分别标为 `hijacked`、`aborted` |
| `yisur_http_overloaded_total` | 仅统计入口并发额度耗尽时拒绝的请求，业务自身返回的 503 和未就绪探针不增加该值 |
| `yisur_http_request_duration_seconds` | 从开始回调完成到处理器返回的耗时，提供 `_bucket`、`_sum` 与 `_count`，有限桶从 5 毫秒到 10 秒，另有 `+Inf` |
| `yisur_http_hijacked_total` | 处理器成功接管连接的次数，耗时只计至处理器返回 |
| `yisur_http_aborted_total` | 处理器异常退出的次数，即使此前已写入响应头也计数 |

例如，按入口和路由观察过去 5 分钟的第 95 百分位处理耗时。

```promql
histogram_quantile(0.95, sum by (le, endpoint, route) (
  rate(yisur_http_request_duration_seconds_bucket[5m])
))
```

## 跨进程传递

启用观测后，入口接受 `cluster.WithHeaders` 校验过的 W3C 00 版 `traceparent`，保留 trace ID 和标志并生成新的 span ID。缺失或无效时创建新的 trace 与 span。处理器看到的入站跟踪头保持原语义。使用 `http.NewRequestWithContext(r.Context(), ...)` 和 `cluster.Client.Do` 时，出站上下文自动携带当前 span，下一跳把它记作 `parent_span_id`。不要复制浏览器整份请求头。日志字段 `trace_id`、`span_id`、`parent_span_id` 用于关联调用，本组件不实现完整追踪后台或 span 导出协议。

公开入口默认仍生成 16 随机字节编码的 22 字符请求号。内部入口只有在可信上游已验证身份并清理请求号时才应设置 `TrustRequestID: true`。跟踪标记和请求号都不能作为身份或授权依据。

## 自定义回调

可直接配置 `&app.Observer{Routes: routes, Start: start}`。`Start(app.RequestStart)` 每次请求调用一次，返回一个 `func(app.RequestEnd)` 处理结束事件，或返回 `nil` 跳过结束观测。开始事件包含入口、规范化方法、路由短名、请求号与链路标识。自定义回调不要直接记录原始请求号。结束事件提供 `Status`、`Duration`、`Overloaded`、`Hijacked`、`Aborted`。回调需并发安全。

响应体直接传给原写入器，不缓存内容。包装保留底层支持的刷新、劫持、推送和关闭通知能力，通过 `Unwrap` 兼容 `http.ResponseController`。HEAD 仍由标准库控制响应体。观测回调发生 panic 不改变业务响应，业务 panic 仍由现有调用链处理。
