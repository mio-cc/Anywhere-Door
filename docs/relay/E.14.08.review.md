# 独立评审 · E.14.08 分支缓存无损键修复（K281）

- 验证者 / 评审者：Antigravity 独立子代理，会话 `6d3299ba-42c1-4a15-86a3-8875909c10ed`，2026-12-04。实施者是父会话 `1a839c93-3842-40db-aa95-5762a4c5506f`；本代理发现原 F1 并参与设计审阅，但未编写本次产品实现或测试，验证期间未改源码、测试、检查工具或领取记录。
- 依据：设计提交 `19f2e657086844f3ac87168ede3003f7c20f23c3` 的已生成 [E.14.08.md](file:///C:/Users/Administrator/Desktop/harness/.relay/tasks/E.14.08.md)，K281 正文最初提交 `2c5db17`；领取记录 [E.14.08.json](file:///C:/Users/Administrator/Desktop/harness/docs/relay/E.14.08.json)。B 节产品白名单两文件，D 节本叶编号为 T1/T3/T4；T2 仍归 ⑥c。
- 审查范围：基线 `f959c77` 到实现 `14d53990e8e773b0bdd5698281c893b3f8fc16a3`，另复核实施者在验证后仅更正 [RELAY.md:21-30](file:///C:/Users/Administrator/Desktop/harness/RELAY.md#L21-L30) 的交接元数据。产品文件哈希与门禁执行时一致。
- 结论：以下 10 项均符合；本次 K281 最小修复可以进入验证者合并流程。原 F1 的大整数 / 继承约束碰撞在本叶回归中已被修复，**不是对原 ⑥a/⑥b 历史评审的追认，也不是 ⑥c 运行缓存、T2 整图传播或其他未解决反馈的验收**。写入本记录时本代理尚未提交、合并、推送或冻结。

## 逐条评审

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | E.14.08 实施卡白名单；G.02-R2/R3；R21 | 符合 | 相对 f959c77 仅 [branch.go](file:///C:/Users/Administrator/Desktop/harness/engine/exec/branch/branch.go)、[branch_test.go](file:///C:/Users/Administrator/Desktop/harness/engine/exec/branch/branch_test.go) 两个产品文件及允许的 CHANGELOG、RELAY、领取记录变化；没有改 graph.Canonical、exec.Key、契约、生成物、其他包或检查器。完整 relay 七项通过。 |
| 2 | E.14.08 §5；K281 无损摘要 | 符合 | [branch.go:71-78](file:///C:/Users/Administrator/Desktop/harness/engine/exec/branch/branch.go#L71-L78) 一次读取 p/r/m，对 `[p,in,r,m]` 直接 json.Marshal，原始编码经 graph.HashBytes 作为 extra 分量，再委托原 exec.Key；摘要之前没有 float64 解码或图规范化。完整 Inputs 含数据、约束、元数据及连线次序，不是仅散列 Data。 |
| 3 | E1408-T4 数据与继承精度 | 符合 | [branch_test.go:103-134](file:///C:/Users/Administrator/Desktop/harness/engine/exec/branch/branch_test.go#L103-L134) 用 json.Number/int64 的 9007199254740992 与 9007199254740993 覆盖 Data、嵌套列表及嵌套 Inherit；断言键不同、fresh Run 完整值不同且输入不改。正常键助手 [71-79](file:///C:/Users/Administrator/Desktop/harness/engine/exec/branch/branch_test.go#L71-L79) 要求 ok=true 且非空，不以全关缓存通过。旧实现失败原文保留，当前普通测试及 race 通过。 |
| 4 | E1408-T4 求值环境 | 符合 | [branch_test.go:135-168](file:///C:/Users/Administrator/Desktop/harness/engine/exec/branch/branch_test.go#L135-L168) 分别使 int64 round/meta 在精度边界上改变，实跑 yes/no 并断言键不同；Params 数字反例只查键覆盖，未扩展 Run 参数；合法 when 改动也使键与出口变化。 |
| 5 | E1408-T4 完整输入及元数据 | 符合 | [branch_test.go:169-210](file:///C:/Users/Administrator/Desktop/harness/engine/exec/branch/branch_test.go#L169-L210) 分别改变 Type/Ref/Taint/TaintSrc/Partial/Inherit、Port/Slot/EdgeID/From，及输入顺序，断言不复用旧键；输出元数据用 fresh Run 核对完整透传。来源项的键测试未冒充普通端口的合法多接线 Run。 |
| 6 | E1408-T4 稳定性与 null | 符合 | [branch_test.go:211-244](file:///C:/Users/Administrator/Desktop/harness/engine/exec/branch/branch_test.go#L211-L244) 覆盖 map 插入顺序和重新分配仍同键、有序数组改序不同键、nil 参数/meta 稳定；合法 null 在 when=true 下成功透传，与空对象/列表不共键。早期自查 SA4000 失败保留；修正为 first/defaultKey 变量后仍比较独立的重复调用，未放宽断言。 |
| 7 | E1408-T4 失败闭锁 | 符合 | [branch.go:74-78](file:///C:/Users/Administrator/Desktop/harness/engine/exec/branch/branch.go#L74-L78) 首步错误返回空键/false，末步直接传播 exec.Key 的失败；[branch_test.go:245-267](file:///C:/Users/Administrator/Desktop/harness/engine/exec/branch/branch_test.go#L245-L267) 在 data/inherit/params/meta 覆盖 NaN、±Inf、非法 json.Number、1e1000、function/channel、循环 map，均旁路不 panic。1e1000 还覆盖“Marshal 成功、图规范化失败”的第二道失败。 |
| 8 | E1408-T1/T3 保留；执行语义及权限边界 | 符合 | 机器对比确认原 TestBranch 函数逐字相同（SHA-256 `be273834a67448b2259936a479edcff96682e0e7618218896a13f19183b0c286`），CacheKey 之前实现和 Run 也完全未改。T1/T3 原断言保留。新增 [branch_test.go:268-295](file:///C:/Users/Administrator/Desktop/harness/engine/exec/branch/branch_test.go#L268-L295) 观察 Params/Meta/Loc 各一次、无外部能力触达、查键不改输入。只承诺正式卡冻结 JSON 值域，不声称自定义 MarshalJSON/任意 Go 对象类型身份等价，不改变 expr。 |
| 9 | E.14.08 完成标志；O.02 §4.2；G.08-R1/R3 | 符合 | 自动门禁全部先于语义评审完成：完整 relay check ①–⑦（3/3、生成13改0）、本包 Windows race、Linux/Darwin vet、deps、固定 gitleaks 全历史及全仓覆盖率测试/汇总均退出0；漏洞扫描按明确授权复用同依赖基线成功证据并独立核对原日志/退出码/依赖文件一致。命令与限制详见下表，不把前端25个 warning 写成零警告，不把交叉vet称为异平台运行测试。 |
| 10 | G.02.06-R20/R22 交接真实性；E1408-T2 跨叶边界 | 符合 | 曾指出 RELAY 的“实现尚未提交/本次未运行”过时记录；实施者只更新元数据为实际14d5399、独立门禁结果及未合并状态。已处理（复核：独立代理6d3299ba，2026-12-04 11:31）。CHANGELOG 限定运行层集成另验；T2 仍待⑥c，没有提前宣称整图缓存或跳过传播通过。 |

## 原始验证证据

日志均在本次父会话 scratch，UTF-8 无 BOM、LF；原始输出保留命令、环境、起止时间及退出码。没有使用 `--no-build`，没有修改检查使其通过。验证脚本只负责以显式 argv 调用现有命令、记录输出，遇首个非零即停；覆盖率参数未经过 PowerShell 拆分。

| 检查 | 实际结果 | 原始证据 |
|---|---|---|
| 完整 `go run ./tools/relay check E.14.08` | 退出0；①–⑦通过，覆盖3/3；生成13改0；Go lint 0 issues；depcheck62包；全仓Go测试通过；Vitest上海60文件167测试、纽约8文件17测试通过 | [branch-verify-relay-check.log](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/branch-verify-relay-check.log) |
| 前端 lint 限制 | 同一relay内通过，0 errors、25 warnings，保留全部警告；本修复未改前端 | 同上日志第14–61行 |
| `CGO_ENABLED=1 CC=gcc go test -race -count=1 -v ./engine/exec/branch` | 退出0；T1/T3/T4及子场景通过；使用本机 WinLibs GCC | [branch-verify-race.log](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/branch-verify-race.log) |
| `CGO_ENABLED=0 GOOS=linux go vet ./engine/exec/branch` | 退出0；交叉编译/静态检查，不是Linux运行测试 | [branch-verify-vet-linux.log](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/branch-verify-vet-linux.log) |
| `CGO_ENABLED=0 GOOS=darwin go vet ./engine/exec/branch` | 退出0；交叉编译/静态检查，不是macOS运行测试 | [branch-verify-vet-darwin.log](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/branch-verify-vet-darwin.log) |
| `go run ./tools/ci/deps` | 退出0；直接依赖均已登记 | [branch-verify-deps.log](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/branch-verify-deps.log) |
| `go run github.com/zricethezav/gitleaks/v8@v8.30.1 git --redact --gitleaks-ignore-path tools/gitleaks/.gitleaksignore .` | 退出0；72 commits scanned，no leaks found；覆盖当前实现提交历史 | [branch-verify-gitleaks.log](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/branch-verify-gitleaks.log) |
| `go test ./... -count=1 -coverpkg=./... -coverprofile=<scratch绝对路径>` | 退出0；真实profile已生成，显式单参数数组 | [branch-verify-coverage-tests.log](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/branch-verify-coverage-tests.log)、[branch-verify-cover.out](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/branch-verify-cover.out) |
| `go run ./tools/ci/cover <上述profile>` | 退出0；分支包80.6%（50/62）；总84.9%（15407/18154）。按现有O.02只出报告，未指定-min，不冒称工具自动阈值验收 | [branch-verify-coverage-summary.log](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/branch-verify-coverage-summary.log) |
| govulncheck v1.10.0、pnpm audit production | 复用基线3d669f4的退出0原始证据；分别为No vulnerabilities found / No known vulnerabilities found。已从原任务完成记录核验退出码，并比较3d669f4→14d5399的go.mod/go.sum/package.json/pnpm-lock/versions/allow均无变化；本次无新import、外部服务或风险调用 | [branch-verify-security-reuse.log](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/branch-verify-security-reuse.log)、[contract-security-evidence.md](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/contract-security-evidence.md) |
| 旧测试/执行语义及范围核对 | 原TestBranch与Run完全未改；非CacheKey产品内容不变；git diff --check通过 | [branch-verify-semantic-check.log](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/branch-verify-semantic-check.log) |
| 旧实现失败与自查失败保留 | 旧实现回归退出1，不当作通过；修复后早期SA4000两处失败保留，最终自查退出0。独立验收以本轮实跑为准，不拿自查代替 | [branch-cache-before.log](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/branch-cache-before.log)、[task-892.log](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/.system_generated/tasks/task-892.log)、[output.txt](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/.system_generated/steps/906/output.txt) |

原日志哈希清单：[branch-verify-evidence-manifest.json](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/branch-verify-evidence-manifest.json)。验证时产品哈希：branch.go `4add92dd258a9adc22e93ae5599f9ee6e026142d4665189555137734075cd1bd`；branch_test.go `df9009aed78584badc34980cd57eae7c9afdf7d6644bcb2db91a7fe6af0021d0`。RELAY元数据更正后再次核对一致，因此未重复已通过的源码门禁。

## 范围外与后续

- 前端构建/程序冒烟按O.02条件不适用：本次未改cmd、internal/api、web或tools/release。
- 未调用真实模型API，未实现或验收运行缓存仓库、TTL、cached状态、跨运行权限恢复及E1408-T2真实下游传播。
- F2工具动态参数、F3可信包多迭代缺测及其他运行设计反馈仍由对应叶子处理，本记录不把它们标为解决。
- 本结论仅对已验证产品内容有效；源码/测试发生新改动须重新核对受影响门禁。交接记录、正式review的提交与合并仍按验证者流程执行。
