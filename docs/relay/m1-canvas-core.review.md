# m1-canvas-core 评审记录（2026-12-08 最终收口：无未处理意见，可进入合并后冻结流程）

- 片：`m1-canvas-core`（M1 ⑪a），叶子 W.03.02 → W.06.01 → W.06.06
- 代码工作树：`C:\Users\Administrator\Desktop\harness-web`，分支 `slice/m1-canvas-core`，HEAD `3f99f9c`，工作区干净（评审开始时核对）；2026-12-08 独立复评时 HEAD `d421811`，工作区干净
- 评审者 / 验证者：anydoor-backend（非实施者；实施者 anydoor-frontend）。运行时看不到 provider/model，档位也不可见
- 依据：设计仓库 W.03.02（78431c2）、W.06.01、W.06.06（67aacdb）原文；`docs/relay/W.03.02.json`、`W.06.01.json`、`W.06.06.json`；`RELAY.md`；各叶 base..head 的 diff
- 独立验证结论已按 Q61 提交 `77a461a` 之后的干净工作树补齐（见下表）；（历史记录）当时评审表中仍有未决项。最终收口（2026-12-08）：全部意见已处理，未处理 0 项，画布片已合入 main（8d8c8bd/6c25ed7），可进入合并后冻结流程

## 独立验证状态（G.02.06-R17）

| 叶子 | 命令 | 状态 |
|---|---|---|
| W.03.02 | `go run ./tools/relay check W.03.02` | **Q61 提交 `77a461a` 后，父方在干净工作树上串行重跑：exit=0，①–⑦ 全过，⑤ 10/10** |
| W.06.01 | `go run ./tools/relay check W.06.01` | **Q61 提交 `77a461a` 后，父方在干净工作树上串行重跑：exit=0，①–⑦ 全过，⑤ 12/12** |
| W.06.06 | `go run ./tools/relay check W.06.06` | **Q61 提交 `77a461a` 后，父方在干净工作树上串行重跑：exit=0，①–⑦ 全过，⑤ 9/9** |

> 三轮干净重跑的共同结果：生成物 0 改动；golangci-lint 0；depcheck、quirkscheck、typenamecheck 通过；web lint 0 errors / 29 warnings；web 主套件 94 文件 / 337 测试、TZ 8 文件 / 17 测试通过。
>
> （历史结论，已被文末“片级复评”与“独立复评”取代；Q59、Q60 已由 K433 裁决并写入 a409f04 中 W.06.01 第 35、87、128 行，见 #29）片级结论：独立验证三条都已通过，可作为提交门禁证据。但整片**仍不可合并**：K433 返工（`4f6212c`）复核后，#7、#9 已处理；#10/#17（开发模式取值已由 `cd642b1` 解决，只剩摇树产物证据）、#20（`boundDoc` 未入 §4.2）、#22（zh.ts 说明矛盾）待设计方按 Q67 裁决；#2、#8 及 Q59、Q60 的口径仍待决。#6、#13、#14 已处理。K433 返工之后的提交还没有重跑独立验证。

## 领取记录与范围核对

- W.03.02 `49f789f..572c926`：只改了 `viewStore.ts`、`viewStore.test.ts`、`RELAY.md`、`docs/relay/W.03.02.json`，都在白名单内。
- W.06.01 `572c926..68b7942`：15 个文件都在实施卡白名单内；`zh.ts` 只追加了 `canvas.aria.root`、`canvas.aria.roledesc`（K420）；`W.03.02.json` 只改了 state→delivered 并补了 head（片内交接）。
- W.06.06 `68b7942..HEAD`：只改了 `render/pool.ts`、`render/pool.test.ts`、`RELAY.md`、`W.06.06.json`，以及 `W.06.01.json` 的 state/head。
- `canvas/core` 下没有 import React；没有 `.skip(` / `.only(`；`innerHTML` 只在测试里用来比较骨架（不违反 W.06-R5）。

## 评审表

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | W.03.02 W0302-T1–T10 | 符合 | `viewStore.test.ts` 10 条，每条都有真实断言；T4 enterScope 立即写（`viewStore.ts:197`，测试 99 行）；T8 `writeBroken` 后不再写盘；T10 夹到 2.5，NaN 忽略 |
| 2 | W.03.02 实施卡白名单 `hooks.ts`（只追加 `useZoomPercent`） | 有疑问 | 本片没有改 `hooks.ts`；`useZoomPercent` 已由 W.03.05（1d433f6）在 `web/src/state/hooks.ts:66` 实现，签名与 §4 一致，追加会造成重复导出。需设计方确认沿用（沟通.md Q38）。R18 复核（anydoor-backend，2026-12-07，只读）：任务包 W.03.02 第 1040-1041 行要求本叶在 `hooks.ts` 末尾追加 `useZoomPercent`，第 1939 行写明实现归 W.03.02；当前 `hooks.ts:66` 的实现来自 W.03.05 `1d433f6`，签名 `(): number`、行为（选择器读 view `zoomPct`）都满足 §4，但再追加会重复导出，任务包没有例外。保持有疑问，等 Q38。收口：K442，a409f04 中 W.03.02 明确沿用 W.03.05 的 `useZoomPercent`，不改 `hooks.ts`，Q38 关闭。已处理（复核：anydoor-backend，2026-12-08） |
| 3 | W.06.01 W0601-T1、T3、T4 | 符合 | `scene.test.ts` 核对层次、类名、tabindex、role、aria，销毁后清空；`frame.test.ts` 核对较早阶段推到下一帧、同帧只执行一次、空闲 5s 内 raf 调用 0 次 |
| 4 | W.06.01 W0601-T2、T5–T10、T12 | 符合 | `engine.test.ts` 断言完整；K421 正序组装、逆序销毁、未注入模块为空操作，有单独用例 |
| 5 | W.06.01 W0601-T11 / §6.1 第 6 步 | 符合 | `Canvas.test.tsx`：nav.enter 调用一次；approve 取 live.approvalId；rerun 不调用 resolveApproval（K423） |
| 6 | W.06.01 §4.1 React 一侧接口 | 不符合 | 文档要求 `CanvasProps={kind?, stores?, className?}`，并导出 `CanvasProvider`、`useCanvasCommands`、`useCanvasEvent`，`CanvasOverlays(p:{engine})`。实现（`web/src/canvas/Canvas.tsx:36`）为 `kind`、`stores` 必填，多了 `children`，没有 `className`，只导出 `useCanvas`；`CanvasOverlays` 无参调用（`Canvas.tsx:114`、`CanvasOverlays.tsx:13`）。复核 `d8cd6e7`、`77a461a`：`Canvas.tsx:60-64` 为 `{kind?, stores?, className?}`，导出 `CanvasProvider`、`useCanvasCommands`、`useCanvasEvent`，`Canvas.tsx:145` 渲染 `CanvasOverlays engine={engine}`；`Canvas.test.tsx` 9 条中，154–173 断言卸载后命令回到 null，175–197 断言 `useCanvasEvent` 退订，199–204 断言显式 stores 原样进入 `bind`，206–211 断言 `CanvasOverlays` 拿到同一个 engine。已处理（复核：anydoor-backend，2026-12-07） |
| 7 | W.06.01 §6.8 hovercard（AI 角标卡、撤销 → `ops.revertOp`、`cmd.locate`） | 不符合 | `CanvasOverlays.tsx:2` 注释写着“待设计方答复后再接”，但沟通.md §6 里没有对应的 Q；K423 只推迟了 rerun 确认和“新建连接…”。复核 `4f6212c`（依据 46454a5，K433）：见 #18。已处理（复核：anydoor-backend，2026-12-07） |
| 8 | W.06.01 / W.01-R6（core 只 import state 的类型） | 有疑问 | `web/src/canvas/core/engine.ts:5-6` 从 `@/state/viewStore`、`@/state/uiStore` 导入了值 `ZOOM_MAX`、`ZOOM_MIN`、`canvasReadonly`；但 W.06.01 §4.3 把 `canvasReadonly` 列为依赖。需设计方裁决是否允许导入纯函数和常量。复核（K433，依据 46454a5）：任务包 §4.3 与 W.01-R6 已允许 core 导入 `canvasReadonly`、`ZOOM_MIN`、`ZOOM_MAX` 等纯值，禁止 hook 和 store 实例；当前 `canvas/core` 的值导入只有 `engine.ts:5-6` 这三项，其余（`engine.ts`、`types.ts`、`render/pool.ts`）都是 `import type`，没有越界。已处理（复核：anydoor-backend，2026-12-07） |
| 9 | W.06.01 `cmd.mountSlot` | 有疑问 | `engine.ts:526-533` 在 host 里额外建了一个 div；缩略图挂载归 W.06.12、W.06.13（W.06 §4.2、K98），本叶只需留空接口还是已经越过范围，请确认。复核 `4f6212c`（K433）：见 #19。已处理（复核：anydoor-backend，2026-12-07）。R18 再确认：当前 `engine.ts` 的 mountSlot 与 #19 复核的是同一份实现（只调 `guard()`，返回空解除函数，不建子元素），符合 K433 |
| 10 | W.06.01 §6.5 性能埋点 `if (__HX_PERF__) performance.mark(...)` | 有疑问 | `frame.ts` 没有实现；测试覆盖不到。请确认是否属于 M1，或归 W.11。页面隐藏时依赖浏览器暂停 rAF，可见后补帧，判符合。K433 已划入本叶并在 `4f6212c` 实现；剩余疑问见 #17。R18 复核：K433 已把性能 mark 划入 W.06.01；`frame.ts:19,55-73` 的实现与任务包 §6.5 一致，W0601-T15 已列入实施卡并有精确断言；父方 relay check W.06.01 ⑤14/14（本次未运行）。旧 #10 关闭；生产产物摇树证据是另一个问题，归 #17 / Q67。已处理（复核：anydoor-backend，2026-12-07） |
| 11 | W.06.01 K420、K421、K423 | 符合 | 类名 `hx-world__ui`、`hx-canvas__ui`；可选 modules 注入；addNode、addNote、tidy 返回 reject |
| 12 | W.06.06 W0606-T1–T7、T9 | 符合 | `pool.test.ts` 断言完整；trimScopes、trimDocs 不丢当前层或当前文档；外壳上没有挂监听；回收时 `getAttributeNames` 清掉全部属性 |
| 13 | W.06.06 §5、§6.1 第 2 步、§6.2（`__hx = {id, kind}`） | 不符合 | `web/src/canvas/core/render/pool.ts` 全文没有设置 `__hx`，回收时也没有清它（只处理了 `__hxv`，第 16、80 行）；`grep __hx web/src/canvas` 只匹配到 `__hxv`。复核 `cb4229a`、`6836dcb`：`pool.ts:173` 取得时（空闲表或新建两条路径）设 `__hx={id,kind}`，`scrub`（`pool.ts:83`）与 `__hxv` 一起清除，release 经 scrub 回收；T1 断言三类 `__hx`，T2 断言回收后清空。已处理（复核：anydoor-backend，2026-12-07） |
| 14 | W.06.06 W0606-T8（WeakRef 检查“在 Map 里找不到”） | 有疑问 | `pool.test.ts:136-150` 只断言重新取得的元素和 `deref()` 不同，没有断言实施卡写明的“在 Map 里找不到”（例如 stats 或 has 加 WeakRef）；断言偏弱，请设计方确认是否需要补。复核 `6836dcb`：T8 覆盖 node/note/edge，`dropDoc(G2)` 与超限丢弃 G1 后重新打开，先断言 `has(kind,id)` 为 false（Map 中找不到），再断言新取元素不是原 `WeakRef.deref()`，满足实施卡。已处理（复核：anydoor-backend，2026-12-07） |
| 15 | W.06.06 W0606-T10 | 符合 | 按实施卡归 W.11，本叶不要求 |
| 16 | 片级 `pnpm run check` | 符合 | 脚本不存在，按 Q45 以 `pnpm test`、lint、test:ids、relay ⑦ 代替；本评审没有向用户提问 |
| 17 | W.06.01 §6.5 / W0601-T15（K433，`4f6212c`） | 有疑问 | `frame.ts` 用 `typeof __HX_PERF__ !== 'undefined' && __HX_PERF__` 读取，测试环境不会抛 ReferenceError；非空阶段打 `hx:frame:<phase>:s/e`，每帧打 `hx:frame:end`，false 分支不打标记；T15 用精确数组断言了顺序、空阶段无标记和 false 时为空。疑问：① §6.5 要求用 `if (__HX_PERF__)` 包住、生产构建整段去掉，实现包了一层函数 `perfOn()`，没有生产包不含 `hx:frame:` 的证据（W.11 §6.7）；② `vite.config.ts` 从 `process.argv` 解析 `--mode`，`vite dev` 下为 false，与 W.11 §4.2“开发模式下也为 true”不一致。见沟通.md Q67。复核 `cd642b1`（anydoor-backend，2026-12-07，只读）：`vite.config.ts:8-14`：没有显式 `--mode` 时，`build` 命令取 `production`（false），其余命令取 `development`（true）；`--mode perf` / `--mode=perf` 为 true，所以 ② 已解决（`vite preview` 等非 build 命令也会是 true，不影响产物）。`frame.ts:19` 的 `typeof` 安全读取、`:55-73` 的成对 mark 与 `frame:end` 不变，T15 满足实施卡。① 仍未解决：生产包里 `perfOn()` 会被替换为 `typeof false…&&false`，按常量折叠理应被去掉，但没有产物证据；而且画布目前没有被入口引用，perf 和生产产物里都没有 frame 代码，无法用 `hx:frame:` 字符串从产物上正反证明。这项检查留给 W.11 §6.7，转 Q67。收口：K434，生产摇树证据归 W.11 §6.7 验收，本叶 W0601-T15 与构建配置证据已足够。已处理（复核：anydoor-backend，2026-12-08） |
| 18 | W.06.01 §6.8 hovercard（K433） | 符合 | `CanvasOverlays.tsx` 订阅 `hovercard.open/close`；理由、操作者取 `origin.reason`、`origin.actor`；时间用 `opId` 在当前 graph store 的 `history.items` 里查 `op.ts`，查不到就隐藏、不发请求；撤销调 `ops.revertOp(opId)`，`status==='done'` 且有 `touched[0]` 时 `cmd.locate`；文案键 `canvas.hovercard.reason/time/actor`，按钮用 `common.undo`。没有 CanvasOverlays 测试（`Canvas.test.tsx` 把 overlays mock 掉了），实施卡也没有列测试用例，结论只依据代码。复核 `cd642b1`：没有改动。W0601-T1–T15 都没有为 hovercard 设用例，所以不缺测试，不记疑问；如需补 CanvasOverlays 测试，应由设计方加卡（已记入 Q67 备注） |
| 19 | W.06.01 `cmd.mountSlot`（K433） | 符合 | `engine.ts` 只调 `guard()`，返回空的解除函数，不在 host 下建子元素；目前 W.06 §4.4 的 minimap、NestApi 都没有挂载能力，没有可路由的已注入模块。W.06.13 加 `mountCard` 后要接上 |
| 20 | W.06.01 §4.2 `boundDoc()` | 有疑问 | `engine.ts` 新增公开方法 `boundDoc(): BoundDoc \| null`，hovercard 需要它，但 §4.2 的引擎接口没有列出。需设计方补卡确认（沟通.md Q67）。收口：K434，W.06.01 §4.2 已列出 `boundDoc`。已处理（复核：anydoor-backend，2026-12-08） |
| 21 | 白名单与元数据（K433） | 符合 | `4f6212c` 改的 8 个文件都在实施卡白名单内（含 K433 新加的 `env.d.ts`、`vite.config.ts`）；`3b0d483` 只改了 `W.06.01.json`、`W.06.06.json` 的 `docs_commit` 和依据哈希（接受 46454a5）；`a5645a8` 只改了 `RELAY.md`。复核 `cd642b1`：只改了 `web/vite.config.ts`（在白名单内）；`91d24f0` 只改了本 review 文件；`4f6212c~1..HEAD` 合计 10 个文件，都在白名单内或属于元数据 |
| 23 | W.06.01 §6.5 / W.11 §4.2 构建开关（`cd642b1`） | 符合 | 开发模式为 true，默认 build 为 false，`--mode perf` 为 true；配置仍是对象导出（照顾 `tests/kit/lint.test.ts`）；`env.d.ts` 的声明不变 |
| 22 | W.06.01 实施卡说明 `zh.ts` | 有疑问 | 实施卡说明写着“只允许新增 `canvas.aria.root`、`canvas.aria.roledesc` 两个键”，§6.8（K433）又要求三个 `canvas.hovercard.*` 键，实现按 §6.8 加了。两处文档矛盾，需设计方改说明（沟通.md Q67）。收口：K434，W.06.01 实施卡已允许 `canvas.aria.root/roledesc` 两键与 `canvas.hovercard.reason/time/actor` 三键。已处理（复核：anydoor-backend，2026-12-08） |

统计（共 23 行；纠正上一轮把符合误计为 13 行）：符合 12 行，不符合 3 行（#6、#7、#13），有疑问 8 行（#2、#8、#9、#10、#14、#17、#20、#22）。其中 #6、#7、#8、#9、#10、#13、#14 已处理。未决：#2（Q38）、#17（只剩摇树产物证据）、#20、#22（有疑问，Q67）；不符合项都已处理。独立验证三条都已通过（见上表）。（历史统计；#2、#17、#20、#22 已在文末片级复评中处理，最新统计见文末）

## 需要设计方决定（建议）

- （历史记录，均已处理，见文末最终收口）
- #2：已处理（K442，Q38 关闭）。原建议：确认沿用 W.03.05 的 `useZoomPercent`，并把 W.03.02 实施卡“本叶追加”的说明改成沿用，避免重复导出。
- #8：已处理（K433 明确允许纯值导入）。
- #9：已处理（K433，同 #19）。
- #10：已处理（K433 划入本叶，T15）；摇树证据见 Q67 / #17。
- #14：已处理（6836dcb）。
- Q67（K433 复核，`cd642b1` 后更新）：#17 开发模式取值已解决；画布目前没有被入口引用，产物无法证明 `perfOn()` 已被摇树去掉，请确定由 W.11 §6.7 验收，还是另行规定证据方式。#20 `boundDoc()` 是否补进 §4.2。#22 zh.ts 实施卡说明与 §6.8 的三个 hovercard 键统一。备注：hovercard 没有专门测试，是否加卡由设计方决定。已处理（K434；hovercard 测试见 e128b75；复核：anydoor-backend，2026-12-08）。
- 退回实施者：无（#6、#7、#13 已处理）。

## 实施者处理

（待实施者填写；由评审者复核后在对应行末尾加“已处理（复核：anydoor-backend，日期）”）

- #6（W.06.01 §4.1 React 一侧接口）：提交 `d8cd6e7`（fix(W.06.01): 按 §4.1 改 Canvas React 接口）已处理。`CanvasProps` 改为 `{kind?, stores?, className?}`，`kind` 缺省为 `'main'`，去掉了 `children`。新增导出 `CanvasProvider`、`useCanvasCommands`、`useCanvasEvent`，去掉 `useCanvas`。`CanvasOverlays` 改为 `CanvasOverlays(p: {engine})`。`CanvasProvider` 用两个 Context：一个放恒定的登记函数，一个放当前引擎，Context 值里只有命令对象和订阅函数，不放 DOM。只有主画布会登记到 Provider。`stores` 缺省时读 `CanvasStoresContext`，和 `useCanvasStores()` 取的是同一个值，但没有 Provider 时不抛错。这个偏离见沟通.md Q59。`Canvas.test.tsx` 保留了 W0601-T11，另补 4 个 §4.1 用例：缺省 stores 和 className、stores 为 null 时不抛错、Provider 与两个 hook、非主画布不登记。局部运行 `pnpm exec vitest run src/canvas/Canvas.test.tsx` 结果 5/5 通过；`tsc --noEmit` 对 Canvas.tsx、CanvasOverlays.tsx 没有报错。复核结论由评审者填写。
  - 复核（anydoor-backend，2026-12-07 02:59，非实施者）：（历史记录，已被下一条复核取代，结论已处理）当时为有疑问。
    - 独立运行：`pnpm -C web exec vitest run src/canvas/Canvas.test.tsx` exit=0，1 个文件 5 条通过（日志 `C:\Users\Administrator\Desktop\review_w0601_vitest.log`）；完整 `pnpm -C web exec tsc --noEmit` exit=0，输出 0 行（日志 `C:\Users\Administrator\Desktop\review_w0601_tsc.log`）。
    - 对照 §4.1 和 d8cd6e7 的代码确认符合：`CanvasProps={kind?, stores?, className?}`；`kind` 缺省为 'main'；`className` 附加在 `hx-canvas` 根上；`stores` 缺省时读 `CanvasStoresContext`（Q59，父方拟采纳），显式 null 时 `bind(null)`，无 Provider 不抛错；`CanvasProvider` 用登记函数和当前引擎两个 Context，Context 里不放 DOM；只有 `kind==='main'` 登记，卸载时 `register(null)`；`useCanvasEvent` 回调放在 ref 里，按 engine 订阅并在清理时退订；`CanvasOverlays(p:{engine})` 只在引擎就绪后渲染，直接用 `engine.events.on`。这些都有用例或代码可对应。
    - 有疑问（只有代码，没有测试证据）：① 卸载后 `useCanvasCommands()` 回到 null、`useCanvasEvent` 退订，没有断言；② 没有 WorkspaceProvider 时，回放画布显式传 stores 的场景只断言了“不登记”，没有断言 `bind` 收到的是显式传入的 stores；③ 没有断言 `CanvasOverlays` 在引擎就绪后挂载、拿到同一个 engine；④ 引擎就绪时 `Canvas` 经 `setEngine` 多渲染一次，不是 store 变化引起的，按理不违反 §6.1 第 1 条，请实施者确认，或在注释里写明。①–③ 补上断言并通过后可改为符合。
  - 复核（anydoor-backend，2026-12-07，非实施者，只读）：**已处理**。当前 `Canvas.test.tsx` 共 9 条：① 见 154–173 行（卸载后 `useCanvasCommands()` 为 null）和 175–197 行（退订后订阅数为 0，事件不再送达）；② 见 199–204 行（无 WorkspaceProvider 时 `bind` 收到的 stores 与传入的对象 `toBe` 相同）；③ 见 206–211 行（只建 1 个引擎，`CanvasOverlays` 收到的都是它）。父方在干净工作树上跑 W.06.01 relay check：exit=0，⑤ 12/12；局部 9/9。④ 只要求确认，`Canvas.tsx` 至今没有补注释，不影响结论，留给实施者顺手补上。
- Q61（`Canvas.test.tsx` 类型标注）：提交 `77a461a`，文件在 W.06.01 白名单内。只把三处 `(unknown | null)[]` 改成 `unknown[]`，断言没有变。局部 `Canvas.test.tsx` 9/9 通过；`pnpm run lint` exit=0（0 errors / 29 warnings）。这次提交之后，三个叶子的 relay check 已在干净工作树上重跑并通过（见独立验证表）。符合（复核：anydoor-backend，2026-12-07）。
- e128b75（W.06.01 §6.8 hovercard 行为测试，Q67 ③）：复核者 anydoor-frontend（2026-12-07 16:05，只读，不是 K433 hovercard 测试的实施者），结论**符合**，不退回。
  - 范围：只改了 `web/src/canvas/Canvas.test.tsx`（在白名单内），新增 111 行、删除 1 行，删除的那行只是 import 加了 `afterEach`；已有断言没有改。
  - 定向运行：`pnpm exec vitest run src/canvas/Canvas.test.tsx`，exit=0，1 个文件 13 条通过（原 9 条加新 4 条）。没有跑整片，也没有跑 gates。
  - 覆盖（对照任务包 §6.8）：①有时间：断言理由、时间、操作者三项，`dt` 为 3 个。②无时间：history 里没有记录时 `dt` 为 2 个；全局 setup 的网络拦截保证没有发请求。③撤销：断言 `revertOp('op1')`，`locate` 只调一次且参数为 `x1`（即 touched[0]），卡片随后关闭。④touched 为空：调了 `revertOp`，没有调 `locate`。
  - 隔离：`vi.importActual` 只在 hovercard 用例里取真实 `CanvasOverlays`，已有用例仍使用文件顶部的 mock。真实组件依赖的 `@/state/hooks` 仍走本文件的 mock，`@floating-ui/dom` 的 mock 只影响 Popover 定位，已有用例不渲染 Popover。全局 setup 每条用例后会 `cleanupRendered`、清空 body、`restoreAllMocks`；本文件的 `afterEach` 会清理 `fakeEnv`。没有发现测试之间互相污染。
  - 建议（不阻塞）：a) `r.unmount()` 写在断言之后，断言一旦失败 root 就留着，靠全局清空 body 兜底，建议移到 `afterEach`；b) 撤销用例只等一个微任务，`undo` 以后多一层 await 就会误判，建议改用 `vi.waitFor`；c) touched 为空的用例没有断言卡片已关闭；d) 没有覆盖 `status!=='done'` 分支，Q67 也没有要求。
  - 对 #18 的影响：#18 原来“结论只依据代码”的限定现在有测试证据支撑，结论仍为符合。Q67 备注里“hovercard 没有专门测试”这一条可以关闭；编号问题（4 条 it 不带 W0601 编号）按 Q67 ③“只新增”处理，relay ⑤ 不受影响。

## 片级复评（2026-12-08，W.06.10 加入后）

- 评审者 / 验证者：anydoor-backend（非实施者；实施者 anydoor-frontend）
- 对象：`slice/m1-canvas-core` HEAD `5e66526`；W.06.10 `d008f2f..5e66526`
- 依据：任务包 `.relay/tasks/W.06.10.md`（docs_commit 199772a）；设计仓库 a409f04 中的 W.03.02、W.06.01 原文；沟通.md Q87、Q88、Q67；K442、K434、K446、K448

### 独立验证（G.02.06-R17）

| 叶子 | 命令 | 状态 |
|---|---|---|
| W.03.02 / W.06.01 / W.06.06 | `relay check` 各叶 | 沿用上表；W.06.01 依据已由 `1ae0504` 接受 a409f04（片级第⑥项的唯一失败点），本轮不重跑 |
| W.06.10 | `go run ./tools/relay check W.06.10 > .relay/w0610_indep_check.log 2>&1` | **anydoor-backend 独立运行：CHECK_EXIT=0，①–⑦ 全过，⑤ 17/17；Vitest 99 个文件 381 个测试、纽约时区 8 个文件 17 个测试全过；检查后工作树干净** |

### 复评表

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 2 | W.03.02 `useZoomPercent` | 符合 | a409f04 中 W.03.02 第 132 行写明沿用 W.03.05 的 `hooks.ts` 实现，本叶不改 `hooks.ts`；变更记录 K442 已从白名单移除 `hooks.ts`。Q38 关闭。已处理（复核：anydoor-backend，2026-12-08） |
| 17 | W.06.01 §6.5 摇树证据 | 符合 | a409f04 中 W.06.01 变更记录（K434/Q67）写明生产摇树证据由 W.11 验收，本叶 T15 已满足。已处理（复核：anydoor-backend，2026-12-08） |
| 20 | W.06.01 §4.2 `boundDoc()` | 符合 | a409f04 中 W.06.01 第 54 行的 `CanvasEngine` 签名已列出 `boundDoc`（K434）。已处理（复核：anydoor-backend，2026-12-08） |
| 22 | W.06.01 zh.ts 说明 | 符合 | a409f04 中 W.06.01 第 159 行已允许 `canvas.aria.root/roledesc` 与 `canvas.hovercard.reason/time/actor` 五个键，与 §6.8 一致（K434/Q67）。已处理（复核：anydoor-backend，2026-12-08） |
| 24 | W.06.10 白名单 | 符合 | `d008f2f..5e66526` 改了 14 个文件：`web/src/canvas/core/geom/` 下 11 个文件（都在实施卡白名单内），另 3 个是元数据 `RELAY.md`、`docs/relay/W.06.10.json`、`docs/relay/W.06.01.json`；没有碰 schema/、gen/、generated、tools/、render/、interact/、layout/、state/、ops/ |
| 25 | W.06.10 W0610-T1–T17 | 符合 | geom 测试里 17 个编号都有；relay ⑤ 17/17。T2 读取的共享资产与 main 一致：Agent 默认 h=359，in 为 context/model/prompt/role/tools，widgets 为 instruction/lifecycle/output_schema/rolecard（K446、K448）；T8 按 K445 内联表达式；T17 读取既有 `schema_expand_vectors.json` |
| 26 | W.06.10 T10 / Q87 | 符合 | 按 K446 方案 B：公共 `Geom.portPos` 对缺失节点或端口退回边线中点，纯函数 `portPosOf` 返回 null，与实施卡 T10 原文一致；Q87 关闭 |
| 27 | W.06.10 领取元数据 / Q88 | 符合 | `docs/relay/W.06.10.json` base=d008f2f6c2d6f010653b56325af2f9c61a1266a7（Q88 答复），docs_commit 199772a 保持不变（`relay diff` EXIT=0），state=delivered，stubs=[] |

统计（截至 d421811，原 23 行加新增 #24–#27，共 27 行）：没有未处理的“不符合 / 有疑问”。原 #2、#17、#20、#22 已按 K442/K434/Q67 处理；W.06.10 新增 4 行全部符合。（已被下方独立复评更新）

## 独立复评（2026-12-08，HEAD `d421811`）

- 评审者 / 验证者：anydoor-backend（非实施者）
- 依据：设计仓库 a409f04 中 W.06（第 140、243、377 行）、W.06.01（第 35、87、128、191 行）、W.06.12（第 41 行）、W.06.13（第 37 行）；沟通.md Q59、Q60（K433）；代码 `web/src/canvas/core/types.ts`、`engine.ts`
- W.06.10 JSON（state=delivered、head=1ae0504、base=d008f2f）已在 `5e66526` 提交，本轮无需再提交

| 叶子 | 命令 | 状态 |
|---|---|---|
| W.06.10 | `go run ./tools/relay check W.06.10 > .relay/w0610_indep_check2.log 2>&1` | **anydoor-backend 独立运行：CHECK_EXIT=0，①–⑦ 全过，⑤ 17/17；Vitest 99 文件 381 测试、纽约时区 8 文件 17 测试全过；检查后工作树干净**。未重跑 W.03.02/W.06.01/W.06.06、slice、gates |

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 28 | W.06 §4.4 / W.06.01 K434：minimap `mount(host)`、nest `mountCard(host)` 预留与 `mountSlot` 转交 | 符合 | K448/Q89 采用方案 B：W.06.01 本叶不扩 `ModuleFactories` 或 `NestApi`，未注入模块保持 `mountSlot` 空操作；W.06.12 实施卡定义 `createMinimap(ctx).mount(host)`，W.06.13 实施卡定义 `createNest(ctx).mountCard(host)`，由后续叶子负责接线；当前叶不返工（K448/Q89）。已处理（复核：anydoor-backend，2026-12-08） |
| 29 | Q59 / Q60 口径 | 符合 | K433 已裁决，a409f04 中 W.06.01 第 35、87 行（`stores` 缺省读 `CanvasStoresContext`，无 Provider 为 null）、第 128 行（hovercard 时间来源与 `canvas.hovercard.*` 键）已落实；前文第 19、75 行“待决 / 拟采纳”为旧文本遗留 |

统计（共 29 行）：未处理 0 项；全部结论为符合，或已处理。Q38、Q59、Q60、Q67、Q87、Q88、Q89 均已由设计依据或工程裁决关闭；W.06.10 独立验证通过。

## 最终收口（2026-12-08，main 6c25ed7）

- 片级统计（共 29 行）：未处理 0 项。#2（K442/Q38）、#17、#20、#22（K434/Q67）、#28（K448/Q89 方案 B）均已处理。
- 片级结论：无未处理意见，画布片已合入 main（8d8c8bd/6c25ed7），可进入合并后冻结流程。
- 上文“片级结论”“统计”“需要设计方决定”“复核：有疑问”等段落为历史记录，以本节为准。
