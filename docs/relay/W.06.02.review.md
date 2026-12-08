# W.06.02 视图变换 · 评审记录

- 评审者 / 验证者：anydoor-backend（非实施者；实施者 anydoor-frontend，G.02.06-R17）
- 分支 / HEAD：`slice/m1-canvas-render` / `876390f`；领取基线 `29e520d`（是 HEAD 的祖先，ANCESTOR_EXIT=0）
- 依据：设计仓库 `12f6fcd`；任务包 `.relay/tasks/W.06.02.md`；Q90 设计方答复（方案 B 登记 stubs；保留 `lod-3`，用 `[class~='lod-3']` 加 `visibility: hidden`）
- 范围：`git diff 29e520d..876390f` 共 15 个文件，即 7 个源文件、6 个测试文件、`docs/relay/W.06.02.json`、`RELAY.md`。设计仓库工作区里未提交的 B.06/B.06.06、P.09、树索引、接力日志、交接说明改动与本叶无关，不在依据清单里，不计入本叶 diff。
- 独立验证：`go run ./tools/relay check W.06.02` 只跑一次，原样输出存于 `/tmp/w0602_review_check.txt`（354 行），退出码 **0**。①–⑦ 全部通过；Vitest 上海 105 个文件 395/395，纽约 8 个文件 17/17；末行“== W.06.02 的检查全部通过 ==”。

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 要建 / 要改的文件（7 个源文件） | 符合 | diff 新增的源文件正好是 viewport/fit/wheel/animate/background.ts、background.css、resize.ts，没有其他源文件 |
| 2 | 测试文件授权（6 个 `*.test.ts` 登记为 stubs） | 符合 | `W.06.02.json` 相对基线只多了 `stubs` 里这 6 项（animate/background/fit/resize/viewport/wheel.test.ts），与 Q90 方案 B 一致；relay ① 通过 |
| 3 | 不许碰（viewStore.ts、shell/layout.ts、其他叶子目录、design/tokens.css） | 符合 | `--name-status` 里没有这些路径；core/ 下只改了 view/ |
| 4 | 契约与依赖（R14 ②③） | 符合 | 没有改 schema/、gen/、generated，没有新增依赖；relay ②③ 通过 |
| 5 | 测试不删、不跳过（R14 ④） | 符合 | 新测试里没有 `.skip(` 和 `.only(`；relay ④ 通过；提交说明称旧测试只做了 prettier 格式化 |
| 6 | 用例编号 W0602-T1…T12（R14 ⑤） | 符合 | 12 个编号都出现在测试名开头。T1、T8 各有一个以编号开头的辅助用例（T1/bg、T8/resize），编号不缺也不错；relay ⑤ 12/12 |
| 7 | §6.1 写视图 | 符合 | `write()` 遇到同值直接返回；transform 保留 2 位和 4 位小数；setView 只在 view 帧任务里执行，值不同时才写；T1 通过 |
| 8 | §6.3、§6.4 缩放、滚轮、合并、settle、预览关闭、文本框 | 符合 | `OWN_WHEEL` 包含 `[data-ctl="area"]`、`.hx-canvas__ui`；用 SETTLE_MS=120；T3、T4、T5、T11、T12 在 check 中通过 |
| 9 | §6.5 fit / reveal、§6.7 补偿 | 符合 | fit.ts 是纯函数；resize.ts 用 ResizeObserver 回调里测得的左边缘位移做 `compensate`；T6、T7、T8 通过 |
| 10 | §6.6 过渡（令牌、减少动效、pointerdown 中止） | 符合 | 时长和曲线只在构造时和主题 `motion` 变化时用 `getComputedStyle` 读；解析失败只 `console.warn` 一次；`reducedMotion()` 或 dur≤0 时直接跳到目标；T9、T10 通过 |
| 11 | §6.8 背景与 `lod-3` 规则 | 符合 | 颜色只用 `--hx-grid-dot`/`--hx-accent-weak` 令牌；光晕动画写在 `prefers-reduced-motion: no-preference` 里，并在 `html[data-motion='reduce']` 下关闭；`[class~='lod-3'] .hx-canvas__bg::after { visibility: hidden; }` 只隐藏颗粒和柔光层，不用 display（U.10.06-R1，Q90）；stylelint 由 ⑦ 覆盖并通过 |
| 12 | 禁止事项：帧任务里不测量布局 | 符合 | `getBoundingClientRect` 只出现在 viewport.ts 第 31、192 行（构造、尺寸回调）和 resize.ts 第 10、14 行（构造、观察回调）；`getComputedStyle` 只在 `readTokens` 里；view/input 帧任务里都没有 |
| 13 | 依据未变、构建检查（R14 ⑥⑦） | 符合 | relay ⑥⑦ 通过 |
| 14 | 跨叶用例 W0602-T13 | 符合 | 按 K450 归 W.12 的 Playwright，不算本叶完成条件，本叶没有实现，正确 |

结论：14 项全部符合，0 项不符合，0 项有疑问，没有未处理的评审意见。

备注（不影响结论）：实施者记录的 `pnpm run check` 脚本在 web/package.json 中不存在，任务包“必须通过”只要求 relay check，不影响本叶。
