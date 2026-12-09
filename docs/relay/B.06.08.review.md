# B.06.08 评审记录 · 资源目录与模型目录（App.Defs / App.Models）

- 评审对象：base `df5c60e81effc5603614b113b754ea098d293506` .. 验证 head `25ca7bedaaae9cc87fd99be09ed8fff907f8bd22`
- 依据：任务包 `.relay/tasks/B.06.08.md` 实施卡（第 692 行起）
- 实施者：anydoor-backend；评审者：anydoor-frontend（2026-12-09）
- 门禁：O.02 由父方在 head `25ca7be` 上执行，最终 summary 为 `C:/Users/Administrator/Desktop/harness/.relay/gates/m1-resource-catalog/summary.txt`：01–07、11–13 全部 exit=0，整体退出码 0；08–10 因 FRONT=0 不适用。**评审者没有自己跑门禁或测试**，本表是只读核对实施卡、代码和测试的结果。

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 白名单 | 符合 | 产品改动只有 `internal/app/app.go`、`app_test.go`、`internal/app/catalog/catalog.go`、`catalog_test.go`；另有 `RELAY.md`、`docs/relay/B.06.08.json` 两个总是允许的文件 |
| 2 | 不许碰 | 符合 | 没有改 `schema/`、`gen/`、`engine/`、`internal/api/`、`web/`，也没有改其他包的实现、B.06.00/B.06.09 冻结设计或会话实现；没有新增依赖 |
| 3 | §4 接口 | 符合 | DefQuery 别名、DefsService 的 9 个方法、ModelService.List 签名与设计一致；`Defs()` / `Models()` 经 Open 返回 |
| 4 | §6.2 快照与隔离（不变量） | 符合 | 每次调用只取一次 `Registry.Catalog()`，Hash 出自同一个快照，新旧快照不会混用；返回值深拷贝，修改响应不会污染注册表 |
| 5 | §6.3–6.6 行为 | 符合 | 筛选与 Ref 排序正确，空结果是非 nil 的 `[]`；类型链从父类型查到根，没有父类型时省略；RoleCard 复用 `prompt.ResolveRoleCard`；`@latest` 按省略版本处理，与 `view.go:138`、`rule_v03.go:73` 一致（已关闭）；Compat 原样返回 `Assignable` 的结果 |
| 6 | §6.7–6.8 模型目录 | 符合 | 显式模型加 DefaultModel，去重后排序，model ID 允许含斜线；能力取自 `Caps()`，quirks/provider/model 三层覆盖；effort 为空时省略；Priced=false；容量映射准确 |
| 7 | §8 错误 | 符合 | 具名的 `ErrNotFound` / `ErrInvalid`，app 导出 `IsCatalog*`；继承内部错误和能力失败都整体返回，不静默跳过，也不返回部分目录；ctx 取消时原样返回原错误 |
| 8 | §6.9 离线与配置安全 | 符合 | Service 只保存 `llm.Target`，不联网、不调 Complete、不取密钥；JSON、error 文本和日志中都没有配置的 URL、headers、auth、keys |
| 9 | B0608-T1 四类目录与快照 | 符合 | 覆盖内置和 Install 的扩展、列表/详情、筛选、Hash 与修改隔离 |
| 10 | B0608-T2 类型链和角色卡继承 | 符合 | 覆盖 layer 筛选、链与省略、覆盖/追加/!replace、具名错误，且内部错误不跳过 |
| 11 | B0608-T3 兼容判定 | 符合 | 38 条无上下文向量，数量有硬断言；名字加 `B0608` 前缀后同步映射，经公开 Install 装入；producer 不复制；全量比对 want；另覆盖 C2、非法类型、未知类型、未绑定变量；向量文件和 E0302-T2 都没改 |
| 12 | B0608-T4 静态模型与能力 | 符合 | 实施卡列出的模型枚举和能力映射场景都已覆盖 |
| 13 | B0608-T5 离线与配置隔离 | 符合 | `25ca7be` 经 `engine.Deps{Logger}` 注入真实 logger，探针证明 sink 能捕获；HTTP、Complete、密钥解析的调用次数都是 0；在日志、JSON、error 三处比对哨兵；能力失败和取消路径都保留（已关闭） |
| 14 | B0608-T6 App 出口 | 符合 | 经 Open 使用 Demo 配置，断言了生成形状和错误谓词；Sessions/Graphs/Ops/Runs/Blobs 出口不变 |
| 15 | 测试编号（R14 ⑤） | 符合 | T1–T6 的测试名都以编号开头；没有删除、跳过或放宽测试（`63d6a0b` 只改写了类型形状断言） |
| 16 | 提交 | 符合 | 按实施卡逐条提交，提交信息格式和 `Refs: B.06.08` 正确 |
| 17 | claim / 记录 | 符合 | `docs/relay/B.06.08.json` 的领取登记与分支一致，RELAY 记录在本叶下 |
| 18 | 门禁 | 符合 | 引用父方在 `25ca7be` 上跑的 O.02 summary，适用项全部 exit=0；评审者没有自己跑 |

合计：18 符合 / 0 不符合 / 0 有疑问。

不阻塞的小问题：Recipes 的循环里没有检查 ctx；`catalog_test.go` 中残留一行 `var _ = llm.Target{}`。

## 实施者处理
无。
