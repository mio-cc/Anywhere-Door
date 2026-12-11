# B.04.06 独立验证与交叉评审

- 评审 HEAD：`c7bd9a1`（实现范围 `f741bcb..c7bd9a1`）。
- 评审者：anydoor-apikey-astra（非实施者）。
- 评审范围：`.relay/tasks/B.04.06.md` 的 B0406-T1/T2、文件白名单、错误映射、ETag、compat 向量覆盖。

## 独立验证

命令：

```text
go -C C:/Users/Administrator/Desktop/harness-b0406 test ./internal/api/ -run 'TestB0406' -count=1 -v
```

原始结果：

```text
=== RUN   TestB0406
=== RUN   TestB0406/B0406-T1_节点库与_ETag
=== RUN   TestB0406/B0406-T2_compat_与测试向量一致
--- PASS: TestB0406 (0.40s)
    --- PASS: TestB0406/B0406-T1_节点库与_ETag (0.26s)
    --- PASS: TestB0406/B0406-T2_compat_与测试向量一致 (0.14s)
PASS
ok  github.com/mio-cc/anywhere-door/internal/api  0.715s
```

退出码：`0`。

增量复核 `131fcf5..c7bd9a1` 后，新增角色卡继承断言的独立结果：

```text
=== RUN   TestB0406
=== RUN   TestB0406/B0406-T1_节点库与_ETag
--- PASS: TestB0406 (0.29s)
    --- PASS: TestB0406/B0406-T1_节点库与_ETag (0.29s)
PASS
ok  github.com/mio-cc/anywhere-door/internal/api  0.698s
```

退出码：`0`。

## 逐项结论

| 条目 | 结论 | 证据 |
|---|---|---|
| B0406-T1：八个 GET、错误状态与 ETag | 符合 | `internal/api/defs.go` 的 `catalogGet` 单次调用取得结果和 Hash，设置实体 ETag，匹配返回无正文 304；T1 覆盖八个 GET、缺失详情、非法 layer、服务失败、ETag 标签列表/`*`/不匹配、斜线 ref。 |
| B0406-T1：类型链与角色卡合并结果 | 符合 | `c7bd9a1` 新增公开 `Registry().Install` 父/子角色卡，GET `/rolecards` 断言子卡含父卡 `good_output`；增量独立复核通过。 |
| B0406-T2：compat 请求映射、状态与向量 | 符合 | 严格解码 `TypeCompatRequest`，合法不兼容返回 200 `Assign{ok:false}`；测试覆盖 46 条向量中的 38 条无上下文项、错误映射和服务失败，含上下文全量向量由既有 E0302-T2 保留。 |

最终结论：**符合，无不符合项，无待决疑问。**

未运行完整门禁、整仓测试或其他额外测试；本评审不替代叶级 `relay check`。

## 正式交叉评审（补，2026-12-11）

- 评审者：Codex（验证者，非实施者）；固定 HEAD eb381c0（产品 f741bcb..c7bd9a1）；依据 .relay/tasks/B.04.06.md 实施卡。只读，未重复测试，引用父方 relay check EXIT=0 证据。
- 说明：本叶已于 fd88704 先合并；前述 Astra 记录属辅助审计，本节为正式交叉评审补录。

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 白名单与 K406 ② | 符合 | routes.go 仅追加 9 条本叶路由；server.go 仅追加 Deps.Defs 字段、缺省取 App.Defs()；未动既有路由/字段/检查 |
| 2 | B0406-T1 八个 GET 与 ETag | 符合 | defs.go catalogGet 单次调用取结果与 Hash，ETag 加双引号；If-None-Match 支持列表、*、W/ 弱比较，命中 304 无正文；{ref...} 接收含 / 的 ref |
| 3 | §7 错误映射 | 符合 | IsCatalogNotFound→notFoundError(404)，IsCatalogInvalid→badRequestError(400)，其余 500；未改 errors.go |
| 4 | B0406-T2 compat | 符合 | 严格解码 gen.TypeCompatRequest，只传 src/dst，不兼容返回 200 Assign；未知类型 400 依赖产品服务返回 Invalid，由 T2 断言覆盖 |

结论：符合，0 不符合，0 有疑问。
