# B.04.16 独立评审记录

- 评审对象：`slice/m1-api` 上的提交 `4d5a50e`（fix(B.04.16): 补齐图恢复 HTTP 接线；原 `5d4b965`，只改提交正文 Refs 行，tree 不变），实施者 anydoor-backend。
- 评审者 / 验证者：anydoor-frontend（不是实施者），2026-12-07 21:18 复评。只读评审，没有改产品代码、工具和契约。
- 范围：`internal/api/graphs.go`、`internal/api/graphs_test.go`、`internal/api/routes.go`；依据 `.relay/tasks/B.04.16.md`（设计仓库 `74f851e`，K439/Q80）；E.07.01 §5 的 `Meta` 可读语义。
- 4d5a50e 之后到 HEAD 只改 `RELAY.md`、`docs/relay/B.04.16.json`、本文件，没有代码改动。

**结论：通过。** 9 行全部符合。第 20:40 轮的 #6、#9 两个疑问已由 K439 和提交正文修正解决。

## 验证（评审者实跑）

| 命令 | 结果 |
|---|---|
| `go run ./tools/relay check B.04.16`（完整，含 ⑦，21:16 起） | ① 通过；② 通过；③ 通过；④ 通过；⑤ 通过，覆盖 2/2；⑥ 通过；⑦ `go run ./tools/build -check` 通过；EXIT=0。web 默认时区 87 个文件 / 293 个测试通过；TZ=America/New_York 8 个文件 / 17 个测试通过（W10-T14 1538ms） |
| `git cat-file -p 4d5a50e` 尾部 | 正文以 `\n\nRefs: B.04.16\n` 结束，`Refs:` 单独一行 |
| 第 20:40 轮 `go test -run 'TestB0416\|TestB0401' -v ./internal/api`、`go vet`、`gofmt -l` | PASS / exit=0 / 无输出（代码 tree 不变，结果仍有效） |

已知不稳定项：协调方另外单独运行 `web/src/lib/i18n/zh.test.ts`，W10-T14 用了 5698ms，超过 5000ms 超时。本次完整 check 里同一用例通过，所以 ⑦ 按原始输出记为本次通过（G.02.06-R17），但不记为稳定通过。W10-T14 计时不稳定属于外部既有问题（K435/Q71，不在本叶白名单），不阻塞本叶独立评审；合并前门禁由设计方另行确认。

## 逐条评审

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | §4 路由注册 | 符合 | `routes.go` 只追加 `POST /api/v1/graphs/{id}/restore`，经 `s.handle` 注册，鉴权和 Origin 规则与其他 `/graphs/{id}` 路由相同；没有动其他路由 |
| 2 | §4 handler | 符合 | `handleGraphRestore` 取 `r.PathValue("id")` 调 `GraphService.Restore`，错误交 `writeError`，成功只写 204；没有业务逻辑（B-R1） |
| 3 | §5-1 204 空体 | 符合 | T1 两次 restore 都断言 204，并且 `Body.Len()==0` |
| 4 | §5-2 不存在图 404 | 符合 | T2 断言 404，code 为 `gen.ErrCodeNotFound` |
| 5 | §5-3 列表隐藏、恢复、幂等 | 符合 | T1 断言删除后列表不含该图，恢复后重新出现；恢复后 GET 的 ID 和版本与新建时一致；第二次 restore 仍为 204 |
| 6 | §4/§5-3、实施卡 T1 删除后 GET 语义 | 符合 | 74f851e（K439）把 T1 改为删除后 GET 保留元数据、列表隐藏；E.07.01 §5 写“`List` 不含已删除；`Meta` 已删除的仍能读到”。`graphs_test.go` T1 断言删除后 GET 200、ID 和版本不变、列表里没有该图，与依据一致。已处理（复核：anydoor-frontend，2026-12-07） |
| 7 | §5-4 不改其他 Graph API | 符合 | TestB0401 通过；graphs.go 只新增 handler 并改第 4 行注释 |
| 8 | 白名单 / 不许碰 | 符合 | 只改三个白名单文件和 RELAY.md；relay ① 通过 |
| 9 | 提交信息（G.07-R3、G.02.06-R8） | 符合 | 4d5a50e 的标题为 `fix(B.04.16): …`；原始提交对象显示正文最后独立一行 `Refs: B.04.16`，前面有空行；完整 check 的 ⑦ 通过。已处理（复核：anydoor-frontend，2026-12-07） |

统计：9 行，符合 9 行，有疑问 0 行，不符合 0 行。

## 需要设计方注意

1. W10-T14 计时不稳定（单独运行 5698ms 超时，完整运行通过），按 K435/Q71 另行处理；本叶不改 W10。
