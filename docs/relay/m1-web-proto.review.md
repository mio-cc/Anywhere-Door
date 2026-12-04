# 评审记录 · 片 m1-web-proto（W.04.05、W.04.01、W.04.02）

- 评审者：Quick（人工授权例外：用户 2026-12-04 10:44 UTC 明确指定由实施方评审，G.02.06-R17）
- 依据：设计仓库 8ca3628；relay slice m1-web-proto 全部通过（合并 main 后 7912796 复跑）
- 验证输出：W.04.05 7/7、W.04.01 15/15、W.04.02 17/17；⑦ build -check 通过；pnpm -C web lint 0 error；pnpm -C web test 全部通过

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | W.04.05 实施卡 / §4 Connectivity | 符合 | offline.ts 导出 createConnectivity、bindNet，形状与 W.04.05 §4 一致；依据更新到 8ca3628，W.03 §4.3 改动不涉及（e76f396） |
| 2 | W.04.01 实施卡 / W.03 §4.3 RestClient、ApiError、NetError | 符合 | client.ts、ulid.ts 按 §4 实现；deps.ts 按 2026-12-04 裁决改为 open<S extends StreamSpec> + StreamEventOf<S>（9ee819f） |
| 3 | W.04.01 / W0401-T15 不泄露 | 符合 | 假值改为低熵 sk-xxxxxxxxxxxx，断言不变；Prettier 改写只有尾逗号与一对括号（7025c6c 记录） |
| 4 | W.04.02 §4 / §6.3 第 1 步 SSE 解析 | 符合 | sse.ts 支持 \n、\r\n、\r、跨 chunk、注释、多行 data，忽略 retry（W0402-T1） |
| 5 | W.04.02 §4.1 三种流地址与续传参数 | 符合 | events.ts streamUrl：会话流、运行流带 ?since，图协同流只带 branch（T4、T5） |
| 6 | W.04.02 §6.2 响应处理 | 符合 | 200 → reportOk、onOpen；401 → reportUnauthorized、ended；404/403 → onError、ended；其他状态码 → reportOk 后退避；fetch 抛错 → reportFailure('stream')（T8）。自主决定：错误码优先取响应体 error.code，取不到时回退 ErrCode.NotFound/Forbidden（G.02 §4） |
| 7 | W.04.02 §6.3 第 4–6 步 去重、回调、终态 | 符合 | seq>0 去重，seq=0 不改 lastSeq；图协同流按 id 记 lastSeq；onEvent 抛异常时 console.error 后继续；运行流终态后关流不重连（T3、T7、T14、T15） |
| 8 | W.04.02 §6.4 断线与重连 | 符合 | 退避 ±20% 抖动、onOnline 立即重连、看门狗共用 5 秒定时器、唤醒阈值 20 秒、closed 时全部结束（T9–T11）。T9 固定 Math.random=0/1 两种情况，覆盖上下界 |
| 9 | W.04.02 §6.5 resync / shutdown | 符合 | resync 不报告故障，重连不带 since，新连接 200 后先 onOpen 再 onResync；shutdown → reportFailure('shutdown') 后退避（T6、T16） |
| 10 | W.04.02 §7 不变量 | 符合 | 每种流 ≤1 条，再开同种时旧句柄收到 ended；close() 后不再回调、定时器清零；不缓存事件内容（T12、T13） |
| 11 | W.04.02 实施卡 / assemble.ts、index.ts | 符合 | createProtocol 共用一个 Connectivity；index.ts 补齐 assemble、client、ulid、events、offline 导出；W0403-T9 仍通过（T17） |
| 12 | G.02.05-R3 生成常量 | 符合 | 控制帧、事件名、终态、错误码都用 SseControl、Ev、RunStatus、ErrCode；未使用 EventSource 和 Last-Event-ID |

## 实施者处理
无"不符合"或"有疑问"项。
