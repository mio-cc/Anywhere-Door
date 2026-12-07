# m1-api 片内交叉评审记录（部分叶子，片未完成）

- 评审对象：分支 `slice/m1-api`（头 `4bf77b5`）上的 `E.10.08`（K419 修复范围）、`E.01.01`、`B.06.00`、`B.06.01`、`B.04.01`、`B.04.02`，相对 `main` 的已提交改动。
- 评审者：anydoor-frontend（不是实施者），2026-12-06 19:15。只读评审，没有改代码，没有提交，没有推送。
- 注意：评审时 `harness` 工作区有后端实施者**未提交**的改动（`docs/relay/B.06.00.json`、`internal/app/app.go`，未跟踪的 `internal/app/ops/`、`internal/app/runs/`），是 B.06.00 OpsService 的进行中工作。下面的 relay check 是在这个工作区上跑的，① 的越界项来自这些未提交文件，不属于已提交的叶子代码。

## relay check 结果（评审者实跑）

| 叶子 | ① | ② | ③ | ④ | ⑤ | ⑥ | ⑦ | 退出码 |
|---|---|---|---|---|---|---|---|---|
| E.10.08 | 通过 | 通过 | 通过 | 通过 | 5/5 | 不通过（K419 改了依据，代码已对齐，需接受新依据） | 通过 | 1 |
| E.01.01 | 通过 | 通过 | 通过 | 通过 | 4/4 | 通过 | 通过 | 0 |
| B.06.00 | 通过 | 通过 | 通过 | 通过 | 3/4，缺 B0600-T4 | 不通过（与 `relay diff` 结论矛盾，见第 6 行） | 不通过：W10-T14 7538ms、W0801-T13 超 15000ms | 1 |
| B.06.01 | 通过 | 通过 | 通过 | 通过 | 3/3 | 通过 | 不通过：W10-T14 7396ms、W0801-T13 15406ms | 1 |
| B.04.01 | 通过 | 通过 | 通过 | 通过 | 5/5 | 通过 | 通过（这一轮 W10-T14 3613ms） | 0 |
| B.04.02 | 不通过（未提交的 app.go、app/ops/、app/runs/） | 通过 | 通过 | 通过 | 3/4，缺 B0402-T1 | 通过 | 不通过：E0704-T1 并发写 28.5s | 1 |

⑦ 的失败全是负载相关的计时：前端 ESLint 类用例（Q47/K404 同类，本次多了 W0801-T13）和 `E0704-T1`（K407 同类，这次是不开 race 的 build -check 也超时，机器在并行跑多个检查）。这些叶子都没有改 web/ 或 engine/store/。

## 逐条评审

| # | 叶子 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | E.10.08 §4、§5 DemoSource | 符合 | `demo.go` 与 K419 后的接口逐项一致：fake 在首位、`fake/large-model` 默认、其他转发 base、base 为 nil 只有 fake；`E1008-T5` 断言覆盖稳定性和不转发。 |
| 2 | E.10.08 ⑥ | 已处理（R18；原为有疑问，已关闭） | 处理：归属方面，`slice/m1-api` 的 `d60452f`（`feat(E.10.08): 演示模式模型源 DemoSource`）正文写明 `Refs: E.10.08`，并带有 `(cherry picked from commit 22a6cd816446ddf6d2af14369cf538f7f2027707)`；`f6a55ae`（`feat(E.01.01): 演示模式接入 DemoSource 并补 Models/DefaultModel`）只改 `engine/engine.go`、`engine/engine_test.go`，只接入 `fake.NewDemoSource`，E.01.01 是组装，不承担 DemoSource 实现。E.10.08 代码在 m1-api 中的归属和 cherry-pick 来源一致。K419 独立分支 `slice/m1-fake-demo` 已完成 `relay slice m1-fake-demo`，领取记录 state=delivered、head=`b1d58b0`；评审 `docs/relay/E.10.08.review.md` 为符合 9、不符合 0、有疑问 0。依据元数据方面，设计方已核对：`4633879` 和 `1daddcb` 的 E.10.08 文档 blob 相同（`d48f7976267266345876b6acad10f91d1e8155a1`），`1daddcb` 只改 P.09，保留原始 `docs_commit=4633879`。本项不代表已合并 main。原记录：依据在领取后被 K419 改过（新增 T5、原 T5 改名 T6）。代码已按新文档实现，但领取记录还停在旧依据，需实施者执行接受新依据后重跑。E.10.08 的 json 仍是 `merged`/`m0-llm`，演示代码却以 E.01.01 的 stubs 进入本片，归属请设计方确认。 |
| 3 | E.01.01 §5 组装顺序与访问器 | 符合 | `checkDeps` 列出全部缺项；Demo 开关接 `NewDemoSource`；`Models()`、`DefaultModel()` 按 K422。 |
| 4 | E.01.01 §5 第 5 条 Close | 有疑问（未处理，Q65、Q66 阻塞） | 第五次修订（复核边界，只读）：`47e67cf` 已解决 cancel 与 `Unfinished` 快照的先后顺序问题。事件同步写入的证据已补上（见前次修订），不再作为未决点。独立只读核对发现另一处问题（Q66）：并发的 `Manager.Start` 可能在 `Unfinished` 查询之后才提交；运行句柄也可能晚于 `runs.Get` 才登记，于是被跳过、不在等待之列。E.01.01 禁止改 `engine/run`，本叶无法兜底。Q65 仍保留：现有 E01-T4 无法证明 Close 调用时存在活动 run；所用编号与任务包里既有的 E01-T4“两次组装互不影响”定义不符。结论保持有疑问、未处理，Q65 和 Q66 两项阻塞。前次修订（复核 `47e67cf`，只读）：代码方面，`e.cancel()` 已放在 `Unfinished` 查询之前，先停止派发再枚举活动 run，消除了前次指出的取快照到 cancel 之间漏等的问题；随后逐个等 `r.Done()`，上限 `closeWait = 10s`，超时返回带运行 ID 的错误；查询失败时，也先等完已知 run 再返回查询错误。符合任务包 §5 第 5 条（第 642 行）的停派发和等待顺序。事件写入方面，运行事件经 `loop.recordBatch` 的 `Store.Tx` → `obs.Writer.EmitRun` → 同步 `AppendRun` 写入，Manager 在 loop 返回后才 `close(r.done)`，所以 Close 等到 Done 时同步事件写入已经结束，没有需要另外刷新的缓冲；前次“事件刷新未验证”的疑问撤销。仍阻塞的问题（Q65）：①`47e67cf` 没有改 `engine/engine_test.go`，`E01-T4 关闭等在飞运行退出` 只用一个没有输入的 join 节点，run 可能在 Close 前就已结束，没有阻塞执行器，也没有在 Close 前确认 run 仍在飞，不能证明 Close 调用时存在活动 run，因此也不能证明 Close 在等待；②任务包里 E01-T4 是“两次组装互不影响”，新用例借用 E01-T4 编号，语义不匹配。按 Q65 等设计方定测试策略和编号，不标已处理。前次修订（复核 `8dffff2`，只读）：代码方面，`Close` 先从 `Unfinished` 取活动 run，再 `e.cancel()` 停派发，逐个等 `r.Done()`，上限 `closeWait = 10s`，超时返回带运行 ID 的错误；读未完成运行失败时，等完已知 run 后再返回该错误。基本符合任务包第 642 行（前次误写为 636 行）。事件刷新只有注释说明 `obs.Writer` 同步落库，diff 没有验证；取快照到 cancel 之间新启动的 run 不在等待列表里。测试方面，`E01-T4 关闭等在飞运行退出` 只用一个没有输入的 join 节点，run 可能在调用 Close 前就已结束；Close 返回后只检查 `Done` 已关闭，没有阻塞执行器，也没有先确认 run 在 Close 时仍在飞。即使 Close 不等待，该用例也可能通过，所以不能证明 Close 在等待。见 Q65，不标已处理。次修订：任务包 `.relay/tasks/E.01.01.md` 第 636 行要求 Close 停止派发、等待在飞执行到安全点（最多 10 秒）、刷新事件写入；`engine/engine.go:231-234` 只调 `cancel()` 并立即返回，不满足该要求，保留为实施返工项。原记录：`Close` 只调 `cancel()` 后返回 `ctx.Err()`，不等运行管理器的 goroutine 退出；调用方随即关 Store 时可能还有写入在进行。请设计方确认 M1 是否要求等待退出。另外先建一个临时 `boot` 管理器取执行器钩子，没有关闭它，确认它不起后台任务。 |
| 5 | B.06.00 图服务与具名错误（T1–T3） | 符合 | `Normalize` 用 `%w：%w` 保留原错误链，`Is*` 可判断；API 不再 import engine 子包。 |
| 6 | B.06.00 T4 / OpsService | 不符合（已知阻塞）。已处理（复核：anydoor-frontend，2026-12-07） | 复核：`c0200d6` 交付 OpsService 和 `B0600-T4`（`internal/app/ops/ops_test.go:44`），该提交在 `slice/m1-api` HEAD 的历史里；`9437961` 又给 T4 补了 Q62 的 actor 断言；定向 `go test ./internal/app/ops -run TestB0600T4 -count=1` 通过。依据元数据矛盾归领取记录状态（B.06.00.json 仍为 claimed），由设计方处理，不影响本行结论。原记录：`B0600-T4` 和 `internal/app/ops/` 未交付，被 Q55 挡住（签名缺 actor、`gen.OpQuery` 不存在），K428 的范围尚未完成。另：relay check ⑥ 报依据改过，`relay diff B.06.00` 报没改过，两者矛盾，可能是工作区里未提交的 `B.06.00.json` 改了领取依据；请设计方核对。 |
| 7 | B.06.01 增删改、挂图、事件 | 符合 | 读改写和事件追加在同一 `Tx`，提交后才广播；seq 回填正确。 |
| 8 | B.06.01 取下当前图的事件 | 有疑问。已处理（复核：anydoor-frontend，2026-12-07） | 复核 `981fb5a`（只改 `internal/app/session/session_test.go`，在 B.06.01 白名单内）：按 Q64① 推荐，清空当前图由 `session.graph_detached` 表达。B0601 断言 detached 事件的 `graph_id` 等于当前图，随后的 `session.updated` 不带 `active_graph_id`；实现和 schema 都没改。定向 `go test ./internal/app/session -run TestB0601` 通过。剩余项是文档：设计方要在 B.06.01 §5 补一句语义说明，前端 sessionStore 按“detached 的 graph_id 等于当前图就置 null”处理。原记录：`DetachGraph` 清空当前图时发的 `session.updated` 不带 `active_graph_id`，接收方分不清“清空”和“没改”。前端 sessionStore 要能把它应用成 null；请设计方确认事件里怎么表达清空（显式 null 或依赖 `graph_detached`）。 |
| 9 | B.04.01 列表、新建、读取、PATCH、删除、校验 | 符合 | T1、T2、T3、T7 都有成功和失败路径；404/409/422 映射有测试。 |
| 10 | B.04.01 T6 恢复 | 不符合（已知阻塞） | 只测了删除，恢复接口未实现，等存储修复片的 `Restore`（Q49 ①）。relay ⑤ 只认编号，所以显示 5/5，但 T6 实际只完成一半。处理：存储由 E.07.07 交付，产品层由 B.06.00 `GraphService.Restore` 交付，HTTP 路由和端到端断言由 B.04.16 `4d5a50e` 交付（K438/K439）；B.04.16 独立评审 9/9（`3352a3c`）。已处理（复核：anydoor-frontend，2026-12-07） |
| 11 | B.04.01 409 详情 | 有疑问。已处理（复核：anydoor-frontend，2026-12-07；兜底文案转 Q69） | 复核 `a178d7a`（只改 `internal/api/graphs_test.go`，在 B.04.01 白名单内）：过期 base_version 的 PATCH 返回 409，B0401 断言 details 里有 `head`、`missed_ops`、`conflicts`，且 `missed_ops` 非空；实现经 `graph.Normalize` 保留了错误链，不用改。定向 `go test ./internal/api -run TestB0401` 通过。`errors.go` 里 `behind: 若干` 的兜底只在产品层没给详情时才走到，要去掉就得改 `errors.zh.yaml` 模板，属于契约，已转 Q69，不阻塞本行。原记录：冲突时文案变量写死 `behind: 若干`，没有 GraphConflictDetails（head、missed_ops、conflicts）；按 K428 由产品层统一构造，目前缺。 |
| 12 | B.04.01 PATCH 的分支 | 符合 | 修订：B.04.01 任务包接口表中 PATCH 没有 `branch` 参数，只有 GET、validate 有；handler 默认 main 符合当前任务包。原记录：`handleGraphPatch` 固定传空分支（即 main），忽略 `?branch=`；GET、validate 都读 branch。请确认 B.04.15 里 PATCH 是否只作用于 main。 |
| 13 | B.04.02 历史、撤销、重做、撤回（T2、T3、T6） | 符合（部分交付） | 按 Q54 方案 A 提交（`67b8ee9`），三个用例通过；actor 取自鉴权，请求体带 actor 被严格解码拒绝。 |
| 14 | B.04.02 T1 提交与 Op 错误映射 | 不符合（已知阻塞）。已处理（复核：anydoor-frontend，2026-12-07） | 复核 `7de7550`（在 HEAD 历史里）：POST ops、历史、撤销、重做、撤回都改调 `App.Ops`；`errors.go` 追加了 node_locked、estopped、forbidden、bad_request 的判断；空撤销返回 200 空 applied；`ops_test.go` 不再 import `engine/op`；`B0402-T1` 在 `internal/api/ops_test.go:94`。423 只在 writeError 层验证，因为 M3 之前没有急停注入入口，与提交说明一致。定向 `go test ./internal/api -run TestB0402` 通过。原记录：POST ops、node_locked/estopped 的判断函数、“无可撤销返回 200 空 applied”都等 OpsService（K428/Q55）；历史仍直接读 `Engine().Store()`；`ops_test.go` 直接 import `engine/op`（Q54 暂时接受）。 |
| 15 | B.04.02 T6 断言强度 | 已处理（R18；原为有疑问，已由 `1f3b377` 处理） | 处理：`1f3b377` 只改 `internal/api/ops_test.go`（新增 6 行、删除 7 行）。local 撤销 other 的 Op 时改为无条件 `wantStatus(t, rec, http.StatusOK, …)`，解析 `gen.OpsApplied` 后 `undoOut.Applied == nil \|\| len(undoOut.Applied) != 0` 就报错，即必须是 200 且 applied 为非 nil 空数组；后面 `g.history` 的历史未撤销断言保留不变。依据：任务包 `.relay/tasks/B.04.02.md` 第 1638 行 `/undo` 返回 `OpsApplied`，第 936–938 行 `applied` 为必填数组，第 1443 行无可撤销返回 200 加空数组（`E.05.02` §7）。父方在该提交上串行执行 `go run ./tools/relay check B.04.02` exit=0，①–⑦ 全过，⑤ 覆盖 4/4；golangci-lint 0 issues，depcheck、quirkscheck、typenamecheck 通过，web lint 0 errors、27 warnings，Go 全仓、Vitest 87 个文件 293 条、TZ 8 个文件 17 条测试通过（父方执行，评审者没有复现）。原记录：“local 撤销动不了 other 的 Op”只在返回 200 时检查 applied；现在没有可撤销会返回错误，这段断言实际不执行。OpsService 到位后应改成必须 200 且 applied 为空。 |
| 16 | B.04.02 历史的 actor 过滤 | 有疑问。已处理（复核：anydoor-frontend，2026-12-07） | 复核 `9437961`（`internal/app/ops/ops.go`、`ops_test.go`，在 B.06.00 白名单内）：`actor` 只接受 `kind:id`，只传 id、kind 为空或 id 为空都返回 ErrBadRequest；匹配时 kind 和 id 都要相等，不比较 instance_id。B0600-T4 断言 `local` 被拒、`user:local` 查到自己提交的条数、`agent:local` 不混入。复核 `2a42afa`（只改 `internal/api/ops_test.go`）：用 `limit=1` 顺着 `next_cursor` 翻页，断言每页至多 1 条、不重复、游标不停滞、总数和顺序与完整历史一致。cursor 仍是版本号的十进制字符串，对外不透明，契约不改。定向测试通过。小注：新翻页子测试和既有“撤销只撤自己的”都以 `B0402-T2` 开头，relay ⑤ 只认编号，不影响结果；如果要区分，可改成 `B0402-T2/翻页` 写法（建议，不阻塞）。剩余项是文档：设计方在 B.04.02 §4 补一句 actor 格式和 cursor 不透明的说明。原记录：`actor=` 同时接受 `kind:id` 和裸 `id`，不同 kind 同 id 会混在一起；任务包未规定 actor 的格式。cursor 方面（修订，原“版本内多条 Op 时可能截断”的断言已删除）：已核对 `engine/store/memstore/graphs.go:55-75` 与 `engine/store/sqlite/graphs.go:59-62` 的 Range 都是 `after < version <= upTo`，`engine/op/pipeline.go:487,534` 在批量提交中为每条 Op 分配递增版本，因此目前没有正常 pipeline 路径同版本截断的证据。仍待设计方确定：外部 cursor 应是版本号还是不透明游标；actor 的匹配规则及相关测试是否需要由设计补充。迁到 OpsService.History 时请按 B.04.15 定义处理。 |

统计（2026-12-07 复核 Q62/Q64 后更新）：共 16 行，原始结论为符合 7 行、不符合 3 行、有疑问 6 行（含已关闭的 #2、#15）。已处理 7 行：#2、#6、#8、#11、#14、#15、#16。仍未决 2 行：#4 有疑问（Q65、Q66），#10 不符合（Q63 Restore）。#11 的“若干”兜底文案转 Q69，不计为未决行。上一轮统计的说明保留如下：（第 15 项原为有疑问，已按 R18 由 `1f3b377` 处理；第 2 项原为有疑问，已按 R18 关闭；第 4 项曾改为不符合（已知缺陷），复核 `8dffff2` 后改为有疑问（未处理，Q65）：代码基本符合，测试证明不了等待；第 12 项改为符合）。

## 需要设计方决定

1. ⑦ 的计时失败（W10-T14、W0801-T13、E0704-T1）是否按 K404/K407 口径放行；W0801-T13 是新出现的同类项。
2. 第 4 行两项阻塞：Q65，E01-T4 的测试策略（要证明 Close 调用时有活动运行）和用例编号（现用编号与既有“两次组装互不影响”不符）；Q66，并发 `Manager.Start` 在 `Unfinished` 查询后提交或句柄登记晚于 `runs.Get` 而被漏等，修复要改 `engine/run`，超出 E.01.01 白名单，请定修复归属。第 8、11、16 行已按 Q62/Q64 处理，只剩文档补句（B.06.01 §5、B.04.02 §4）和 Q69。
3. 仍未完成：B.04.01 T6 Restore（Q63）；其余未决语义与 History（Q62 等）。补完以前本片不能进入 `relay slice`。（B.06.00 与 B.04.02 T1/T6 已交付，单叶 relay check 通过。）

---

## 第二轮复核（HEAD 153bafc）

### 旧轮次处理（均无门禁结论）

- rev2、rev2b：和其他检查并行跑，机器有负载，结果不可比。**无门禁结论**，不采纳其结果，也不和本轮拼接。
- rev2c：第一次运行在等待阶段异常退出（退出码 4294967295 / -1），六条检查均未开始。记为“**等待阶段异常退出，无门禁结论**”，不采纳其任何结果。

### 门禁轮 rev2d（串行，单条上限 10 分钟）

证据：`.relay/review/m1-api-rev2d/exit_codes.txt`，各叶子 `check_<叶子>.log`、`exit_<叶子>.txt`。开跑前确认本机没有其他 relay check、build -check、go test 进程（`remaining=0 waited_until=00:01:42`）；`runner.err` 为空。

| 叶子 | 起止 | 原始退出码 | 结论 |
|---|---|---|---|
| E.10.08 | 00:01:42–00:05:38 | 1 | 只有⑥不过，原因是领取后依据改过（K419）；其余项通过，日志已核 |
| E.01.01 | 00:05:38–00:09:20 | 0 | 通过 |
| B.06.00 | 00:09:20–00:13:01 | 0 | 通过 |
| B.06.01 | 00:13:01–00:16:40 | 0 | 通过 |
| B.04.01 | 00:16:40–00:20:25 | 0 | 通过 |
| B.04.02 | 00:20:25–00:24:05 | 1 | ⑦通过；①为误报 |

以上为 rev2d 原始结果，下面的后续复跑不覆盖它。

### 后续单独复跑：B.04.02（不属于 rev2d）

- rev2d 之后，设计方按 K430 把四个 B.06.00 文件登记进 B.04.02 的 stubs，并把 `m1-canvas-core.review.md` 移到 `harness-web`。
- 在同一工作树单独复跑 `go run ./tools/relay check B.04.02`：原始退出码 0；①–⑦全部通过，⑤ 4/4，build-check 通过。
- 这是一次单独复跑，结果另记，不改写上表中 B.04.02 的 rev2d 原始退出码 1。

### 未决事项

- **Q56**：已按 K431（2026-12-07）关闭。设计依据已提交到设计仓库，新依据 commit `99cb1ce`：B.06.00 补了 RunService §5 行为与 B0600-T5，B.04.03 只做 HTTP 适配。B.06.00 领取记录正在 `resume --accept-docs`。**RunService 实现和 T5 尚未完成；实施提交后由前端线独立评审。**
- E.10.08 的⑥（K419 改据）还需设计方处理。
- 本轮复核**不构成可以合并的结论**。

---

## 第三轮复核：B.06.00 RunService（K431/K432，HEAD 625a6a4）

评审者：anydoor-frontend。依据：任务包 `.relay/tasks/B.06.00.md` 第 717–720 行（§5 第 4 条）、第 743 行（B0600-T5），docs_commit `37b2b97`。被评审提交：`7dcde6d`、`1e0fe3f`、`d67a4b5`、`336c477`（记录 `625a6a4`）。改动只在 `internal/app/runs/`（runs.go、runs_test.go、control_internal_test.go）。

领取记录：`docs/relay/B.06.00.json` 为 `state=claimed`、`docs_commit=37b2b97`、没有 `head` 字段（已清空），base `9e2d8f5`，重开范围覆盖这次返工。

评审者实跑：`go test -count=1 ./internal/app/...`，原始退出码 0，6 个包都 ok（app 1.235s、assets 1.247s、graph 0.889s、ops 0.921s、runs 1.161s、session 1.298s）；日志在 `.relay/frontend_review_app_test_0300.log`。按指示没有跑 relay check 和 build，也没有和 lint 并发。

| # | 核对项 | 结论 | 证据 |
|---|---|---|---|
| K1 | Start 拒权：不建运行、不写事件 | 符合 | `runs.go:196-199` 在调用 `Engine.Runs().Start` 之前先用 authorize 判 run.start；`runs_test.go:193-203` 断言拒绝后同一张图的运行数不变。因为没有建运行，也就没有 run.created |
| K2 | 控制完成竞态 | 符合 | `runs.go:305-313` 在 Done 检查之后，把控制错误交给 controlErr 归一；`control_internal_test.go:61-88` 用假 controller 覆盖 pause/resume/cancel 三条路径下控制器已关闭、句柄已摘除两种情况都归 ErrRunState，ErrCancelReason 归 ErrBadRequest，调用方 ctx 取消时原样返回，原错误链都保留 |
| K3 | Nodes.seq 与投影一致 | 符合 | `runs.go:351` 的 Seq 取 RunMeta.LastSeq；`runs_test.go:379` 断言它等于 AppendRun 返回的 last；按 exec_key 排序；scope 只匹配完整路径段；scope 与 node_id 同时给时取交集；空结果是 `[]`（第 395-399 行） |
| K4 | ExecKey 隔离：跨 attempt、跨 Scopes、Path 改名 | 符合 | `runs.go:416` 按 `obs.ExecKey(*ev.Loc) == row.ExecKey` 筛选。夹具在第 324 行先断言 locAScoped 的键与 kA 不同、locARenamed 的键与 kA 相同；kA 详情不含 Scopes 的 500 和 attempt 3 的 700，改名那条 12 计入（第 420-425 行）；kA2 详情的费用是 700（第 430-433 行） |
| K5 | 费用非零、不叠加投影 | 符合 | `runs.go:457` 只累加筛选后的 llm.call；夹具里投影 CostMicros=1000，断言结果为 42 = 30 + 12 |
| K6 | 正例夹具合法 | 符合 | WsRef 写成 `ws://sha256:<64 hex>`（第 97 行）；执行键由 obs.ExecKey 生成；strategy 取 native_schema、text、tool_call、text_repair，都是 schema enum 里的值；usage 是 `{in,out,cached}` |
| K7 | 授权空页游标遍历 | 符合 | `runs.go:247-256` 先过滤不可读项，next_cursor 原样沿用原始页的游标；`runs_test.go:261-310` 用 limit=1 顺游标翻页，断言出现带游标的空页，并且没有重复、漏项、停滞，也不返回不可读运行 |
| K8 | 损坏事件的解码错误带上下文 | 已处理（复核：anydoor-frontend，2026-12-07） | 原问题：`runs_test.go:474-478` 把断言放在 `AppendRun` 成功的分支里，条件执行。修复提交 `dc07825`：AppendRun 失败时 `t.Fatalf` 报测试前提不成立；成功时断言 NodeDetail 错误含 `seq=<AppendRun 返回的实际 seq>` 和 `gen.EvLLMCall`，断言无条件执行。复核实跑 `go test -count=1 ./internal/app/...`，原始退出码 0，6 个包 ok；日志 `C:\Users\Administrator\Desktop\review-logs\k8_go_test_internal_app.log` |
| K9 | current_path 排序 | 符合 | 在 rows 已按 exec_key 排序的基础上过滤 running/waiting；第 372-374 行断言顺序为 root/a2、root/b/c |

统计：符合 8 行，有疑问 0 行（K8 原为有疑问，已由 `dc07825` 处理），不符合 0 行。

### 旧行按 G.02.06-R18 更新

- #6（B.06.00 T4 / OpsService）：**已处理**。证据：`internal/app/ops/ops.go`、`ops_test.go` 已在分支上（`git diff --stat 9e2d8f5..625a6a4`），本轮 `internal/app/ops` 测试 ok。⑥ 与 relay diff 的矛盾要以 K432 新依据下的整片 ⑦ 为准，本轮没有重跑。
- #14（B.04.02 T1 与 Op 错误映射）：**已处理**。证据：`7de7550` 补了 POST ops 和 B0402-T1；K430 之后单独复跑 B.04.02 relay check 退出码 0，⑤ 4/4（见第二轮记录）。本轮没有重读 internal/api 的代码。
- #15（B.04.02 T6 断言强度）：**未确认已处理**，本轮没有核对 `ops_test.go`，保持“有疑问”。

### 残留问题

- K8：已处理（复核：anydoor-frontend，2026-12-07），见上表，修复提交 `dc07825`。
- 本叶 relay check 和整片 ⑦ 还没有在 K432 依据下重跑。
- 第 2、4、8、10、11、12、16 行和 E.10.08 ⑥ 仍未决。B.04.01 T6 的恢复部分仍缺。
- 本轮复核**不构成整片可以合并的结论**。

---

## 第四轮复核：B.06.00 测试条件化简（QF1001，提交 c8de19a）

评审者：anydoor-frontend（独立评审，2026-12-07）。被评审提交：`c8de19a` fix(B.06.00): 按 De Morgan 化简运行测试中的条件以消除 QF1001。改动范围：`git show --stat c8de19a` 显示只有 `internal/app/runs/runs_test.go` 一个文件，1 insertion、1 deletion（第 324 行附近，TestB0600T5 的夹具前提检查），没有改实施代码。

| # | 核对项 | 结论 | 证据 |
|---|---|---|---|
| K10 | QF1001 化简与原条件等价 | 已处理（复核：anydoor-frontend，2026-12-07） | 原条件 `!(kA < kA2 && kA2 < kB)`，按 De Morgan 等于 `!(kA < kA2) \|\| !(kA2 < kB)`。执行键是 Go 字符串，按字典序比较，是全序，所以 `!(a < b)` ⇔ `a >= b`，新条件 `kA >= kA2 \|\| kA2 >= kB` 逐值相同。前两个析取项（`kA == obs.ExecKey(locAScoped)`、`kA != obs.ExecKey(locARenamed)`）没动，短路顺序不变 |
| K11 | 预期顺序断言仍然覆盖 | 符合 | 只有 kA < kA2 < kB 严格递增时才不触发 `t.Fatalf`，断言强度和化简前一样，没有放宽 |

验证证据：评审者只读了 diff，没有重跑测试或 relay（按指示）。父方在最新提交上串行跑了正式门禁，结果 exit=0：relay ①–⑦ 都通过，⑤ 5/5；golangci-lint 0 issues；depcheck、quirkscheck、typenamecheck 通过；Go 测试全过；web lint 0 errors、27 warnings，Prettier 通过；web 主套件 87 个文件、293 条测试通过，TZ 套件 8 个文件、17 条通过；生成物改动 0。以上数字转述自父方，评审者没有复现。

残留：第三轮“残留问题”里的未决项（第 2、4、8、10、11、12、16 行，E.10.08 ⑥，B.04.01 T6 恢复，#15）本轮没有核对，仍未决。**本轮复核只关闭 QF1001 这一项，不构成整片可以合并的结论。**

---

## 第五轮复核（片级，2026-12-07 20:07）

评审者：anydoor-frontend（只读，没有改代码）。分支 `slice/m1-api`，HEAD `68dad39`，工作区没有改动。

**结论：不通过，本片还不能进入 `relay slice`。**

| # | 核对项 | 结论 | 证据 |
|---|---|---|---|
| S1 | E.16.08 交付状态 | 不符合 | RELAY.md 最新一条是复评通过，但 `docs/relay/E.16.08.json` 仍为 `claimed`、`head=None`，没有交付记录；关闭错误名还在等 Q78 答复（Q75/Q77 与 K436 有冲突）。处理：`E.16.08.json` 已为 delivered（head `c57cfb1`，依据 `baf0c2e`/K437），叶评审 9/9，按 Q77 导出 `ErrShuttingDown`。已处理（复核：anydoor-frontend，2026-12-07） |
| S2 | 第 10 行 B.04.01 T6 恢复 | 不符合 | `9219f6a` 已按 K434 在服务层加了 `GraphService.Restore`，但 HTTP `/restore` 接口还没实现，`internal/api/graphs.go:4` 的注释也没更新。处理：同第 10 行，由 B.04.16 `4d5a50e` 关闭。已处理（复核：anydoor-frontend，2026-12-07） |
| S3 | 领取提交越界 | 有疑问 | `e6e8d23`、`0f4773d`、`10418d9`、`510c919` 这四个领取提交改了别的叶子的 JSON，还没有按 K430 先例登记进 stubs。处理：K441 裁决这些改动是 relay 领取流程写入的接力元数据，不是叶子产品文件越界；按现状放行，不补 stubs。已处理（复核：设计方代表，2026-12-07） |
| S4 | 第 4 行（Q65） | 未决 | 要等 E.16.08 交付后才能关闭 |
| S5 | Q69 兜底文案、E.10.08 ⑥（K419） | 未决 | 设计方还没答复 |

验证：本轮没有重跑 relay 和测试，结论只来自记录和 git 状态的核对。

---

## 第六轮复核（片级最终，2026-12-07 23:40）

评审者：anydoor-frontend（只读，没有改代码、测试、工具、领取 JSON 和设计仓库）。分支 `slice/m1-api`，HEAD `44a906e`，工作区干净。

**结论：代码和门禁通过；K441 已处理 S3，本片通过片级评审，可以进入合并前 gates。**

### 整片门禁

`go run ./tools/relay slice m1-api`（完整）EXIT=0。⑤ 覆盖：E.01.01 4/4、B.06.00 5/5、B.06.01 3/3、B.04.01 5/5、B.04.02 4/4、E.16.08 3/3、B.04.16 2/2、W.12.01 0/0。生成物改动 0；golangci-lint、depcheck、quirkscheck、typenamecheck 通过；Go 全仓测试通过；web lint 0 errors / 27 warnings；TZ=Asia/Shanghai 87 个文件 293 个测试、TZ=America/New_York 8 个文件 17 个测试通过；lint-heavy 的四个 ESLint 测试通过；build -check 通过。relay 已把 B.04.16（head `c125484`）、W.12.01（head `c2837b6`）写为 delivered。以上数字转述自协调方的正式运行，评审者没有复现，也没有找到原始日志文件。上一轮 `c125484` 的 EXIT=1（⑦ 四个 ESLint 测试超时，Q81）已由 W.12.01 修复取代。

| # | 核对项 | 结论 | 证据 |
|---|---|---|---|
| S1 | E.16.08 交付 | 符合 | delivered，依据 K437，叶评审 9/9；本轮 slice ⑤ 3/3。Q78 已按 K441 正式确认 Q77 口径：导出 `run.ErrShuttingDown`，产品层后续归一为现有 `app.ErrRunState` / HTTP `run_state`。已处理（复核：anydoor-frontend，2026-12-07） |
| S2 | 第 10 行 B.04.01 T6 恢复 | 符合 | B.04.16 `4d5a50e` 交付 HTTP restore，评审 9/9（`3352a3c`），slice ⑤ 2/2；B.04.01（`744bcb7`）、B.04.02（`e7aa20d`）已接受 `74f851e`，⑥ 通过。已处理（复核：anydoor-frontend，2026-12-07） |
| S3 | 四个领取提交跨叶改 JSON | 有疑问 | `e6e8d23` 改 B.06.00.json、`0f4773d` 改 E.01.01.json、`10418d9` 改 B.06.01.json、`510c919` 改 B.04.01.json，都没有登记进本叶 stubs；K430 只覆盖 B.04.02 的 B.06.00 前置服务文件；Q79 ② 设计方答复为空。处理：K441 裁决这些改动是 relay 领取流程写入的接力元数据，不是叶子产品文件越界；按现状放行，不补 stubs。已处理（复核：设计方代表，2026-12-07） |
| S4 | 第 4 行 Q65、Q66 | 符合 | K434：Close 调 `Runs().Shutdown`，等待测试和并发测试归 E.16.08；`engine/engine.go:241` 调用 `e.runs.Shutdown(wctx)`；E1608-T1、T3 评审符合。已处理（复核：anydoor-frontend，2026-12-07） |
| S5 | Q69、E.10.08 ⑥（K419） | 符合 | Q69 按 K434 保留“若干”兜底；E.10.08 ⑥ 已在第 2 行按 R18 关闭（文档 blob 相同）。#8、#16 的文档补句已落在 B.06.01 §5、B.04.02 §4。已处理（复核：anydoor-frontend，2026-12-07） |
| S6 | W.12.01 ESLint 测试降峰 | 符合（引用他方评审） | 本叶实施者是 anydoor-frontend，片级评审者不给自己的实施下结论；引用 anydoor-backend 的独立评审 `c2837b6`（docs/relay/W.12.01.review.md），9 行全部符合；本轮 slice 中四个文件通过，未再超时 |

统计：6 行，符合 6 行（S6 引用他方评审），有疑问 0 行，不符合 0 行。W10-T14 的计时问题（K435/Q71）在本轮 slice 中没有复现，只记本次通过，不写成稳定。

### 需要设计方决定

无。K441 已关闭 S3/Q79②，Q78 也已正式收口。片级代码、门禁和交叉评审均通过，可进入合并前 gates。
