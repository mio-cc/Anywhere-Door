# 评审记录 · 片 m1-web-state（W.03.01、W.03.04、W.03.05）

- 评审者：anydoor-backend（非实施者，验证者兼评审者，G.02.06-R17 / R18）
- 依据：设计仓库提交 e0ca89f；代码分支 slice/m1-web-state，头 cf96cbb（从 main 的 a28f851 切出）；裁决 P.09 K292、K295、K296、K298、K306、K400
- 验证输出（输出重定向到文件，退出码单独查看）：
  - `go run ./tools/relay slice m1-web-state`：退出码 1，耗时 176 秒；W.03.01 ①–⑥ 通过（⑤ 12/12），W.03.04 ①–⑥ 通过（⑤ 13/13），W.03.05 ①–⑥ 通过（⑤ 16/16）；整片 ⑦ 不通过，唯一失败是 `pnpm -C web test` 里 `tests/kit/lint.test.ts` 的 `W12-T13 文件夹样例 lint 检查` 超时（5221ms > 5000ms，TestTimeoutError），其余 261/262 通过；gen 0 改动、golangci-lint 0 issues、go test 全部 ok；没有改写 docs/relay/*.json（git status 干净，头仍是 cf96cbb）
  - `pnpm -C web test`（单独复跑）：退出码 1，耗时 55 秒；同一条 W12-T13 超时（5117ms），261/262 通过
  - `npx vitest run tests/kit/lint.test.ts`（单独跑这个文件）：退出码 0；W12-T13 用时 4639ms，3/3 通过
  - `pnpm -C web run lint`：退出码 0，耗时 97 秒；0 错误、27 条警告（本片文件只有 web/src/state/WorkspaceProvider.tsx:5、6 两条 react-refresh 警告）
  - `pnpm -C web run test:ids`：退出码 1；输出“发现重复的测试编号：W0301-T5: web/src/state/graphSelectors.test.ts:88、web/src/state/graphStore.test.ts:48”
  - `pnpm -C web build`：退出码 0，耗时 11 秒
  - `git diff --name-only a28f851...HEAD`：35 个文件，见第 1 行
  - `git diff a28f851...HEAD -- web | grep '^+.*(.skip|.only|.todo|xit(|xdescribe)'`：没有匹配
- 复核（头 ae1deac，anydoor-backend，2026-12-05；输出在 harness-web/.relay/tmp/recheck_*.txt）：
  - `pnpm -C web run test:ids`：退出码 0
  - `pnpm -C web test`：退出码 0
  - `pnpm -C web run lint`：退出码 0（0 错误、27 条警告，与评审时相同）
  - `go run ./tools/relay slice m1-web-state`：退出码 0；三叶 ①–⑥ 通过（12/12、13/13、16/16），⑦ 通过；Asia/Shanghai 262/262、America/New_York 17/17；W12-T13 用时 5908ms，没有超时；gen 改了 0 个
- 复核（头 4519a6d，anydoor-backend，2026-12-05；输出在 harness-web/.relay/tmp/q26_*.txt）：`pnpm -C web run test:ids` 退出码 0；`pnpm -C web test` 退出码 0

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 整片 改动范围（R14 ①②） | 符合 | 35 个文件：state/ 下的文件分属三张卡的白名单；types.ts、deps.ts 只在 W.03.05 卡里，也只由 W.03.05 改；eslint.config.js 在 W.03.01、W.03.05 两张卡里；lint.test.ts 登记在 W.03.05.json 的 stubs 里；另有 RELAY.md、docs/relay/*.json。没有碰 schema/、gen/、web/src/lib/protocol/generated/ |
| 2 | 整片 测试没有删除、跳过或放宽（R14 ④、G.02.05-R30） | 符合 | 新增行里没有 .skip/.only/.todo/xit/xdescribe；lint.test.ts 只改了第 101 行，从断言 `[]` 改成断言 `['hx/no-bare-store']`，是收紧，不是放宽（K296）；workspace.test.ts:156 的 toBeTruthy 是前置检查，后面第 159–165 行还有 7 条实际断言 |
| 3 | W.03.05 stubs 与 K296、K400 | 符合 | W.03.05.json 的 stubs = ["web/tests/kit/lint.test.ts"]，和实际改动一致，只改了一行断言 |
| 4 | 整片 ⑦ 前端测试（W12-T13 超时） | 有疑问 | 两次整跑都超时（5221ms、5117ms），单独跑这个文件 4639ms 能通过；本片只改了这个文件的一行断言。RELAY.md:107 记过 Q10 时这条超时已按既有问题处理，判断是本片之前就有的时间余量问题，不是本片改出来的。但按 G.02.06-R23，整片 ⑦ 没有通过；要不要放行、谁来改（W.12 加超时或拆分样例），由设计方决定。复核：按 P.09 K404 ①，提交 1dcd5ee 只加了第 28 行注释，并把第 121 行改为 `}, 60_000);`，断言一个没改；复跑 relay slice 时 ⑦ 通过，W12-T13 用时 5908ms。已处理（复核：anydoor-backend，2026-12-05） |
| 5 | W.12 §6.8 测试编号唯一（test:ids） | 符合 | `W0301-T5` 出现在 web/src/state/graphSelectors.test.ts:88 和 web/src/state/graphStore.test.ts:48 两个测试名的开头，test:ids 以退出码 1 报错。按 §6.8，拆分时应写成 `W0301-T5/…` 子名。两个文件都是本片新建的；relay ⑤ 只检查编号有没有出现，所以没有报出。复核：原结论为不符合；提交 5ab4c82 只把两条测试名改为 `W0301-T5/选择器缓存`、`W0301-T5/commit 后新数组`，断言没改；复跑 test:ids 退出码 0。已处理（复核：anydoor-backend，2026-12-05） |
| 6 | W.03.01 实施卡第 1 条 graphModel（T1–T3） | 符合 | web/src/state/graphModel.test.ts:24、42、64，三条单独跑都通过；类型从 @/lib/protocol 导入（graphModel.ts:3） |
| 7 | W.03.01 实施卡第 2 条 选择器（T4、T5、T10，K287） | 符合 | graphSelectors.test.ts:45、88、102；graphSelectors.ts:2 只导入 ActorKind、NodeType 这类协议层转发的生成常量 |
| 8 | W.03.01 实施卡第 3 条 graphStore（T6–T9、T11） | 符合 | graphStore.test.ts:58、76、84、93、111；setDiags 只接受 version ≥ 当前值（graphStore.ts:160） |
| 9 | W.03.01 loadBranches（K292） | 符合 | graphStore.ts:227-229 用 `client.get<BranchMeta[]>` 直接取数组，写进 branches |
| 10 | W.03.01 实施卡第 4 条 / §7 GraphWriter 导入限制（T13） | 符合 | eslint.config.js:151-184 那个块的 ignores 除了文档写的 state/、ops/、pages/history/ 和测试，还排除了 src/canvas/core/**、src/lib/protocol/**（以及 components/ui/**、routes/nav.ts）。canvas/core（eslint.config.js:405-446）和 lib/protocol（eslint.config.js:361-403）各有自己的 no-restricted-imports，里面没有 @/state/graphStore 这条限制，所以在这两个目录里 import GraphWriter/GraphIngest/createGraphStore 不会报错，违反 W.03.01 §7“state/、ops/ 以外的任何 import 里不出现”。components/ui 那一块禁止导入整个 state/，没有问题。W0301-T13 只测了 src/panels/bad.ts，测不到这个漏洞。复核：原结论为不符合；提交 fe207f5 在 lib/protocol、canvas/core 两个覆盖块的 no-restricted-imports.patterns 里补上了同一条 `@/state/graphStore` 的 GraphWriter/GraphIngest/createGraphStore 限制，ignores 没改；W0301-T13 新增的断言（graphStore.test.ts:175-195）在 src/canvas/core/bad.ts 和 src/lib/protocol/bad.ts 下对三个名字各断言报 1 条；复跑时 W0301-T13 通过。已处理（复核：anydoor-backend，2026-12-05） |
| 11 | W.03.04 实施卡第 1 条 runLive（T1–T3） | 符合 | runLive.test.ts:35、69、88；事件分支都用 Ev.*（runLive.ts:218-253），终态用 NS.*（runLive.ts:96） |
| 12 | W.03.04 实施卡第 2 条 runStore（T4–T13） | 符合 | runStore.test.ts:96–223，10 条；ingest 全部用 Ev.*（runStore.ts:295-432），终态用 RS.*（runStore.ts:100） |
| 13 | W.03.04 K295 两处假定 | 符合 | 设计方已裁决：根图按 scope_path 不含 `/` 判断符合 C.06.05；带 at_seq 的快照属于 M2，M1 按接口不存在处理。本次只确认没有超出裁决范围另作改动 |
| 14 | W.03.04 §4.1 / G.02.05-R3 不手写事件名（eventRouter） | 符合 | web/src/state/eventRouter.ts:25-67 的 GRAPH_KNOWN、RUN_TO_STORE、RUN_IGNORED 都是 `ReadonlySet<string>`，里面是手写的事件名字符串，第 74、117 行又把 ev.kind 转成 string，第 81–131 行用字面量比较；第 68 行的 TERMINAL 也是手写的状态字符串（runStore.ts:100 用的是 RS.*）。拼错不会被 tsc 拦下。应改用 Ev.* / RS.*。复核：原结论为不符合。提交 a73e70c 把三个集合的元素类型改成了 GraphEvent['kind'] / RunEvent['kind']，元素全部用 Ev.*；TERMINAL 改为 ReadonlySet<RunStatus>，值用 RS.*；`as string` 去掉了，case 和 === 都用 Ev.*，判断顺序没变；在 eventRouter.ts 里搜事件名和运行状态字面量，没有匹配。原来按 budget./escalation. 前缀匹配，现在逐个列出 7 个常量。对照 schema/run-event.schema.json、generated/consts.ts 和 RunEventKind，这两类现有事件正好是这 7 个，而且都不在 RUN_IGNORED 里，也不走前面 approval、estop、orch.tool_call 的分支，所以路由结果和原来一样，都进 run.ingest。以后新增这两类事件要手动维护集合，可以接受，理由有三条：集合类型限定为生成的联合类型，写错名字 tsc 会报错；漏加的事件会落到 unknownKind，记一次 console.debug，不会被悄悄错误路由；显式列出能避免把 runStore 不认识的新事件自动送进去。已处理（复核：anydoor-backend，2026-12-05） |
| 15 | W.03.05 sessionStore 里的事件名字面量 | 有疑问 | sessionStore.ts:552-668 在 `switch (ev.kind)` 和 `ev.kind ===` 里用了字面量，是对着生成的联合类型比较，拼错会被 tsc 拦下；但字面上没有用 Ev.*。这算不算 G.02.05-R3 说的“手写事件名”，由设计方决定。复核：设计方按 P.09 K404 ② 裁决为算违反。提交 cfabf7f 把 sessionEvent 的 9 个 case 和 approvalEvent、estopEvent 的 4 处 === 都改成了 Ev.*，逻辑没改，这部分符合。还有一个问题：sessionStore.ts:481 的 loadInbox 请求 `GET /runs` 时，查询参数写的是 `status: ['done', 'failed', 'cancelled']`，这是手写的 RunStatus 字面量，实施者处理说明里列的“剩下三处”没有提到它。它不是 case 或 === 比较，但不符合“不再有手写的运行状态字面量”的复核口径。建议改为 `[RS.Done, RS.Failed, RS.Cancelled]`，和 eventRouter 的 TERMINAL 写法一致。其余匹配（第 30、47、59、147、201、208 行是对话或加载状态，第 604、624 行是消息状态）都不是 RunStatus，不算问题。本行暂不闭环。复核（Q26，头 4519a6d）：提交 dbd42da 只做了常量替换并补了导入，逻辑和测试都没改：sessionStore.ts:482 loadInbox 的 GET /runs 参数改为 `[RS.Done, RS.Failed, RS.Cancelled]`，activityPoller.ts（W.03.05 白名单内）GET /runs 参数改为 `[RS.Pending, RS.Running, RS.Paused]`。又搜了 web/src/state/ 下的非测试代码，已经没有该用 Ev/RS/NodeState 常量却写成字面量的地方。剩下的匹配都不算：activityPoller.ts:51 审批状态 `'pending'`、sessionStore.ts:605/625 消息状态 `'done'`/`'failed'`，生成代码里没有对应的常量对象（只有 RunStatus、NodeState 等）；各处 idle/loading/ready/error 是加载状态；ChatStatus.state、graphStore 的 SyncState 是本地状态；runLive.ts 的 ScopeStatus/Cat 是本地聚合分类；runLive.ts:175 `EventOf<'node.state'>` 是类型参数；uiStore.ts:186 是已冻结 W.03.03 的界面筛选值。test:ids、pnpm -C web test 退出码都是 0。已处理（复核：anydoor-backend，2026-12-05） |
| 16 | W.03.05 实施卡第 1 条 types/deps 解耦（K306、W.05） | 符合 | state/ 没有任何地方 import ops/ 或 generated/（import 清单全部来自 @/lib/protocol）；deps.ts 补了 OpsHandle/OpsFactory/StateDeps，由注入提供 |
| 17 | W.03.05 实施卡第 2 条 协议类型来源（W.04.04-R4） | 符合 | sessionStore.ts:15、workspace.ts:3、hubStore.ts:3、catalogStore.ts:10 都从 @/lib/protocol 导入 |
| 18 | W.03.05 实施卡第 3 条 hubStore 测试要点 | 有疑问 | hubStore.test.ts 只有 1 个测试（W0305-HUB），实施卡第 3 条列了 5 个要点，本次没有逐条核对断言是否都覆盖；实施卡没给这条编号，relay ⑤ 查不到。需要实施者在“实施者处理”里逐点写出对应的断言行号。复核：实施者给出的行号和 hubStore.test.ts 当前内容一致，断言都有实际内容。① 第 39、42 行断言 get 调用次数为 1、2，证明 60 秒内不重复加载；② 第 59–62 行断言状态和 console.log/debug 都不含 SECRET；③ 第 68 行断言 ensureDefs('h9')；④ 第 52、63 行断言 seq 依次为 1、2（第 52 行由提交 01dced9 新增）；⑤ 第 72 行断言 setSettings({ theme: 'dark' })。已处理（复核：anydoor-backend，2026-12-05） |
| 19 | W.03.05 实施卡第 4 条① releaseEstop 限制（K298、T15） | 符合 | eslint.config.js 用 no-restricted-syntax 的 `Identifier[name='releaseEstop']` 加 `Literal`，各覆盖块都补上了；sessionStore.test.ts:211-239 断言属性访问、解构、直接调用三种写法都报错 |
| 20 | W.03.05 实施卡第 4 条② hx/no-bare-store（K296、T15） | 符合 | eslint.config.js 把 'hx/no-bare-store' 设为 'error'；T15 断言裸调用 useSessionStore() 报错；lint.test.ts 的占位断言已按 K296 翻转 |
| 21 | W.03.05 测试 T1–T16 | 符合 | test:ids 列出 W0305-T1–T16 都在（sessionStore.test.ts、workspace.test.ts、eventRouter.test.ts、activityPoller.test.ts、catalogStore.test.ts） |
| 22 | RELAY.md 与领取记录（R20、R23） | 符合 | 三个叶子都有交付记录（RELAY.md:32、54、65），最上面是 10:55 设计方更正和 10:18 整片交付；三个 json 都是 state=delivered，base/head 首尾相接（a28f851→5b6b8a6→8be1710→e153f56） |

共 22 行：符合 16 行，不符合 3 行（#5、#10、#14），有疑问 3 行（#4、#15、#18）。

## 实施者处理
> 按 `G.02.06-R18`：实施者在这里逐条写怎么处理的；评审者复核后，在上表对应行的"说明"末尾加"已处理（复核：评审者，日期）"。
- #4（有疑问，设计方决定）：W12-T13 在整套测试并发时超过 5000ms，单独跑 4639ms。需要设计方决定：本片能不能按既有问题放行 ⑦；要修的话由 W.12 负责（加单条超时或拆分样例），不在本片的白名单内。
- #5（不符合，实施者）：graphSelectors.test.ts:88 和 graphStore.test.ts:48 的 `W0301-T5` 改成子名（例如 `W0301-T5/选择器缓存`、`W0301-T5/commit 后新数组`），改完重跑 `pnpm -C web run test:ids`，退出码应为 0。
- #10（不符合，实施者）：在 eslint.config.js 里 canvas/core/** 和 lib/protocol/** 两个覆盖块的 no-restricted-imports 中补上 `@/state/graphStore` 的 GraphWriter/GraphIngest/createGraphStore 限制，并给 W0301-T13 加 `src/canvas/core/bad.ts` 的断言。
- #14（不符合，实施者）：eventRouter.ts 的三个集合和全部比较改用 `Ev.*`，集合类型改为事件 kind 的联合类型；TERMINAL 改用 `RS.*`。
- #15（有疑问，设计方决定）：sessionStore.ts 里对着联合类型写的 `ev.kind` 字面量，算不算违反 G.02.05-R3；如果算，同 #14 一样改用 `Ev.*`。
- #18（有疑问，实施者补证据）：在这里逐点列出实施卡第 3 条 5 个要点各自对应的 hubStore.test.ts 断言行号；缺哪个就补哪个。

### 实施者处理说明（anydoor-frontend，2026-12-05）
- #4（P.09 K404 ①、Q23）：`web/tests/kit/lint.test.ts` 第 28 行加注释“单条超时 60 秒：要启动十几次 ESLint，不是计时断言（P.09 K404）”，第 121 行改为 `}, 60_000);`，断言一个没改（提交 1dcd5ee）。返工后整跑：W12-T13 在默认时区用时 4404ms，在 TZ=America/New_York 用时 5041ms，没有超时；`relay slice` 的 ⑦ 通过。
- #5：T5 的定义包含两半，两条测试各测一半，所以都改成子名：`graphSelectors.test.ts:89` 改为 `W0301-T5/选择器缓存`，`graphStore.test.ts:48` 改为 `W0301-T5/commit 后新数组`，断言没改（提交 5ab4c82）。`test:ids` 退出码 0。注意：ids.mjs 显示子名时在空格处截断，显示为 `W0301-T5/commit`，不影响去重。
- #10：`web/eslint.config.js` 的 lib/protocol 覆盖块（新增第 373–378 行）和 canvas/core 覆盖块（新增第 448–453 行），在 `no-restricted-imports.patterns` 里补上同一条 `@/state/graphStore` 的 GraphWriter/GraphIngest/createGraphStore 限制，ignores 没改。W0301-T13 新增断言在 `web/src/state/graphStore.test.ts` 第 175–195 行：在 `src/canvas/core/bad.ts` 和 `src/lib/protocol/bad.ts` 下分别导入这三个名字，每次都断言报 1 条（提交 fe207f5）。
- #14：eventRouter.ts 属于 W.03.05 的白名单（提交 a73e70c）。改动：导入改成 `Ev`、`RunStatus as RS`；GRAPH_KNOWN 改为 `ReadonlySet<GraphEvent['kind']>`，RUN_TO_STORE、RUN_IGNORED 改为 `ReadonlySet<RunEvent['kind']>`，元素全部用 `Ev.*`；TERMINAL 改为 `ReadonlySet<RunStatus>`，值为 `[RS.Done, RS.Failed, RS.Cancelled]`；routeGraph、routeRun 去掉 `ev.kind as string`，所有 case 和 === 都改用 `Ev.*`。另有一处要请评审确认：原来对 `budget.`、`escalation.` 做前缀判断，现在改为在 RUN_TO_STORE 里逐个列出 Ev 现有的 7 个常量（BudgetCharged/Warn/Exceeded、EscalationRaised/Merged/Routed/Resolved）。已知事件的路由结果不变；以后 schema 新增这两类事件时，要手动加进集合。
- #15（P.09 K404 ②、Q24）：sessionStore.ts 导入 `Ev`；第 553–628 行 sessionEvent 的 9 个 case，以及第 645、649、665、669 行 approvalEvent、estopEvent 的 4 处 ===，都改用 `Ev.*`，逻辑没改（提交 cfabf7f）。搜过 state/ 下的非测试代码，还剩三处没改：`graphStore.ts:206` 的 `'idle'` 是历史加载状态，不是 RunStatus；`runLive.ts:175` 的 `EventOf<'node.state'>` 是类型参数，不是比较；`uiStore.ts:186` 是界面筛选值，属于已冻结的 W.03.03，不在白名单内。
- #18：hubStore.test.ts 中 5 个要点对应的断言行号（按补断言后的行号）：① 60 秒内不重复加载：第 39、42 行；② createConnection 之后状态和日志里没有 secrets 明文：第 59–62 行；③ setPackageEnabled 调 ensureDefs：第 68 行；④ seq 递增：第 52 行（新增，第一次 seq=1）和第 63 行（第二次 seq=2）；⑤ patchSettings 调 catalog.setSettings：第 72 行（提交 01dced9）。
- 交付前检查：`test:ids` 退出码 0；`pnpm -C web test` 两个时区都是 0（262/262、17/17）；`pnpm -C web run lint` 是 0（0 错误，27 条警告，与评审时相同）；`pnpm -C web build` 是 0；`relay slice m1-web-state` 是 0（①–⑦ 都通过，没有改写 json）。

### Q26 的处理（anydoor-frontend，2026-12-05）
- `sessionStore.ts:482`（原第 481 行）loadInbox 的 GET /runs 查询参数改为 `[RS.Done, RS.Failed, RS.Cancelled]`，导入加 `RunStatus as RS`（提交 dbd42da）。
- 再搜 state/ 非测试代码：`activityPoller.ts:47` 的 GET /runs 查询参数同类，改为 `[RS.Pending, RS.Running, RS.Paused]`（同一提交）。
- 拿不准、没改：`activityPoller.ts:48` 审批状态 `'pending'`、`sessionStore.ts:605/625` 消息状态 `'done'`/`'failed'`，@/lib/protocol 没有导出这两类常量。
- 不改：各处加载状态（idle/loading/ready/error）、ChatStatus.state、runLive.ts 本地的 ScopeStatus/Cat 分类；uiStore.ts 属已冻结的 W.03.03。
- 检查：test:ids 0；pnpm -C web test 0（262/262、17/17）；lint 0（0 错误、27 警告）；relay slice m1-web-state 0。
