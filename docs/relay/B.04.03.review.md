# B.04.03 评审记录

- 评审者：anydoor-frontend（非实施者；实施者 anydoor-backend）
- 日期：2026-12-09
- 范围：`main(bbd4ab7)...2c21634`（最终；2c21634 为产品/测试末端、唯一最终测试夹具，其后提交只改 RELAY.md、B.04.03.json 与本评审文件；历史范围 `main(9b837c3)...9a4c0d4`，二次重基前为 `main(7731070)...27fbd76`；产品/测试末端原为 4389964，27fbd76 为确定性夹具修复；重基前为 `main(5f3b658)...7d5b598`；返工复核 7b4a575→d631fe9、7d5b598→4389964；0117bf1→3ad90f7 只改注释；RELAY.md 记录提交不在范围内），对照 `.relay/tasks/B.04.03.md` 实施卡、沟通.md Q91/Q100（均已关闭）
- 最终验证：父方（非实施者）于 2026-12-09 在 worktree `harness-backend`、片 `m1-backend-api-followup`、基线 main `bbd4ab7`、HEAD `eb9dce9` 运行 O.02，01–13 全部 EXIT=0、整体 EXIT=0。01 relay slice 用时 340s，B.04.03 ①–⑥通过、⑤覆盖 3/3；Go 全仓测试通过，golangci-lint 0 issues，Vitest 上海 112 文件 437/437、纽约 8 文件 17/17，engine/run 覆盖率 84.3%；Linux/Darwin vet、依赖/漏洞/密钥检查、web build、preview build、smoke、覆盖率报告均通过。原始证据：`harness/.relay/gates/m1-backend-api-followup/summary.txt`、`head.txt`、`01_relay_slice.log` 及 02–13 各项日志。领取 JSON 保持 delivered，精确产品/测试范围为 `bbd4ab7..2c21634`；源码交叉评审 18/0/0，允许合并。评审者未运行命令（anydoor-frontend，2026-12-09）
- 历史验证：评审者只做源码评审，未跑命令。独立验证由父方（非实施者）跑片级 O.02 gates：工作树 harness-backend，片 m1-backend-api-followup，基线 main 7731070，头 99cb6cd，2026-12-09 05:00:23 开始；13 项全部 exit=0，整体退出码 0（`harness/.relay/gates/m1-backend-api-followup/summary.txt`、`head.txt`）。01_relay_slice（318s，原始日志 `01_relay_slice.log`）：B.04.03 ①–⑥ 通过，⑤ 覆盖 3/3；golangci-lint 0 issues；Vitest 上海 111 文件 433/433、纽约 8 文件 17/17；⑦ build -check 通过；“片 m1-backend-api-followup 的检查全部通过”。relay 自动将 docs/relay/B.04.03.json 标为 delivered（base 7731070、head 99cb6cd）
- 重基后复核（2026-12-09，anydoor-frontend，只读）：分支重基到 main 7731070，产品/测试末端 4389964，领取 base 由 5ef3a81 改为该 main（只改 B.04.03.json 一行）。`git range-diff 5f3b658..7d5b598 7731070..4389964`：全部产品/测试提交为 `=`，仅 RELAY 记录提交 befbccb→fac62e6 因解冲突不同；`git diff 7d5b598 4389964` 在 runs.go、blobs.go、runs_test.go、errors.go、routes.go、server.go 上为空；runs_test.go 返工用例（201、控制成功、nodes、limit 400、运行 404、416、runRef(99) 缺失对照）均在；errors.go:133 注释为“依据 Q100 已关闭，K451/Q91 授权”。结论不变：18/0/0
- 确定性复核（2026-12-09，anydoor-frontend，只读）：27fbd76 只改 internal/api/runs_test.go（+55/−3）。T1 控制成功路径原用孤立 wait=timeout 汇合节点，该节点无入边即判 Ready 并立即失败，与 pause/resume/cancel 竞争；改为经 Registry().Install 装仅测试扩展 NodeDef（b0403-t1-fixture/测试阻塞@1），经 Executors().Register 注册阻塞 executor（首次进入关闭 entered，之后阻塞到 rc.Done()），channel 同步进入后再控制。原断言全部保留：pause/resume/cancel 各 200 RunMeta、h.Done() 后持久化 cancelled、limit 0/201/x 400、不存在运行 404。无真实模型调用；cleanup 有效（graphs_test.go:49 t.Cleanup 调 ap.Close 关闭引擎、取消阻塞 executor）。产品代码无 diff，结论不变：18/0/0。门禁说明：上文 13 项 gates 全部 exit=0 针对头 99cb6cd，不覆盖 27fbd76；新测试由父方在最终 slice 门禁中运行，本条未跑命令
- 二次重基复核（2026-12-09，anydoor-frontend，只读）：分支重基到 main 9b837c3（含 B.06.07）。`git range-diff 7731070..f080bb2 9b837c3..0c37972`：28 个提交中 27 个为 `=`；仅 #25 e81367f→bbf4787 为 `!`，差异只在 RELAY.md 解冲突的上下文，不涉及产品/测试代码。映射：4389964→7df84dd、27fbd76→9a4c0d4、d360197→f94ba72、f080bb2→0c37972。`git diff 27fbd76 9a4c0d4 -- internal/api/` 为空（EXIT=0），本叶夹具与 27fbd76 一致；该区间 internal/ 下唯一变化 internal/app/runs/runs_test.go 来自 main 上 B.06.07，不属本叶。领取 JSON base 已为 9b837c3，head 9a4c0d4。结论不变：18/0/0。本条未跑门禁
- 最终范围复核（2026-12-09，anydoor-frontend，只读）：main bbd4ab7 已含 B.06.07（9b837c3）、9b0b858 与 W.06.16 合并；bbd4ab7 是 2c21634 的祖先，2c21634 是分支 HEAD 的祖先。`git diff 9a4c0d4 2c21634 -- internal/api/` 为空（EXIT=0），2c21634 是 B.04.03 唯一最终测试夹具（只改 internal/api/runs_test.go，+55/−3），归属本叶；`git diff --stat 7731070 9b837c3 -- internal/` 只有 internal/app/runs/runs_test.go，属 B.06.07，不属本叶；9b837c3..bbd4ab7 只改 web/src/canvas/（W.06.16）。2c21634 之后 b673e76、82a7faa、c8411af、58469bd 只改 RELAY.md、B.04.03.json 与本评审文件。领取 JSON 由父方改为 base bbd4ab7、head 2c21634。表内 runs_test.go 行号已按 2c21634 校正（#11、#14–#18）。结论不变：18/0/0。本条未跑测试或门禁

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 白名单 | 符合 | diff 只有 runs.go、blobs.go、runs_test.go、errors.go、routes.go 和 RELAY.md、B.04.03.json；server.go 没有改；schema/、gen/ 没有改 |
| 2 | routes.go 只追加本叶路由（K415） | 符合 | 只追加 8 条 runs 路由和 1 条 blobs 路由，已有路由没有改 |
| 3 | errors.go statusOf 追加 run_unsupported→422（Q7） | 符合 | 只加一行，表外兜底不变 |
| 4 | classify：IsRunUnsupported 透传 details、IsRunNotFound→404（Q91 ①） | 符合 | errors.As 取 Details() 原样写出；运行不存在返回 404，details {resource:"运行"} |
| 5 | classify：Blob 400/404（Q100 ③） | 符合 | IsBlobBadRef→400 bad_request；IsBlobNotFound→404 not_found，details {resource:"内容"}；内容损坏走兜底返回 500，只输出文案，不带原文。观察：注释原写“Q100 ③ 待追认”，已由 0117bf1（重基后 3ad90f7）改为“依据 Q100 已关闭”；400 的 details 多了 FieldError /ref，与其他接口写法一致 |
| 6 | B-R1：runs 只调 RunService | 符合 | runs.go 只调 s.app.Runs()；actor 取自鉴权结果，不用请求体里的 actor；没有 import engine 子包 |
| 7 | §5 /blobs 可见性与再脱敏不绕过 App.Blobs | 符合 | blobs.go:26 是唯一读取入口；API 实现里没有 Engine().Blobs()、eblob、授权或脱敏调用 |
| 8 | Range 作用于脱敏结果（Q91 ②） | 符合 | blobs.go:32 用 io.ReadAll 读出脱敏后的全部内容，:44 交给 http.ServeContent；Content-Length、Content-Range 和 416 都按脱敏后的长度计算 |
| 9 | 响应头 | 符合 | Content-Type 取 MediaType，为空时用 application/octet-stream；另有 nosniff、Cache-Control: no-store；Accept-Ranges 由标准库给出；modtime 为零值，不发 Last-Modified。观察：416 和多段 Range 的响应体是标准库格式，不是 ApiError，文档没有规定 |
| 10 | 鉴权 | 符合 | 没有 Caller 时返回 401，不读内容 |
| 11 | T1 冻结预检 422 | 符合 | runs_test.go:122-144 断言 422 run_unsupported、details node/reason/param=shape、hx_runs 无记录、列表为空 |
| 12 | T1 启动与控制其余部分 | 符合 | 有 400 未知字段、概览 200、pause/resume/cancel 对不存在的运行返回 404 |
| 13 | B.04-R3 每个接口一个成功、一个失败用例 | 符合 | 依据：任务包第 573 行 B.04-R3“每个接口至少一个成功用例和一个失败用例”、第 639 行 B.04.03 §8-1；第 1710–1715 行 B.04.15 §4.1 的 M1 接口清单。runs_test.go 和其他测试文件都没有间接覆盖。要补的缺口：① POST /runs 的 201 RunStarted 成功用例；② pause/resume/cancel 各自的成功用例（返回 RunMeta）；③ GET /runs/{id}/nodes 的成功用例和失败用例（例如运行不存在返回 404）；④ GET /runs 的失败用例（例如 limit=0 或越界返回 400）；⑤ GET /runs/{id} 的 not-found 用例（运行不存在返回 404 not_found，details {resource:"运行"}）。设计方裁决：按现有 B.04-R3、§8 判为不符合，不新增 K/Q。返工 7b4a575、7d5b598：① POST /runs 返回 201 RunStarted（graph_version 一致）；② pause/resume/cancel 各返回 200 RunMeta，取消后状态写成 cancelled；③ GET /runs/{id}/nodes 返回 200 快照，运行不存在返回 404；④ GET /runs limit=0/201/x 返回 400；⑤ GET /runs/{id} 运行不存在返回 404 not_found。9 个接口都有成功和失败用例，没有其他 R3 漏项。已处理（复核：anydoor-frontend，2026-12-09） |
| 14 | T3 节点详情 | 符合 | runs_test.go:227-260 断言状态、错误，大内容只给引用；不存在的执行返回 404 |
| 15 | T7 可见、Range、脱敏 | 符合 | runs_test.go:276-293：200 + 响应头；206 bytes 2-4/10；SENTINEL-T7 不出现在响应里。Engine().Blobs().Put 只用来写测试数据 |
| 16 | T7 不可见、坏引用、未鉴权 | 符合 | 不可见返回 404，且不含原文（runs_test.go:295-298）；坏引用返回 400（:319-322）；未鉴权返回 401（:324-327） |
| 17 | T7 非本机身份被拒绝 | 符合 | HTTP 层的 Actor 只来自本机鉴权得到的 Caller。auth.go:44-52 的 callerOf 只会产生 user:local（cookie）和 external:anydoorctl（Bearer），否则不放行；middleware.go:102 authenticate 对没有凭据的请求返回 401。所以 model 或 external:other 无法经本机鉴权入口注入，HTTP 层也构造不出这类请求。无效 actor 已由产品层 B0606-T7 覆盖，API 层测了 401（runs_test.go:324-327）。设计方裁决：符合 |
| 18 | T7 边界 | 符合 | 依据：B.04.03 §4“支持 Range”、§5；B.06.06 §5（缺失与拒绝归一）。runs_test.go:149-196 缺两个用例：① 不可满足的 Range（例如 bytes=100-200，内容只有 10 字节）返回 416；② 对照用例：已被图引用、授权通过但底层内容缺失的引用，与未被引用、不可见的引用（现在的 hidden），都返回同样的 404 not_found，details 相同，且都不含原文。设计方裁决：不符合。返工 7b4a575、7d5b598：① bytes=100-200 返回 416；② runRef(99) 先挂到可读图上（引用归属可读、底层 blob 缺失），与未引用的 hidden 对照，两者都是 404 not_found，错误码和 details 一致（2c21634 中 416 在 runs_test.go:300-305，对照在 :307-317）。已处理（复核：anydoor-frontend，2026-12-09） |

统计：18 行，18 符合、0 不符合、0 有疑问（#13、#18 经 7b4a575、7d5b598 返工，已复核）。#13/#17/#18 由设计方于 2026-12-09 直接裁决。

## 实施者处理

- #13：已由 7b4a575、7d5b598 补测（重基后为 d631fe9、4389964）。补了 POST /runs 201、pause/resume/cancel 成功用例、GET /runs/{id}/nodes 成功与 404、GET /runs limit 400、GET /runs/{id} 缺失 404。
- #18：已由 7b4a575、7d5b598 补测。补了 bytes=100-200 返回 416；runRef(99) 先挂到可读图，作缺失引用，与不可见引用对照，两者都返回 404 not_found，details 相同。
- #17：按本机 Caller 边界，HTTP 层只能得到 user:local 和 external:anydoorctl；无效 actor 由产品层 B0606-T7 覆盖，不扩 API。

（实施者：anydoor-backend，2026-12-09）
