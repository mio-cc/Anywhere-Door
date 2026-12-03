# 评审 · m1-exec-agent（第 ⑥b 片）

- 评审者：Gemini（对照 `sj/项目树_v0.5` 设计提交 `cd2825d` 与五份实施卡逐项复核） · 2026-12-04
- 依据：设计仓库 main（`cd2825d`）；五份领取记录 `docs/relay/G.03.01.json`、`E.13.04.json`、`E.14.02.03.json`、`E.14.02.01.json`、`E.14.03.json`；裁决 `P.09` K274、K276、K278
- 结论：8 项全部符合。`go run ./tools/relay slice m1-exec-agent`（①–⑦ 全仓检查）、`go test -race -count=1 ./engine/exec/... ./engine/ctxasm/... ./tools/depcheck/...` 与 `go run ./tools/ci/deps` 全部通过，允许 squash 合并。

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | G.03.01、K276 / 依赖方向精确放行 | 符合 | `tools/depcheck/rules.yaml` 仅对 `engine/exec/**` 精确放行 `engine/llm/structured`，未放开其他 `llm` 子包；`G0301-T1`–`T4` 全绿，`depcheck` 62 个包零违规。 |
| 2 | E.13.04、K274 ③ / 结构化指针摘要 | 符合 | `engine/ctxasm/fit.go` 的 `PointerText` 跳过空行、裸 `-`、以冒号结尾的容器行与独立括号，取首条有效值生成摘要并同步更新 `exec_packet.golden`；`E1304-T1`–`T5`、`TestPointerStructured/K274`、`TestAssemble/E1302-T1` 全绿。 |
| 3 | E.14.02.03 / Agent 输出解析与校验 | 符合 | `engine/exec/agent/output.go` 调用 `engine/llm/structured` 做类型校验，校验失败向模型反馈错误修正重试，大结果自动转工作区引用；`E140203-T1`–`T3` 通过。 |
| 4 | E.14.02.01、K271 / 工具调用循环与 ws_read | 符合 | `engine/exec/agent/{agent,loop}.go` 实现模型-工具调用循环、最大轮数与最大工具调用次数保护、并发工具按原序回传、错误回传与污染传播；仅在可信上下文包 `Pointers` 为真时注入 `ws_read`；`E140201-T1`/`T2`/`T5` 与 `E1402-T5` 全绿。 |
| 5 | E.14.03、K32、K271 / 上下文装配与子 Agent 摘要 | 符合 | `engine/exec/ctxassembly/assembly.go` 实现可信上下文包装配与 `sidecar` 元数据保留；`engine/exec/agent/summary.go` 实现受限内部 Agent 摘要；`engine/exec/builtin/m1.go` 提供 M1 六项执行器注册入口 `RegisterM1` 且保留原有四项 `Register`；`E1403-T1`–`T4` 全绿。 |
| 6 | G.02.06-R14 / 整片门禁与竞态检测 | 符合 | `go run ./tools/relay slice m1-exec-agent` ①–⑦ 全绿；`-race` 在 `engine/exec/...`、`engine/ctxasm/...`、`tools/depcheck/...` 全部通过；`go run ./tools/ci/deps` 通过。 |
