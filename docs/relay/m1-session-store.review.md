# m1-session-store 整片交叉评审记录

- 评审对象：`E.07.06`（本片唯一叶子），分支相对 `main`（`ad90537`）改动 11 个文件。
- 评审者：anydoor-frontend，2026-12-05。
- 验证命令和退出码：`relay check E.07.06` 0；`go test -count=1 -race ./engine/store/...` 1（只挂 `E0704-T1`，见第 11 行）；`go vet ./engine/store/...` 0；`golangci-lint run ./engine/store/...`（2.15.0）0，0 issues；`go run ./tools/ci/deps` 0；`go test -count=1 -cover ./engine/store/...` 0（memstore 93.2%，sqlite 86.8%）；`relay slice m1-session-store` 0。

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | `SessionRepo` 五个方法的语义 | 符合 | 接口加在 `engine/store/store.go`，语义用例在 `engine/store/storetest/sessions.go`；实施卡 6 条用例对应 6 个测试（relay ⑤ 覆盖 6/6），不开 race 时全部通过。 |
| 2 | 两种实现一致 | 符合 | `memstore/sessions.go` 和 `sqlite/sessions.go` 跑的是同一套共享测试集，两边都通过。 |
| 3 | 迁移文件 | 符合 | 新增 `sqlite/migrations/0002_sessions.sql`；`migrate_test.go` 的迁移用例通过，日志显示 from=0 to=2，迁移前有备份。 |
| 4 | 表结构 | 符合 | 表结构与 `E.07.02` 对应小节一致，迁移以后 sqlite 的共享用例全部通过。 |
| 5 | 游标 | 符合 | 两种实现各自私有游标编解码（K405），分页用例在两边都通过。 |
| 6 | `memstore.go` 只改三处 | 符合 | 只改了 K403 允许的三处，其余逻辑放进了新文件 `memstore/sessions.go`。 |
| 7 | `RunSessionCase` 的做法 | 符合 | 由 `storetest/storetest.go` 统一挂入，`memstore` 和 `sqlite` 的测试都调用它，不重复写用例；`storetest` 自身显示 0% 覆盖率是正常的。 |
| 8 | 白名单、schema、依赖、已有测试 | 符合 | relay ①–④ 都通过。白名单里的 `sqlite/sessions_test.go` 没有新建，用例已经由共享测试集覆盖，不算缺项。 |
| 9 | 构建、vet、lint、deps、覆盖率 | 符合 | relay ⑦ build -check 通过，vet、lint（0 issues）、deps 都通过，覆盖率见文件开头。 |
| 10 | `RELAY.md` 交付记录 | 符合 | `RELAY.md` 在本片改动里，整片检查 `relay slice m1-session-store` 通过。 |
| 11 | `E0704-T1` 开 race 的情况 | 有疑问 | 开 race 时超时：本片写入 34.1s、总耗时 35.4s，阈值 < 10s；`main`（`ad90537`）上开 race 单独跑也超时（35.2s / 36.5s）。不开 race 1.5–2s 通过。本片没有改 `writer.go` 和 `writer_test.go`，日志里没有 DATA RACE。这是原有问题，本片不放宽断言（`G.02.05-R30`）。裁决：`P.09` K407 ③——计时断言衡量的是不加检测时的性能，开 `-race` 的结果不作为它的判据，测试不改；`-race` 下只有这一条超时、其余用例通过且日志里没有数据竞争时，按已知情况记录。设计方代表已在 rebase 后的头 `8dd67a2` 上复核：`go test -count=1 ./engine/store/...` 通过，门禁各项退出码 0。已处理（裁决：设计方代表，2026-12-05） |

统计：符合 10 行，不符合 0 行，有疑问 1 行。

## 实施者处理

- 不符合：无。
- 第 11 行（有疑问）：由设计方决定开 race 时 `writer_test.go:100–105` 的计时断言怎么处理（例如开 race 时放宽阈值，或者跳过这条计时断言）。决定以后，由 `E.07.04` 的负责方修改；本片的实施者不用处理。
- 另外：`relay slice m1-session-store` 改写了 `docs/relay/E.07.06.json`（标为片内已完成）。评审者没有提交它，由实施者或设计方按流程提交。
