# B.06.09 交叉评审

- 叶子：B.06.09 会话产品服务补足
- 实现者：anydoor-backend；评审者：anydoor-frontend（非实施者，不是自评）
- 依据：设计仓库提交 3fee7ec，任务包 `.relay/tasks/B.06.09.md`（叶正文 §4–§10 与实施卡）
- 评审范围：`11ebc9d..a8b4de7` 五个产品/测试文件（产品49293bf、初测245365e、补测a8b4de7）；7bd4c90复核已覆盖新增空effort表断言，其他后续改动仅为接力元数据和验证证据。
- 结论：**18 项，18 符合、0 不符合、0 有疑问**（有疑问项 b 已由实施者在 a8b4de7 处理，评审者只读复核）

## 逐项

| # | 条目 | 结论 | 依据（文件:行） |
|---|---|---|---|
| 1 | §4 SessionPatch 六个指针字段，与 gen.SessionUpdate 一一对应；Sessions/SessionQuery/New 签名保留，M4 方法仍在内部接口 | 符合 | session/session.go:31-62、75-78、341-351 |
| 2 | §4 facade.go：ListQuery、AppFacade、NewAppFacade；七个方法除 List 外都直接转交；不 import internal/app | 符合 | session/facade.go:3-7、10-22、24-61 |
| 3 | §4 app.go：SessionListQuery/SessionPatch 别名、SessionService 七方法、App.Sessions() | 符合 | app.go:84-98、152、191-192 |
| 4 | §5 effort 由 map[string]gen.Effort 复制成 map[string]string；last_location 逐字段复制 GraphID、Scope；没有改生成物 | 符合 | session/session.go:236-246 |
| 5 | §6.1 Open 用已选时钟和 ULID 组装 facade 并保存；Sessions() 返回同一实例 | 符合 | app.go:160-173、192；app_test.go:28-31 |
| 6 | §6.2 Update 在 m.tx 的同一个 Store.Tx 里完成读、校验、应用、写回和追加一条事件；没有在事务外预读，没有另加服务锁 | 符合 | session/session.go:107-136、205-253 |
| 7 | §6.3 拒绝空 patch；title 可为空串；pinned=false 是显式更新；没有调用 ApplyDefaults；active_graph_id 必须已挂在会话上 | 符合 | session/session.go:173-179、217-228 |
| 8 | §6.4 model 空串清除覆盖；ref 按第一个 `/` 拆，model 部分可以含 `/`；effort 只认 7 个值；不联网 | 符合 | session/session.go:97-104、180-192、229-235 |
| 9 | §6.5 effort/last_location 整体替换，不从旧值合并；输入的 map 和指针复制隔离 | 符合 | session/session.go:196-202、224-246 |
| 10 | §6.6 session.updated data 只有 title/pinned/active_graph_id/updated_at；只改 model/effort/位置时为 {updated_at}；只发一条 | 符合 | session/session.go:216-228、252 |
| 11 | §6.7 失败时整体回滚；提交成功后才走 obs.Hub 广播；返回完整 Session | 符合 | session/session.go:121-144、248-257 |
| 12 | §6.8 List：ListQuery 转 SessionQuery；空结果给空数组；NextCursor 为空时为 nil，否则为非 nil 副本 | 符合 | session/facade.go:33-47 |
| 13 | §8 ErrNotFound 旧链保留，新增 ErrSessionNotFound 双包装；Get/Update/Delete/Attach/Detach 都经过 load；图 Meta 缺失不包装成会话缺失 | 符合 | session/session.go:19-23、84-91、160、208、263、272-279、316；说明见附注 a |
| 14 | §8 ErrInvalid 覆盖四类参数错误；存储/AppendSession 错误带上下文返回，不归为参数错误；app.go 导出两个错误和两个 Is* | 符合 | session/session.go:25-26、93-95、127-130、248-250；app.go:74-81 |
| 15 | T1 六字段更新与完整读取 | 符合 | session_test.go T1；a8b4de7 补非 nil 空 effort 表清除旧键，返回与重读均非 nil、长度 0（附注 b） |
| 16 | T2 图归属和模型引用校验：7 种拒绝，Session 与事件不变，model 部分可含 `/` | 符合 | session_test.go:365-401 |
| 17 | T3 事务事件与回滚：失败时不写、不广播；成功只写一条、只广播一条且 seq 一致；起跑 channel 控制并发、不用 sleep，断言与执行顺序无关 | 符合 | session_test.go:33-54、403-484 |
| 18 | T4 事件字段兼容（用冻结 schema 校验）；T5 App facade：Q/Limit/Cursor、空列表、next_cursor、新旧错误链、图缺失不误判；只用 memstore、虚拟时钟和 fake | 符合 | session_test.go:255-295、486-528；app_test.go:20-96、146-161 |

## 附注

- a（不要求改）：图缺失时 AttachGraph 原样返回 store.ErrNotFound，而 `session.ErrNotFound` 就是 `store.ErrNotFound` 的别名，所以 `errors.Is(err, session.ErrNotFound)` 对"图缺失"也成立，只能靠 `IsSessionNotFound` 区分（app_test.go:82-84 已验证）。这和 §8"API 先判会话错误，再判通用图错误"一致，B.04.09 映射时必须按这个顺序判。
- b（已处理）：§6.5 要求空 effort 表清空旧条目，原 T1 只测非空替换。设计方裁决补测试、不改产品代码；实施者 anydoor-backend 在 a8b4de7 于 T1 末尾补非 nil 空表用例，断言返回与重读均非 nil、长度 0（实施者报告 gofmt/vet/TestB0609 局部通过）。评审者只读复核：该提交只改 session_test.go，产品文件与 claim 无变化；本评审未运行测试，验证由父方负责。

## 范围核对

- 改动文件只有实施卡白名单里的五个；没有改 schema/、gen/、engine/store/、engine/obs/、internal/api/、web/；没有新增依赖（go.mod/go.sum 没变）。
- 验证由父方完成；HEAD7bd4c90（含a8b4de7）最终 `relay check B.06.09` EXIT=0，①–⑦通过、覆盖5/5，原始证据 `harness/.relay/B.06.09-final-after-empty-effort.log/.exit`。本次只更新验证与范围信息，不改变评审者18/0/0结论。
