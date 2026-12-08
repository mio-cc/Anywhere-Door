# 评审 · C.14（第 5 片）

- 评审者：Codex · 2026-11-24
- 依据：设计仓库 `72bc633`；C.14 任务包和领取记录 `docs/relay/C.14.json`

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | C.14 §2 输出清单、`main.go` 子命令 | 符合 | `tools/gen/generate.go`、`main.go` 对应文档 §2 的清单；`tokens`、`icons`、`fonts` 子命令均按“缺省”返回 `1`，未越权扩展生成器职责。 |
| 2 | C.14 §3 类型映射、`model.go` / `golang.go` / `typescript.go` | 符合 | `anon`、`fill`、`fieldsOf`、`refType`、`nameForLoc` 与 Go/TS 字段映射一致；`Timestamp` 走自定义类型，Go 与 TS 都保留精度并按文档输出; `gen/types.go` 与 `web/src/lib/protocol/generated/types.ts` 中的 `Op`、`Session`、`MessageBlock` 已抽查，字段与文档一致。 |
| 3 | C.14 §4 R1–R3 判别联合、`unionSource` | 符合 | `Op`、三个事件流按判别字段生成；`MessageBlock`、`MessageRef`、`Impl` 正确识别为整体联合。校验型 `if/then` 的 `Expiry`、`DataNodeState` 未被误当成联合，`cause` 仍按 `to` 约束。 |
| 4 | C.14 §4 R5–R7、§5.2 命名与常量 | 符合 | `node_ids`、`tool.L0`、事件常量按流取类型、`NodeTypeResource`、`SseResync` 等命名均与文档相符；`names.go` / `consts.go` 含重名检查。 |
| 5 | C.14 §4 R8 字段映射、`wire.go` / `wire.ts` | 符合 | `WIRE_TYPES` 按类型生成，`Mandate.overrides`、`NodeDef.params`、`Node.params`、`Message.usage` 等字段映射与文档示例一致；判别联合与整体联合的区分正确。 |
| 6 | C.14 §4 R9 字段名检查、`checkFieldName` | 符合 | `checkFieldName` 拒绝 `x_2`、尾部下划线和连续下划线等非法字段名，字段名往返无损。 |
| 7 | C.14 §5.3 数据表与文案、`tables.go` / `messages.go` | 符合 | YAML 读取严格限定字段，动作、Op 种类、actor、状态与 schema 枚举一致; `ERRORS`、`ASSIGN` 键集合检查存在。 |
| 8 | C.14 测试 C14-T1–T7 | 符合 | 测试期望按文档手写，不是从生成物反抄；T5 覆盖状态机表，T6 覆盖字段映射，T7 覆盖数据表与文案。 |
| 9 | C.14 RELAY.md 自主决定 | 符合 | 字段排序、`DecodeAs[T]`、整体联合 `{Kind, Raw}`、默认值仅处理标量层面等自主决定与 §3、§4、§5 的边界一致，未引入未约定的行为。 |

## 实施者处理

---

# 评审 · C.14（m1-layout-contract 修复片，第二轮）

- 评审者 / 验证者：anydoor-frontend（不是 C.14 实施者）· 2026-12-08
- 依据：设计仓库 90d4a0b（K443、K444）；任务包 `.relay/tasks/C.14.md`；沟通.md Q82、Q83
- 被评审范围：`c762d00..2ef263e`（0ac47c8、780b556、e772c81、523f083、2ef263e）
- 独立命令（原始退出码）：
  - `go test -count=1 ./tools/gen`：ok，EXIT=0
  - `go test -count=1 -run TestLayout -v ./tools/gen`：C14-T11 8 个子用例、T12 7 个、T13 8 个（7 个 tokens 子命令 + 1 个默认生成）全部 PASS，EXIT=0
  - `go run ./tools/relay check C.14`（完整，含 ⑦）：①–⑦ 通过，⑤ 覆盖 13/13，EXIT=0；Vitest 上海 87/293、纽约 8/17 全过
  - `git diff --check c762d00..HEAD`：EXIT=0；`cmp schema/builtin/layout.yaml internal/app/assets/schema/builtin/layout.yaml`：EXIT=0；`git status --short`：空

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | C.14 §5.3、§5.4；W.06.10 §5.1 `layout.yaml` 字段与数值 | 符合 | `schema/builtin/layout.yaml` 有 21 个键，键名、顺序和数值逐项和 W.06.10 §5.1 的设计稿一致（node_w 236 … place.scan_max 50，compact_types 6 项） |
| 2 | §5.3 严格解析；C14-T11 | 符合 | `tools/gen/tables.go` 的 `readLayout`：所有字段用指针区分“没写”和 0，经 `readYAMLStrict` 拒绝未知键；能报出缺字段、负数、compact_types 重复或含空白、tidy/place 子键缺失或多余。T11 的 8 个反例都断言了错误文本 |
| 3 | §5.4 Go `LayoutTable`/`Layout` 与 TS `LAYOUT` 同源 | 符合 | `emitTables` 只调用一次 `readLayout`：Go 由 `emitLayoutGo` 按同一字段表输出（int64、[]string、LayoutTidy、LayoutPlace）；TS 用 `addTS` 输出 YAML 原文（`as const`，键保持 snake_case）。生成物里没有第二份常数；T11 同时断言了 `gen.Layout` 和 tables.ts 的内容 |
| 4 | §5.4 `layout_vectors.json` 资产与结构校验；C14-T12 | 符合 | 资产里的 1 条向量与 W.06.10 §5.2 一致。`readLayoutVectors` 检查：合法 JSON 数组且非空、name 非空且唯一、def/node/expect 存在、expect.w/h 为非负整数、in/out/widgets 为字符串数组。默认生成会调用它（generate.go:48）；T12 的 7 个反例有真实断言。只校验形状，没有实现几何算法 |
| 5 | §5.3、§5.5 tokens 子命令与默认生成共用 7 个令牌检查；C14-T13 | 符合 | main.go:24（`tokens`）和 generate.go:44（默认生成）都调用 `generateTokensWithLayout` → `readLayout` + `checkLayoutTokens`。7 个映射与 §5.3 一致；CSS 值必须是带 px 的整数，报错写明 YAML 字段、令牌名和两边数值。T13 对 7 个令牌分别走 tokens 路径，另有 1 个用例走默认 `Generate`，并断言错误文本 |
| 6 | 实施卡说明：`design/tokens.css` 只读 | 符合 | diff 里没有 design/；7 个令牌的现值（236/184/38/24/28/20/10px）与 YAML 相等 |
| 7 | 实施卡说明：`web/src/lib/protocol/index.ts` 只新增 LAYOUT 转发 | 符合 | 只增加了一行 `LAYOUT,`，保留了 SHORTCUTS 等已有转发 |
| 8 | K444：`internal/app/assets/schema/builtin/layout.yaml` 逐字节复制 | 符合 | cmp EXIT=0；`git diff --name-only c762d00..HEAD -- internal/` 只有这一个文件，资产测试和嵌入代码都没动 |
| 9 | G.02.05-R1、R30；Q.01-R7 生成物与既有测试 | 符合 | gen/tables.go 和 generated/tables.ts 由生成器产出，⑦ 显示生成物改动 0；diff 里没有被删除的 `func Test`，也没有新增 t.Skip、.skip(、.only(；C14-T1–T10 仍然存在且通过 |
| 10 | relay check 七项、白名单、提交信息 | 符合 | relay check C.14 EXIT=0；12 个改动文件都在白名单内或属于总是允许的文件；提交信息格式为 `类型(C.14): 中文`，正文末行是 `Refs: C.14` |

结论：10 行全部符合，没有不符合，也没有有疑问。本叶独立评审通过。

## 实施者处理（第二轮）
无需处理。

---

# 评审 · C.14（第三轮：K446 向量资产修复）

- 评审者 / 验证者：anydoor-frontend（不是 C.14 实施者）· 2026-12-08
- 依据：设计仓库 88018bf（K446）；任务包 `C:\Users\Administrator\Desktop\harness\.relay\tasks\C.14.md`；`relay diff C.14` EXIT=0，领取后依据没有改过
- 被评审范围：`slice/m1-layout-vector-fix`，合并基点 eeb5ceb 起的 fa829a1（领取）、719bdc8（资产）、fd5f409（交付记录）
- 独立命令（在 C:\Users\Administrator\Desktop\harness 上运行，原始退出码）：
  - `go run ./tools/relay check C.14`：RELAY_CHECK_EXIT=0，①–⑦ 全部通过，⑤ 覆盖 13/13；⑦ 中 Vitest 293/293、17/17 通过
  - `go run ./tools/gen`：GEN_EXIT=0；之后 `git status --porcelain` 0 行（无生成物漂移）
  - `go test ./tools/gen -run TestLayout -v -count=1`：TESTLAYOUT_EXIT=0，C14-T11 8 个、T12 7 个、T13 8 个子用例，`--- PASS: TestLayout`
  - `cmp schema/builtin/layout.yaml internal/app/assets/schema/builtin/layout.yaml`：CMP_EXIT=0

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | §5.4 / C14-T12 向量值与内置 NodeDef、K446 一致 | 符合 | 719bdc8 只改 Agent 默认项：h 307→359，in 为 context/model/prompt/role/tools，widgets 为 rolecard/instruction/output_schema/lifecycle；w=236、out=[result] 不变。内置 Agent 有 5 个输入、4 个常用参数（instruction 为高行），按 W.06.10 §6.2 得 38+12+5×24+13+92+28×3=359 |
| 2 | 只改允许资产、无生成物漂移 | 符合 | 合并基点起只改 RELAY.md、docs/relay/C.14.json、schema/examples/layout_vectors.json，均在白名单或总是允许范围；gen 后 0 行改动；同步副本 cmp 一致 |
| 3 | C14-T11、T12、T13 | 符合 | TestLayout 全部 PASS，EXIT=0 |
| 4 | relay check ①–⑦，⑤ 13/13 | 符合 | RELAY_CHECK_EXIT=0，“C.14 的检查全部通过” |
| 5 | 提交与 RELAY 记录格式 | 符合 | 719bdc8 `fix(C.14): …`、fd5f409 `docs(C.14): …`，正文末行均为 `Refs: C.14`；RELAY.md 顶部 08:35 交付条目按模板填写 |

结论：5 行全部符合，没有不符合，也没有有疑问。本轮独立评审通过。

## 实施者处理（第三轮）
无需处理。

---

# 评审 · C.14（第四轮：K448 向量控件顺序）

- 评审者 / 验证者：anydoor-frontend（不是 C.14 实施者）· 2026-12-08
- 依据：设计仓库 a409f04（K448）；任务包 `C:\Users\Administrator\Desktop\harness\.relay\tasks\C.14.md`；`relay diff C.14` EXIT=0，领取后依据没有改过
- 被评审范围：`slice/m1-layout-vector-fix-2`，从合并基点 e8daf2a 起的 7ee3335（领取）、a3d14cb（资产）、5ed780c（交付记录）
- 独立命令（在 C:\Users\Administrator\Desktop\harness 上运行，原始退出码）：
  - `go run ./tools/relay diff C.14`：RDIFF_EXIT=0
  - `go run ./tools/gen`：GEN_EXIT=0；之后 `git status --porcelain` 0 行（没有生成物漂移）
  - `go test ./tools/gen -run TestLayout -v -count=1`：TESTLAYOUT_EXIT=0
  - `cmp schema/builtin/layout.yaml internal/app/assets/schema/builtin/layout.yaml`：CMP_EXIT=0
  - `git diff --check e8daf2a..HEAD`：DIFFCHECK_EXIT=0
  - `go run ./tools/relay check C.14`：RELAY_CHECK_EXIT=0，①–⑦ 全部通过，⑤ 覆盖 13/13；⑦ 中 Vitest 293/293、17/17 通过；检查后工作树 0 行改动

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | §5.4 / C14-T12 向量与内置 NodeDef、K448 一致 | 符合 | a3d14cb 只把 Agent 默认 widgets 改为 instruction/lifecycle/output_schema/rolecard。`schema/examples/builtin_nodedefs_vectors.json` 里 Agent params 按键名排序，`ui.group=常用` 的四个参数就是这个顺序；w=236、h=359、in、out 都没变 |
| 2 | 只改允许的资产，没有生成物漂移 | 符合 | 从合并基点起只改了 RELAY.md、docs/relay/C.14.json、schema/examples/layout_vectors.json；gen 之后 0 行改动；同步副本 cmp 一致 |
| 3 | C14-T11、T12、T13 | 符合 | TestLayout 全部 PASS，EXIT=0 |
| 4 | relay check ①–⑦，⑤ 13/13 | 符合 | RELAY_CHECK_EXIT=0，输出“C.14 的检查全部通过” |
| 5 | 提交与 RELAY 记录格式 | 符合 | 7ee3335 `chore(C.14)`、a3d14cb `fix(C.14)`、5ed780c `docs(C.14)`，正文末行都是 `Refs: C.14`；RELAY.md 顶部 10:40 交付条目按模板写 |

结论：5 行全部符合，没有不符合，也没有有疑问。本轮独立评审通过。

## 实施者处理（第四轮）
无需处理。
