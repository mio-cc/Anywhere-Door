# E.16.07 运行层生产接线 · 独立交叉评审

- 评审者：anydoor-frontend（非实施者）
- 范围：`git diff 578e4b4..cde0df9`（片首 base 578e4b4，代码头 cde0df9）；8950c06 不在片分支历史中（`merge-base --is-ancestor` 退出码 1），不计入
- 改动文件：`RELAY.md`、`docs/relay/E.16.07.json`、`engine/run/loop.go`、`engine/run/manager.go`、`engine/run/services.go`、`engine/run/services_test.go`，都在白名单或总是允许的范围内
- 依据：任务包 `.relay/tasks/E.16.07.md`（设计仓库 b20ab08，K409、K410、K418）

| # | 实施卡/小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 白名单与不许碰 | 符合 | 只改了 services.go、services_test.go、manager.go、loop.go 和记录文件；没有改 schema/、gen/、本包的其他实现文件或已有测试 |
| 2 | manager.go：ManagerConfig Models/Tools | 符合 | 只加 `Models Models`、`Tools Tools` 两个字段；NewManager 的检查没有改 |
| 3 | manager.go：Start 建 Runtime、填 runDeps | 符合 | `newRuntime` 每次运行建一个；runDeps 填了 Providers、ToolLimits、Blobs；每次执行复制一份 runDeps，在里面带上 LLM、Tool；Models/Tools 为 nil 时不设，对应 auth_denied |
| 4 | manager.go：Executors | 符合 | 返回 agent.Executor（LoadPacket、OutputSchema、RecordPrompt、Seen、Counter）和 ctxassembly.Executor（ResolveModel、PublishPacket），error 恒为 nil，不再有 errOutputSchemaPending 占位 |
| 5 | K410 ①：OutputSchema 用 TypeSchemaJSON | 符合 | services.go:40 从冻结视图调用 `v.TypeSchemaJSON(typ)` |
| 6 | K409 ①：loop.go 四处接缝 | 符合 | ① loopDeps 加 `events *eventPipe`（nil 表示没有）；② 两处 select 各加一个 `case e := <-l.events.recv()` 走 writeExec；③ `defer l.events.close()`；④ drain 里用 rejectExec 回错误。调度判定、派发、结算、取消的代码没有改 |
| 7 | §5 第 1 条、§6：单写者 execEvent | 符合 | 执行 goroutine 经 eventPipe 送事件并等 done，由循环调用 record；toolRecorder 也经 pipeEmitter 走管道；循环退出后返回 errLoopClosed |
| 8 | §5 第 2 条：llm.call、llm.fallback(target) | 符合 | Wrap 的 Hooks.OnCall 写 llm.call，OnFallback 写 llm.fallback；流式调用在结束时再取一次写入错误（recordedStream） |
| 9 | §5 第 2 条：OnWait 写 node.throttled、strategy 降级写 llm.fallback(kind: strategy) | 符合 | 本次核对只看到 OnCall、OnFallback 的接线，没有确认 OnWait 和 strategy 降级的写入，T1–T7 也没有覆盖这两项。请实施者指明代码位置，或说明 M1 怎么处理。c909e50 补上：services.go:384 OnWait 写 node.throttled，services.go:265/295 noteStrategy 写 llm.fallback(kind: strategy)；services_test.go:634 断言 throttled 的 pool/waiting 和 native→text 的策略降级，:685 断言写失败时返回 internal。已处理（复核：anydoor-frontend，2026-12-06） |
| 10 | §5 第 3 条：工具句柄 | 符合 | 先查注册表，未注册时返回 auth_denied + ErrCapDenied；用 tools.NewHandle 建句柄，带上 toolRecorder 和本运行的 blobs；记录失败时这次调用失败（recordedHandle） |
| 11 | K418：E1607-T2 默认 transient 重试 3+1 | 符合 | 断言主提供方 `llm.DefaultRetry.Max` 条、备用 1 条 llm.call，一条 kind 为 target 的 llm.fallback；没有改 ModelOptions 和 engine/llm |
| 12 | 测试用例 T1–T7 | 符合 | services_test.go 里都用 `t.Run("E1607-Tn …")` 起名，T3、T6 各有两个子用例；都有真实断言，没有 skip |
| 13 | 时钟：sched.RealClock | 符合 | services.go 的缺省 Now 和等待都经 sched.RealClock（47fdb33）。测试里的 time.Now、time.Sleep 只出现在测试代码中 |
| 14 | 不调用真实模型 API | 符合 | 模型服务用 llm/fake 的脚本 client；services 和测试里都没有 http 客户端或厂商地址 |
| 15 | relay check 证据 | 符合 | RELAY 交付记录：`relay check E.16.07` 退出码 0（①–⑦，⑤ 7/7），`go test ./...`、`-race -run E1607`、golangci-lint 都是 0；本评审没有重跑 |

统计：符合 15、不符合 0、有疑问 0。

## 实施者处理

- 第 9 行：确认是缺项，已在 c909e50 补上。① OnWait：`engine/run/services.go:384` 中 `rt.llm` 的 `Hooks.OnWait` 经事件管道写 `node.throttled`（`gen.DataNodeThrottled{Pool, Waiting}`），写失败时走 `recordedClient.fail`，这次调用失败。② 策略降级：`recordedClient.noteStrategy`（services.go:265，在 `Complete` 开头调用，services.go:295）加锁，按 `callStrategy(req)` 和上一次的策略比较，变了就经 `rc.onStr`（services.go:390）用 `strategyFallbackData(from, to, "unsupported")` 写 `llm.fallback(kind: strategy)`；写失败时这次调用直接返回 internal，不再调用模型。没有改 engine/exec、engine/llm。测试在 `engine/run/services_test.go:633` 的 `TestE1607_接线辅助_排队与策略降级`：子用例“E1607-T2 辅助 OnWait 与策略降级事件”（:634，断言 2 条 node.throttled 的 pool/waiting，以及 1 条 native_schema→text 的策略降级），子用例“E1607-T6 辅助 策略事件写失败则调用失败”（:685，断言返回 internal，模型只调用 1 次）。等评审者复核。
