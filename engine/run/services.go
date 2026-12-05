package run

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/mio-cc/anywhere-door/engine/ctxasm"
	"github.com/mio-cc/anywhere-door/engine/ctxasm/prompt"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/llm/structured"

	"github.com/mio-cc/anywhere-door/engine/authz"
	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/agent"
	"github.com/mio-cc/anywhere-door/engine/exec/ctxassembly"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/obs"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
)

// errLoopClosed：调度循环已退出（或正在收尾），事件没有写入，这次调用失败（K409 ①）。
var errLoopClosed = errors.New("run: 调度循环已退出，事件没有写入")

// hookOutputSchema：输出契约取冻结视图上的原始 JSON Schema（K410 ①），与 TypeSchema 同一快照。
// 视图缺失是接线错误（internal）；类型不在冻结视图里是图的问题（user_input）。
func hookOutputSchema(v schema.View, typ string) (json.RawMessage, error) {
	if v == nil {
		return nil, exec.Fail(gen.FailureClassInternal, errors.New("run: 缺少冻结视图"))
	}
	raw, ok := v.TypeSchemaJSON(typ)
	if !ok || len(raw) == 0 {
		return nil, exec.Fail(gen.FailureClassUserInput, errors.New("run: 冻结视图里没有输出类型 "+typ))
	}
	return raw, nil
}

// execEvent 是执行期间产生、要写进运行流的一条事件（llm.call、llm.fallback、prompt.rendered）。
// 执行 goroutine 不直接写事件：交回调度循环，由循环用 record 写入（同一事务、先落库再广播）。
type execEvent struct {
	kind gen.RunEventKind
	loc  *gen.Loc
	data any        // gen.DataXxx
	done chan error // 循环写完后的结果
}

// eventPipe 是交回事件的通道。循环退出时关闭 quit（不关闭 ch：执行 goroutine 往已关闭的通道发送会 panic），
// 之后的发送和还在等待的发送立刻拿到 errLoopClosed。
type eventPipe struct {
	ch   chan execEvent
	quit chan struct{}
	once sync.Once
}

func newEventPipe() *eventPipe {
	return &eventPipe{ch: make(chan execEvent), quit: make(chan struct{})}
}

// recv 给循环的 select 用；nil 管道返回 nil 通道（永远收不到，行为和没有接缝一样）。
func (p *eventPipe) recv() <-chan execEvent {
	if p == nil {
		return nil
	}
	return p.ch
}

func (p *eventPipe) close() {
	if p != nil {
		p.once.Do(func() { close(p.quit) })
	}
}

// send 把事件交给循环并等写入结果。送达后不看调用方的取消：已经发生的调用必须有记录。
func (p *eventPipe) send(kind gen.RunEventKind, loc *gen.Loc, data any) error {
	if p == nil {
		return errLoopClosed
	}
	e := execEvent{kind: kind, loc: loc, data: data, done: make(chan error, 1)}
	select {
	case p.ch <- e:
	case <-p.quit:
		return errLoopClosed
	}
	return <-e.done
}

// writeExec 由循环调用：用已有的 record 写入并回结果（K402 的用量累计随 record 成立）。
func (l *loop) writeExec(ctx context.Context, e execEvent) {
	e.done <- l.record(ctx, e.kind, e.loc, e.data, func(store.Store, gen.RunEvent) error { return nil })
}

// rejectExec：收尾时不再写入，回失败。
func rejectExec(e execEvent) { e.done <- errLoopClosed }

// pipeEmitter 让 toolRecorder 的事件也经管道交给循环写（record 只由循环调用）。
type pipeEmitter struct{ p *eventPipe }

func (e pipeEmitter) EmitRun(_ context.Context, _ string, evs ...gen.RunEvent) error {
	for _, ev := range evs {
		if err := e.p.send(ev.Kind, ev.Loc, ev.Data); err != nil {
			return err
		}
	}
	return nil
}

var _ runEmitter = pipeEmitter{}

// ---- 工具服务 ----

// ToolOptions 是进程级工具服务的依赖。
type ToolOptions struct {
	Registry *tools.Registry
	Pool     func(name string) tools.Limiter
	Counter  tools.Counter
	Now      func() time.Time
}

// ToolService 是进程级的工具服务，由总组装提供。
type ToolService struct{ o ToolOptions }

// Tools 是 ManagerConfig 里的工具服务；nil 时运行里取不到工具（auth_denied）。
type Tools = *ToolService

func NewToolService(o ToolOptions) *ToolService { return &ToolService{o: o} }

func capDenied() error { return exec.Fail(gen.FailureClassAuthDenied, exec.ErrCapDenied) }

// Runtime 是一次运行的接线；钩子经根 context 的值找到它（不建进程级的表）。
type Runtime struct {
	runID     string
	graphID   string
	actor     gen.Actor
	store     store.Store
	authz     authz.Checker
	blobs     *runBlobs
	limits    map[string]int
	tools     *ToolService
	models    *ModelService
	packets   *packetStore
	events    *eventPipe
	ctl       *control
	providers map[string]bool
	newID     func() gen.Ulid
	view      schema.View
}

type runtimeKey struct{}

// recordedHandle：toolRecorder 写事件失败时，这次调用失败（不能有调用却没有记录）。
type recordedHandle struct {
	tools.Handle
	rec *toolRecorder
}

func (h recordedHandle) Call(ctx context.Context, args json.RawMessage, taint bool) (tools.Result, error) {
	r, err := h.Handle.Call(ctx, args, taint)
	if rerr := h.rec.err(); rerr != nil {
		return tools.Result{}, exec.Fail(gen.FailureClassInternal, rerr)
	}
	return r, err
}

// tool 按 E.16.07 §5 第 3 条发句柄。
func (rt *Runtime) tool(loc gen.Loc, node gen.Ulid, id string, opt exec.ToolOpts) (tools.Handle, error) {
	if rt == nil || rt.tools == nil || rt.tools.o.Registry == nil {
		return nil, capDenied()
	}
	impl, ok := rt.tools.o.Registry.Get(id)
	if !ok {
		return nil, capDenied()
	}
	def := impl.Def()
	if def.Risk < opt.MinRisk {
		return nil, capDenied()
	}
	if limit := rt.limits[id]; limit > 0 && opt.Rate > limit {
		return nil, capDenied()
	}
	key := obs.ExecKey(loc)
	led, err := newCallLedger(rt.store.ToolCalls(), rt.runID, key, def.ID)
	if err != nil {
		return nil, exec.Fail(gen.FailureClassInternal, err)
	}
	l := loc
	rec := &toolRecorder{w: pipeEmitter{rt.events}, runID: rt.runID, loc: &l, blobs: rt.blobs}
	h := tools.NewHandle(impl, tools.Env{
		RunID: rt.runID, ExecKey: key, Scope: opt.Scope, Actor: rt.actor,
		Target: authz.Target{Graph: rt.graphID, Scope: string(graph.RootScope), Nodes: []string{string(node)}},
		Authz:  rt.authz, Ledger: led, Blobs: rt.blobs, Pool: rt.tools.o.Pool, Counter: rt.tools.o.Counter,
		Trim: opt.Trim, Hooks: rec.hooks(), Now: rt.tools.o.Now,
	})
	return recordedHandle{h, rec}, nil
}

// ---- 模型服务 ----

// Models 是进程级的模型服务（K409 ②）；*llm.Registry 满足它。
type Models = llm.Source

// ModelOptions 是调用外层的依赖。
type ModelOptions struct {
	Pools    func(target llm.Target) llm.Limiter
	Breakers *llm.Breakers
	Keys     *llm.KeyRing
	Now      func() time.Time
	Sleep    func(context.Context, time.Duration) error
	Rand     func() float64
	Counter  ctxasm.Counter
}

// ModelService 把注册表和调用外层的依赖放在一起。
type ModelService struct {
	Models
	o ModelOptions
}

func NewModelService(reg Models, o ModelOptions) *ModelService {
	if o.Now == nil {
		o.Now = sched.RealClock.Now // E.15-R3：时间一律经 Clock 取
	}
	if o.Sleep == nil {
		o.Sleep = func(ctx context.Context, d time.Duration) error {
			select {
			case <-sched.RealClock.After(d):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	return &ModelService{Models: reg, o: o}
}

// callStrategy 是这一次调用实际用的结构化策略（C.06.02 §5.2）。
func callStrategy(r llm.Req) string {
	switch {
	case r.Output != nil:
		return string(structured.Native)
	case strings.HasPrefix(r.ToolChoice, llm.EmitPrefix):
		return string(structured.ForcedTool)
	}
	return "text"
}

// recordedClient：调用外层的钩子写事件；写失败时这次调用失败。
type recordedClient struct {
	llm.Client
	mu    sync.Mutex
	first error
	last  string                      // 上一次调用的策略；空表示还没调用过
	onStr func(from, to string) error // 策略变化时写 llm.fallback(kind: strategy)
}

// noteStrategy 记下本次策略；和上一次不同时写一条策略降级事件，写失败走 fail。
func (c *recordedClient) noteStrategy(s string) {
	c.mu.Lock()
	prev := c.last
	c.last = s
	c.mu.Unlock()
	if prev == "" || prev == s || c.onStr == nil {
		return
	}
	if err := c.onStr(prev, s); err != nil {
		c.fail(err)
	}
}

func (c *recordedClient) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.first == nil {
		c.first = err
	}
}

func (c *recordedClient) take() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	err := c.first
	c.first = nil
	return err
}

func (c *recordedClient) Complete(ctx context.Context, req llm.Req) (llm.Stream, error) {
	c.noteStrategy(callStrategy(req))
	if rerr := c.take(); rerr != nil {
		return nil, exec.Fail(gen.FailureClassInternal, rerr)
	}
	s, err := c.Client.Complete(ctx, req)
	if rerr := c.take(); rerr != nil {
		if s != nil {
			_ = s.Close()
		}
		return nil, exec.Fail(gen.FailureClassInternal, rerr)
	}
	if err != nil || s == nil {
		return s, err
	}
	return &recordedStream{Stream: s, c: c}, nil
}

// recordedStream：OnCall 在流结束时才触发，结束时再取一次写记录的错误，写失败则这次调用失败。
type recordedStream struct {
	llm.Stream
	c *recordedClient
}

func (s *recordedStream) Next() (llm.Delta, error) {
	d, err := s.Stream.Next()
	if err != nil || d.Done {
		if rerr := s.c.take(); rerr != nil {
			return llm.Delta{}, exec.Fail(gen.FailureClassInternal, rerr)
		}
	}
	return d, err
}

func (rt *Runtime) putJSON(ctx context.Context, v any) (blob.Ref, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return rt.blobs.Put(context.WithoutCancel(ctx), bytes.NewReader(b), "application/json")
}

// llm 按 §5 第 2 条：取 client，包调用外层，钩子经管道写 llm.call / llm.fallback / node.throttled。
func (rt *Runtime) llm(loc gen.Loc, provider, model string) (llm.Client, error) {
	if rt == nil || rt.models == nil || rt.models.Models == nil {
		return nil, capDenied()
	}
	l := loc
	rc := &recordedClient{}
	o := rt.models.o
	hooks := llm.Hooks{
		OnCall: func(ctx context.Context, r llm.CallRecord) {
			reqRef, err := rt.putJSON(ctx, r.Req)
			if err != nil {
				rc.fail(err)
				return
			}
			var resp any = r.Resp
			var u llmUsage
			if r.Resp != nil {
				u = llmUsage{In: int64(r.Resp.Usage.In), Out: int64(r.Resp.Usage.Out), Cached: int64(r.Resp.Usage.Cached)}
			} else {
				resp = redactedError{Class: string(gen.FailureClassInternal), Code: "unknown"}
				if r.Err != nil {
					resp = redactedError{Class: string(r.Err.Class), Code: r.Err.Code}
				}
			}
			respRef, err := rt.putJSON(ctx, resp)
			if err != nil {
				rc.fail(err)
				return
			}
			d, err := llmCallData(llmCall{Pool: r.Target.Pool(), Provider: r.Target.Provider, Model: r.Target.Model, Usage: u,
				LatencyMs: r.Latency.Milliseconds(), ReqRef: reqRef, RespRef: respRef, Strategy: callStrategy(r.Req)})
			if err == nil {
				err = rt.events.send(gen.EvLLMCall, &l, d)
			}
			if err != nil {
				rc.fail(err)
			}
		},
		OnFallback: func(_ context.Context, from, to llm.Target, reason *llm.Error) {
			code := ""
			if reason != nil {
				code = string(reason.Class)
			}
			if err := rt.events.send(gen.EvLLMFallback, &l, targetFallbackData(from.Provider, from.Model, to.Provider, to.Model, code)); err != nil {
				rc.fail(err)
			}
		},
		OnWait: func(pool string, waiting int64) {
			if err := rt.events.send(gen.EvNodeThrottled, &l, gen.DataNodeThrottled{Pool: rawJSON(pool), Waiting: waiting}); err != nil {
				rc.fail(err)
			}
		},
	}
	rc.onStr = func(from, to string) error {
		return rt.events.send(gen.EvLLMFallback, &l, strategyFallbackData(from, to, "unsupported"))
	}
	c, err := llm.Wrap(llm.Target{Provider: provider, Model: model}, llm.WrapOpts{
		Source: rt.models.Models, Pools: o.Pools, Breakers: o.Breakers, Keys: o.Keys,
		Now: o.Now, Sleep: o.Sleep, Rand: o.Rand, Hooks: hooks,
	})
	if err != nil {
		return nil, exec.Fail(gen.FailureClassUserInput, err)
	}
	rc.Client = c
	return rc, nil
}

// ---- 钩子（经根 context 的值找到本运行） ----

func runtimeOf(rc exec.RunCtx) *Runtime {
	if rc == nil {
		return nil
	}
	rt, _ := rc.Value(runtimeKey{}).(*Runtime)
	if rt == nil || rt.runID != rc.RunID() {
		return nil
	}
	return rt
}

func hookLoadPacket(rc exec.RunCtx, v exec.Value) (ctxasm.Packet, error) {
	rt := runtimeOf(rc)
	if rt == nil || rt.packets == nil {
		return ctxasm.Packet{}, packetDenied()
	}
	return rt.packets.Load(rc, v)
}

func hookSeen(rc exec.RunCtx, ref blob.Ref) bool {
	rt := runtimeOf(rc)
	return rt != nil && rt.packets != nil && rt.packets.Seen(rc, ref)
}

func hookPublishPacket(rc exec.RunCtx, v exec.Value, p ctxasm.Packet, ev gen.DataCtxAssembled) error {
	rt := runtimeOf(rc)
	if rt == nil || rt.packets == nil {
		return packetDenied()
	}
	return rt.packets.Publish(rc, v, p, ev)
}

// hookRecordPrompt：全文写工作区，再经管道写 prompt.rendered；失败则这次执行失败。
func hookRecordPrompt(rc exec.RunCtx, r prompt.Rendered) error {
	rt := runtimeOf(rc)
	if rt == nil {
		return capDenied()
	}
	ref, err := rt.blobs.Put(context.WithoutCancel(rc), strings.NewReader(r.FullText()), "text/plain")
	if err != nil {
		return exec.Fail(gen.FailureClassInternal, err)
	}
	loc := rc.Loc()
	if err := rt.events.send(gen.EvPromptRendered, &loc, gen.DataPromptRendered{Ref: gen.WsRef(ref), Segments: r.Segments()}); err != nil {
		return exec.Fail(gen.FailureClassInternal, err)
	}
	return nil
}

// runeCount 是缺省计数器（一个字算一个 token）。
type runeCount struct{}

func (runeCount) CountText(s string) int { return len([]rune(s)) }

func userErr(msg string) error { return exec.Fail(gen.FailureClassUserInput, errors.New(msg)) }

// hookResolveModel：只读模型规格，取完能力即弃 client（§5 第 5 条）。
func hookResolveModel(rc exec.RunCtx, v *exec.Value) (ctxassembly.Model, error) {
	rt := runtimeOf(rc)
	if rt == nil || rt.models == nil || rt.models.Models == nil {
		return ctxassembly.Model{}, capDenied()
	}
	if v == nil {
		return ctxassembly.Model{}, userErr("装配缺少模型资源引用")
	}
	obj, _ := v.Data.(map[string]any)
	m, _ := obj["ref"].(map[string]any)
	provider, _ := m["provider"].(string)
	model, _ := m["model"].(string)
	if provider == "" || model == "" || !rt.providers[provider] {
		return ctxassembly.Model{}, userErr("模型引用不在冻结配置内")
	}
	c, err := rt.models.Client(provider, model)
	if err != nil || c == nil {
		return ctxassembly.Model{}, userErr("取不到模型能力")
	}
	var cnt ctxasm.Counter = runeCount{}
	if rt.models.o.Counter != nil {
		cnt = rt.models.o.Counter
	}
	sum := agent.SummaryAgent{Provider: provider, Model: model, Begin: rt.beginSummary, RecordPrompt: hookSummaryPrompt}
	return ctxassembly.Model{Caps: c.Caps(), Counter: cnt, InternalAgent: sum}, nil
}

// beginSummary：在父执行下建子执行（E.14.03 §5），子上下文只拿到模型能力。
func (rt *Runtime) beginSummary(parent exec.RunCtx) (exec.RunCtx, agent.SummaryFinish, error) {
	if runtimeOf(parent) != rt || rt.newID == nil {
		return nil, nil, capDenied()
	}
	pl := parent.Loc()
	loc := gen.Loc{NodeID: rt.newID(), Path: pl.Path + "/摘要"}
	d := &runDeps{RunID: rt.runID, View: rt.view, Meta: map[string]any{}, Providers: rt.providers, Blobs: rt.blobs,
		LLM: func(_ context.Context, p, m string) (llm.Client, error) { return rt.llm(loc, p, m) }}
	child := newChildRunCtx(rt.ctl, parent, d, nodeSite{Loc: loc}, agent.Executor{})
	return child, func(llm.Usage, error) error { return nil }, nil
}

// hookSummaryPrompt：摘要请求全文写工作区，再写 prompt.rendered（同 §5 第 4 条）。
func hookSummaryPrompt(rc exec.RunCtx, req llm.Req) error {
	rt := runtimeOf(rc)
	if rt == nil {
		return capDenied()
	}
	ref, err := rt.putJSON(rc, req.Messages)
	if err != nil {
		return exec.Fail(gen.FailureClassInternal, err)
	}
	loc := rc.Loc()
	if err := rt.events.send(gen.EvPromptRendered, &loc, gen.DataPromptRendered{Ref: gen.WsRef(ref), Segments: json.RawMessage(`[]`)}); err != nil {
		return exec.Fail(gen.FailureClassInternal, err)
	}
	return nil
}

var _ blob.Store = (*runBlobs)(nil)
