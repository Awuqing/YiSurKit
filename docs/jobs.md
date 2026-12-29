# 任务中心

独立服务启用 `jobs` 模块后，进入「系统运维 → 任务中心」。默认载入随框架注册的 `system_summary` 方法，参数 `{"files":true}` 会额外汇总文件数与字节数。历史 `kit_tasks` 和 `kit_runs` 仍由原接口管理，已有 `TaskHandler.Run` 不会自动成为可从页面发起的任务。

## 注册任务和发起执行

应用启动前在 `platform.Config.Tasks` 注册代码中的方法。只设置 `Async` 时无需设置原有周期字段。以下示例假定 `cfg` 在初始化阶段配置，应用拥有 `reports` 业务表，并且业务权限允许有执行权的运维人员调用此方法。

```go
cfg.Tasks = map[string]platform.TaskHandler{
    "report_ready": {Async: &jobs.Method{
        Definition: protocol.JobMethod{
            Name: "完成报表",
            Parameters: []protocol.JobParameter{{Name: "report_id", Kind: "integer", Required: true}},
        },
        Run: func(ctx context.Context, x *jobs.Execution) (jobs.Result, error) {
            var in struct { ReportID int64 `json:"report_id"` }
            if err := x.Decode(&in); err != nil { return jobs.Result{}, err }
            if in.ReportID <= 0 { return jobs.Result{}, &jobs.Failure{Code: "invalid_report"} }
            err := x.Once(ctx, "mark_ready", func(tx *sql.Tx) error {
                _, err := tx.ExecContext(ctx, "UPDATE reports SET ready=1 WHERE id=?", in.ReportID)
                return err
            })
            if err != nil { return jobs.Result{}, err }
            return jobs.Result{Summary: "已处理"}, x.Progress(ctx, 1, 1)
        },
    }},
}
```

- 方法、参数和队列名以小写英文字母开头，可包含小写字母、数字、下划线和短横线，最长 63 个字符。参数为 JSON 对象字符串，上限 4096 字节，支持 `string`、`boolean`、`integer`。未知字段、重复字段、空值和类型错误均拒绝。页面无法注册脚本或执行任意命令。
- 参数、进度、结果、产物引用与每次执行记录对 `jobs.read` 可见，禁止传入口令、密钥或敏感个人信息。仅 `jobs.Failure` 可将开发者指定的安全错误详情交给用户。普通错误和异常只保留稳定错误码。
- 独立服务须运行 `s.RunWorker(ctx)`。同一数据库的所有节点应部署相同方法，设置不同的 `YISURKIT_JOBS_NODE`，未设置时启动时随机生成。主动路由至指定节点时建议使用固定标识。

业务代码可直接投递。将最后一个参数留空记为业务触发，填写事件名称记为事件触发。`s.Jobs()` 在模块未启用或宿主嵌入模式时返回 `nil`。

```go
item, err := s.Jobs().Enqueue(ctx, protocol.JobSubmit{
    Spec: protocol.JobSpec{Method: "report_ready", Arguments: `{"report_id":42}`},
    IdempotencyKey: "report.42.ready",
}, "report.generated")
```

同库事务中用 `EnqueueTx(ctx, tx, input, event)`，业务提交成功后调用 `s.Wake()` 即可加快领取。来源、事件、发起账号、计划标识及幂等键共同定位原任务。相同内容直接返回原记录，修改内容重用键会冲突。跨服务重投应保持幂等键和业务参数稳定。

同时启用 `events` 时，主管理员可以在「事件订阅 → 任务订阅」把已登记事件绑定到已注册任务。仅处理指定版本的新事件。任务参数按方法定义填写，运行时可通过 `x.Job()` 获取 `EventID`、`EventVersion`、`EventResource`。这些引用不能代替业务权限校验。消费事务和排队同库提交，详情见 [事件订阅](events.md)。

## 调度和执行语义

| 配置 | 处理方式 |
| --- | --- |
| 固定间隔 | 5 秒至 365 天。以计划触发时刻为基准，不随执行耗时漂移 |
| 指定时间 | 未来的 Unix 秒，触发后停用 |
| Cron | 分、时、日、月、星期五个字段，默认 UTC。示例 `30 9 * * 1-5` 搭配 `Asia/Shanghai` 在工作日早上 9 点半执行。解析遵循 [robfig/cron v3](https://github.com/robfig/cron/blob/v3.0.1/README.md) |
| 重叠 | `queue` 默认排队串行，`parallel` 限额并行，`skip` 遇到未结束任务时跳过本次调度并拒绝新的手动重叠执行 |
| 补偿 | 延迟超过 5 秒视为错过。`skip` 跳过，`once` 默认合并补一次，`all` 分批补发。每轮最多处理 16 个计划，每个计划最多 8 次，仍受重叠策略约束 |
| 队列 | 按队列分类。全局按已到期、可领取任务的优先级 0–100 降序，同优先级默认按投递顺序。等待或暂停的任务可改派、调级、置顶或移至队尾，保持等待截止时间和原幂等指纹。首选节点在线时由该节点执行，失联后允许接管。并发默认 2，可在 1–64 范围内调整，受服务配置上限约束。降低并发不会打断在途执行 |
| 超时与重试 | 默认等待 24 小时，单次执行 300 秒。等待超时策略 `waitPolicy` 默认 `fail`，执行超时策略 `timeoutPolicy` 默认 `retry`。两项均可改为直接结束或退避重试。失败和超时共用重试次数 0–20，默认 0，默认间隔 30 秒。等待超时单独累计，不会虚构一次执行记录。固定或指数退避，单次退避最多 24 小时 |
| 结果 | 默认保留 24 小时，可设为 60 秒至 365 天。到期隐藏并清除结果和文件引用，保留任务历史与幂等记录。文件本身由文件模块控制访问、保留和删除 |

调度和领取在短事务内完成，任务代码在事务之外执行。节点每 5 秒更新心跳。租约为 30 秒，超过租约后允许其他节点接管，过期执行器不能写回进度、提交 `Once` 或覆盖新结果。执行中的暂停和取消依赖处理器遵守 `ctx`，恢复时方法从入口重新运行，可通过 `x.Job()` 获取上次进度。手动重试失败、超时或已取消的任务时沿用原任务 ID。对成功任务选择「再次提交」会带入已有参数并创建全新任务，可能再次产生业务结果。

**处理器可能执行多次。** 同库效果通过 `x.Once(ctx, effectKey, fn)` 与去重记录在同一事务内提交。回调应使用传入的事务，保持短小。外部副作用须向下游传递稳定的任务 ID 和业务幂等键，并按下游结果对账。不要在 `Once` 事务内调用远程服务、嵌套进度更新或重新申请本库写锁。

## 接口与验证

| 权限 | 接口 |
| --- | --- |
| `jobs.read` | `GET /v1/jobs/overview`、`/schedules`、`/queue`、`/queue/{id}`、`/events` |
| `jobs.manage` | `POST /v1/jobs/preview` 预览未来至多五个触发点，`PUT /v1/jobs/concurrency`，`PUT` 或 `DELETE /v1/jobs/schedules/{key}` |
| `jobs.execute` | `POST /v1/jobs/queue`、`POST /v1/jobs/schedules/{key}/trigger` |
| `jobs.control` | `PUT /v1/jobs/queue/{id}/routing` 调整队列，`POST /v1/jobs/control`，最多 100 项。暂停、继续、取消、重试全部成功才提交 |

写操作同时要求读取权限。修改或批量操作携带最新 `revision`，冲突后刷新。删除计划不会删除已发任务。SSE 仅推送变更序号，客户端通过受权限保护的接口读取最新内容，断线期间转为定时刷新。`GET /v1/jobs/queue` 还可按 `source` 和 `schedule` 筛选。点击计划中的「记录」查看关联任务，`#/jobs?id=<id>` 打开执行详情。成功率按成功、失败和超时的已结束任务计算，平均耗时累计同一任务的执行尝试，排除等待时间。

运行 `go test -race ./pkg/jobs` 和 `go test -race ./pkg/platform -run '^TestJobPlatform$'` 可验证本机 SQLite、重试去重、租约接管、调度与权限。外部数据库测试仅使用专门分配的独立空库，分别为每次测试设置 `YISURKIT_JOBS_TEST_DRIVER` 和 `YISURKIT_JOBS_TEST_DSN`。测试不清空已有数据库。
