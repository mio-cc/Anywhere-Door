# E.07.07 评审记录

- 评审者：anydoor-frontend（不是实施者；实施者是 anydoor-backend）
- 日期：2026-12-07
- 对象：分支 `slice/m1-store-restore`，提交 `55546a5`（base `49f789f`）
- 依据：任务包 `.relay/tasks/E.07.07.md`（docs_commit `ee0fb63`），E.07.01 §4/§5，E.07.02 §5，E.07.05 §5
- 验证命令（评审者自跑，原始输出在 `C:\Users\Administrator\Desktop\e0707_test.log`、`e0707_vet.log`）：
  - `go test -count=1 -v -run 'TestContract|TestSQLite' ./engine/store/...` exit=0（memstore ok 2.412s，sqlite ok 14.503s；E0707-T1、T2 在两种实现、全集与单独子测试中均 PASS）
  - `go vet ./engine/store/...` exit=0
  - `gofmt -l engine/store` 无输出

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 白名单（任务包 B 节） | 符合 | `git show --stat 55546a5` 只有白名单内 7 个文件；未碰 `schema/`、`gen/`、`migrations/`、`internal/`、`tools/` |
| 2 | E.07.01 §4 `GraphRepo.Restore` 接口 | 符合 | `engine/store/store.go:42-43`，签名 `Restore(ctx, id) error`，注释写明只清 deleted_at、不存在 ErrNotFound、未删除 nil |
| 3 | memstore 实现（E.07.05 §5） | 符合 | `memstore/graphs.go:254-266`，在写锁内取元数据→未删除直接 nil→清 DeletedAt 写回；不读时钟（E.07-R5） |
| 4 | SQLite 实现（E.07.02 §5） | 符合 | `sqlite/graphs.go:246-258`，经写队列事务取元数据并写回全文，冗余列由 putMeta 同步；无迁移改动 |
| 5 | `E0707-T1 恢复契约` | 符合 | `storetest/graphs.go:99-114`：删除后列表只有 g2；恢复后列表 [g2, g1]；Meta 与删除前完全相等（版本不变）；两种实现共用同一用例 |
| 6 | `E0707-T2 不存在与幂等` | 符合 | `storetest/graphs.go:115-127`：不存在 ErrNotFound；未删除恢复 nil；删除后连续两次恢复成功且 deleted_at 为空 |
| 7 | 测试入口与编号（G.02.06-R14 ⑤） | 符合 | 新增 `RunGraphCase`（照 `RunSessionCase` 写法），`memstore_test.go`、`sqlite_test.go` 以 `t.Run("E0707-Tn …")` 起子测试；未删除、未跳过已有测试 |

备注：`relay check E.07.07` ⑦ 仅因前端既有用例 W10-T14 并行超时不通过，已由 K435/Q71 归类为外部质量问题，不属本叶；本评审不据此改结论。
