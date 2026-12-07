# E.16.08 评审记录 · 运行管理器关闭修复（K436 / K437 复评）

- 评审对象：`5688858`（fix：按 Q77 导出 ErrShuttingDown）、`d6350db`（style：测试类型推断）；依据登记 `13bf476`、`9c45db6`、`50a0178` 只改依据 JSON，不算代码实施
- 取代：`d89e08b` 的旧评审结论（当时是不导出的 errManagerClosing，已被 Q77 裁决取代）
- 依据：任务包 `.relay/tasks/E.16.08.md`；K436、K437；Q75、Q76、Q77（沟通.md:832）
- 实施者：anydoor-backend；评审者 / 验证者：anydoor-frontend（2026-12-07，HEAD `50a0178`）

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | Manager 关闭标志与在途 Start 计数 | 符合 | closing 标志和在途计数都在 `mu` 锁下维护，计数在 Start 返回路径上成对增减 |
| 2 | `Manager.Shutdown(ctx)` | 符合 | 先置 closing，等在途 Start 归零，再等已登记句柄 Done；ctx 到期时原样返回 ctx 错误 |
| 3 | 关闭后 Start 的错误（Q75/Q77） | 符合 | 按 Q77/K437 返回导出的 `ErrShuttingDown`；`engine/` 下已没有 `errManagerClosing`，不新增错误码 |
| 4 | `Engine.Close` | 符合 | 运行等待段是 `e.runs.Shutdown(wctx)`，其余关闭顺序不变 |
| 5 | E1608-T1 Shutdown 等待在飞运行 | 符合 | 断言 Done 已关闭、持久化运行仍为 running（Q76/K436） |
| 6 | E1608-T2 Shutdown 拒绝新 Start | 符合 | 断言返回 `ErrShuttingDown`，没有运行元数据和运行事件 |
| 7 | E1608-T3 Start 与 Shutdown 并发 | 符合 | gateStore 让真实 Start 卡在提交后、句柄登记前；`d6350db` 只把 `var cfgStore store.Store = st` 改成 `cfgStore := store.Store(st)`，行为不变 |
| 8 | 白名单 | 符合 | `5688858` 只改 `engine/run/manager.go`、`engine/run/shutdown_test.go`；`d6350db` 只改 `shutdown_test.go` 一行 |
| 9 | 验证 | 符合（外部门禁失败已知且不阻塞本叶） | `go test -count=1 -race ./engine/run/...` ok 61.421s（协调方独立复跑 ok 141.611s）；`go vet` exit=0；gofmt exit=0。完整 `go run ./tools/relay check E.16.08`（HEAD 50a0178）exit=1：①–⑥ 通过（⑤ 3/3，⑥ 通过），⑦ 不通过，原因只有 TZ=America/New_York 那一轮 `src/lib/i18n/zh.test.ts` W10-T14 `TestTimeoutError: Test timed out in 5000ms`（Test Files 1 failed / 86 passed；Tests 1 failed / 292 passed），与本叶代码无关（本叶未改 web/）；按 Q77 设计方答复（沟通.md:832）和 K435 记为外部既有失败 |

## 实施者处理
无代码不符合项；⑦按 Q77/K435 记录为外部既有失败。
