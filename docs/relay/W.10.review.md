# W.10 验证与评审（W10-T14 测试归类修正）

- 验证者 / 评审者：接管方（Quick）。**项目负责人 2026-12-04 人工授权特殊情况，实施、验证、评审由同一方完成**，不符合 G.02.06 常规“另一方”要求，在此明示。
- 代码基线 / HEAD：`main` → `60b0c21`，分支 `fix/W.10-t14-node-env`。
- 设计依据：`df75ce1`（含裁决 `37ca079`）；上报单 `反馈/2026-12-04_W.10_T14前端测试超时阻塞整仓验收.md`。

| # | 项 | 结论 | 说明 |
|---|---|---|---|
| 1 | 白名单 | 符合 | 仅改 `web/vitest.config.ts` 一行（`NODE_DIRS` 增加 `src/lib/i18n/zh.test.ts`）与领取记录；relay ① 通过 |
| 2 | 不放宽测试 | 符合 | 超时阈值 5000ms、断言、样例、测试编号均未改；无 skip/retry；relay ④ 通过 |
| 3 | 归类正确性 | 符合 | `zh.test.ts` 不引用 document/window/render/screen/@testing-library；W10-T13/T14 均为纯 Node/ESLint API |
| 4 | 根因证据 | 符合 | 修复前：node 单跑 1465ms、jsdom 单跑 2253ms、jsdom 全量 4144ms；原失败日志 SHA-256 `b5b42b16…` 保留未改 |
| 5 | 完整门禁 | 符合 | `go run ./tools/relay check W.10` ①–⑦ 通过（15/15，未用 --no-build）；上海 60/167、纽约轮 8/17 通过；W10-T14 2585ms / 1179ms |
| 6 | 安全扫描 | 符合 | `pnpm -C web audit --audit-level high --prod`：No known vulnerabilities |
| 7 | lint | 符合 | 0 errors；25 个 warning 为既有 react-refresh 提示，非本次引入 |

结论：批准合并。
