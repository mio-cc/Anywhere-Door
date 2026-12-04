# E.14.04 工具最终参数校验独立评审（K282 / F2）

## 身份、基线与结论

- 验证/评审者：Antigravity 子会话 `aec270ad-aaf4-4511-8454-1b1cea302e5a`，2026-12-04。曾参与 F2 设计草案及正式设计交叉复核，**未编写或修改本次产品代码及测试**；本次独立执行验证与逐条代码评审，不引用实施者自测代替验证。
- 实施者：主会话 Antigravity（`1a839c93-3842-40db-aa95-5762a4c5506f`）。
- 实现：`bf17f2ee57003783879921c8aeeee36d23280bcc`，分支 `fix/E.14.04-args-validation`；比较基线 `main` / `origin/main` 均为 `01debf541e6197e82053f23ef9d5eadc232c66d6`。
- 任务依据：设计提交 `02d9727b5b7178f83ca130a9e181488dca7e8697` 的 [E.14.04.md](file:///C:/Users/Administrator/Desktop/harness/.relay/tasks/E.14.04.md)。设计当前 HEAD `6eedb89` 仅追加交接日志；完整 relay 第⑥项确认依据文档未变。
- 验证前、全部命令执行后工作区均干净；本评审者唯一新增正式文件为本记录。没有修改产品、测试、检查工具、领取记录或冻结状态，未提交、合并或推送。
- **代码及测试的本次 K282 修复符合任务包，全部独立门禁退出0；交接日志已按真实证据更新并由评审者复核。正式结论为通过。** 当前元数据变更（`RELAY.md` 与本评审记录）尚未提交；在主代理明确授权前，不提交、不合并。此结论不追认旧⑥a/⑥b评审，也不代表⑥c运行层、缓存或其他上报已经完成。

## 逐项评审

| # | 实施卡 / 小节 | 结论 | 说明 |
|---|---|---|---|
| 1 | 文件白名单、依赖、R21 | 符合 | 对基线仅改两个产品文件及允许的CHANGELOG/RELAY/领取记录；[tool.go](file:///C:/Users/Administrator/Desktop/harness/engine/exec/tool/tool.go#L15-L21)只新增已登记锁定的jsonschema/v6导入，go.mod/go.sum、schema/gen、tools.Handle与检查工具未改。relay①–③及deps/depcheck通过。 |
| 2 | §5.1 单次定义与冻结输入 | 符合 | [prepare](file:///C:/Users/Administrator/Desktop/harness/engine/exec/tool/tool.go#L194-L212)从受限Handle只取一次Def，立即slices.Clone(Input)，展开和校验使用相同c.def.Input；不查live配置。身份/风险校对原样保留。此项为源码审阅，不将缺少专门计数测试冒称已有专测。 |
| 3 | §5.1 最终参数校验位置 | 符合 | [arguments→validateArguments](file:///C:/Users/Administrator/Desktop/harness/engine/exec/tool/tool.go#L206-L242)在接线覆盖/插值/JSON组装之后；[Run](file:///C:/Users/Administrator/Desktop/harness/engine/exec/tool/tool.go#L405-L425)和[CacheKey](file:///C:/Users/Administrator/Desktop/harness/engine/exec/tool/tool.go#L479-L503)共用prepare，成功才Call/AuthorizeReuse；传递c.final或其字节副本，验证后不改参数。T7各来源正例比对实际收到的完整JSON。 |
| 4 | §5.1 原schema及数字语义、T7 | 符合 | 直接编译原Input，不把ExpandedParam当validator；Input完整JSON检查，最终decode保留json.Number。T7覆盖字符串/null/下界/小数/最大值/multipleOf/enum/嵌套/items/组合/required/additionalProperties以及9007199254740993边界，动态/内联/request整值插值各有正反例，错误均零Call。见[测试](file:///C:/Users/Administrator/Desktop/harness/engine/exec/tool/tool_test.go#L556-L615)。 |
| 5 | §5.1 draft与离线编译、T10 | 符合 | [validator](file:///C:/Users/Administrator/Desktop/harness/engine/exec/tool/tool.go#L215-L242)局部NewCompiler、显式Draft2020、空SchemeURLLoader、固定内存URI；不启用额外format/content/custom关键字，不用MustCompile。局部$defs与显式draft07成功/拒绝有对照，外部file/http、自定义meta、坏本地引用和非法schema闭锁。 |
| 6 | §5.1 空值/不可展开schema、T8 | 符合 | [T8](file:///C:/Users/Administrator/Desktop/harness/engine/exec/tool/tool_test.go#L618-L665)分别验证type数组/anyOf/oneOf nullable接受null、required缺席拒绝；true/false schema按原义执行；无properties时完整对象仍受maxProperties约束；required有default仍不自动补值。没有扩大Ref读取。 |
| 7 | T1/T2 出口模式与调用一次 | 符合 | endpoint-only仍不求值直接调用args且零Call，无出口不查找；双输出合法时一次Call，无效args返回nil而非半个endpoint。原T1/T2断言保留，T8补了失败路径。见[模式测试](file:///C:/Users/Administrator/Desktop/harness/engine/exec/tool/tool_test.go#L628-L658)。 |
| 8 | T3/T9 缓存前校验 | 符合 | [T9](file:///C:/Users/Administrator/Desktop/harness/engine/exec/tool/tool_test.go#L668-L690)在L0/permit允许前提下，对错误类型/null/小数拒绝给键，checks/calls均为0；合法值只授权一次且不Call，后续坏schema不再次授权。旧T3策略/位置/stamp及无损数值测试未改并通过。 |
| 9 | T4/T6 授权及工具缺失 | 符合 | 仍只走运行能力门和Handle，不调用Impl.Invoke；身份/风险不可信为auth_denied，原deny/ask/propose及能力门断言保留，默认search未注册不回退ws_read。新增输入检查不覆盖合法调用后的工具错误类别。 |
| 10 | §5.1 R8裁决、T5 | 符合 | [原null样本](file:///C:/Users/Administrator/Desktop/harness/engine/exec/tool/tool_test.go#L210-L238)未删除，明确改为user_input/nil Outputs/Call=0。随后合法false保留未参与request污染不传播、参与输入污染传播、工具结果污染传播及坏内联被接线覆盖的原断言，并加calls=1/2/3。共享[boolean fixture](file:///C:/Users/Administrator/Desktop/harness/engine/exec/tool/tool_test.go#L24-L25)未改宽，nullable另有独立正例。 |
| 11 | §7 错误安全、T10 | 符合 | 新validator返回固定安全消息，不包装schema/参数/URI或库原始错误。输入/定义失败为user_input；合法调用后的原错误和result_type校验原样保留。T10使用敏感哨兵覆盖实例值、description、带凭据URI及错误schema；Run失败零Call，坏定义CacheKey零授权。见[测试](file:///C:/Users/Administrator/Desktop/harness/engine/exec/tool/tool_test.go#L692-L733)。 |
| 12 | 旧测试保留、输入不可变 | 符合 | 原T1–T6全部标识和全部原函数仍在；去除新增imports与获裁决T5后，原测试主体与基线逐字相同。生产代码去除新增validator/import/Input克隆/调用接缝后也逐字同基线。T7辅助函数额外比较原args/in前后JSON不变；[保留核对证据](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-semantic-check.log)。 |
| 13 | 完整relay及平台/竞态门禁 | 符合 | 实际运行完整relay check（未使用no-build），①–⑦通过、10/10、生成13改0；exec全树Windows race、Linux/Darwin交叉vet通过。Linux/macOS是静态/编译检查，不冒称在对应系统跑测试。 |
| 14 | O.02安全/依赖/覆盖率 | 符合 | 重新跑govulncheck1.10.0，因为新导入改变可达路径；无漏洞。gitleaks8.30.1全历史76提交无泄漏。deps/depcheck通过。全仓coverage与summary均退出0，tool=90.4%(265/293)，仅报告无-min。web生产audit依据未变依赖清单/锁文件复用之前退出0结果，明确未重新扫描。 |
| 15 | G.02.06-R9/R20 真实交接记录 | 符合 | 主代理仅更新[RELAY最新条](file:///C:/Users/Administrator/Desktop/harness/RELAY.md#L21-L30)：实现提交bf17f2e、完整门禁、coverage无-min、web audit复用范围、评审身份与未合并状态均与原始证据一致；明确“正在完成评审/未提前批准合并”，未把范围外问题写成已解决。工作区产品/测试保持bf17f2e。原不符合已处理（复核：Antigravity `aec270ad`，2026-12-04）。 |

## 独立执行的命令与原始证据

所有新命令日志由本验证会话执行产生，UTF-8无BOM、LF换行，逐项保存真实argv、环境覆盖、开始/结束UTC与退出码；串行runner在首非零即停，本轮没有失败后重跑。实现者旧反例失败日志仅作为背景，未替代本轮验证。

| 命令 | 真实状态 | 原始输出 |
|---|---|---|
| `go version` / `gcc --version` / `go env` | 0；Go1.27.4，WinLibs GCC16.2.0 | [Go](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-go-version.log)、[GCC](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-gcc-version.log)、[env](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-go-env.log) |
| `go run ./tools/relay check E.14.04` | 0，①–⑦全部通过，覆盖10/10 | [relay](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-relay-check.log) |
| `CGO_ENABLED=1 go test -race -count=1 -v ./engine/exec/...` | 0，Windows amd64；CC为记录的GCC绝对路径 | [race](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-race.log) |
| `CGO_ENABLED=0 GOOS=linux go vet ./engine/exec/...` | 0 | [Linux vet](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-vet-linux.log) |
| `CGO_ENABLED=0 GOOS=darwin go vet ./engine/exec/...` | 0 | [Darwin vet](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-vet-darwin.log) |
| `go run ./tools/depcheck` | 0，62包无违规 | [depcheck](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-depcheck.log) |
| `go run ./tools/ci/deps` | 0 | [deps](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-deps.log) |
| `go run github.com/zricethezav/gitleaks/v8@v8.30.1 git --redact --gitleaks-ignore-path tools/gitleaks/.gitleaksignore --report-format json --report-path <artifact> .` | 0，76提交，无泄漏，JSON结果为空数组 | [gitleaks](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-gitleaks.log)、[脱敏JSON](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-gitleaks.json) |
| `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...` | 0，No vulnerabilities found | [govulncheck](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-govulncheck.log) |
| `go test ./... -count=1 -coverpkg=./... -coverprofile=<artifact>/tool-verify-cover.out` | 0，明确argv，CGO_ENABLED=0 | [coverage tests](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-coverage-tests.log) |
| `go run ./tools/ci/cover <artifact>/tool-verify-cover.out` | 0；tool90.4%，总计84.9%；未启用阈值文件，不冒称自动阈值门禁 | [summary](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-coverage-summary.log) |
| Web生产依赖audit | 复用2026-12-04T02:08:28Z退出0的扫描；本轮git比较清单/锁文件/版本差异退出0，无依赖变化 | [复用范围与原输出](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-web-audit-reuse.log) |

完整relay中前端lint有既有warning、无error并退出0；前端单元测试167项及第二时区17项均通过，不把warning隐去或说全仓没有告警。本次未改cmd/internal/api/web/tools/release，不触发额外前端打包冒烟条件。

命令索引：[tool-verify-results.json](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-results.json)；证据指纹：[tool-verify-evidence-manifest.json](file:///C:/Users/Administrator/.gemini/antigravity/brain/1a839c93-3842-40db-aa95-5762a4c5506f/scratch/tool-verify-evidence-manifest.json)。

## 实施者处理

- 第15项：主代理已仅更新本叶接力记录，评审者复核符合；处理完毕。
- 其他项：本次未发现需产品代码/测试返工的问题；任何后续产品改动都会使相应验证结论需要重新确认。
- 元数据状态：`RELAY.md` 与本评审记录尚未提交；等待主代理明确授权，不自行提交或合并。

## 范围外待办

F3可信包多迭代测试、⑥c安全缓存重绑定、模型事件语义等仍由各自设计/上报流程处理，不因本次F2通过而关闭。此次未实现/批准M2/M3能力。
