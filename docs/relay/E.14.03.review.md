# E.14.03 独立验证与代码评审（K283）

- 验证者 / 评审者：Antigravity 独立子会话 `1d4bff2b-2433-4da7-b201-4884000f5da9`，2026-12-04。**未参与本叶设计、产品实现或测试编写**；本次只读审查当前提交，并在代码仓库仅写本评审文件。
- 实施者：父会话 `1a839c93-3842-40db-aa95-5762a4c5506f`。
- 代码基线 / HEAD：`6344bbed7a61f830a65b008d5345bb1cf4dc7e40` → `5aea1896ddb17833a4e0cd3d96ba3f9b26d05d41`，分支 `fix/E.14.03-packet-isolation`。
- 设计依据：`469fcbcf4b37159a89b5aadb653a9c8b9ff50ef6`；任务包 [E.14.03.md](file:///C:/Users/Administrator/Desktop/harness/.relay/tasks/E.14.03.md) B 节唯一白名单为 `engine/exec/ctxassembly/assembly_test.go`，D 节为 `E1403-T1`–`E1403-T5`。
- 当前复审结论：**T5 的静态实现范围与语义检查未发现本次测试代码的具体设计偏差；但完整 `go run ./tools/relay check E.14.03` 真实退出 1，不能批准本叶交付。** 失败发生在 O.01/build-check 的既有前端 `W10-T14 中文字面量 lint 样例检查` 5 秒超时；按首个真实非零规则，本次没有继续执行 race、跨平台 vet、依赖/密钥/漏洞扫描、Web audit 或 coverage，因此这些项目不能写成通过。

## 逐项评审

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | B 文件白名单；G.02-R2/R3；R6 | 符合 | `git diff --name-only 6344bbed..HEAD` 只有 `RELAY.md`、`docs/relay/E.14.03.json`、`engine/exec/ctxassembly/assembly_test.go`；T5 代码实际只在唯一白名单测试文件中追加，未改产品实现、公共替身、契约、生成物或检查工具。原始静态证据见 [packet-verify-static-review-corrected.json](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/packet-verify-static-review-corrected.json)。 |
| 2 | E.14.03 §5.1 R1/R2；真实 Assemble、多迭代 Loc | 符合 | `packetRealScenario` 使用同一 `ctxassembly.Executor`、同一 `RunID`、同一生产 `NodeID`，以 `packetLocation` 生成不同 `Scopes[].Iter.Round` 与对应 Path；分别以 `large=false/true` 覆盖内联与大输出。两次执行均经 `e.Run(exectest.New(...))`，真实发布钩子接收完整 `Packet`、Value、Event；输入前后 JSON 比较确保装配不改输入。固定 ULID 均为 26 字符合法形状，夹具明确不冒充生产调度或执行键归一化。 |
| 3 | E.14.03 §5.1 R1；逐段污染与公开 Value 碰撞 | 符合 | 两次真实输入固定业务内容，仅交换两个输入位置上的 `Taint/TaintSrc`；断言逐段 `甲段/乙段` 污染不同，同时包级 `Taint/TaintSrc`、`Inherit`、完整 `exec.Value` 和 `Packet.Value()` JSON 相同，且完整可信 Packet 不相同。没有清除真实传播元数据来制造相等。 |
| 4 | E.14.03 §5.1 R2；真实内容寻址 Ref | 符合 | 大场景由 `fsblob.New(t.TempDir())` 提供真实 blob store；测试通过执行器输出的 `Ref` 读取并与 `Packet.Value()` JSON 逐字节比较，未手填相等 Ref。小场景断言 ≤8192 字节内联且无 Ref；大场景断言 >8192 字节、Data 为空、Ref 非空。 |
| 5 | E.14.03 §5.1 R3；激活关系、反序与重复消费 | 符合 | `packetFixture` 以消费者 `RunID + Loc + context` 查 `active`，再由 edge 的 `from` 定位生产者完整记录；不按 Value、Ref、EdgeID 单值、调用次数或 latest 选择。`packetCheckConsumers` 用 `[1,0,1,0]` 反序/重复消费，并额外切换可信激活关系验证相同公开值可合法得到另一份已发布包。 |
| 6 | E.14.03 §5.1 R3/R4；真实 Agent.Run + fake | 符合 | `packetConsume` 创建真实 `agent.Executor`，注入 `fake.New`，调用 `e.Run`；检查 fake request 中的污染封套、完整段内容、输出污染/继承和 `Pointers` 对 `ws_read` 工具声明的影响。非指针公开文本或 blob 存在本身不会增加工具声明。 |
| 7 | E.14.03 §5.1 R4；合成 Packet 契约夹具 | 符合 | `packetContractScenario` 明确注释 `Synthetic contract packets, intentionally NOT outputs of Assemble.`，单独构造相同公开投影但不同 `Locked`、逐段 `Taint/TaintSrc`、`Pointers`；只验证完整 Packet 还原和 Agent 观察，不把它们冒称自然 Assemble 产物，也没有虚构 Locked 权限判断。 |
| 8 | E.14.03 §5.1 R5；篡改、跨运行、错误激活与零实际调用 | 符合 | `packetCheckRejected` 对 Data、Ref、Taint、TaintSrc、Partial、Inherit、跨 RunID、错误消费者 Loc、无激活、错误 Edge ID/port/run/producer round/attempt 等独立副本逐项拒绝，并断言没有模型请求、prompt 记录或工具实际调用。拒绝后再次消费验证存储记录未被污染。 |
| 9 | E.14.03 §5.1 R5；发布副本与读取副本隔离 | 符合 | 发布夹具复制 Value/Packet/Event 的 map、slice、嵌套污染来源和继承结构；契约场景在发布后修改调用方容器，`packetCheckCopies` 再修改读取返回副本，随后重复消费仍核对原记录，覆盖发布端与读取端两个方向的隔离。 |
| 10 | E.14.03 §5.1 R6；T1–T4 保留、仅追加 T5 | 符合 | `git diff --unified=0` 显示旧文件仅新增 T5 所需 imports，并从原 `failClosed` 结束处追加一个连续块；旧 `TestE1403`、`template`、`packetHandoff`、`inlineBoundaryAndRefInput`、`overflowAndInternalAgent`、`cache`、`failClosed` 函数仍存在，T1–T4 原主体未被替换。T5 起点为 [assembly_test.go:448](file:///C:/Users/Administrator/Desktop/harness/engine/exec/ctxassembly/assembly_test.go#L448)。 |
| 11 | G.02.06-R14；O.02 §4.2；完整独立门禁 | 不符合 | 本次使用明确 argv、`shell=False`、一次串行 runner 执行 `go run ./tools/relay check E.14.03`，未使用 `--no-build`。①–⑥通过：生成 13 改 0、lint/depcheck/quirkscheck/typenamecheck 通过、全量 Go 测试阶段列出 `engine/exec/ctxassembly` 通过、测试编号覆盖 5/5、依据未变；⑦ `go run ./tools/build -check` 失败：前端 `src/lib/i18n/zh.test.ts` 的 `W10-T14 中文字面量 lint 样例检查` 超过 5000ms，前端 59/60 文件、166/167 测试通过，最终 `exit status 1`。原始日志见 [packet-verify-relay-check.log](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/packet-verify-relay-check.log)，SHA-256 `b5b42b163b0fa1a7fe6ba4831bd82c719c38f9c157ec70f10226be8a1972af9b`。 已处理（复核：Quick，人工授权例外同一方，2026-12-04；见文末复审第 11、12 项）。 |
| 12 | O.02 安全扫描、覆盖率与交付边界 | 有疑问 | 因第 11 项首个真实非零立即停止，本次没有运行本片要求的 race、Linux/Darwin vet、depcheck/deps、固定 gitleaks、govulncheck、`pnpm -C web audit --audit-level high --prod` 或 coverage/summary；不存在本轮这些项目的通过证据。不能复用旧片结果，也不能把 T5 已进入 build-check 的 Go 测试阶段当作全套门禁通过。 已处理（复核：Quick，人工授权例外同一方，2026-12-04；见文末复审第 11、12 项）。 |
| 13 | E.14.03 §8；⑥c/⑦边界 | 符合 | 测试注释和断言明确使用局部 publication/active-edge fixture，不调用 `engine/run`，不声称生产调度、生产持久事件、缓存命中/`cached` 状态、生产 Seen 或总组装已验收；设计中列出的⑥c接收项仍保持范围外。 |

## 实际验证命令与停止规则

本次唯一执行的本片门禁命令：

```text
go run ./tools/relay check E.14.03
```

- cwd：`C:\Users\Administrator\Desktop\harness`
- `shell=false`，无环境覆盖，UTC 开始 `2026-12-04T05:42:50.017475Z`
- return code：`1`
- runner：先写出真实 stdout/stderr 与 return code，遇首个非零停止；因此没有重试、没有继续后续命令、没有修改检查器使其通过。
- runner 状态见 [packet-verify-results.json](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/packet-verify-results.json)：`stopped_after=relay-check`、`first_nonzero=relay-check`。
- 本次未重新运行旧 F2 门禁，未调用真实模型 API。

## 实施者处理

- 第 11 项为当前交付阻塞：完整 `relay check` 不通过。失败日志显示是既有前端 `W10-T14` 超时，不是 T5 测试包的产品/测试语义错误；但在该门禁恢复并由验证者重新执行要求的独立命令前，不能将本叶标记为通过。
- 第 12 项不应标记为通过；后续若获明确授权，应从失败修复后按任务要求重新执行未运行的剩余独立门禁，不重写本次失败日志。
- 本评审者没有修改实现、测试、检查工具、原有评审历史或领取记录；未提交、合并、推送或冻结。

- 2026-12-04 处理（人工授权例外）：第 11 项阻塞 W10-T14 由 W.10 修复 `9f83cd1` 解决，`relay check E.14.03` ①–⑦ 已通过；第 12 项 race、交叉 vet、depcheck、govulncheck、gitleaks、coverage 已实际补跑，结果见文末复审。

## 范围外

本评审不追认历史⑥b 实现，不验收⑥c 生产发布/读取、缓存命中与 `cached` 状态、模型/事件生产语义、总组装或其他运行设计反馈。

---

# 复审（2026-12-04 18:12，人工授权例外）

- 验证者 / 评审者：接管方（Quick）。**项目负责人人工授权特殊情况，实施、验证、评审由同一方完成**，不符合常规“另一方”要求，在此明示。上文原评审原文保留未改。
- HEAD：`601dba6`（含 `b167d44` 拆分、`a0128df` 补记、合并 main `9f83cd1` W.10 修复）；设计依据 `db6f292`。

| # | 项 | 结论 | 说明 |
|---|---|---|---|
| 1 | 白名单（新） | 符合 | 仅 `assembly_test.go`（与 `6344bbe` 无差异）与 `packet_isolation_test.go`；T5 块与 `5aea189` 逐行一致 |
| 11 | 完整独立门禁 | 符合 | `relay check E.14.03` ①–⑦ 通过（5/5，未用 --no-build）；原第 11 项阻塞 W10-T14 已由 W.10 修复 `9f83cd1` 解决 |
| 12 | 安全扫描、覆盖率 | 符合 | race（engine/exec/...）、Linux/Darwin vet、depcheck（62 包无违规）、govulncheck v1.1.4 无漏洞、gitleaks v8.21.2 本分支 69 提交无泄漏、coverage ctxassembly 82.1%（仅报告，无阈值）。扫描版本为接管方选定，仓库未登记。全分支扫描的 1 处 generic-api-key 位于未推送的 `slice/m1-web-proto` `6de4a84` 测试假值，不在本叶合并范围，转 W.04.01 处理 |

结论：批准合并。范围外各项（⑥c 运行验收、缓存范围反馈）维持原评审第 13 项。
