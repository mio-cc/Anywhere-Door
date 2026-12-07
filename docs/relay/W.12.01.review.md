# W.12.01 独立评审

- 评审者 / 验证者：anydoor-backend（不是本叶实施者；实施者是 anydoor-frontend）
- 日期：2026-12-07
- 依据：设计仓库 5c47c86（docs/relay/W.12.01.json；设计依据 2da945b，补记 5c47c86）
- 被评审提交：622a8d7（实现）、9001cf2（交付记录）；分支 slice/m1-api
- 验证命令：`go run ./tools/relay check W.12.01`（完整，不带 --no-build）EXIT=0，①–⑦ 全部通过，⑤ 覆盖 0/0（实施卡没有新增用例）；`pnpm -C web run test:ids` EXIT=0；`npx vitest list --project <jsdom|node|lint-heavy> --filesOnly` 分项目列出文件

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 白名单（实施卡“要建 / 要改的文件”） | 符合 | 622a8d7 只改了 web/vitest.config.ts、nav.test.ts、registry.test.ts、Button.test.tsx；zh.test.ts 不需要改。relay ① 通过 |
| 2 | §4 普通 jsdom / node 项目排除四个文件 | 符合 | vitest.config.ts:54 jsdom 的 exclude 包含 ...LINT_HEAVY；:64 node 的 exclude 包含 ...LINT_HEAVY。zh.test.ts 同时在 NODE_DIRS（:23）和 LINT_HEAVY 里，被 node 项目的 exclude 排除。实测 jsdom、node 两个项目的文件清单里都没有这四个文件 |
| 3 | §4 lint-heavy 只含四个文件、node 环境、fileParallelism=false、sequence.groupOrder=1 | 符合 | vitest.config.ts:30-35 逐个写出四个文件，不用通配；:67-77 name=lint-heavy、environment=node、setupFiles 和其他项目相同、fileParallelism=false、sequence.groupOrder=1。实测 lint-heavy 列出的正好是这四个文件 |
| 4 | §5 验收 4：include/exclude 互斥且覆盖完整 | 符合 | 实测 jsdom 49 + node 34 + lint-heavy 4 = 87 个文件，去重后仍为 87，没有重复；和 check 里 TZ=Asia/Shanghai 的 87 个测试文件一致 |
| 5 | §4 三个原 jsdom 文件保留环境语义 | 符合 | nav.test.ts、registry.test.ts、Button.test.tsx 第 1 行加了 `// @vitest-environment jsdom`，第 2 行写了原因（符合 W.12 §6.2“文件头写标记并注明原因”）。zh.test.ts 原来就在 node 项目里，lint-heavy 也是 node 环境，语义不变 |
| 6 | §2 / G.02.05-R30 不新增、删除、跳过或放宽测试 | 符合 | `git diff cb459f1 622a8d7 -- web/src` 只有 6 行新增，都是上面说的注释；没有出现 .skip( / .only( / timeout 的改动；relay ④ 通过；test:ids 中 W0201-T1/T6、W0204-T8、W0801-T13、W10-T14 各出现一次，没有重复 |
| 7 | §5 验收 1 双时区 | 符合 | check 中 TZ=Asia/Shanghai 87 个文件 293 个测试全部通过；TZ=America/New_York 8 个文件 17 个测试全部通过。四个文件都由 lint-heavy 运行：Button 3710ms、nav 3344ms、registry 3265ms、zh 1655ms（纽约时区那轮 zh 1691ms），都没有超时 |
| 8 | §5 验收 3 lint / build | 符合 | pnpm -C web lint 0 errors / 27 warnings（warnings 都是已有的 react-hooks、react-refresh 提示，不在本叶文件里），Prettier 通过；⑦ build -check 通过。go test、golangci-lint、depcheck、quirkscheck、typenamecheck 都通过 |
| 9 | §5 验收 5 / 依据 / 交付记录 | 符合 | relay ⑥ 通过；没有改 tools/、schema/、gen/、package.json、eslint.config.js；RELAY.md 23:15 的交付记录和命令实际输出一致；W.12.01.json 仍是 claimed，按 G.02.06-R23 等 m1-api 整片验证时统一写入，不手改 |

结论：9 行全部符合，没有不符合，也没有有疑问。本叶独立评审通过。说明：本次是单叶 check，整片 `relay slice m1-api` 还没有在这次改动之后重跑，四个超时在整片门禁里是否消失要以那次结果为准。
