# B.06.07 运行控制测试确定性 · 交叉评审

- 范围：`88b4f6a..485ba21`（测试修复 485ba21；829794f 只登记文档），HEAD 829794f
- 依据：任务包 `.relay/tasks/B.06.07.md`（设计仓库 b31ba23）§2、§4、§5 与实施卡
- 评审者：anydoor-frontend（未参与本叶实施）。只读 git diff 和任务包，没跑测试和门禁：父方正在串行跑 O.02 gates，原始门禁结果由父方补
- 结论：14 行，符合 14 / 不符合 0 / 有疑问 0

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 白名单 | 符合 | `git diff --stat 7731070..485ba21`：代码只有 `internal/app/runs/runs_test.go`（+106/−43），另有 relay 登记 `RELAY.md`（+11）和 `docs/relay/B.06.07.json`（+26）；`485ba21..829794f` 只有 `RELAY.md`（+11） |
| 2 | 不许碰 | 符合 | runs.go、control_internal_test.go、app.go、internal/api/、engine/、schema/、gen/、tools/、go.mod、go.sum 都没有改动 |
| 3 | §4-1 公开接口注册，早于任何 Start | 符合 | installBlockNode 先用 `Engine().Registry().Install` 装独立包 b0600-t5-fixture 的扩展 NodeDef，再用 `Engine().Executors()` 注册执行器。它在 TestB0600T5 里最先调用（早于 Graphs().Create 和任何 Start）。没写 schema 文件，没覆盖内置节点，没加生产接口 |
| 4 | §4-2 entered 通道阻塞 | 符合 | blockExec.Run 用 sync.Once 关闭 entered，然后只在 `<-rc.Done()` 之后返回 rc.Err()。测试在 Start 后用 select 等 entered，10 秒超时只用来防止卡死，没有 time.Sleep |
| 5 | §4-3 节点 ID 与参数、图变量在外层 | 符合 | 节点 ID 仍是 ulid(900)，类型改为 NodeTypeRef(blockKind)，参数为空。g、res 在外层声明，后面的 Start 校验、拒绝和列表测试照常使用 |
| 6 | §4-4 Pause→Resume→Cancel 有序 | 符合 | Pause/Resume 改用有序切片遍历，不再用 map，之后是缺 actor 校验和 Cancel，顺序固定 |
| 7 | §4-4 原 Cleanup 有效 | 符合 | openApp 没有改动，它在 Cleanup 里先取消活动运行、等 Done，再关闭 App/Store，这一机制原样复用。超时值没有改 |
| 8 | §4-5 嵌套用例编号 | 符合 | 外层 TestB0600T5 和 `B0600-T5 RunService 行为与错误出口` 保留，活动控制段嵌套 `t.Run("B0607-T1 活动运行控制确定性", …)`，整套流程没有复制成两遍 |
| 9 | 原 T5 断言保留：Start | 符合 | Start 成功、RunID 非空、GraphVersion==head、持久化 Branch=main/StartedBy/Status 非空、活动句柄存在，这些断言逐条都在 |
| 10 | 原 T5 断言保留：控制 | 符合 | pause/resume 成功且返回的 ID 一致、缺 actor 返回 ErrBadRequest、cancel 成功（Fatalf）、Done 在 10 秒内关闭、持久化状态为 cancelled，逐条都在 |
| 11 | 终态三项控制 | 符合 | 终态下 pause/resume/cancel 仍从 map 遍历，但每项都独立断言 ErrRunState，与顺序无关，不构成不确定性 |
| 12 | §5 其余覆盖 | 符合 | hunk 之后的 graph_id/version/query 校验、授权、列表、Get、Nodes、NodeDetail 等代码都在 diff 之外，没有改动 |
| 13 | 禁止事项 | 符合 | 没有删除、skip 或放宽断言，超时没改，没加依赖（新 import 都是仓库已有的 exec/graph/schema 和标准库 sync） |
| 14 | 用例编号 | 符合 | B0607-T1 写在子测试名开头，符合 G.05.04-R2 |

## 非阻塞观察
- B0607-T1 子测试 Fatal 时，外层其余断言会继续使用 g；运行由 openApp 的 Cleanup 兜底取消，不影响结论。

## 门禁原始结果
（父方串行运行，main 基线 7731070；评审者只转录，没有自己运行）
- O.02 gates：summary 01–07、11–13 全部 EXIT=0；08–10 因 FRONT=0 不适用，整体 EXIT=0。
- 01 `go run ./tools/relay slice m1-run-control-test`：EXIT=0，⑤ 覆盖 1/1，relay 自动标记 delivered、head 829794f。
- Linux/Darwin vet、deps、govulncheck、pnpm audit、gitleaks、cover 报告以及 engine/run 覆盖率在 summary 里全部为 0（EXIT=0）。
- web build/preview/smoke：本叶没有前端相关改动，不适用。
- 局部检查（实施者）：`go test -race -count=20 -run TestB0600T5$ ./internal/app/runs` RACE_EXIT=0，原始输出 `.relay/B.06.07-race20.log`；整包 PKG_EXIT=0，原始输出 `.relay/B.06.07-pkg.log`；gofmt/vet/lint 均为 0（0 issues）。

## 实施者处理
- 本次评审没有“不符合”和“有疑问”，无需返工。
- 原 T5 断言逐条保留，只把活动运行夹具换成公开接口注册的通道阻塞执行器，并固定 Pause→Resume→Cancel 的顺序；超时、编号和其余覆盖都没有改。
- 非阻塞观察：子测试 Fatal 时由 openApp 的 Cleanup 兜底取消运行，维持现状。
- 结论仍是 14 符合 / 0 不符合 / 0 有疑问。
