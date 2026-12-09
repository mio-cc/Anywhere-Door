# E.03.05 评审记录 · Registry 目录视图

- 评审者：anydoor-frontend（未参与本叶实施）
- 依据：任务包 `.relay/tasks/E.03.05.md`，设计仓库 `5a110b2`（sj-catalog-basis）
- 精确范围：base `9a8b074`，产品/测试 head `d768169`，验证 HEAD `16106b3`
- 评审方式：只读对照任务包与 `9a8b074..bbde61f` 差异，另复核 `dfa8039..d768169`。**评审者未运行任何测试、relay、lint 或门禁**；验证由父方执行（见文末）。
- 结论：11 符合 / 0 不符合 / 0 有疑问

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 白名单 / 不许碰 | 符合 | 产品范围只改 `engine/schema/catalog.go`、`catalog_test.go`；其余只有 `RELAY.md`、`docs/relay/E.03.05.json`（总是允许）。`registry.go`、`view.go`、`schema/`、`gen/`、`internal/`、`cmd/`、`web/` 无改动。`d768169` 只改 `catalog_test.go`（+11/-2），`16106b3` 只改 `RELAY.md`。 |
| 2 | §4 接口形状 | 符合 | 四类 Entry 字段与 §4 一致；`CatalogView` 内嵌 `View` 加四个枚举方法；`Registry.Catalog()` 定义在 catalog.go；有 `var _ CatalogView = (*state)(nil)` 编译期检查。 |
| 3 | §6.1 节点目录 | 符合 | 每个查找键取 `l[len(l)-1]` 即最高次版本（registry.go:310 按次版本升序）；Ref 即查找键，内置为名字、扩展为 `包/名称@主版本`（`nodeKey`，registry.go:267-272）；按 `sortedKeys` 排序，与 `View.NodeDefs()` 规则相同（view.go:45-53）。 |
| 4 | §6.2 类型目录 | 符合 | 每个 `名称@主版本` 取最高次版本（registry.go:351）；Ref 为实际 `名称@主.次`，`sort.Slice` 按 Ref 排序；其他主版本是不同键，保留。 |
| 5 | §6.3 配方 / 角色卡 | 符合 | 按 `名称@版本` 精确键列出，不合并版本（registry.go:392、407）；角色卡 Def 为 map 原指针，不合并继承。 |
| 6 | §5 owner / 包归属 | 符合 | `packageOf` 读 `owner[kind+":"+name]`，前缀与注册 `claim` 一致：node（registry.go:299）、type（324）、recipe（389）、role（404）；内置 owner `""`（registry.go:155）转 `core`；不靠名称外形猜归属。 |
| 7 | §6.4–6.6 同一快照与 Hash | 符合 | `Catalog()` 返回 `r.state()`，RLock 下取一次指针（registry.go:48-52）；Install 在副本上改、成功后整体替换（registry.go:70）；枚举、查询与 `Hash()`（view.go:146）同出一个 state，不重算 Hash。 |
| 8 | §6.4 空目录 / §5 外层切片 | 符合 | 四个枚举均 `make(..., 0, n)` 新建切片；空注册表返回非 nil 空切片；每次调用返回新外层切片。 |
| 9 | §2、§7 旧接口兼容 / 返回只读 | 符合 | View、TypeSource、Snapshot、Live 无新增方法要求；`d768169` 新增包级 `_ View = live{}`、`_ View = (*state)(nil)` 编译断言，`onlyView` 不满足 `CatalogView` 的反向断言保留。Def 与 View 共享指针，产品代码无写入。 |
| 10 | 测试 T1–T4 完整性 | 符合 | 四个编号均以 `t.Run("E0305-Tn …")` 开头，均有真实断言。T1 内置 13/17/6/7、排序、core、同快照可查、空注册表非 nil 空切片；T2 扩展包版本选择与归属；T3 安装/卸载后旧快照不变、新快照反映变化、失败安装不改目录、安装顺序无关；T4 切片独立、旧 View 兼容、目录与 NodeDefs 指针一致、Hash 一致。`d768169` 将两行仅类型声明（QF1011）换成对 Live/Snapshot 的 `NodeDef("Agent")` 与 Hash 运行时断言，未删、未放宽、未 skip、未加 nolint；map 遍历中各断言独立，不依赖顺序。 |
| 11 | 提交规范 / claim | 符合 | 提交 `27eb3b0`（领取）、`61d8815`（实现）、`bbde61f`（测试）、`d768169`（测试 lint 修复）、`16106b3`（RELAY 续做记录）均为 `类型(E.03.05): 中文`，最后一行 `Refs: E.03.05`（已逐条核实）。粒度事实：T1–T4 在 `bbde61f` 同一提交，未按用例分开；`d768169` 为之后单独的 lint 修复。本行只核对提交信息格式与 claim 范围，不作为逐用例独立提交的合规依据。claim base `9a8b074`、`stubs` 为空，评审者未改动 claim。 |

观察（不影响结论）：扩展项 `Package` 与 Def 指针分别读 owner 表和定义表，但同出一个 state，结果一致。

## 验证证据（父方执行，评审者未运行）
- 父方 O.02（HEAD `dfa8039`）：首项 01 relay slice 因 `catalog_test.go:261/262` QF1011 失败，原失败记录保留；02、03、04、05、06、07、11、12、13 均 EXIT=0；08–10 因 FRONT=0 不适用，未执行。
- 修复 `d768169` 后，父方仅补跑首项：`01_relay_slice_retry.log` EXIT=0（base `9a8b074`，验证 HEAD `16106b3`）。
