# 评审 · m1-exec-core（第 ⑥a 片）

- 评审者：Gemini（对照 `sj/项目树_v0.5` 设计提交 `b0b4ed0` 与五份实施卡逐项复核） · 2026-12-04
- 依据：设计仓库 main（`b0b4ed0`）；五份领取记录 `docs/relay/E.14.15.json`、`E.14.01.json`、`E.14.04.json`、`E.14.08.json`、`E.14.06.json`；裁决 `P.09` K276、K277
- 结论：12 项全部符合。`go run ./tools/relay slice m1-exec-core`（含 ①–⑦ 全仓检查）、`go test -race -count=1 ./engine/exec/...`、`go run ./tools/ci/deps` 全部通过，允许 squash 合并。

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | E.01、K276、K277 / 依赖方向与注册拆分 | 符合 | `engine/exec` 核心契约与注册表不引入具体执行器，无导入环；`engine/exec/builtin` 独立子包装配 `resource`、`tool`、`branch`、`join` 四项（`engine/exec/builtin/register.go:12-19`）。`tools/depcheck` 检查 60 个包零违规。 |
| 2 | E.14.15 §4、§5 / Executor、RunCtx 与能力隔离 | 符合 | `Executor`、`Caps`、`Cacheable`、`EarlyReady` 签名与实施卡一致（`engine/exec/executor.go:11-28`）；`Registry.Register` 与 `Bind` 分别限制仅 `Agent` 可声明并调用 `Model` 能力（`registry.go:35-37`、`runctx.go:42-61`），非授权或未声明能力返回 `FailureClassAuthDenied`。 |
| 3 | E.14.15 §5 / 有序输入、引用保留与测试替身 | 符合 | `Inputs` 按快照顺序传递并保留 `Ref`、`Taint` 及 `inherit` 元数据；`engine/exec/exectest/context.go` 提供无调度器测试替身；9/9 用例（`E1415-T1`–`T7`、`E0301-T11`、`E01-T3`）全部通过。 |
| 4 | E.14.01 §5 / 资源节点 5 类 kind 与密钥隔离 | 符合 | `engine/exec/resource/resource.go` 支持模型、提示词、角色卡、列表、常量 5 类 `kind` 解析与 `{{var}}` 插值，密钥不进输出；`E1401-T1`/`T3`/`T4`/`T5` 全部通过，`E1401-T2` 按 K277 归 ⑥c 验收。 |
| 5 | E.14.04 §5 / 工具节点两用模式与限流 | 符合 | `engine/exec/tool/tool.go` 实现端口输出工具句柄与直接调用两种模式，速率限制不降档、参数合并与校验、结果类型转换及 `CacheKey`；未注册 `builtin:search` 按 K277 明确报错而非以 `ws_read` 冒充；`E1404-T1`–`T6`（6/6）通过。 |
| 6 | E.14.08 §5 / 分支节点表达式与沙箱 | 符合 | `engine/exec/branch/branch.go` 使用 `expr-lang/expr` 求值，强制布尔结果、禁用危险函数调用并做双向路由；`E1408-T1`、`E1408-T3` 通过，`E1408-T2` 归 ⑥c 验收。 |
| 7 | E.14.06 §5、K277 ② / 汇合等待策略与 dict 边界 | 符合 | `engine/exec/join/join.go` 实现 `all` / `any` / `count` / `quorum` 四种等待策略与 `EarlyReady`；`shape=dict` 在编辑态兼容、M1 冻结运行预检时明确拒绝（`E1406-T3`）；`E1406-T1`/`T3`/`T4` 通过，`E1406-T2` 归 ⑥c 验收。 |
| 8 | G.02.06-R14、K277 / 整片门禁与竞态检测 | 符合 | `go run ./tools/relay slice m1-exec-core` ①–⑦ 全绿（含 Go 全仓测试、golangci-lint 0 issues、depcheck、quirkscheck、typenamecheck、前端 lint 与双时区 Vitest）；`CGO_ENABLED=1 CC=gcc go test -race -count=1 ./engine/exec/...` 7 个包全部通过；`go run ./tools/ci/deps` 通过。 |
