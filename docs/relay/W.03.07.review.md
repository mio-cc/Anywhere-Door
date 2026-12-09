# W.03.07 会话元数据刷新 · 交叉评审

- 范围：原交付 `11ebc9d..6ad8a6c`（2ae906d、c98f631、5f87b31、28e6fbc、3a0860a，6ad8a6c 只登记文档）；K465 返工 `6ad8a6c..1886c68`（fix），`f7e2ef6` 只登记依据和 RELAY。当前 HEAD 是 f7e2ef6
- 依据：任务包 `.relay/tasks/W.03.07.md`（设计仓库 6fb3491）§4–§10 与实施卡 T1–T6；原交付按 3fee7ec 实施，返工时用 `--resume --accept-docs` 接受了 6fb3491
- 评审者：anydoor-backend（没有参与本叶实施）。只读 git diff 和任务包，没跑测试、check 和门禁
- 结论：10 行，符合 10 / 不符合 0 / 有疑问 0（初评 6ad8a6c 时是 9 / 1 / 0，K465 复核 1886c68 后已处理）

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | §4 接口；§6-1；T1、T2 | 符合 | `SessionIngest` 新增 `refreshSessionMetadata` / `invalidateSessionMetadata`。`sessionEvent` 收到任意 `session.updated` 时，先保留 seq 和已知字段的即时展示，再调 `invalidateMeta`，`eventRouter` 没改。T1 先后用只带 updatedAt 的事件和带 title 的事件触发回取，断言六字段、模型覆盖已清除、强度表整体替换、activeGraphId 缺省即清除。T2 发混合事件后，完整 GET 覆盖事件里的值 |
| 2 | §6-2、§6-3；T3 | 符合 | `runWorker` 让同一 sid 只有一个 worker；记下请求开始时的代次，过期就丢弃并顺序补取；refresh 在已有 worker 时共用同一个 Promise。T3 断言共用 Promise、只有 1 个 GET 在途、旧结果不写入且 Promise 不提前 resolve、补取后才拿到最终值 |
| 3 | §6-4、§8；T4 | 符合 | 最新代次 GET 失败时抛出原错误，数据和 dirty 保留。过期的失败会被丢弃，继续追最新代次。事件入口用 `.catch` 吞掉错误，不自动重试。T4 断言显式调用 reject、旧值保留、事件入口没有未处理拒绝、GET 次数没有增加、invalidate 后能刷新成功 |
| 4 | §6-7；T5 | 符合 | `enable` 设为当前后非阻塞 refresh 并捕获错误；`activate` 改用 refresh，与 enable 共用 worker。`onResync` 和 `onOpen.reconnected` 先 invalidate，再走原来的 `routeSessionResync`。T5 断言 enable+activate 只发 1 个 GET、两种重连都先 invalidate 后 resync（invocationCallOrder）、`reconnected=false` 不刷新、重新启用会补取 |
| 5 | §6-5、§6-6 本地写入保护；T6 | 符合 | `optimistic`、`attachGraph`、`saveLastLocation` 都经 `beginWrite`/`endWrite` 登记；写入没结束时 worker 不发新 GET，也不应用旧 GET 的结果；只有最新代次的回滚会生效；`saveLastLocation` 忽略响应，但会在 finally 里结束登记。T6 覆盖旧 GET 不覆盖、较早 PATCH 失败的回滚不覆盖、attachGraph、saveLastLocation 结束后补取 |
| 6 | §6-8 loadList 与列表外 Session；T6 | 符合 | loadList 请求开始时记下各 sid 的代次；对请求后已失效或有写入在途的 sid 保留现有项；刚进入列表且仍 dirty 的 sid 会补取。列表外的 Session 不插入列表，refresh 仍返回服务端的 Session。T6 有对应断言 |
| 7 | §6-8 并行、updatedAt 与排序；T6 | 符合 | 代次按 sid 独立，不比较 updatedAt；`replaceItem` 沿用原有的排序规则。T6 断言 S1、S2 并行发 2 个 GET，S1 的 updatedAt 倒退不影响新旧判断，排序变为 [S2, S1] |
| 8 | §6-9 dispose；T6 | 符合 | dispose 释放全部 idle；之后迟到的结果不写 state，也不再补取；新的 refresh 以普通 Error 拒绝。T6 有对应断言 |
| 9 | 白名单、不许碰、禁止事项 | 符合 | 两次产品和测试改动只涉及 sessionStore.ts、sessionStore.test.ts、workspace.ts、workspace.test.ts；protocol、generated、routes、canvas、ops 和 eventRouter 都没改；没加依赖；没删除、跳过或放宽测试；用例名以 W0307-T1–T6 开头 |
| 10 | §6-6、§7、§10-5 两次 PATCH 反序都成功（K465） | 符合 | 初评 6ad8a6c 时判为不符合：`localWrite` 只在 `isLatest` 时设 clean，旧代次 PATCH 成功后既不推进 wanted，也不保持 dirty；`runWorker` 被唤醒后，只要 `clean===wanted && last` 就直接返回 last。所以 A 先发、B 后发、B 先成功、A 后成功又没有 SSE 回推时，不会再发 GET，等待中的共享 refresh 会拿到 B 提前 resolve。T6 也缺这个场景。已处理（复核 1886c68）：`localWrite` 遇到 `!isLatest` 的成功响应且没有 dispose 时，执行 `wanted += 1`，不写 state；写入全部结束后 `endWrite` 看到 wanted>clean，就由同一个 worker 发 1 个 GET；共享 refresh 被唤醒时 clean≠wanted，会继续等这次 GET。T6 新增受控 Promise 场景，断言旧的成功响应不写本地、共享 refresh 不提前 resolve、写入结束后只有 1 个 GET、最终 resolve 为终值并写入列表、PATCH 共 2 次。原有断言没改，改动只有 sessionStore.ts +4、sessionStore.test.ts +38 |

## 非阻塞观察
- 列表外的 sid 刷新成功后不设 clean，dirty 一直保留，等 loadList 把它带进列表时再补取，符合 §6-8。
- dispose 后，等待写入的 worker 被唤醒，并以 disposed Error 结束，符合 §6-9。

## 门禁原始结果
（父方运行，评审者只转录，没有自己运行）
- 修复前（K465 前，第一次门禁，状态原样保留）：旧 HEAD 6ad8a6c，基线 11ebc9d1f2f357f22cf2b7b4c0fd1bba4c1981fb：O.02 适用项全部 EXIT=0，原始证据已移到 `harness/.relay/gates/m1-session-metadata-before-k465/`（head.txt、summary.txt：01–13 exit=0，02/03 没有改到 Go 文件，整体退出码 0）；relay check ①–⑦ 通过、⑤ 覆盖 6/6；Vitest 上海组 112 个文件 443 个用例、纽约组 8 个文件 17 个用例通过。这次结果不能算作修复后版本通过。
- 重基后最终验证：精确范围 base 6c86406c3584f46f9a1b9a74c0128a5276bf0ed2、产品 head 5af4b6f314304a84a8ebac53153b1c9771588a8a（K465 修复 1886c68 重基后的提交）；验证 HEAD 8f92fd0。父方 O.02 原始证据在 `harness/.relay/gates/m1-session-metadata/`：head.txt 写明工作树 harness-web、基线 6c86406、头 8f92fd0，开始和结束时未提交的文件数都是 0；summary.txt 01–13 所有适用项 exit=0（02/03 没有改到 Go 文件），整体退出码 0。
- 局部检查（实施者自报，见 RELAY）：tsc、eslint、prettier 退出码 0；vitest 2 个文件 19/19 通过。

## 实施者处理
- K465（第 10 行）：按 6fb3491 返工，修复提交 1886c68，评审方已复核为已处理。
- 最终结论：10 符合 / 0 不符合 / 0 有疑问。修复后最终验证已由父方完成，O.02 适用项全部 EXIT=0；同一证据目录保留两次完整成功运行记录，均通过，不删除任一次原始记录。
