package run

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
)

// runEmitter 是事件写入入口；*obs.Writer 满足它。
type runEmitter interface {
	EmitRun(ctx context.Context, runID string, evs ...gen.RunEvent) error
}

var (
	errToolStatus  = errors.New("未知的工具调用内部状态")
	errNoReqRef    = errors.New("工具调用缺少请求引用")
	errNoResultRef = errors.New("工具调用缺少结果引用")
	errLLMStrategy = errors.New("未知的模型调用策略")
	errLLMRef      = errors.New("模型调用缺少请求或响应引用")
)

var schedActor = gen.Actor{Kind: gen.ActorKindRuntime, ID: "sched"}

func emitData(ctx context.Context, w runEmitter, runID string, loc *gen.Loc, kind gen.RunEventKind, data any) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return w.EmitRun(ctx, runID, gen.RunEvent{Actor: schedActor, Kind: kind, Loc: loc, RunID: gen.Ulid(runID), Data: b})
}

func rawJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v) // 只用于 string / int / 简单结构体，不会失败
	return b
}

// ---- 工具账本（候选 CallLedger 移入并改为不导出） ----

// callLedger 把单个已授权工具句柄绑定到运行、节点执行和工具；本身不授予调用权限。
type callLedger struct {
	repo                 store.ToolCallRepo
	run, execution, tool string
}

func newCallLedger(repo store.ToolCallRepo, runID, execution, tool string) (*callLedger, error) {
	if repo == nil || runID == "" || execution == "" || tool == "" {
		return nil, errors.New("工具账本缺少绑定信息")
	}
	return &callLedger{repo, runID, execution, tool}, nil
}

func (l *callLedger) owns(runID, execution, tool string) bool {
	return l.run == runID && l.execution == execution && l.tool == tool
}

func (l *callLedger) Begin(ctx context.Context, r tools.Record) (*tools.Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !l.owns(r.RunID, r.ExecKey, r.Tool) || r.IdemKey == "" || r.Status != tools.StatusStarted || r.Risk > tools.RiskL3 {
		return nil, fmt.Errorf("%w：工具调用起始记录不属于这个句柄或状态无效", store.ErrConflict)
	}
	existing, err := l.repo.Begin(ctx, store.ToolCall{RunID: r.RunID, ExecKey: r.ExecKey, IdemKey: r.IdemKey, Tool: r.Tool, Risk: int(r.Risk), Status: r.Status, ArgsRef: string(r.ArgsRef), StartedAt: r.StartedAt})
	if err != nil || existing == nil {
		return nil, err
	}
	if !l.owns(existing.RunID, existing.ExecKey, existing.Tool) || existing.IdemKey != r.IdemKey || existing.Risk != int(r.Risk) {
		return nil, fmt.Errorf("%w：已有幂等记录与句柄不匹配", store.ErrConflict)
	}
	return &tools.Record{RunID: existing.RunID, ExecKey: existing.ExecKey, IdemKey: existing.IdemKey, Tool: existing.Tool, Risk: r.Risk, Status: existing.Status, ArgsRef: blob.Ref(existing.ArgsRef), ResultRef: blob.Ref(existing.ResultRef), StartedAt: existing.StartedAt}, nil
}

func (l *callLedger) Finish(ctx context.Context, key, status string, result blob.Ref, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r, err := l.repo.Get(ctx, key)
	if err != nil {
		return err
	}
	if !l.owns(r.RunID, r.ExecKey, r.Tool) {
		return fmt.Errorf("%w：不能结束其他执行的工具调用", store.ErrConflict)
	}
	return l.repo.Finish(ctx, key, status, string(result), at)
}

var _ tools.Ledger = (*callLedger)(nil)

// ---- 运行限定的工作区视图 ----

// runBlobs 只放行本运行写过的引用与快照授予的引用；
// 其他引用一律 ErrNotFound（不暴露存在性），另一运行即使知道引用也读不到。
type runBlobs struct {
	base blob.Store
	mu   sync.Mutex
	seen map[blob.Ref]bool
}

func newRunBlobs(base blob.Store, granted ...blob.Ref) *runBlobs {
	b := &runBlobs{base: base, seen: map[blob.Ref]bool{}}
	b.grant(granted...)
	return b
}

func (b *runBlobs) grant(refs ...blob.Ref) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range refs {
		b.seen[r] = true
	}
}

func (b *runBlobs) allowed(ref blob.Ref) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.seen[ref] {
		return fmt.Errorf("%w：%s", blob.ErrNotFound, ref)
	}
	return nil
}

func (b *runBlobs) Put(ctx context.Context, r io.Reader, mediaType string) (blob.Ref, error) {
	ref, err := b.base.Put(ctx, r, mediaType)
	if err == nil {
		b.grant(ref)
	}
	return ref, err
}

func (b *runBlobs) Get(ctx context.Context, ref blob.Ref) (io.ReadCloser, blob.Meta, error) {
	if err := b.allowed(ref); err != nil {
		return nil, blob.Meta{}, err
	}
	return b.base.Get(ctx, ref)
}

func (b *runBlobs) Stat(ctx context.Context, ref blob.Ref) (blob.Meta, error) {
	if err := b.allowed(ref); err != nil {
		return blob.Meta{}, err
	}
	return b.base.Stat(ctx, ref)
}

var _ blob.Store = (*runBlobs)(nil)

// ---- K279 工具调用记录映射（C.06.02 §5.1） ----

func toolEventStatus(r tools.CallRecord) (string, error) {
	switch r.Status {
	case tools.StatusSucceeded:
		return "ok", nil
	case tools.StatusDeduplicated:
		return "deduplicated", nil
	case tools.StatusFailed:
		if r.Err != nil && r.Err.Class == gen.FailureClassAuthDenied {
			return "denied", nil
		}
		return "error", nil
	}
	return "", fmt.Errorf("%w：%q", errToolStatus, r.Status)
}

// redactedError 只含失败类别与错误码，不含 Msg、请求正文或外部错误原文。
type redactedError struct {
	Class string `json:"class"`
	Code  string `json:"code"`
}

func toolCallData(ctx context.Context, blobs blob.Store, r tools.CallRecord) (gen.DataToolCall, error) {
	status, err := toolEventStatus(r)
	if err != nil {
		return gen.DataToolCall{}, err
	}
	if r.ArgsRef == "" {
		return gen.DataToolCall{}, errNoReqRef
	}
	result := r.ResultRef
	if result == "" {
		if status != "error" && status != "denied" {
			return gen.DataToolCall{}, errNoResultRef
		}
		re := redactedError{Class: string(gen.FailureClassInternal), Code: "unknown"}
		if r.Err != nil {
			re = redactedError{Class: string(r.Err.Class), Code: r.Err.Code}
		}
		b, _ := json.Marshal(re)
		if result, err = blobs.Put(context.WithoutCancel(ctx), bytes.NewReader(b), "application/json"); err != nil {
			return gen.DataToolCall{}, fmt.Errorf("工具调用错误内容写入工作区失败：%w", err)
		}
	}
	return gen.DataToolCall{
		Tool: rawJSON(r.Tool), Risk: rawJSON(int(r.Risk)), IdemKey: rawJSON(r.IdemKey),
		QueuedMs: r.Queued.Milliseconds(), LatencyMs: r.Latency.Milliseconds(),
		ReqRef: gen.WsRef(r.ArgsRef), ResultRef: gen.WsRef(result), Taint: r.Taint, Status: status,
	}, nil
}

// toolRecorder 作为 tools.Hooks 写 tool.intent / tool.call。
// 写工作区或事件失败时记下首个错误；调度循环据 err() 阻止结果发布。
type toolRecorder struct {
	w     runEmitter
	runID string
	loc   *gen.Loc
	blobs blob.Store
	mu    sync.Mutex
	first error
}

func (t *toolRecorder) hooks() tools.Hooks {
	return tools.Hooks{OnIntent: t.onIntent, OnCall: t.onCall}
}

func (t *toolRecorder) fail(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.first == nil {
		t.first = err
	}
}

func (t *toolRecorder) err() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.first
}

func (t *toolRecorder) onIntent(ctx context.Context, in tools.Intent) {
	d := gen.DataToolIntent{Tool: rawJSON(in.Tool), Risk: rawJSON(int(in.Risk)), IdemKey: rawJSON(in.IdemKey), ReqRef: gen.WsRef(in.ArgsRef)}
	if err := emitData(ctx, t.w, t.runID, t.loc, gen.EvToolIntent, d); err != nil {
		t.fail(err)
	}
}

func (t *toolRecorder) onCall(ctx context.Context, r tools.CallRecord) {
	d, err := toolCallData(ctx, t.blobs, r)
	if err == nil {
		err = emitData(ctx, t.w, t.runID, t.loc, gen.EvToolCall, d)
	}
	if err != nil {
		t.fail(err)
	}
}

// ---- K285 模型调用与故障转移（C.06.02 §5.2） ----

type llmUsage struct {
	In     int64 `json:"in"`
	Out    int64 `json:"out"`
	Cached int64 `json:"cached"`
}

type llmCall struct {
	Pool, Provider, Model string
	Usage                 llmUsage
	CostMicros, LatencyMs int64
	ReqRef, RespRef       blob.Ref
	Strategy              string // native_schema | tool_call | text_repair | text
}

func llmCallData(c llmCall) (gen.DataLlmCall, error) {
	switch c.Strategy {
	case "native_schema", "tool_call", "text_repair", "text":
	default:
		return gen.DataLlmCall{}, fmt.Errorf("%w：%q", errLLMStrategy, c.Strategy)
	}
	if c.ReqRef == "" || c.RespRef == "" {
		return gen.DataLlmCall{}, errLLMRef
	}
	return gen.DataLlmCall{
		Pool: rawJSON(c.Pool), Provider: rawJSON(c.Provider), Model: rawJSON(c.Model), Usage: rawJSON(c.Usage),
		CostMicros: max(c.CostMicros, 0), LatencyMs: max(c.LatencyMs, 0),
		ReqRef: gen.WsRef(c.ReqRef), RespRef: gen.WsRef(c.RespRef), Strategy: c.Strategy,
	}, nil
}

// strategyFallbackData：输出策略降级，必写 kind=strategy，不带 from/to。
func strategyFallbackData(from, to, reason string) gen.DataLlmFallback {
	k := "strategy"
	return gen.DataLlmFallback{Kind: &k, FromStrategy: rawJSON(from), ToStrategy: rawJSON(to), Reason: rawJSON(reason)}
}

// targetFallbackData：换提供方，必写 kind=target，不带 from_strategy/to_strategy。
func targetFallbackData(fromProvider, fromModel, toProvider, toModel, reason string) gen.DataLlmFallback {
	k := "target"
	return gen.DataLlmFallback{Kind: &k,
		From:   &gen.DataLlmFallbackFrom{Provider: fromProvider, Model: fromModel},
		To:     &gen.DataLlmFallbackTo{Provider: toProvider, Model: toModel},
		Reason: rawJSON(reason)}
}
