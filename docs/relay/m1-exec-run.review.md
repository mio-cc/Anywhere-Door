# 评审记录 · 片 m1-exec-run（E.16.01、E.16.06）

- 评审者：anydoor-frontend（非实施者，验证者兼评审者，G.02.06-R17 / R18）
- 依据：设计仓库提交 3499360；代码分支 slice/m1-exec-run，头 2a310e3（从 main 的 a28f851 切出）；裁决 P.09 §2 K279–K286、K294、K297、K299、K400、K401
- 验证输出（输出重定向到文件，退出码单独查看）：
  - `go run ./tools/relay slice m1-exec-run`：退出码 0，耗时 275s；E.16.01 ①–⑥ 通过（⑤ 13/13），E.16.06 ①–⑥ 通过（⑤ 4/4，goleak 在 allow.txt 里），⑦ build -check 通过（web lint 0 error，25 条前端旧 warning）
  - `go test -count=1 -race ./engine/run/...`：退出码 0，耗时 29s；`ok  github.com/mio-cc/anywhere-door/engine/run  23.852s`，无 DATA RACE
  - `go vet ./engine/run/...`：退出码 0，无输出
  - `golangci-lint run ./engine/run/...`（2.15.0，与 tools/versions.txt 一致）：退出码 0，0 issues
  - `go test -count=1 -cover ./engine/run/...`：退出码 0，耗时 6s；coverage 84.4%（门槛 Q.01-R5 80%）

### 复核（头 87e6e8f）
- 依据：设计仓库提交 e0ca89f（P.09 K402；E.16.01 §5 第 6 条、实施卡 E1601-T10）
- `go test -count=1 -race -run TestE1601_T10 ./engine/run/...`（`-run E1601-T10` 匹配不到，Go 子测试名里空格转为 `_`，改用顶层函数名）：退出码 0；三个子用例（两次调用后完成、取消保留累计、无模型调用）都运行，`--- PASS: TestE1601_T10_用量汇总 (2.02s)`，`ok  github.com/mio-cc/anywhere-door/engine/run  3.297s`，无 DATA RACE
- `go test -count=1 -race ./engine/run/...`：退出码 0，耗时 34s；`ok  github.com/mio-cc/anywhere-door/engine/run  29.531s`，无 DATA RACE
- `go vet ./engine/run/...`：退出码 0，无输出
- `golangci-lint run ./engine/run/...`：退出码 0，0 issues
- `go test -count=1 -cover ./engine/run/...`：退出码 0，耗时 32s；coverage 84.8%（门槛 80%）

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | E.16.01 实施卡 / 测试用例编号（13 项） | 符合 | T1–T5、T9、E1401-T2、E1403-T1/T2/T4、E1406-T2（唤醒、次序、超时）、E1408-T2、E0901-T3 都在 `func Test…(` 或 `t.Run("…")` 开头；断言核对状态、事件和输出，不是只断言无错 |
| 2 | E.16.01 §5 第 1 条 启动顺序与冻结预检 | 符合 | start.go：authz.Check(ActRunStart) → FreezeSnapshot（校验、预检）→ run.created → AcquireLease；预检拒绝不建 run（E1601-T3 三个场景） |
| 3 | E.16.01 §5 K286 queued 时机 | 符合 | loop.go:171 Judge=Ready 写 queued(cause ready)；:188 通过 acquire 后才写 running；粗过滤失败留在 rest，不回 idle（TestE1601_K286_粗过滤停在queued） |
| 4 | E.16.01 §5 第 3、4 条 调度循环、完成判定 | 符合 | 单写者循环；failed 时 cancelRest(upstream_failed)，paused→failed 有保护；结果迟到经 control.accept 丢弃 |
| 5 | E.16.01 §5 第 5 条 暂停与继续 | 符合 | syncPause 写 run.status paused/running；暂停超时 24h 经 manager.go 定时器 cancelRoot(timeout)（E1601-T2 三个子用例） |
| 6 | E.16.01 §5 第 6 条 结束时 run.status 带用量汇总 | 有疑问 | loop.go:487 runState 只写 From/To/Cause，终态不写 C.06.02 的 `cost?`；4c38669 接力记录写过"未做：run.status 终态用量汇总"，之后没有补，13 项用例也都不检查。请实施者确认是 M1 有意不做（需登记）还是漏做。复核：K402 裁定属 M1 漏做；87e6e8f 中 loop.go recordBatch 在写 llm.call 的同一事务里调 tx.Runs().AddUsage，提交成功后才累加内存 usage；只有终态 run.status 带 cost `{tokens: in+out, cost_micros}`，tokens 不含 cached；E1601-T10 三个子用例断言终态 cost、RunMeta.usage/cost_micros 及中间状态不带 cost，均为真实断言。代码改动只在 loop.go、run_test.go（另有 E.16.01/E.16.06.json 仅更新依据 docs_commit 与 hash，state/base/head/stubs 未变）。注：用例中 llm.call 由测试经 l.record 写入，M1 生产路径尚未注入 LLM（RELAY.md 已说明）。已处理（复核：anydoor-frontend，2026-12-05） |
| 7 | E.16.01 §5 K265 投影、重放、视图快照 | 符合 | projection.go 重放与内存投影逐节点对照（E0901-T3）；views.go viewInterval=2s、viewStride=200，终态必存 |
| 8 | E.16.01 §5 K279 / K284 / K285 适配器与缓存反向 | 符合 | E1601-T9 四种状态映射、失败引用可读、跨运行不可读；E1403-T2 只验反向；K285 事件写入有单独测试 |
| 9 | E.16.06 实施卡 / 测试用例编号（4 项） | 符合 | E1606-T1、T2、T4 和 E1406-T2 软取消那一半都在测试名开头。注：E1606-T2 与 E1406-T2 共用一个函数 testE1606T2软取消（cancel_test.go:197–198），场景同时含三类上游，满足 §8 第 2 条 |
| 10 | E.16.06 §5 软取消（K297） | 符合 | cancel.go softCancel：wait=first → first_satisfied，k_of_n → k_of_n_satisfied，all/timeout 直接返回；只取 Scope.Dominated 中非终态节点，先写 cancelled 再对在飞执行 cancelExec。调用点只有 loop.go:193 一处。注：只按 wait 参数判断、不判节点类型；目前只有 汇合.yaml 有 wait 参数，以后别的节点加同名参数会误触发 |
| 11 | E.16.06 §5 硬取消（E1606-T1） | 符合 | 不可中断工具取消后才返回：tool.call 恰一条，账本与之对应，迟到输出不激活，全部节点 cancelled，cancel_requested reason=user |
| 12 | E.16.06 §6 goleak（E1606-T4） | 符合 | goleak.IgnoreCurrent + VerifyNone，在硬取消收尾后检查 |
| 13 | E.16.06 / K400 ① 派发前终态判断 | 符合 | loop.go:180 gen.NodeIsTerminal 跳过且不放回 rest。逐个核对 loop.go 所有节点状态写入（:163 idle→skipped、:171 idle→queued、:188 queued→running、:314/:320 running→failed/done、:345 非终态→cancelled、cancel.go 非终态→cancelled），都在 C.07 §3.1 内；被软取消的在飞执行结果由 accept 返回 false 丢弃，不会出现 cancelled→done/failed |
| 14 | E.16.06 / K299 cause 常量 | 符合 | cancel.go 7 个不导出常量；run.go cancelReasons 与兜底 user、manager.go timeout、loop.go upstream_failed 换成常量；TestE1606_cancelled原因常量与schema一致 从 schema 读枚举双向比对 |
| 15 | E.16.06 / K400 ④ run.status cause 字面量 | 符合 | 77116b6 撤回 finishFailed 的 run.status 替换；23922bf..HEAD 的 loop.go diff 中 run.status 字面量未动 |
| 16 | E.16.06 / 授权文件 diff 纪律（loop.go、run.go、manager.go） | 符合 | `git diff 23922bf..HEAD`：loop.go 只有终态判断（3 行）、软取消调用（3 行）、两处 upstream_failed 换常量；run.go、manager.go 只有字面量换常量 |
| 17 | E.16.06 / run_test.go diff（K400 ③、K401） | 符合 | E1406-T2 提前就绪只加下游 4 与边 103，断言不变；TestE1606_额外覆盖 9 个 t.Run 不带编号，断言有实际内容。注：packetStore.Seen 子测试直接写内部 seen 表，没有走真实登记路径，断言仍有效 |
| 18 | E.16.06 / go.mod、go.sum | 符合 | 只加 go.uber.org/goleak v1.3.0 |
| 19 | E.16.01、E.16.06 / 越界与契约 | 符合 | 改动只在 engine/run/、docs/relay/、RELAY.md、go.mod/go.sum（stubs 已登记）；schema/、gen/、*/generated/ 无改动；非测试代码没有手写事件名（全用 gen.Ev*） |
| 20 | E.16.01、E.16.06 / 测试不调用真实模型或网络 | 符合 | engine/run 测试无 net/http、Dial 或厂商地址；用假执行器、受控工具替身 |
| 21 | E.16.06 / 交付记录（AGENTS.md §5 第 3 条，G.02.06-R20） | 有疑问 | RELAY.md 最上面一条仍是 03:50"续做（阻塞）Q20"；4e96ebe…2a310e3 的修复、K401 测试和整片检查通过只写在 沟通.md，没有写本棒交付记录。复核：87e6e8f 在 RELAY.md 最上面补了 2026-12-05 11:25 · E.16.06 · anydoor-backend · 交付，按模板写全依据、完成、进行中、下一步、桩、阻塞、relay check、评审、提交/推送 9 项。已处理（复核：anydoor-frontend，2026-12-05） |

## 实施者处理
- #6：确认终态 run.status 的 cost 用量汇总是否属于 M1；不属于则请设计方登记，属于则补实现和测试。
- #21：在 RELAY.md 最上面补 E.16.06 交付记录。
