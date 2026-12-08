# B.06.06 评审记录

- 评审者 / 验证者：anydoor-frontend（非实施者；实施者 anydoor-backend）
- 日期：2026-12-09
- 范围：`29e520d..0d115de`（base 取自 docs/relay/B.06.06.json），对照 `.relay/tasks/B.06.06.md` 实施卡逐条评审
- 验证：`go run ./tools/relay check B.06.06` 只跑一次，EXIT=0；①–⑦ 全部通过，⑤ 覆盖 7/7；gen 改了 0 个，golangci-lint 0 issues，depcheck/quirkscheck/typenamecheck 通过，`go test ./... -count=1` 全部 ok，Web lint 0 errors / 29 warnings，Vitest 上海 381/381、纽约 17/17。原始输出：`.relay/B.06.06-review-check.log`，退出码：`.relay/B.06.06-review-check.exit`
- 最终独立验证（2026-12-09 02:24，验证者：anydoor-frontend，非实施者）：范围 `c389bef..7c816cf`，只有 `RELAY.md` 和 `docs/relay/B.06.06.json` 的 delivered head 元数据，没有产品代码；工作区干净。在 `7c816cf` 上只跑一次 `go run ./tools/relay check B.06.06`，EXIT=0：① 白名单通过；② schema/gen/generated 通过；③ 依赖通过；④ 没有删除或跳过测试，通过；⑤ 用例覆盖 7/7，通过；⑥ 依据文档没变，通过；⑦ build -check 通过（gen 改了 0 个，golangci-lint 0 issues，go test ./... 全部 ok，Web lint 0 errors / 29 warnings，Vitest 上海 381/381、纽约 17/17）。①② 没有报 delivered claim 状态差异。原始输出：`C:\Users\Administrator\AppData\Local\Temp\b0606verify\relay_check.txt`。评审统计不变：23/0/0

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 白名单与不许碰（实施卡） | 符合 | 改动只有 6 个白名单文件和 RELAY.md、docs/relay/B.06.06.json；relay ①② 通过；schema/、gen/、engine/、internal/api/、runs/、session/ 没有改 |
| 2 | §4 接口：BlobService、BlobMeta 别名、App.Blobs()、错误出口 | 符合 | app.go 只追加 BlobService、`BlobMeta = appblob.Meta`（Size int64、MediaType string）、ErrBlobNotFound/ErrBlobBadRef、IsBlobNotFound/IsBlobBadRef、`blobs` 字段、Open 接线和 Blobs()；已有服务的构造没变 |
| 3 | §4 只用 Engine 公开方法；读事件走 Store().Events()；生产用 Engine.Authz() | 符合 | blob.go:48-56 用 e.Store()/Blobs()/Ops().Read/Authz()；事件读取走 RunRange/SessionRange（blob.go:193、267）；newService 是包内接缝，没有导出 |
| 4 | §5-1 引用格式校验，坏引用不读存储 | 符合 | blob.go:63-68 先用标准库正则校验 `ws://sha256:<64 位小写十六进制>`，然后才读存储 |
| 5 | §5-3 图引用：未删除图、graph.read、main 最新文档、完整字符串值匹配 | 符合 | blob.go:121-161；containsRef/walk 只比较字符串值、不看键名或子串；M1 不扫描历史版本和其他分支 |
| 6 | §5-4 运行引用：快照 run.read、事件 trace.read、Target.Graph=GraphID、分页、不读正文 | 符合 | blob.go:163-207；扫描事件只读事件 Data，授权后才调用 Get；T2 断言了拒绝时不会调用 Get |
| 7 | §5-5 会话引用：挂图 graph.read，事件对仍存在、未删除的挂图 trace.read；不新增消息 | 符合 | blob.go:209-281；`live` 只收录未删除的图；没有可读挂图时不放行；没有读写消息仓库 |
| 8 | §5-6 生成动作常量；只有 EffectAllow 放行 | 符合 | blob.go:105-107 判断 `Effect == authz.EffectAllow`；用的是 gen.ActGraphRead/ActRunRead/ActTraceRead |
| 9 | §5-7 本机 actor 精确限定，其余身份不读存储 | 符合 | blob.go:69-71、92-96 只接受 user:local、external:anydoorctl；身份检查在扫描之前 |
| 10 | §5-7/§5-8 缺失/拒绝归一；其他错误保留错误链 | 符合 | normNotFound 把 eblob.ErrNotFound、store.ErrNotFound 归一为 ErrNotFound；扫描错误用 %w 包装；ErrCorrupt 经 io.ReadAll 的 %w 保留 |
| 11 | §6-1/§6-3 完整读取后脱敏，Size 是脱敏后长度，MediaType 保留，二进制原样，服务里不做 Range | 符合 | blob.go:79-89；redact.go:33-41；服务不处理 Range |
| 12 | §6-2 键名与凭据前缀、≥32 随机串判据 | 符合 | redact.go 的 kvRe（大小写不敏感，保留键名、引号、分隔符）、prefixRe、randRe+looksRandom 与文档判据一致 |
| 13 | §6-2 / T4 嵌套对象和多行值不能泄露 | 符合 | redact.go:14 的 kvRe 在值以 `{`、`[` 开头时跳过（交给内层规则），在 YAML 块标量 `password: \|` 时只替换 `\|`。所以敏感键下的非敏感子键（例如 `"api_key":{"v":"SENTINEL"}`）和多行块值的后续行没有被脱敏。redact_test.go 的 T4 只覆盖内层键名也敏感的嵌套情况，没有覆盖多行块值。依据 B.06.06 §6-2、§9-4，实施卡 T4。请设计方裁决：这是否属于 T4 要求的范围。返工 7309021、53345a8：敏感键后的对象或数组值整段替换，YAML 块标量各行替换，T4 追加了嵌套和多行哨兵断言。已处理（复核：anydoor-frontend，2026-12-09） |
| 14 | §6-4 脱敏失败不返回原文 | 符合 | 当前实现没有会失败的脱敏路径；读取失败时返回错误、不返回内容 |
| 15 | §7 不调用模型、不写状态 | 符合 | 服务只读；测试使用 memstore、fsblob(t.TempDir())、fake Checker，没有网络或模型调用 |
| 16 | T1 图引用可见性 | 符合 | blob_test.go:148-170 覆盖可读、图外、graph.read 拒绝三种情况 |
| 17 | T2 运行引用授权 | 符合 | blob_test.go:172-203 断言动作和所属图目标，拒绝时 Get 次数不变 |
| 18 | T3 会话引用范围 | 符合 | blob_test.go:205-241 用生成常量和合法 DataSessionUpdated 夹具，覆盖挂图 trace.read 的放行和拒绝 |
| 19 | T4 脱敏 | 符合 | 同第 13 行。已处理（复核：anydoor-frontend，2026-12-09） |
| 20 | T5 脱敏后元信息 | 符合 | blob_test.go:243-266 断言 Size 等于实际字节数、媒体类型不变、底层 blob 不变 |
| 21 | T6 错误归一 / §9-6 损坏场景 | 符合 | blob_test.go:268-298 覆盖了坏引用、缺失与拒绝错误相同、无效 actor、存储异常时保留错误链且不读内容；但没有“底层内容损坏（ErrCorrupt）”的断言，§9-6 写明“损坏……场景均有断言”。“授权检查异常”在 authz.Checker 只返回 Result 的接口下无法单独构造，只能按非 Allow 处理，已由拒绝用例覆盖。请设计方裁决：是否需要补损坏用例。返工 44becc4：先用真实 fsblob 写入，再翻转磁盘文件的一位，断言 Open 返回 ErrCorrupt、不返回 reader、错误里不含原文。已处理（复核：anydoor-frontend，2026-12-09） |
| 22 | T7 App 入口 | 符合 | app_test.go TestB0606T7：用 memstore/fsblob/fake 时钟/假密钥组装；user:local 和 external:anydoorctl 可读，model 和 external:other 被拒绝，坏引用返回 ErrBlobBadRef |
| 23 | 交付记录与提交规范 | 符合 | 每条实施卡单独提交，提交信息带 Refs；RELAY 记录齐全；stubs 为空 |

统计：23 行，23 符合、0 不符合、0 有疑问（#13、#19、#21 经 7309021、53345a8、44becc4 返工，已复核）。

## 实施者处理

（待填）
