# m1-web-ops 评审记录（W.05）

- 评审者：anydoor-backend（不是 W.05 的实施者 anydoor-frontend）
- 日期：2026-12-06
- 分支：`slice/m1-web-ops`，HEAD `c442815`，基线 `270309d`（merge-base 与 `main` 相同）
- 依据：`.relay/tasks/W.05.md` 实施卡（设计仓库 ff77f25）

## 评审者独立运行的命令

| 命令 | 退出码 | 结果 |
|---|---|---|
| `go run ./tools/relay slice m1-web-ops` | 0 | ①–⑦ 全部通过；全量 web 测试 87 个文件、293 条通过，TZ 子集 8 个文件、17 条通过；⑦ build -check 通过 |
| `pnpm -C web run test:ids` | 0 | 通过 |
| `pnpm -C web lint` | 0 | 0 error、27 warning（都在已有文件里） |
| `pnpm -C web exec vitest run src/ops` | 0 | 9 个文件、31 条通过；W05-T15 500 节点最短 7.68ms |
| `ANYDOOR_PERF=1 pnpm -C web exec vitest run src/ops/typecheck.test.ts` | 0 | 7 条通过；500 节点最短 4.56ms（< 10ms） |

说明：此前有一次全量 web test 因 ESLint 样例并行超时没有通过；本次 slice 里的全量测试通过了。两次结果都如实记录。

## 结论表

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 要建 / 要改的文件（白名单） | 符合 | `git diff --name-only 270309d6b4d221bfbc936ad89772b12f2019ae14..HEAD`：除 `RELAY.md`、`docs/relay/W.05.json` 外，只有白名单里的 23 个文件 |
| 2 | 不许碰（state、protocol、generated、canvas、panels、schema、engine、internal） | 符合 | 上面的 diff 里没有这些路径 |
| 3 | 依赖 | 符合 | `web/package.json`、`pnpm-lock.yaml`、`go.mod`、`go.sum` 都没有改动 |
| 4 | W05-T15 计时只在 ANYDOOR_PERF=1 时判定（K413） | 符合 | `web/src/ops/typecheck.test.ts:233-234` |
| 5 | W05-T15 内置节点定义读 builtin_nodedefs_vectors.json，不解析 YAML（K410 ②、K417） | 符合 | `web/src/ops/typecheck.test.ts:237-240` |
| 6 | group / ungroup 不做乐观应用，只应用回声（K261 ⑥）；W05-T19 用合成回声 | 符合 | `web/src/ops/apply.test.ts:71-73` 断言 `isOptimistic('group')` 为 false；`web/src/ops/apply.ts:337-395` 只在回声时应用，ungroup 回声直接报 unsupported（M2） |
| 7 | 禁止：Op 里填 actor / approver / reason / taint，使用 `tmp:N`，用 localStorage | 符合 | `web/src/ops/queue.ts` 里没有 localStorage、`tmp:`、approver、taint；`actor` 只出现在 graph store 的 change 字段里（85、112、164 行），来自服务端回声 |
| 8 | 幂等键与 base_version（W05-T3、T6、T9） | 符合 | `queue.ts:318` 用 `max(confirmedVersion, ackVersion)`；409 重提时换新键（300 行）；重试沿用 `entry.idemKey`（326 行） |
| 9 | 手势最多每 250ms 提交一次，共用 groupId 和 coalesceKey（W05-T14） | 符合 | `web/src/ops/gesture.ts:5、16-17、28、62` |
| 10 | 测试用例覆盖 W05-T1–T22、T25 | 符合 | relay ⑤ 23/23；test:ids 通过 |
| 11 | W05-T23、T24 在其他叶子跑 | 符合 | 本叶子不算完成条件 |
| 12 | `docs/relay/W.05.json` 的 base / head | 符合 | 原来的 `head` = `a20c1b2`，不在重放后的分支历史里；原来的 `base` = `ade7b87`，不是当前分支的起点。重放后已校正为 base `270309d`（当前 main/merge-base）、head `c442815`（重放后的评审头），state 仍为 delivered。校正后的 claim 元数据和 relay check 一致。已处理（复核：anydoor-backend，2026-12-06） |

## 实施者处理

- 第 12 行：`docs/relay/W.05.json` 的 base 和 head 已经校正。base 改为 `578e4b4ac23e8b1a1528e8c48565833d37cfc18c`（当前的 merge-base/main），head 改为 `a65f6276af8812a900dc337a8327cd7dd1381bc6`（当前评审头），state 保持 delivered。没有改其他叶子，也没有改 web 代码。
