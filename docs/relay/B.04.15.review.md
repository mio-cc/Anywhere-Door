# B.04.15 初步独立静态评审

- 评审者：`anydoor-apikey-astra`（非实施者；此记录为辅助静态核对，不替代按工作备忘安排的前后端交叉评审）
- 范围：任务包 `.relay/tasks/B.04.15.md`；基线 `f741bcb` 至实现提交 `77657bf`、`a2e0e66`，以及生成提交 `0260998`。
- 方法：只读核对；评审者未运行测试或生成器。

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 卡1：`PresenceReport` schema 与 x-version | 符合 | 封闭对象；editing 必填且唯一；scope 可省略并限于 root/ULID；cursor 可选、封闭且 x/y 必填；不含 actor；x-version 1.1→1.2，符合 K464-R21。 |
| 2 | 卡2：B0415-T1 合法例 | 符合 | 覆盖空 editing、省略 scope/cursor、root、容器形状 scope、负坐标 cursor。 |
| 3 | 卡2：B0415-T2 反例 | 符合 | 覆盖缺 editing、多 actor、非法 scope、cursor 缺 x/y、重复 editing。非阻塞建议：增加 cursor 内层额外字段的专门反例。 |
| 4 | 卡2：B0415-T3/T4 | 符合 | 结构名清单加入 PresenceReport；既有结构差异未见修改。非阻塞建议：T4 的结构数量/样例断言不是旧 schema 逐字节不变快照。 |
| 5 | 生成提交 `0260998` | 符合 | Go/TypeScript 类型及 wire 映射与 schema 的字段形状一致；schema 校验层负责拒绝未知字段，生成类型/wire 映射本身不承担封闭性校验。位置：`gen/types.go:1860-1874`、`web/src/lib/protocol/generated/types.ts:1873-1887`、`web/src/lib/protocol/generated/wire.ts:1734-1745`、`schema/api.schema.json:597-635`。 |

## 实施者处理

本次辅助静态评审未列出“不符合”或“有疑问”项，无阻断性契约偏差；上表两项属于不改变本次合规结论的测试增强建议。B.04.15 整叶门禁的失败另见 `RELAY.md` 与 `.relay/B.04.15-relaycheck.log`，不由静态评审替代。

## 评审边界

此辅助评审不等同于前后端交叉评审；按工作备忘，正式交叉评审仍待前端线完成。运行时 actor 映射及 K464-R21 下游校验属于后续产品叶子，不在 B.04.15 的 schema/test 范围内。

---

# B.04.15 正式交叉评审

- 评审者：anydoor-frontend（前端线；非实施者 anydoor-backend，G.02.06-R17）
- 日期：2026-12-10
- 依据：任务包 `.relay/tasks/B.04.15.md`（设计提交 787b7ef）；实施卡与 §4.2/§4.3（K464-R21）
- 范围：`f741bcb..a2decc8`（77657bf、a2e0e66、0260998、03af190、8d0ebec 及 RELAY/claim 记录提交）
- 方法：只读核对 diff、文件行号与原始门禁日志；评审者未运行测试、生成器或门禁，未改代码。上方 Astra 辅助记录仅作参考，不作为本结论依据。

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 文件白名单（任务包 B 节） | 符合 | `git diff --name-only f741bcb..a2decc8` 共 10 个文件：7 个在实施卡白名单内，`RELAY.md`、`docs/relay/B.04.15.json`、`docs/relay/B.04.15.review.md` 3 个属总是允许；未触碰 `engine/`、`cmd/`、`tools/gen/`、`tools/relay/`、`tools/build/`、`tools/schemacheck/api_test.go`；`internal/` 只改逐项列出的 `internal/app/assets/schema/api.schema.json`。`gen/consts.go`、`gen/union.go`、`generated/consts.ts` 未变，符合“改不到的生成物不改”。 |
| 2 | §4.2 PresenceReport 结构（K464-R21） | 符合 | `schema/api.schema.json:597-636`：`type: object`、`additionalProperties: false`、`required: [editing]`；`editing` 为 `Ulid` 引用数组且 `uniqueItems: true`；`scope` 可选，pattern `^(root\|[0-9A-HJKMNP-TV-Z]{26})$` 与 §4.2 逐字一致；`cursor` 可选、封闭、`required: [x, y]`、x/y 为 number（不限制负数）；不含 `actor`。图内归属检查按 §4.2 留给 B.06.10，本叶不实现，正确。 |
| 3 | §4.3 文件头 | 符合 | `schema/api.schema.json:4-5`：`x-version` 1.1→1.2；`title` 改为“HTTP 接口与存储共用的结构（正文在 B.04.15）”，与 §4.3 一致；只增不改（C.01-R17）。 |
| 4 | §2 / §6 不改已有结构 | 符合 | schema diff 仅有文件头两行与 `PresenceReport` 新增块（插在 `UndoRequest` 后、`RunStart` 前），未改动其他 `$defs`。 |
| 5 | B0415-T1 合法例 | 符合 | `tools/schemacheck/api_m1_test.go:53` m1Valid 加入 `{"editing": []}`（空 editing、省略 scope/cursor）；`:137-144` 另测两个 editing、显式 `root`、容器 ULID scope、容器 scope 加负数 cursor `{x:-12.5,y:340}`。覆盖实施卡所列全部情形。测试名以编号开头 `:97`。 |
| 6 | B0415-T2 反例 | 符合 | `api_m1_test.go:194-199`：缺 editing `{}`、额外 `actor`、scope 为“子图”（/scope）、cursor 缺 x、cursor 缺 y（/cursor）、editing 重复 ULID（/editing），逐项对应实施卡。测试名 `:147`。非阻塞建议：可补 cursor 内层额外字段反例，实施卡未要求，不影响结论。 |
| 7 | B0415-T3 前端要用的结构名 | 符合 | `api_m1_test.go:205` 起未被本次修改，仍断言 W.04.04 §3.5 的 M1 结构名；`m1Names`（`:77`）按字母序加入 `PresenceReport`。 |
| 8 | B0415-T4 已有结构不变 | 符合 | `api_test.go` 未改（不在 diff 中）；`api_m1_test.go:220` 的 T4 照常存在；最终门禁中 schemacheck 通过。 |
| 9 | 生成物 `0260998`（§5，C.14-R5） | 符合 | `gen/types.go:1860-1874`、`web/src/lib/protocol/generated/types.ts:1873-1887`、`generated/wire.ts:205-206,1734-1746` 类型名与 `$defs` 名一致；`editing` 必填非指针，`scope`/`cursor` 可选（Go 指针+omitempty、TS `?`）；cursor 内联类型命名 `PresenceReportCursor`。最终门禁“gen：13 个生成物，改了 0 个”，说明与 schema 一致、非手写偏差。 |
| 10 | 嵌入副本 `03af190` | 符合 | 实施卡要求与源逐字节一致：diff 中两文件 index 同为 `62b97ce..e8520b7`（同一 blob），`cmp` exit=0；未改 B0600-T1 与 `TestAssetsCopyMatchesSource`。 |
| 11 | 前端 FromWire 别名 `8d0ebec` | 符合 | `web/src/lib/protocol/types.ts:202-203` 为 `export type PresenceReport = FromWire<gen.PresenceReport>;`、`export type PresenceReportCursor = FromWire<gen.PresenceReportCursor>;`，形式与实施卡逐字一致，按字母序位于 `Pos` 与 `Proposal` 之间；W0403-T9 未改（测试文件不在 diff 中）。前端视角：snake_case 原始类型只在 `lib/protocol/` 内部导入，符合 W.04.04。 |
| 12 | 提交规范（G.02.06-R8） | 符合 | 各提交信息均为 `类型(B.04.15): 中文描述`，按实施卡分步提交（schema、测试、生成、副本、别名分开）。 |
| 13 | 最终门禁 `.relay/B.04.15-final-relaycheck.log/.exit` | 符合 | 原始日志在 HEAD a2decc8：①–⑥ 全部通过、⑤覆盖 4/4、⑦ `go run ./tools/build -check` 通过（golangci-lint 0 issues，lint 仅既有 warning），末行“B.04.15 的检查全部通过”；`.exit` 为 0。 |

## 结论

13 符合 / 0 不符合 / 0 有疑问。无阻塞，B.04.15 严格符合任务包、实施卡与 K464-R21，可交设计方按流程合并与冻结。非阻塞建议（cursor 内层额外字段反例）不属本叶完成条件，是否补由设计方决定。
