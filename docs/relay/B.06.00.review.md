# B.06.00 评审记录 · K434/Q63 GraphService.Restore

- 评审对象：提交 `9219f6a`（fix(B.06.00): 图服务增加 Restore 并补 T3 恢复断言），前置登记 `0386b3a`
- 依据：任务包 `.relay/tasks/B.06.00.md`（设计仓库 90aa7c7）；E.07.07 §4、E.07.01 §5
- 实施者：anydoor-backend；评审者 / 验证者：anydoor-frontend（2026-12-07）

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | §4 GraphService.Restore | 符合 | `internal/app/graph/graph.go` 在接口中加了 Restore，实现只有一行：`Normalize(s.e.Store().Graphs().Restore(ctx, id))`，没有调用其他存储方法，也没有调用 Op 方法 |
| 2 | 前置登记（K434） | 符合 | `0386b3a` 在 stubs 里新增 7 个文件，与 `c4df231`（E.07.07）改动的文件一一对应，只读使用，没有复制存储代码 |
| 3 | B0600-T3：不存在 | 符合 | 断言同时满足 `app.IsNotFound` 和 `errors.Is(err, store.ErrNotFound)`，原错误链得到保留 |
| 4 | B0600-T3：软删除后恢复 | 符合 | 软删除后列表中没有该图；恢复后重新出现；Get 读出的标题仍是“乙”。与 E.07.07 §4“列表重新返回、元数据不变”一致 |
| 5 | B0600-T3：幂等 | 符合 | 未删除的图再恢复返回 nil，与 E.07.01 §5、E.07.07 §4“未删除返回 nil / 重复恢复成功”一致 |
| 6 | §7 错误归一 | 符合 | `Normalize` 用 `%w：%w` 同时包装 ErrNotFound 和底层错误，与图服务其他方法使用同一出口 |
| 7 | 白名单 | 符合 | 只改了 `internal/app/graph/graph.go` 和 `graph_test.go`，两者都是本叶在 K426 范围内建的文件；没有改 `engine/`、`internal/api/`、`schema/`、`gen/` |
| 8 | 定向验证 | 符合 | `go test -count=1 -v -run TestB0600T3 ./internal/app/graph/...` exit=0（PASS）；`go test -count=1 ./internal/app/...` exit=0（6 个包 ok）；`go vet ./internal/app/...` exit=0；`gofmt -l internal/app` 无输出。按派单要求，没有跑整片门禁，也没有跑 `relay check B.06.00` |

## 实施者处理
无（没有不符合项或有疑问项）。
