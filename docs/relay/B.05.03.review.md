# B.05.03 独立验证与交叉评审

- 最终评审 HEAD：`c10d137`；实现范围 `f741bcb..c10d137`。
- 评审者：`anydoor-apikey-astra`（非实施者，只读评审）。
- 依据：`.relay/tasks/B.05.03.md`；对照实施卡 T1–T3 和文件白名单。

## 首轮评审发现及处理

在固定 HEAD `c421a5c` 上，独立评审发现 `writer.go` 只接受测试注入的 tick channel，没有真实 15 秒生产 ticker 入口，因此 T1 当时不符合。`506ba39` 增加生产入口 `writeFrames`，用 `time.NewTicker(heartbeatInterval)` 创建并接入 15 秒 ticker；同一提交范围还将 T2/T3 的测试替身改为按写 deadline 阻塞。T1/T2/T3 在该 HEAD 上全部定向通过。随后 `c10d137` 为 T3 增加健康 writer 写出 shutdown 时，慢 writer 尚未退出的显式断言。

## 最终逐项结论

| 条目 | 结论 | 评审说明 |
|---|---|---|
| 文件白名单 | 符合 | 实现只改 `internal/sse/writer.go`、`internal/sse/writer_test.go`；交接与评审文件为任务包允许的常规文件。未改 `schema/`、`gen/` 或其他包实现。 |
| B0503-T1 心跳 | 符合 | `writeFrames` 创建真实 15 秒 ticker 并交给 writer；注入 tick 的核心路径可由虚拟时间确定性验证。测试也调用生产入口并验证订阅释放，不等待真实 15 秒。 |
| B0503-T2 写超时 | 符合 | 每帧写/Flush 设置 deadline，生产默认 `writeTimeout` 为 10 秒。测试 writer 等到缩短的测试 deadline 后才返回超时；健康 writer 在慢 writer 仍阻塞期间写出帧，并断言慢 writer 尚未退出。 |
| B0503-T3 服务关闭终止帧 | 符合 | Stop 优先于普通帧；只发送一帧 `event: shutdown` 并 Flush；主动断开不发送 shutdown。慢 shutdown writer 按测试 deadline 阻塞时，健康 writer 仍能输出 shutdown；测试确认健康帧写出时慢 writer 未退出，之后超时并释放订阅。生产仍使用 10 秒上限。 |

最终结论：**符合；0 项不符合，0 项未决疑问。** 首轮 T1 缺陷已由 `506ba39` 修复，T3 并发证据观察已由 `c10d137` 关闭。

## 独立定向验证

固定 `506ba39` 后，评审者运行：

```text
go -C C:/Users/Administrator/Desktop/harness-b0503 test ./internal/sse -run TestB0503 -count=1 -v
```

原始输出：

```text
=== RUN   TestB0503
=== RUN   TestB0503/B0503-T1_心跳
=== RUN   TestB0503/B0503-T2_写超时
=== RUN   TestB0503/B0503-T3_服务关闭终止帧
--- PASS: TestB0503 (0.20s)
    --- PASS: TestB0503/B0503-T1_心跳 (0.00s)
    --- PASS: TestB0503/B0503-T2_写超时 (0.10s)
    --- PASS: TestB0503/B0503-T3_服务关闭终止帧 (0.10s)
PASS
ok   github.com/mio-cc/anywhere-door/internal/sse 1.152s
```

退出码：`0`。

固定最终 HEAD `c10d137` 后，评审者只对 T3 增量运行：

```text
go -C C:/Users/Administrator/Desktop/harness-b0503 test ./internal/sse -run 'TestB0503/B0503-T3' -count=1 -v
```

原始输出：

```text
=== RUN   TestB0503
=== RUN   TestB0503/B0503-T3_服务关闭终止帧
--- PASS: TestB0503 (0.25s)
    --- PASS: TestB0503/B0503-T3_服务关闭终止帧 (0.25s)
PASS
ok   github.com/mio-cc/anywhere-door/internal/sse 1.270s
```

退出码：`0`。

## 未运行

评审者未运行 relay check、整仓测试或其他测试。叶级 `relay check B.05.03` 由实施者在最终产品 HEAD 上运行并记录于 `RELAY.md`。

## 正式交叉评审（补，2026-12-11）

- 评审者：Codex（验证者，非实施者）；固定 HEAD 32f048d（产品 f741bcb..c10d137）；依据 .relay/tasks/B.05.03.md 实施卡。只读，未重复测试，引用父方 relay check EXIT=0 证据。
- 说明：本叶已于 e963700 先合并；前述 Astra 记录属辅助审计，本节为正式交叉评审补录。

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 白名单 | 符合 | 仅 internal/sse/writer.go、writer_test.go |
| 2 | §4 响应头与 Flush | 符合 | 四个响应头齐全；WriteHeader 后及每帧后 Flush |
| 3 | B0503-T1 心跳 | 符合 | writeFrames 用 time.NewTicker(15s)；空闲写 ': ping' 注释帧 |
| 4 | B0503-T2 写超时 | 符合 | writeFrameWithTimeout 每帧 SetWriteDeadline(10s)，写/Flush 失败即退出并经 defer closeSub 释放订阅 |
| 5 | B0503-T3 shutdown | 符合 | 每轮及取帧/心跳后先查 stop，优先写一次 'event: shutdown'（无 id）后返回；ctx.Done 仅释放不写 shutdown；沿用 10s 上限 |

结论：符合，0 不符合，0 有疑问。
