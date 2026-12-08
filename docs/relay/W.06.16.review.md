# W.06.16 画布生产装配 · 交叉评审

- 范围：`9b0b858..4b78d79`（最终产品/测试端点，第二次重基到 main 9b0b858 后；其后 27c5ccd、8edf005、f4af09d、d291aba 只改评审文件和 docs/relay/W.06.16.json，没有产品变化）
- 第二次重基映射（main 9b837c3→9b0b858；9b0b858 只新增 B06 stale 领取元数据和 RELAY 记录，没有产品或依赖变化）：9d60e69→66ecf4b、1253c5b→1d7c57f、d1177be→b46c9bf、819d51a→d18cb6b、cc97a0a→48ad325、9120968→1cebba7、7cbeea3→0355604、52bc307→a03753f、9d63fe4→ebf5d5d、4dbee5d→1da3f9d、89d4074→53bd776、433d3d0→6c3784f、882f08e→984cafc、e6465e5→4b78d79、77cb9b6→27c5ccd、709264c→8edf005、0071439→f4af09d。`git range-diff 9b837c3..0071439 9b0b858..f4af09d`：17/17 全为 `=`；`git diff 0071439 f4af09d -- web/` 为空（EXIT=0）。claim JSON 已在 d291aba 更新为 base=9b0b858、head=4b78d79。评审者没有重新评代码：映射全为 `=` 且 Web diff 为空，评审结论原样沿用（anydoor-frontend，2026-12-09）
- 历史范围（第一次重基后）：`9b837c3..e6465e5`，加上最终元数据范围 `e6465e5..709264c`（只有 JSON 和评审文件，没有产品变化）（产品/测试头 9d63fe4 之后的尾部提交 e6465e5 只对 web/src/canvas/Canvas.assembly.test.tsx 做 prettier 格式化（+3/−1，把一行 expect(() => readFileSync(...)).not.toThrow() 拆成三行），断言语义不变；重基后产品/测试范围为 `9b837c3..9d63fe4`，重基前为 `7731070..e898ec9`，返工 06b63eb）
- 重基映射（main 9b837c3）：c9b896b→9d60e69、36973cd→1253c5b、200246a→d1177be、864c2bc→819d51a、ed67b91→cc97a0a、89bf59c→9120968、e898ec9→7cbeea3、e22314c→52bc307、06b63eb→9d63fe4。`git range-diff 7731070..06b63eb 9b837c3..9d63fe4`：产品/测试提交全为 `=`；仅 #1/#3/#4（chore/docs）为 `!`，差异只在 RELAY.md 解冲突上下文。`git diff 06b63eb 9d63fe4 -- web/` 为空（EXIT=0），改动文件仍只有 Canvas.tsx 与 Canvas.assembly.test.tsx。本条只读复核，未跑测试或门禁（anydoor-frontend，2026-12-09）
- 最终元数据复核（anydoor-frontend，非实施者，2026-12-09）：`git diff --stat e6465e5 709264c` 只涉及两个文件。77cb9b6 只改了本评审文件。709264c 只改了 docs/relay/W.06.16.json，state 从 claimed 改成 delivered，新增 head=e6465e57c61cfd3b7b4ea0a981f4f179763e65be，claim 的 head 指向产品和测试的最终头 e6465e5。709264c 这条 head 元数据提交本身不含代码。两条提交都没有产品或测试改动，结论 14/0/0 不变。本条只读 git，没有重跑测试或门禁（以父方最终 O.02 在 9b837c3..e6465e5 上 EXIT=0、T1–T4 4/4 为准，原始日志在 harness/.relay/gates/m1-canvas-assembly/）
- 依据：任务包 W.06.16（设计仓库 6220455）§4–§7 与实施卡
- 评审者：anydoor-backend（未参与本叶实施）；只读 git，未运行测试或门禁（重资源由父方 B.06.07 gates 占用）
- 结论：14 行，符合 14 / 不符合 0 / 有疑问 0（#9/#11/#13 经 06b63eb（重基后 9d63fe4）返工复核闭环）

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 白名单 | 符合 | 改动文件只有 `web/src/canvas/Canvas.tsx`、新增的 `Canvas.assembly.test.tsx`，以及总是允许的 RELAY.md、docs/relay/W.06.16.json |
| 2 | 不许碰 | 符合 | `git diff --stat` 显示 core/、state/、ops/、lib/protocol/、schema/、gen/、tools/、package.json、vitest.config.ts、Canvas.test.tsx 都没有改动 |
| 3 | §4 六模块真实工厂 | 符合 | Canvas.tsx 注入 createGeom、createPool、createViewport、createNodeNoteLayer、createEdgeLayer、createLodModule，都是生产实现；创建顺序由 MODULE_ORDER 决定，没有用空实现替代 |
| 4 | §4 nodes 局部组合 | 符合 | 两层各创建一次；sync 委托给两层；其他 NodeLayer 方法原样委托；dispose 先 notes 后 nodes，与创建顺序相反；没有新增 ModuleFactories 槽位。engine.destroy 会逆序调用 inst.dispose?.()（core/engine.ts 251-263），所以组合层的 dispose 一定会被调到 |
| 5 | §4 不重复安装 background/wheel/resize | 符合 | Canvas.tsx 没有另外安装这几个模块 |
| 6 | §4 五份 CSS | 符合 | node/edge/note/widgets/lod 五份 import 都在；background.css 由 core/view/background.ts:2 导入，入口没有重复导入 |
| 7 | 说明：不改既有事件转发、Provider、store 绑定、props | 符合 | diff 只有新增的 import、组合工厂和工厂表，其余逻辑未变 |
| 8 | W0616-T1 生产组合渲染 | 符合 | 用真实 Canvas、CanvasEngine 和工厂，绑定两个节点、一条连线、一张便签；断言 DOM 存在、节点和便签的 translate3d 坐标与文档一致、连线 d 非空 |
| 9 | W0616-T2 生产视图与 LOD | 符合 | zoomBy 和根元素 Ctrl+wheel 都改变了世界 transform、view store 和背景；缩放停下后，级别等于 lodOf(k1)，再缩小后为 lod-3 且不是 lod-2。不足：lod-2 是否出现取决于 lodOf(k1) 的值，没有固定断言“先进入 lod-2 再进入 lod-3”。建议补充断言 lodOf(k1)===2。已处理（复核：anydoor-backend，2026-12-09；06b63eb（重基后 9d63fe4）断言 k=0.5 为 2 级、k<0.3 为 lod-3 且无 lod-2、放大到 k≥0.55 回到 1 级） |
| 10 | W0616-T3 样式入口 | 符合 | 用正则静态检查五份 import 存在且对应文件存在，入口没有导入 background.css；没有用 computedStyle 代替截图验收；产品 build 由门禁执行 |
| 11 | W0616-T4 组合销毁 | 符合 | 已断言卸载后 rAF 队列为空、ResizeObserver 全部 disconnect、旧根上的 wheel 不再写 view store、再次挂载后一次 wheel 只写一次。不足：§6 不变量要求“没有节点 DOM 残留”，但没有直接断言。note.ts 的 dispose 只清空 Map，不移除 DOM，目前依靠 React 卸载 .hx-canvas。建议补充断言：host 内没有 [data-node-id]、[data-note-id]，或者 oldRoot.isConnected===false。已处理（复核：anydoor-backend，2026-12-09；06b63eb（重基后 9d63fe4）断言 host 内无 node/note/edge DOM 且 oldRoot.isConnected===false） |
| 12 | §5 不 mock 引擎和工厂、不读私有 ctx | 符合 | 测试文件里没有 vi.mock、没有访问 .ctx 或私有字段；只替换了 rAF、ResizeObserver、setTimeout、REST 客户端和路由，在 §5 允许的范围内 |
| 13 | §5 用已有类型构造夹具 | 符合 | stores 用 `as unknown as CanvasStores` 绕过了类型检查（run、model 为 null）；console.warn 被整体 mock 屏蔽（注释说是因为 jsdom 读不到动效 token），可能掩盖其他告警。请设计方裁决是否需要收紧。已处理（复核：anydoor-backend，2026-12-09；06b63eb（重基后 9d63fe4）改为 satisfies CanvasStores，console.warn 只放过与 viewport.ts:52 一致的 motion token 告警，其余在 afterEach 判失败） |
| 14 | 用例编号与既有测试 | 符合 | W0616-T1 到 T4 都写在测试名开头；Canvas.test.tsx 没有改；没有 skip 或 only |

## 非阻塞观察
- createNodeNoteLayer 里如果 createNoteLayer 构造时抛错，已经建好的节点层不会被释放。是否处理由实施者决定。
- Canvas.tsx 第 197 行的 workspaces.onDispose 登记没有对应的注销。这是原有的 store 绑定逻辑，实施卡要求不改，不计入本叶。

## 实施者处理
- 处理提交：06b63eb（重基后 9d63fe4；只改 web/src/canvas/Canvas.assembly.test.tsx，原有断言全部保留）
- #9：已改。去掉 lodOf 自比，改用固定阈值的独立期望：zoomBy(0.5) 后 k=0.5，断言为第 2 级（lod-2）；再缩小到 k<0.3，断言为 lod-3 且没有 lod-2；放大到 k≥0.55，断言回到第 1 级，lod-2 和 lod-3 都没有
- #11：已改。卸载后断言 host 里没有 [data-node-id]、[data-note-id]、[data-edge-id]，且 oldRoot.isConnected === false
- #13：已改。stores 改用 satisfies CanvasStores（run、model 是类型允许的 null），去掉 as unknown 整体强转。console.warn 不再整体屏蔽：只放过 '[canvas] motion token parse failed'，afterEach 断言没有其他告警
- T3：负断言只检查 import 行，含义仍是入口不重复导入 background.css
- 另外修了 lint 的 3 个 error（FakeRO 构造参数未使用、Probe 在渲染期写外部变量改到 useLayoutEffect、多余的类型断言）
- 验证：tsc --noEmit EXIT=0；vitest run src/canvas/Canvas.assembly.test.tsx 4/4 通过；eslint 两个文件 0 error、2 warning。修复前全量 pnpm test 通过（上海 112 个文件 437/437，纽约 8 个文件 17/17），test:ids EXIT=0
- 最终门禁（父方运行，评审者和实施者都没有自跑）：父方最终 O.02 gates 在 main 9b837c3..HEAD e6465e5 上整体 EXIT=0；精确 slice ①–⑥ 通过，W0616-T1–T4 4/4 通过
- 非阻塞观察①（createNoteLayer 构造抛错时节点层没有释放）：本叶不处理。卡里没有要求，两个构造函数目前都不会抛错；如果需要处理，请设计方另行指示
- 非阻塞观察②：同意，不属于本叶
