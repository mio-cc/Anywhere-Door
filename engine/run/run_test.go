package run

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mio-cc/anywhere-door/engine/ctxasm/prompt"
	"github.com/mio-cc/anywhere-door/engine/exec/agent"
	"github.com/mio-cc/anywhere-door/engine/exec/branch"
	"github.com/mio-cc/anywhere-door/engine/exec/ctxassembly"
	"github.com/mio-cc/anywhere-door/engine/exec/join"
	"github.com/mio-cc/anywhere-door/engine/exec/resource"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/llm/fake"
	"github.com/mio-cc/anywhere-door/engine/obs"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/store"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine/authz"
	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
)

func doneCtx() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestE1601_控制接缝_根取消(t *testing.T) {
	c := newControl(t.Context())
	if err := c.cancelRoot(nil); !errors.Is(err, errNilCause) {
		t.Fatal(err)
	}
	cause := errors.New("user cancel")
	if err := c.cancelRoot(cause); err != nil {
		t.Fatal(err)
	}
	<-c.context().Done()
	if !errors.Is(context.Cause(c.context()), cause) {
		t.Fatal(context.Cause(c.context()))
	}
	if err := c.cancelRoot(errors.New("again")); err != nil || !errors.Is(context.Cause(c.context()), cause) {
		t.Fatal("重复取消应幂等且保留首个原因", err)
	}
	if err := c.waitPoint(t.Context()); !errors.Is(err, cause) {
		t.Fatal(err)
	}
	if err := c.pause(); !errors.Is(err, cause) {
		t.Fatal("取消后不可暂停", err)
	}
	o := newControl(t.Context())
	if o.context().Err() != nil {
		t.Fatal("不同运行应隔离")
	}
}

func TestE1601_控制接缝_暂停继续与安全点(t *testing.T) {
	c := newControl(t.Context())
	if err := c.waitPoint(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := c.pause(); err != nil || !c.isPaused() {
		t.Fatal(err)
	}
	// 暂停中：只能因调用方 ctx 结束而返回，证明安全点在闸门处阻塞。
	if err := c.waitPoint(doneCtx()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- c.waitPoint(t.Context()) }()
	if err := c.resume(); err != nil || c.isPaused() {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// 暂停中取消：安全点返回取消原因。
	_ = c.pause()
	go func() { done <- c.waitPoint(t.Context()) }()
	cause := errors.New("estop")
	_ = c.cancelRoot(cause)
	if err := <-done; !errors.Is(err, cause) {
		t.Fatal(err)
	}
	if c.isPaused() {
		t.Fatal("取消应解除暂停")
	}
	c.close()
	if err := c.waitPoint(t.Context()); !errors.Is(err, errControlClosed) {
		t.Fatal(err)
	}
}

func TestE1601_控制接缝_按执行取消与迟到丢弃(t *testing.T) {
	c := newControl(t.Context())
	a, b := c.execContext("a"), c.execContext("b")
	if c.execContext("a") != a {
		t.Fatal("同一执行应复用子 context")
	}
	soft := errors.New("first_satisfied")
	if err := c.cancelExec("a", soft); err != nil {
		t.Fatal(err)
	}
	<-a.Done()
	if !errors.Is(context.Cause(a), soft) {
		t.Fatal(context.Cause(a))
	}
	if b.Err() != nil || c.context().Err() != nil {
		t.Fatal("软取消不应波及兄弟执行或根")
	}
	if c.accept("a") {
		t.Fatal("被取消执行的迟到结果应丢弃")
	}
	if !c.accept("b") {
		t.Fatal("正常结果应采纳")
	}
	d := c.execContext("d")
	_ = c.cancelRoot(errors.New("user cancel"))
	<-d.Done()
	if c.accept("d") {
		t.Fatal("根取消后到达的结果应丢弃")
	}
	e := newControl(t.Context())
	x := e.execContext("x")
	e.close()
	<-x.Done()
}

func TestE1601_T2_暂停继续_RunCtx安全点(t *testing.T) {
	t.Run("E1601-T2 暂停继续_RunCtx安全点", testE1601T2安全点)
}

func testE1601T2安全点(t *testing.T) {
	calls := 0
	d := &runDeps{RunID: "r1",
		LLM:  func(context.Context, string, string) (llm.Client, error) { calls++; return nil, nil },
		Tool: func(context.Context, string, exec.ToolOpts) (tools.Handle, error) { calls++; return nil, nil },
	}
	c := newControl(t.Context())
	mk := func(id string) *runCtx { return &runCtx{Context: c.execContext(id), ctl: c, d: d} }

	// 暂停中软取消该执行：返回其原因，后端调用为零。
	_ = c.pause()
	a := mk("a")
	soft := errors.New("first_satisfied")
	_ = c.cancelExec("a", soft)
	if _, err := a.LLM("p", "m"); !errors.Is(err, soft) {
		t.Fatal(err)
	}
	if _, err := a.Tool("x", exec.ToolOpts{}); !errors.Is(err, soft) {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatal("安全点拦截时不得调用后端", calls)
	}

	// 继续后放行。
	b := mk("b")
	done := make(chan error, 1)
	go func() { _, err := b.LLM("p", "m"); done <- err }()
	_ = c.resume()
	if err := <-done; err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	if _, err := b.Tool("x", exec.ToolOpts{}); err != nil || calls != 2 {
		t.Fatal(err, calls)
	}

	// 根取消：返回根原因。
	cause := errors.New("user cancel")
	_ = c.cancelRoot(cause)
	if _, err := mk("c").LLM("p", "m"); !errors.Is(err, cause) || calls != 2 {
		t.Fatal(err, calls)
	}

	// 能力门：执行器未声明能力时 Bind 拒绝。
	rc := newRunCtx(newControl(t.Context()), "z", d, nodeSite{}, nil)
	if _, err := rc.LLM("p", "m"); !errors.Is(err, exec.ErrCapDenied) {
		t.Fatal(err)
	}
	if _, err := rc.Tool("x", exec.ToolOpts{}); !errors.Is(err, exec.ErrCapDenied) || calls != 2 {
		t.Fatal(err, calls)
	}
	if rc.RunID() != "r1" {
		t.Fatal(rc.RunID())
	}
}

type capEmit struct {
	evs []gen.RunEvent
	err error
}

func (c *capEmit) EmitRun(_ context.Context, _ string, evs ...gen.RunEvent) error {
	if c.err != nil {
		return c.err
	}
	c.evs = append(c.evs, evs...)
	return nil
}

type okTool struct{}

func (okTool) Def() tools.Def {
	return tools.Def{ID: "test:reader", Name: "reader", Risk: tools.RiskL0}
}
func (okTool) Invoke(context.Context, tools.Call) (tools.Raw, error) {
	return tools.Raw{Text: "done"}, nil
}

type badTool struct{}

func (badTool) Def() tools.Def { return tools.Def{ID: "test:bad", Name: "bad", Risk: tools.RiskL0} }
func (badTool) Invoke(context.Context, tools.Call) (tools.Raw, error) {
	return tools.Raw{}, errors.New("secret-xyz upstream body")
}

type failPut struct{ blob.Store }

func (failPut) Put(context.Context, io.Reader, string) (blob.Ref, error) {
	return "", errors.New("disk full")
}

func toolData(t *testing.T, ev gen.RunEvent) gen.DataToolCall {
	t.Helper()
	if ev.Kind != gen.EvToolCall {
		t.Fatal(ev.Kind)
	}
	var d gen.DataToolCall
	if err := json.Unmarshal(ev.Data, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func readRef(t *testing.T, b blob.Reader, ref gen.WsRef) ([]byte, error) {
	t.Helper()
	rc, _, err := b.Get(t.Context(), blob.Ref(ref))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	return io.ReadAll(rc)
}

func TestE1601_T9_适配器记录(t *testing.T) {
	t.Run("E1601-T9 适配器记录", testE1601T9适配器记录)
}

func testE1601T9适配器记录(t *testing.T) {
	base, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := memstore.New()
	defer func() { _ = s.Close() }()
	view := newRunBlobs(base)
	foreign := newRunBlobs(base)
	em := &capEmit{}
	rec := &toolRecorder{w: em, runID: "r", blobs: view}
	mk := func(impl tools.Impl) tools.Handle {
		l, err := newCallLedger(s.ToolCalls(), "r", "n|a1", impl.Def().ID)
		if err != nil {
			t.Fatal(err)
		}
		return tools.NewHandle(impl, tools.Env{Authz: authz.Fixed{}, RunID: "r", ExecKey: "n|a1", Ledger: l, Blobs: view,
			Actor: gen.Actor{Kind: gen.ActorKindRuntime, ID: "node:n"}, Hooks: rec.hooks()})
	}

	// 真实 Handle：succeeded → ok，重复调用 deduplicated → deduplicated。
	h := mk(okTool{})
	if _, err := h.Call(t.Context(), json.RawMessage(`{"a":1}`), false); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Call(t.Context(), json.RawMessage(`{"a":1}`), false); err != nil {
		t.Fatal(err)
	}
	// 真实 Handle：工具报错 → error，result_ref 为脱敏错误，本运行可读、他运行不可读。
	if _, err := mk(badTool{}).Call(t.Context(), json.RawMessage(`{"q":"x"}`), false); err == nil {
		t.Fatal("应失败")
	}
	if rec.err() != nil || len(em.evs) != 3 {
		t.Fatal(rec.err(), len(em.evs))
	}
	ok, dd, bad := toolData(t, em.evs[0]), toolData(t, em.evs[1]), toolData(t, em.evs[2])
	if ok.Status != "ok" || dd.Status != "deduplicated" || dd.ResultRef != ok.ResultRef || bad.Status != "error" {
		t.Fatal(ok.Status, dd.Status, bad.Status)
	}
	if string(ok.Risk) != "0" || bad.ReqRef == "" || bad.ResultRef == "" || bad.ResultRef == bad.ReqRef {
		t.Fatal(string(ok.Risk), bad)
	}
	body, err := readRef(t, view, bad.ResultRef)
	if err != nil || strings.Contains(string(body), "secret-xyz") || !bytes.Contains(body, []byte(`"class"`)) {
		t.Fatal(string(body), err)
	}
	for _, r := range []gen.WsRef{bad.ResultRef, ok.ResultRef} {
		if _, err := readRef(t, foreign, r); !errors.Is(err, blob.ErrNotFound) {
			t.Fatal("另一运行不应读到", err)
		}
	}

	// 授权拒绝 → denied。
	args, _ := view.Put(t.Context(), strings.NewReader(`{}`), "application/json")
	denied := tools.CallRecord{IdemKey: "k", Tool: "t", Status: tools.StatusFailed, ArgsRef: args,
		Err: tools.Errorf(gen.FailureClassAuthDenied, "auth_denied", "拒绝")}
	if d, err := toolCallData(t.Context(), view, denied); err != nil || d.Status != "denied" || d.ResultRef == "" {
		t.Fatal(d, err)
	}

	// 未知状态、缺请求引用、成功却无结果引用：拒绝，不发布。
	n := len(em.evs)
	for _, r := range []tools.CallRecord{
		{Status: "weird", ArgsRef: args},
		{Status: tools.StatusFailed},
		{Status: tools.StatusSucceeded, ArgsRef: args},
	} {
		r2 := &toolRecorder{w: em, runID: "r", blobs: view}
		r2.onCall(t.Context(), r)
		if r2.err() == nil {
			t.Fatal("应拒绝", r.Status)
		}
	}
	if _, err := toolCallData(t.Context(), view, tools.CallRecord{Status: "weird", ArgsRef: args}); !errors.Is(err, errToolStatus) {
		t.Fatal(err)
	}
	// 工作区写入失败、事件写入失败：错误可见，不发布。
	r3 := &toolRecorder{w: em, runID: "r", blobs: failPut{view}}
	r3.onCall(t.Context(), tools.CallRecord{Status: tools.StatusFailed, ArgsRef: args})
	r4 := &toolRecorder{w: &capEmit{err: errors.New("store down")}, runID: "r", blobs: view}
	r4.onCall(t.Context(), tools.CallRecord{Status: tools.StatusSucceeded, ArgsRef: args, ResultRef: args})
	if r3.err() == nil || r4.err() == nil || len(em.evs) != n {
		t.Fatal(r3.err(), r4.err(), len(em.evs))
	}
}

func TestE1601_K285_模型事件写入(t *testing.T) {
	ref := blob.RefOf(strings.Repeat("a", 64))
	d, err := llmCallData(llmCall{Pool: "small", Provider: "fake", Model: "m", Usage: llmUsage{In: 3, Out: 2}, ReqRef: ref, RespRef: ref, Strategy: "text"})
	if err != nil || d.Strategy != "text" || string(d.Usage) != `{"in":3,"out":2,"cached":0}` {
		t.Fatal(d, err)
	}
	if _, err := llmCallData(llmCall{ReqRef: ref, RespRef: ref, Strategy: "json"}); !errors.Is(err, errLLMStrategy) {
		t.Fatal(err)
	}
	if _, err := llmCallData(llmCall{Strategy: "text"}); !errors.Is(err, errLLMRef) {
		t.Fatal(err)
	}
	keys := func(v any) map[string]json.RawMessage {
		b, _ := json.Marshal(v)
		m := map[string]json.RawMessage{}
		_ = json.Unmarshal(b, &m)
		return m
	}
	s := keys(strategyFallbackData("native_schema", "text_repair", "unsupported"))
	if string(s["kind"]) != `"strategy"` || s["from_strategy"] == nil || s["to_strategy"] == nil || s["from"] != nil || s["to"] != nil {
		t.Fatal(s)
	}
	g := keys(targetFallbackData("a", "m1", "b", "m2", "rate_limited"))
	if string(g["kind"]) != `"target"` || g["from"] == nil || g["to"] == nil || g["from_strategy"] != nil || g["to_strategy"] != nil {
		t.Fatal(g)
	}
}

type loopExec struct {
	join.Executor
	run func(rc exec.RunCtx) (exec.Outputs, error)
}

func (e loopExec) Run(rc exec.RunCtx, _ exec.Inputs) (exec.Outputs, error) { return e.run(rc) }

type loopFix struct {
	l   *loop
	ctl *control
	st  store.Store
	id  string
	evs chan gen.RunEvent
}

func newLoopFix(t *testing.T, n int, pools *sched.PoolSet, run func(rc exec.RunCtx) (exec.Outputs, error), edges ...gen.Edge) *loopFix {
	t.Helper()
	reg := schema.NewRegistry(schema.Options{})
	if err := reg.LoadBuiltin(os.DirFS("../../schema")); err != nil {
		t.Fatal(err)
	}
	es := exec.NewRegistry()
	if err := es.Register(loopExec{run: run}); err != nil {
		t.Fatal(err)
	}
	var nodes []gen.Node
	for i := 1; i <= n; i++ {
		p := map[string]json.RawMessage{"shape": json.RawMessage(`"list"`)}
		nodes = append(nodes, gen.Node{ID: gen.Ulid(fmt.Sprintf("%026d", i)), Type: gen.NodeTypeJoin, Params: &p})
	}
	g, err := graph.FromDoc(&gen.Graph{ID: startGraphID, Version: 3, Branch: "main", SchemaVersion: "1.0", Root: gen.Subgraph{Nodes: nodes, Edges: append([]gen.Edge{}, edges...)}})
	if err != nil {
		t.Fatal(err)
	}
	bs, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := memstore.New()
	t.Cleanup(func() { _ = st.Close() })
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	s := &starter{store: st, blobs: bs, registry: reg, executors: es, authz: authz.Fixed{}, graphs: fakeReader{g: g},
		now: func() time.Time { return now }, newID: func() gen.Ulid { return startRunID }, owner: "test", lease: time.Minute}
	p, err := s.prepare(t.Context(), startReq())
	if err != nil {
		t.Fatal(err)
	}
	f := &loopFix{ctl: newControl(t.Context()), st: st, id: string(p.meta.ID), evs: make(chan gen.RunEvent, 256)}
	d := loopDeps{store: st, executors: es, now: func() time.Time { return now }, owner: "test", lease: time.Minute, pools: pools,
		retry: func() <-chan time.Time { return make(chan time.Time) },
		newCtx: func(n *loopNode) exec.RunCtx {
			return newRunCtx(f.ctl, n.key(), &runDeps{RunID: f.id}, nodeSite{Loc: n.loc, Node: n.n}, n.e)
		},
		onEvent: func(ev gen.RunEvent) error { f.evs <- ev; return nil }}
	if f.l, err = newLoop(d, p, f.ctl); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *loopFix) waitFor(t *testing.T, pred func(gen.RunEvent) bool) {
	t.Helper()
	for ev := range f.evs {
		if pred(ev) {
			return
		}
	}
}

func isRun(to gen.RunStatus) func(gen.RunEvent) bool {
	return func(ev gen.RunEvent) bool {
		var d gen.DataRunStatus
		return ev.Kind == gen.EvRunStatus && json.Unmarshal(ev.Data, &d) == nil && d.To == to
	}
}

func isNode(to gen.NodeState) func(gen.RunEvent) bool {
	return func(ev gen.RunEvent) bool {
		var d gen.DataNodeState
		return ev.Kind == gen.EvNodeState && json.Unmarshal(ev.Data, &d) == nil && d.To == to
	}
}

// T5：运行终态时所有节点行都在终态。
func (f *loopFix) assertFinal(t *testing.T, want gen.RunStatus) []gen.NodeStateRow {
	t.Helper()
	m, err := f.st.Runs().Get(context.Background(), f.id)
	if err != nil || m.Status != want {
		t.Fatal(m.Status, err)
	}
	rows, err := f.st.Runs().NodeStates(context.Background(), f.id)
	if err != nil || len(rows) != len(f.l.ordered) {
		t.Fatal(len(rows), err)
	}
	for _, r := range rows {
		if !gen.NodeIsTerminal(r.State) {
			t.Fatal("节点未终态", r.NodeID, r.State)
		}
	}
	return rows
}

func okRun(exec.RunCtx) (exec.Outputs, error) { return exec.Outputs{}, nil }

// mixExec：汇合类型；fake 认领的节点当假上游，其余走真实汇合执行器。
type mixExec struct {
	join.Executor
	fake func(rc exec.RunCtx) (exec.Outputs, bool, error)
}

func (e mixExec) Run(rc exec.RunCtx, in exec.Inputs) (exec.Outputs, error) {
	if out, ok, err := e.fake(rc); ok {
		return out, err
	}
	return e.Executor.Run(rc, in)
}

type gNode struct {
	id     int
	typ    gen.NodeTypeRef
	params map[string]any
}

func gEdge(id, from int, fp string, to int, tp string) gen.Edge {
	return gen.Edge{ID: lineID(id), From: gen.PortRef{Node: lineID(from), Port: fp}, To: gen.PortRef{Node: lineID(to), Port: tp}}
}

func gVal(v any) exec.Outputs { return exec.Outputs{"collected": {Type: "列表[任意]", Data: v}} }

var listP = map[string]any{"shape": "list"}

// newGraphFix：真实汇合 / 分支执行器 + 假上游；参数经 nodeParams 传入，截止走注入的调度时钟。
func newGraphFix(t *testing.T, clock sched.Clock, fake func(rc exec.RunCtx) (exec.Outputs, bool, error), ns []gNode, edges ...gen.Edge) *loopFix {
	t.Helper()
	reg := schema.NewRegistry(schema.Options{})
	if err := reg.LoadBuiltin(os.DirFS("../../schema")); err != nil {
		t.Fatal(err)
	}
	es := exec.NewRegistry()
	if err := es.Register(mixExec{fake: fake}); err != nil {
		t.Fatal(err)
	}
	if err := es.Register(branch.Executor{}); err != nil {
		t.Fatal(err)
	}
	var nodes []gen.Node
	for _, x := range ns {
		p := map[string]json.RawMessage{}
		for k, v := range x.params {
			b, _ := json.Marshal(v)
			p[k] = b
		}
		nodes = append(nodes, gen.Node{ID: lineID(x.id), Type: x.typ, Params: &p})
	}
	g, err := graph.FromDoc(&gen.Graph{ID: startGraphID, Version: 3, Branch: "main", SchemaVersion: "1.0", Root: gen.Subgraph{Nodes: nodes, Edges: edges}})
	if err != nil {
		t.Fatal(err)
	}
	bs, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := memstore.New()
	t.Cleanup(func() { _ = st.Close() })
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	s := &starter{store: st, blobs: bs, registry: reg, executors: es, authz: authz.Fixed{}, graphs: fakeReader{g: g},
		now: func() time.Time { return now }, newID: func() gen.Ulid { return startRunID }, owner: "test", lease: time.Minute}
	p, err := s.prepare(t.Context(), startReq())
	if err != nil {
		t.Fatal(err)
	}
	f := &loopFix{ctl: newControl(t.Context()), st: st, id: string(p.meta.ID), evs: make(chan gen.RunEvent, 256)}
	d := loopDeps{store: st, executors: es, now: func() time.Time { return now }, owner: "test", lease: time.Minute, clock: clock,
		retry: func() <-chan time.Time { return make(chan time.Time) },
		newCtx: func(n *loopNode) exec.RunCtx {
			return newRunCtx(f.ctl, n.key(), &runDeps{RunID: f.id}, nodeSite{Loc: n.loc, Node: n.n, Params: nodeParams(n.n)}, n.e)
		},
		onEvent: func(ev gen.RunEvent) error { f.evs <- ev; return nil }}
	if f.l, err = newLoop(d, p, f.ctl); err != nil {
		t.Fatal(err)
	}
	return f
}

func collected(f *loopFix, id int) string {
	return fmt.Sprint(f.l.byID[lineID(id)].outputs["collected"].Data)
}

func TestE1406_T2_汇合唤醒与次序(t *testing.T) {
	t.Run("E1406-T2 汇合提前就绪唤醒", testE1406T2提前就绪)
	t.Run("E1406-T2 乱序完成按插口编号排列", testE1406T2插口次序)
	t.Run("E1406-T2 超时截止唤醒零到达记timeout", testE1406T2超时唤醒)
}

// first：上游 2 仍在运行时，上游 1 完成即唤醒汇合；入选集合只有 1 项。
func testE1406T2提前就绪(t *testing.T) {
	release := make(chan struct{})
	fake := func(rc exec.RunCtx) (exec.Outputs, bool, error) {
		switch rc.Node().ID {
		case lineID(1):
			return gVal("a"), true, nil
		case lineID(2):
			<-release
			return gVal("b"), true, nil
		}
		return nil, false, nil
	}
	f := newGraphFix(t, sched.NewVirtualClock(time.Unix(0, 0)), fake,
		[]gNode{{1, gen.NodeTypeJoin, listP}, {2, gen.NodeTypeJoin, listP}, {3, gen.NodeTypeJoin, map[string]any{"shape": "list", "wait": "first"}}, {4, gen.NodeTypeJoin, listP}},
		gEdge(101, 1, "collected", 3, "in[0]"), gEdge(102, 2, "collected", 3, "in[1]"), gEdge(103, 2, "collected", 4, "in[0]")) // K400：上游 2 另连下游 4，成为共享上游，不被软取消
	errc := make(chan error, 1)
	go func() { errc <- f.l.run(t.Context()) }()
	f.waitFor(t, isNode(gen.NodeStateDone)) // 上游 1
	f.waitFor(t, isNode(gen.NodeStateDone)) // 汇合：上游 2 仍阻塞，只能是汇合
	close(release)
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	for _, r := range f.assertFinal(t, gen.RunStatusDone) {
		if r.State != gen.NodeStateDone {
			t.Fatal(r.NodeID, r.State)
		}
	}
	if got := collected(f, 3); got != "[a]" {
		t.Fatal(got)
	}
}

// all：in[10] 的上游先完成、in[2] 后完成，输出仍按插口数值 2 < 10。
func testE1406T2插口次序(t *testing.T) {
	gate := make(chan struct{})
	fake := func(rc exec.RunCtx) (exec.Outputs, bool, error) {
		switch rc.Node().ID {
		case lineID(1):
			return gVal("u10"), true, nil
		case lineID(2):
			<-gate
			return gVal("u2"), true, nil
		}
		return nil, false, nil
	}
	f := newGraphFix(t, sched.NewVirtualClock(time.Unix(0, 0)), fake,
		[]gNode{{1, gen.NodeTypeJoin, listP}, {2, gen.NodeTypeJoin, listP}, {3, gen.NodeTypeJoin, listP}},
		gEdge(101, 1, "collected", 3, "in[10]"), gEdge(102, 2, "collected", 3, "in[2]"))
	errc := make(chan error, 1)
	go func() { errc <- f.l.run(t.Context()) }()
	f.waitFor(t, isNode(gen.NodeStateDone)) // in[10] 的上游先完成
	close(gate)
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	f.assertFinal(t, gen.RunStatusDone)
	if got := collected(f, 3); got != "[u2 u10]" {
		t.Fatal(got)
	}
}

// timeout：上游一直在运行、没有完成事件；推进调度时钟到期唤醒汇合，零到达记 timeout。
func testE1406T2超时唤醒(t *testing.T) {
	vc := sched.NewVirtualClock(time.Unix(0, 0))
	fake := func(rc exec.RunCtx) (exec.Outputs, bool, error) {
		if rc.Node().ID == lineID(1) {
			<-rc.Done()
			return nil, true, rc.Err()
		}
		return nil, false, nil
	}
	f := newGraphFix(t, vc, fake,
		[]gNode{{1, gen.NodeTypeJoin, listP}, {2, gen.NodeTypeJoin, map[string]any{"shape": "list", "wait": "timeout", "timeout_ms": 1000}}},
		gEdge(101, 1, "collected", 2, "in[0]"))
	errc := make(chan error, 1)
	go func() { errc <- f.l.run(t.Context()) }()
	vc.BlockUntil(1) // 截止定时器已登记
	vc.Advance(time.Second)
	err := <-errc
	if exec.ClassOf(err) != gen.FailureClassTimeout {
		t.Fatal(err)
	}
	for _, r := range f.assertFinal(t, gen.RunStatusFailed) {
		want := gen.NodeStateCancelled
		if r.NodeID == lineID(2) {
			want = gen.NodeStateFailed
		}
		if r.State != want {
			t.Fatal(r.NodeID, r.State)
		}
	}
}

func TestE1408_T2_分支下游跳过(t *testing.T) {
	t.Run("E1408-T2 分支下游跳过", testE1408T2下游跳过)
}

// yes、no 各有专属下游，交换条件再跑：选中侧执行一次，另一侧从未派发且为 skipped。
func testE1408T2下游跳过(t *testing.T) {
	for _, c := range []struct {
		when       string
		port       string
		run, other int
	}{{"value[0] == true", "yes", 3, 4}, {"value[0] == false", "no", 4, 3}} {
		t.Run(c.port, func(t *testing.T) {
			calls := map[gen.Ulid]*atomic.Int32{lineID(3): {}, lineID(4): {}}
			fake := func(rc exec.RunCtx) (exec.Outputs, bool, error) {
				id := rc.Node().ID
				if id == lineID(1) {
					return gVal([]any{true}), true, nil
				}
				if n, ok := calls[id]; ok {
					n.Add(1)
					return gVal("x"), true, nil
				}
				return nil, false, nil
			}
			f := newGraphFix(t, sched.NewVirtualClock(time.Unix(0, 0)), fake,
				[]gNode{{1, gen.NodeTypeJoin, listP}, {2, gen.NodeTypeBranch, map[string]any{"when": c.when}}, {3, gen.NodeTypeJoin, listP}, {4, gen.NodeTypeJoin, listP}},
				gEdge(101, 1, "collected", 2, "value"), gEdge(102, 2, "yes", 3, "in[0]"), gEdge(103, 2, "no", 4, "in[0]"))
			if err := f.l.run(t.Context()); err != nil {
				t.Fatal(err)
			}
			for _, r := range f.assertFinal(t, gen.RunStatusDone) {
				want := gen.NodeStateDone
				if r.NodeID == lineID(c.other) {
					want = gen.NodeStateSkipped
				}
				if r.State != want {
					t.Fatal(r.NodeID, r.State)
				}
			}
			if calls[lineID(c.run)].Load() != 1 || calls[lineID(c.other)].Load() != 0 {
				t.Fatal(calls[lineID(c.run)].Load(), calls[lineID(c.other)].Load())
			}
			out := f.l.byID[lineID(2)].outputs
			if _, ok := out[c.port]; !ok || len(out) != 1 {
				t.Fatal(out)
			}
		})
	}
}

func TestE1601_T1_模板全流程_假执行器(t *testing.T) {
	t.Run("E1601-T1 模板全流程_假执行器", testE1601T1假执行器)
}

func testE1601T1假执行器(t *testing.T) {
	f := newLoopFix(t, 3, nil, okRun)
	if err := f.l.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, r := range f.assertFinal(t, gen.RunStatusDone) {
		if r.State != gen.NodeStateDone {
			t.Fatal(r.State)
		}
	}
}

func TestE1601_T2_暂停继续_调度循环(t *testing.T) {
	t.Run("E1601-T2 暂停继续_调度循环", testE1601T2调度循环)
}

func testE1601T2调度循环(t *testing.T) {
	f := newLoopFix(t, 2, nil, okRun)
	_ = f.ctl.pause()
	done := make(chan error, 1)
	go func() { done <- f.l.run(t.Context()) }()
	dispatched := false
	f.waitFor(t, func(ev gen.RunEvent) bool {
		dispatched = dispatched || isNode(gen.NodeStateRunning)(ev)
		return isRun(gen.RunStatusPaused)(ev)
	})
	if dispatched {
		t.Fatal("暂停中不应派发")
	}
	_ = f.ctl.resume()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	f.assertFinal(t, gen.RunStatusDone)
}

func TestE1601_T10_用量汇总(t *testing.T) {
	t.Run("E1601-T10 用量汇总", testE1601T10用量汇总)
}

func testE1601T10用量汇总(t *testing.T) {
	ref := blob.RefOf(strings.Repeat("b", 64))
	calls := []llmCall{
		{Pool: "small", Provider: "fake", Model: "m", Usage: llmUsage{In: 3, Out: 2, Cached: 1}, CostMicros: 40, ReqRef: ref, RespRef: ref, Strategy: "text"},
		{Pool: "small", Provider: "fake", Model: "m", Usage: llmUsage{In: 5, Out: 4, Cached: 2}, CostMicros: 60, ReqRef: ref, RespRef: ref, Strategy: "text"},
	}
	emit := func(t *testing.T, f *loopFix) {
		t.Helper()
		for _, c := range calls {
			d, err := llmCallData(c)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.l.record(t.Context(), gen.EvLLMCall, nil, d, func(store.Store, gen.RunEvent) error { return nil }); err != nil {
				t.Fatal(err)
			}
		}
	}
	// 终态 run.status 的 cost；中间状态不得带 cost
	finalCost := func(t *testing.T, f *loopFix, want gen.RunStatus) runCost {
		t.Helper()
		var c runCost
		f.waitFor(t, func(ev gen.RunEvent) bool {
			var d gen.DataRunStatus
			if ev.Kind != gen.EvRunStatus || json.Unmarshal(ev.Data, &d) != nil {
				return false
			}
			if !gen.RunIsTerminal(d.To) {
				if len(d.Cost) != 0 {
					t.Fatal("中间状态不应带 cost", string(d.Cost))
				}
				return false
			}
			if d.To != want || json.Unmarshal(d.Cost, &c) != nil {
				t.Fatal("终态或 cost 不符", d.To, string(d.Cost))
			}
			return true
		})
		return c
	}
	checkMeta := func(t *testing.T, f *loopFix, u gen.RunMetaUsage, cost int64) {
		t.Helper()
		m, err := f.st.Runs().Get(context.Background(), f.id)
		if err != nil || m.Usage != u || m.CostMicros != cost {
			t.Fatal("存储用量不符", m.Usage, m.CostMicros, err)
		}
	}
	sum := gen.RunMetaUsage{In: 8, Out: 6, Cached: 3}

	t.Run("两次调用后完成", func(t *testing.T) {
		f := newLoopFix(t, 2, nil, okRun)
		emit(t, f)
		if err := f.l.run(t.Context()); err != nil {
			t.Fatal(err)
		}
		if c := finalCost(t, f, gen.RunStatusDone); c != (runCost{Tokens: 14, CostMicros: 100}) {
			t.Fatal("终态 cost 不等于两次之和", c)
		}
		checkMeta(t, f, sum, 100)
	})

	t.Run("取消保留累计", func(t *testing.T) {
		f := newLoopFix(t, 2, nil, okRun)
		emit(t, f)
		_ = f.ctl.pause()
		done := make(chan error, 1)
		go func() { done <- f.l.run(t.Context()) }()
		f.waitFor(t, isRun(gen.RunStatusPaused))
		if err := f.ctl.cancelRoot(&cancelRequest{by: testUser, reason: "user"}); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Log("取消后 run 返回", err)
		}
		if c := finalCost(t, f, gen.RunStatusCancelled); c != (runCost{Tokens: 14, CostMicros: 100}) {
			t.Fatal("取消后 cost 丢失", c)
		}
		checkMeta(t, f, sum, 100)
	})

	t.Run("无模型调用", func(t *testing.T) {
		f := newLoopFix(t, 1, nil, okRun)
		if err := f.l.run(t.Context()); err != nil {
			t.Fatal(err)
		}
		if c := finalCost(t, f, gen.RunStatusDone); c != (runCost{}) {
			t.Fatal("无调用时 cost 应为 0", c)
		}
		checkMeta(t, f, gen.RunMetaUsage{}, 0)
	})
}

func TestE1601_T4_panic隔离(t *testing.T) {
	t.Run("E1601-T4 panic 隔离", testE1601T4panic隔离)
}

func testE1601T4panic隔离(t *testing.T) {
	f := newLoopFix(t, 2, nil, func(rc exec.RunCtx) (exec.Outputs, error) {
		if rc.Node().ID == gen.Ulid(fmt.Sprintf("%026d", 1)) {
			panic("boom")
		}
		return exec.Outputs{}, nil
	})
	err := f.l.run(t.Context())
	if err == nil || exec.ClassOf(err) != gen.FailureClassInternal {
		t.Fatal(err)
	}
	failed := 0
	for _, r := range f.assertFinal(t, gen.RunStatusFailed) {
		if r.State == gen.NodeStateFailed {
			failed++
			if r.Error == nil || r.Error.Class != gen.FailureClassInternal {
				t.Fatal(r.Error)
			}
		}
	}
	if failed != 1 {
		t.Fatal("只应有 panic 节点失败", failed)
	}
}

func TestE1601_K286_粗过滤停在queued(t *testing.T) {
	pools := sched.NewPools(sched.Config{Global: 1}, sched.NewVirtualClock(time.Unix(0, 0))).Snapshot()
	gate := make(chan struct{}, 2)
	f := newLoopFix(t, 2, pools, func(exec.RunCtx) (exec.Outputs, error) { <-gate; return exec.Outputs{}, nil })
	done := make(chan error, 1)
	go func() { done <- f.l.run(t.Context()) }()
	f.waitFor(t, isNode(gen.NodeStateRunning))
	rows, err := f.st.Runs().NodeStates(context.Background(), f.id)
	if err != nil {
		t.Fatal(err)
	}
	count := map[gen.NodeState]int{}
	for _, r := range rows {
		count[r.State]++
	}
	if count[gen.NodeStateRunning] != 1 || count[gen.NodeStateQueued] != 1 {
		t.Fatal("全局并发 1 时另一节点应停在 queued", count)
	}
	gate <- struct{}{}
	gate <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	f.assertFinal(t, gen.RunStatusDone)
}

func lineID(i int) gen.Ulid { return gen.Ulid(fmt.Sprintf("%026d", i)) }

func lineEdges() []gen.Edge {
	return []gen.Edge{
		{ID: lineID(101), From: gen.PortRef{Node: lineID(1), Port: "collected"}, To: gen.PortRef{Node: lineID(2), Port: "in[0]"}},
		{ID: lineID(102), From: gen.PortRef{Node: lineID(2), Port: "collected"}, To: gen.PortRef{Node: lineID(3), Port: "in[0]"}},
	}
}

func TestE1601_T1_模板全流程_带连线直线图(t *testing.T) {
	t.Run("E1601-T1 模板全流程_带连线直线图", testE1601T1带连线直线图)
}

func testE1601T1带连线直线图(t *testing.T) {
	t.Run("上游输出激活下游", func(t *testing.T) {
		f := newLoopFix(t, 3, nil, func(exec.RunCtx) (exec.Outputs, error) {
			return exec.Outputs{"collected": exec.Value{}}, nil
		}, lineEdges()...)
		if err := f.l.run(t.Context()); err != nil {
			t.Fatal(err)
		}
		for _, r := range f.assertFinal(t, gen.RunStatusDone) {
			if r.State != gen.NodeStateDone {
				t.Fatal(r.NodeID, r.State)
			}
		}
	})
	t.Run("未激活出口下游跳过", func(t *testing.T) {
		f := newLoopFix(t, 3, nil, func(rc exec.RunCtx) (exec.Outputs, error) {
			if rc.Node().ID == lineID(1) {
				return exec.Outputs{}, nil
			}
			return exec.Outputs{"collected": exec.Value{}}, nil
		}, lineEdges()...)
		if err := f.l.run(t.Context()); err != nil {
			t.Fatal(err)
		}
		for _, r := range f.assertFinal(t, gen.RunStatusDone) {
			want := gen.NodeStateSkipped
			if r.NodeID == lineID(1) {
				want = gen.NodeStateDone
			}
			if r.State != want {
				t.Fatal(r.NodeID, r.State)
			}
		}
	})
}

func newManagerFix(t *testing.T, clock *sched.VirtualClock, run func(rc exec.RunCtx) (exec.Outputs, error)) (*Manager, store.Store) {
	t.Helper()
	reg := schema.NewRegistry(schema.Options{})
	if err := reg.LoadBuiltin(os.DirFS("../../schema")); err != nil {
		t.Fatal(err)
	}
	es := exec.NewRegistry()
	if err := es.Register(loopExec{run: run}); err != nil {
		t.Fatal(err)
	}
	p := map[string]json.RawMessage{"shape": json.RawMessage(`"list"`)}
	g, err := graph.FromDoc(&gen.Graph{ID: startGraphID, Version: 3, Branch: "main", SchemaVersion: "1.0",
		Root: gen.Subgraph{Nodes: []gen.Node{{ID: lineID(1), Type: gen.NodeTypeJoin, Params: &p}}, Edges: []gen.Edge{}}})
	if err != nil {
		t.Fatal(err)
	}
	bs, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := memstore.New()
	t.Cleanup(func() { _ = st.Close() })
	m, err := NewManager(ManagerConfig{Store: st, Blobs: bs, Registry: reg, Executors: es, Authz: authz.Fixed{}, Graphs: fakeReader{g: g},
		Clock: clock, NewID: func() gen.Ulid { return startRunID }, Owner: "test", Lease: time.Minute, Context: t.Context()})
	if err != nil {
		t.Fatal(err)
	}
	return m, st
}

func startRun(t *testing.T, m *Manager) *Run {
	t.Helper()
	meta, err := m.Start(t.Context(), startReq())
	if err != nil {
		t.Fatal(err)
	}
	r, ok := m.Get(string(meta.ID))
	if !ok {
		t.Fatal("活动运行表缺少该运行")
	}
	return r
}

// cancelTrail 返回 cancel_requested 的原因、节点 cancelled 的 cause、运行终态。
func cancelTrail(t *testing.T, st store.Store) (reasons, causes []string, final gen.RunStatus) {
	t.Helper()
	es, err := st.Events().RunRange(context.Background(), string(startRunID), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range es {
		switch ev.Kind {
		case gen.EvRunCancelRequested:
			var d gen.DataRunCancelRequested
			_ = json.Unmarshal(ev.Data, &d)
			reasons = append(reasons, d.Reason)
		case gen.EvNodeState:
			var d gen.DataNodeState
			if json.Unmarshal(ev.Data, &d) == nil && d.To == gen.NodeStateCancelled {
				causes = append(causes, string(d.Cause))
			}
		case gen.EvRunStatus:
			var d gen.DataRunStatus
			if json.Unmarshal(ev.Data, &d) == nil {
				final = d.To
			}
		}
	}
	return reasons, causes, final
}

func blockingRun(started chan struct{}) func(rc exec.RunCtx) (exec.Outputs, error) {
	return func(rc exec.RunCtx) (exec.Outputs, error) {
		started <- struct{}{}
		<-rc.Done()
		return nil, rc.Err()
	}
}

var testUser = gen.Actor{ID: "u1", Kind: "user"}

func TestE1601_Manager_启动到done(t *testing.T) {
	m, st := newManagerFix(t, sched.NewVirtualClock(time.Unix(0, 0)), okRun)
	r := startRun(t, m)
	<-r.Done()
	if r.Err() != nil {
		t.Fatal(r.Err())
	}
	meta, err := st.Runs().Get(context.Background(), r.ID())
	if err != nil || meta.Status != gen.RunStatusDone {
		t.Fatal(meta.Status, err)
	}
	if _, _, ok, err := st.Runs().ViewBefore(context.Background(), r.ID(), 1<<40); !ok || err != nil {
		t.Fatal("终态应保存最终视图", ok, err)
	}
	if _, ok := m.Get("nope"); ok {
		t.Fatal("不存在的运行")
	}
	if err := m.Pause(t.Context(), "nope", testUser); !errors.Is(err, ErrRunNotFound) {
		t.Fatal(err)
	}
}

func TestE1601_Manager_用户取消(t *testing.T) {
	started := make(chan struct{}, 1)
	m, st := newManagerFix(t, sched.NewVirtualClock(time.Unix(0, 0)), blockingRun(started))
	r := startRun(t, m)
	<-started
	if err := m.Cancel(t.Context(), r.ID(), testUser, "bored"); !errors.Is(err, ErrCancelReason) {
		t.Fatal(err)
	}
	if err := m.Cancel(t.Context(), r.ID(), testUser, "user"); err != nil {
		t.Fatal(err)
	}
	<-r.Done()
	reasons, causes, final := cancelTrail(t, st)
	if len(reasons) != 1 || reasons[0] != "user" || len(causes) != 1 || causes[0] != `"user"` || final != gen.RunStatusCancelled {
		t.Fatal(reasons, causes, final)
	}
}

// K401：额外覆盖（不带用例编号）。
func TestE1606_额外覆盖(t *testing.T) {
	t.Run("Manager.Resume 错误与暂停后恢复", func(t *testing.T) {
		clock := sched.NewVirtualClock(time.Unix(0, 0))
		started := make(chan struct{}, 1)
		m, st := newManagerFix(t, clock, blockingRun(started))
		if err := m.Resume(t.Context(), "nope", testUser); !errors.Is(err, ErrRunNotFound) {
			t.Fatal("不存在的运行", err)
		}
		r := startRun(t, m)
		<-started
		if err := m.Pause(t.Context(), r.ID(), testUser); err != nil {
			t.Fatal(err)
		}
		clock.BlockUntil(1)
		if err := m.Resume(t.Context(), r.ID(), testUser); err != nil {
			t.Fatal(err)
		}
		if r.ctl.isPaused() {
			t.Fatal("恢复后不应仍暂停")
		}
		r.mu.Lock()
		stopped := r.stopPause == nil
		r.mu.Unlock()
		if !stopped {
			t.Fatal("恢复后应停止暂停超时定时器")
		}
		if err := m.Cancel(t.Context(), r.ID(), testUser, causeUser); err != nil {
			t.Fatal(err)
		}
		<-r.Done()
		reasons, _, final := cancelTrail(t, st)
		if len(reasons) != 1 || reasons[0] != causeUser || final != gen.RunStatusCancelled {
			t.Fatal("恢复后取消原因应为 user 而非暂停超时", reasons, final)
		}
		if err := m.Resume(t.Context(), r.ID(), testUser); err == nil {
			t.Fatal("已结束的运行恢复应报错")
		}
	})

	t.Run("RunCtx.ToolRateLimit", func(t *testing.T) {
		rc := &runCtx{d: &runDeps{ToolLimits: map[string]int{"builtin:ws_read": 30}}}
		if got := rc.ToolRateLimit("builtin:ws_read"); got != 30 {
			t.Fatal(got)
		}
		if got := rc.ToolRateLimit("x:none"); got != 0 {
			t.Fatal("未登记的工具应为 0", got)
		}
	})

	t.Run("RunCtx.Log", func(t *testing.T) {
		var buf bytes.Buffer
		rc := &runCtx{Context: context.Background(), d: &runDeps{RunID: "r1", Logger: slog.New(slog.NewTextHandler(&buf, nil))},
			s: nodeSite{Loc: gen.Loc{Path: "root"}}}
		rc.Log(slog.LevelInfo, "hello", "k", "v")
		out := buf.String()
		for _, want := range []string{"hello", "run_id=r1", "path=root", "k=v"} {
			if !strings.Contains(out, want) {
				t.Fatal("日志缺少", want, out)
			}
		}
		(&runCtx{d: &runDeps{}}).Log(slog.LevelInfo, "无 Logger 不应 panic")
	})

	t.Run("packetStore.Seen", func(t *testing.T) {
		var s packetStore
		rc := &runCtx{d: &runDeps{RunID: "r1"}}
		if s.Seen(rc, "sha256:aa") {
			t.Fatal("未登记的运行应为 false")
		}
		p := s.run("r1")
		p.seen["sha256:aa"] = true
		if !s.Seen(rc, "sha256:aa") {
			t.Fatal("已登记的引用应为 true")
		}
		if s.Seen(rc, "sha256:bb") {
			t.Fatal("未登记的引用应为 false")
		}
	})

	t.Run("runBlobs.Stat", func(t *testing.T) {
		base, err := fsblob.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		b := newRunBlobs(base)
		ref, err := b.Put(t.Context(), strings.NewReader("hello"), "text/plain")
		if err != nil {
			t.Fatal(err)
		}
		m, err := b.Stat(t.Context(), ref)
		if err != nil || m.Size != 5 {
			t.Fatal(m, err)
		}
		if _, err := newRunBlobs(base).Stat(t.Context(), ref); !errors.Is(err, blob.ErrNotFound) {
			t.Fatal("未授予的引用应为 ErrNotFound", err)
		}
	})

	t.Run("toolRecorder.onIntent", func(t *testing.T) {
		em := &capEmit{}
		rec := &toolRecorder{w: em, runID: "r1"}
		rec.onIntent(t.Context(), tools.Intent{IdemKey: "k1", Tool: "test:gate", Risk: tools.RiskL0, ArgsRef: "sha256:aa"})
		if len(em.evs) != 1 || em.evs[0].Kind != gen.EvToolIntent {
			t.Fatal("应恰一条 tool.intent", em.evs)
		}
		var d gen.DataToolIntent
		if err := json.Unmarshal(em.evs[0].Data, &d); err != nil {
			t.Fatal(err)
		}
		if string(d.Tool) != `"test:gate"` || string(d.IdemKey) != `"k1"` || string(d.ReqRef) != "sha256:aa" {
			t.Fatal(string(d.Tool), string(d.IdemKey), d.ReqRef)
		}
		bad := &toolRecorder{w: &capEmit{err: errors.New("写入失败")}, runID: "r1"}
		bad.onIntent(t.Context(), tools.Intent{IdemKey: "k1", Tool: "test:gate"})
		if bad.err() == nil {
			t.Fatal("事件写入失败应记下错误")
		}
	})

	t.Run("错误类型的 Error 文本", func(t *testing.T) {
		if s := (&cancelRequest{by: testUser, reason: causeBudget}).Error(); !strings.Contains(s, causeBudget) {
			t.Fatal(s)
		}
		ve := &ValidationError{Diags: []gen.Diag{{Level: gen.DiagLevelError, Code: "cycle"}}}
		if s := ve.Error(); !strings.Contains(s, "cycle") {
			t.Fatal(s)
		}
		p := "shape"
		ue := &UnsupportedError{Node: lineID(1), Reason: "param_unsupported", Param: &p}
		s := ue.Error()
		for _, want := range []string{string(lineID(1)), "param_unsupported", "shape"} {
			if !strings.Contains(s, want) {
				t.Fatal("缺少", want, s)
			}
		}
	})
}

func TestE1601_T2_暂停超时自动取消(t *testing.T) {
	t.Run("E1601-T2 暂停继续_暂停超时自动取消", testE1601T2暂停超时)
}

func testE1601T2暂停超时(t *testing.T) {
	clock := sched.NewVirtualClock(time.Unix(0, 0))
	started := make(chan struct{}, 1)
	m, st := newManagerFix(t, clock, blockingRun(started))
	r := startRun(t, m)
	<-started
	if err := m.Pause(t.Context(), r.ID(), testUser); err != nil {
		t.Fatal(err)
	}
	clock.BlockUntil(1)
	clock.Advance(pauseLimit)
	<-r.Done()
	reasons, causes, final := cancelTrail(t, st)
	if len(reasons) != 1 || reasons[0] != "timeout" || len(causes) != 1 || causes[0] != `"timeout"` || final != gen.RunStatusCancelled {
		t.Fatal(reasons, causes, final)
	}
}

// E1601-T5：运行终态与全部节点行、事件重放（或取消轨迹）一致。
func TestE1601_T5_终态一致(t *testing.T) {
	t.Run("E1601-T5 终态一致_done与failed", func(t *testing.T) {
		panicFirst := func(rc exec.RunCtx) (exec.Outputs, error) {
			if rc.Node().ID == lineID(1) {
				panic("boom")
			}
			return exec.Outputs{}, nil
		}
		for _, tc := range []struct {
			name string
			run  func(exec.RunCtx) (exec.Outputs, error)
			want gen.RunStatus
		}{{"done", okRun, gen.RunStatusDone}, {"failed", panicFirst, gen.RunStatusFailed}} {
			f := newLoopFix(t, 3, nil, tc.run)
			_ = f.l.run(t.Context())
			if f.l.status != tc.want {
				t.Fatal(tc.name, "内存终态", f.l.status)
			}
			f.assertFinal(t, tc.want)
			got, err := Replay(t.Context(), f.st.Events(), gen.Ulid(f.id), f.l.seq)
			if err != nil || got.Status() != tc.want {
				t.Fatal(tc.name, "重放终态", err)
			}
			for _, n := range f.l.ordered {
				if got.States()[n.key()] != n.state || !gen.NodeIsTerminal(n.state) {
					t.Fatal(tc.name, n.key(), n.state)
				}
			}
		}
	})
	t.Run("E1601-T5 终态一致_cancelled", func(t *testing.T) {
		started := make(chan struct{}, 1)
		m, st := newManagerFix(t, sched.NewVirtualClock(time.Unix(0, 0)), blockingRun(started))
		r := startRun(t, m)
		<-started
		if err := m.Cancel(t.Context(), r.ID(), testUser, "user"); err != nil {
			t.Fatal(err)
		}
		<-r.Done()
		meta, err := st.Runs().Get(context.Background(), r.ID())
		if err != nil || meta.Status != gen.RunStatusCancelled {
			t.Fatal(meta.Status, err)
		}
		rows, err := st.Runs().NodeStates(context.Background(), r.ID())
		if err != nil || len(rows) == 0 {
			t.Fatal(len(rows), err)
		}
		for _, row := range rows {
			if !gen.NodeIsTerminal(row.State) {
				t.Fatal("节点未终态", row.NodeID, row.State)
			}
		}
		if _, _, final := cancelTrail(t, st); final != gen.RunStatusCancelled {
			t.Fatal("事件终态", final)
		}
	})
}

// E1403-T2（⑥c 只验反向，K284）：M1 不查缓存，节点一律实际执行，done 不变 cached。
func TestE1403_T2_缓存反向(t *testing.T) {
	for i := range 2 {
		var calls atomic.Int64
		f := newLoopFix(t, 2, nil, func(exec.RunCtx) (exec.Outputs, error) {
			calls.Add(1)
			return exec.Outputs{}, nil
		})
		if err := f.l.run(t.Context()); err != nil {
			t.Fatal(i, err)
		}
		if calls.Load() != 2 {
			t.Fatal("每个节点都应实际执行", i, calls.Load())
		}
		for _, r := range f.assertFinal(t, gen.RunStatusDone) {
			if r.State != gen.NodeStateDone {
				t.Fatal("不得伪造 cached", i, r.State)
			}
		}
		es, err := f.st.Events().RunRange(context.Background(), f.id, 0, 1000)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range es {
			if isNode(gen.NodeStateCached)(ev) {
				t.Fatal("出现 cached 事件", i, ev.Seq)
			}
		}
	}
}

// recordingClient：运行层包装，每次实际调用写一条 llm.call（strategy=text）。
type recordingClient struct {
	llm.Client
	w     *capEmit
	runID string
	loc   gen.Loc
	ref   blob.Ref
}

func (c recordingClient) Complete(ctx context.Context, r llm.Req) (llm.Stream, error) {
	s, err := c.Client.Complete(ctx, r)
	if err != nil {
		return nil, err
	}
	d, derr := llmCallData(llmCall{Pool: "small", Provider: "frozen", Model: "small", ReqRef: c.ref, RespRef: c.ref, Strategy: "text"})
	if derr != nil {
		return nil, derr
	}
	loc := c.loc
	if err := emitData(ctx, c.w, c.runID, &loc, gen.EvLLMCall, d); err != nil {
		return nil, err
	}
	return s, nil
}

func TestE1403_T4_内部摘要运行记录(t *testing.T) {
	ref := blob.RefOf(strings.Repeat("b", 64))
	parentLoc := gen.Loc{NodeID: lineID(1), Path: "根图/装配"}
	childLoc := gen.Loc{NodeID: lineID(2), Path: "根图/装配/摘要"}
	setup := func(t *testing.T, steps ...fake.Step) (*control, exec.RunCtx, *fake.Client, *capEmit, agent.SummaryAgent, *llm.Usage, *error, *int) {
		ctl := newControl(t.Context())
		em := &capEmit{}
		client := fake.New(llm.Caps{MaxOutput: 90}, steps...)
		child := &runDeps{RunID: "r", Providers: map[string]bool{"frozen": true},
			LLM: func(_ context.Context, p, m string) (llm.Client, error) {
				if p != "frozen" || m != "small" {
					t.Fatal(p, m)
				}
				return recordingClient{client, em, "r", childLoc, ref}, nil
			}}
		parentDeps := &runDeps{RunID: "r"} // 父执行（装配）不注入模型
		parent := newRunCtx(ctl, obs.ExecKey(parentLoc), parentDeps, nodeSite{Loc: parentLoc}, &ctxassembly.Executor{})
		var usage llm.Usage
		var failure error
		finished := 0
		a := agent.SummaryAgent{Provider: "frozen", Model: "small",
			Begin: func(p exec.RunCtx) (exec.RunCtx, agent.SummaryFinish, error) {
				if p.RunID() != "r" || p.Loc().Path != parentLoc.Path {
					t.Fatal("父执行位置不符")
				}
				rc := newChildRunCtx(ctl, p, child, nodeSite{Loc: childLoc}, agent.Executor{})
				return rc, func(u llm.Usage, f error) error { usage, failure = u, f; finished++; return nil }, nil
			},
			RecordPrompt: func(rc exec.RunCtx, _ llm.Req) error {
				if rc.Loc().Path != childLoc.Path {
					t.Fatal("提示词不在子执行下")
				}
				return nil
			}}
		return ctl, parent, client, em, a, &usage, &failure, &finished
	}

	t.Run("完成", func(t *testing.T) {
		_, parent, client, em, a, usage, failure, finished := setup(t, fake.Step{Resp: &llm.Resp{Text: "摘要", Finish: llm.FinishStop, Usage: llm.Usage{In: 7, Out: 3}}})
		if _, err := parent.LLM("frozen", "small"); !errors.Is(err, exec.ErrCapDenied) {
			t.Fatal("装配节点不得直接取模型", err)
		}
		out, err := a.Summarize(parent, "很长的原文", nil, 50)
		if err != nil || out == "" {
			t.Fatal(out, err)
		}
		if len(client.Requests()) != 1 || len(em.evs) != 1 || em.evs[0].Kind != gen.EvLLMCall || em.evs[0].Loc.Path != childLoc.Path {
			t.Fatal("每次实际调用恰一条子执行下的 llm.call", len(client.Requests()), len(em.evs))
		}
		if *finished != 1 || *failure != nil || usage.In != 7 || usage.Out != 3 {
			t.Fatal("usage/终态不可追溯", *finished, *failure, *usage)
		}
	})
	t.Run("父执行取消传到子执行", func(t *testing.T) {
		ctl, parent, client, em, a, _, failure, finished := setup(t, fake.Step{Resp: &llm.Resp{Text: "摘要", Finish: llm.FinishStop}})
		_ = ctl.cancelExec(obs.ExecKey(parentLoc), errors.New("first_satisfied"))
		if _, err := a.Summarize(parent, "很长的原文", nil, 50); err == nil {
			t.Fatal("父执行已取消，摘要应失败")
		}
		if len(client.Requests()) != 0 || len(em.evs) != 0 {
			t.Fatal("取消后不应有模型调用或 llm.call", len(client.Requests()), len(em.evs))
		}
		if *finished > 1 || (*finished == 1 && *failure == nil) {
			t.Fatal("已开始的子执行须以失败收尾", *finished, *failure)
		}
	})
}

// ---- E1403-T1 运行发布交接：资料 → 装配 → Agent ← 资源，走真实循环 ----

type t1Counter struct{}

func (t1Counter) CountText(s string) int { return len([]rune(s)) }

const t1Wire = `{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}`

type t1Fix struct {
	*loopFix
	ps     *packetStore
	client *fake.Client
	es     *exec.Registry
	deps   *runDeps
}

func t1Raw(s string) json.RawMessage { return json.RawMessage(s) }

func newT1Fix(t *testing.T, right map[string]any) *t1Fix {
	t.Helper()
	reg := schema.NewRegistry(schema.Options{})
	if err := reg.LoadBuiltin(os.DirFS("../../schema")); err != nil {
		t.Fatal(err)
	}
	yes := true
	leftVar, rightVar := "left", "right"
	if err := reg.Install(&schema.Package{Name: "t1-fixture", Types: []*gen.TypeDef{
		{Name: "左资料", Major: 1, Fields: &[]gen.Field{{Name: "text", Type: "string", Required: &yes}}},
		{Name: "右资料", Major: 1, Fields: &[]gen.Field{{Name: "text", Type: "string", Required: &yes}}},
		{Name: "隔离答案", Major: 1, Fields: &[]gen.Field{{Name: "ok", Type: "boolean", Required: &yes}}},
	}, Recipes: []*gen.Recipe{{Name: "隔离配方", Version: 1, Budget: gen.RecipeBudget{Ratio: 0.1}, OnOverflow: "reject",
		Inputs:   &map[string]gen.TypeRef{"left": "左资料@1", "right": "右资料@1"},
		Sections: []gen.Section{{Name: "甲段", From: "in.left.text", Required: &yes, Var: &leftVar}, {Name: "乙段", From: "in.right.text", Required: &yes, Var: &rightVar}}}}}); err != nil {
		t.Fatal(err)
	}
	ps := &packetStore{}
	es := exec.NewRegistry()
	src := loopExec{run: func(rc exec.RunCtx) (exec.Outputs, error) {
		if rc.Node().ID == lineID(1) {
			return exec.Outputs{"collected": exec.Value{Type: "左资料@1", Data: map[string]any{"text": "LEFT_PRIVATE_TEXT"}}}, nil
		}
		return exec.Outputs{"collected": exec.Value{Type: "右资料@1", Data: right}}, nil
	}}
	asm := &ctxassembly.Executor{PublishPacket: ps.Publish, ResolveModel: func(exec.RunCtx, *exec.Value) (ctxassembly.Model, error) {
		return ctxassembly.Model{Caps: llm.Caps{Window: 1000000}, Counter: t1Counter{}}, nil
	}}
	ag := &agent.Executor{Base: "fixed base", LoadPacket: ps.Load, Seen: ps.Seen,
		OutputSchema: func(schema.View, string) (json.RawMessage, error) { return json.RawMessage(t1Wire), nil },
		RecordPrompt: func(exec.RunCtx, prompt.Rendered) error { return nil }}
	for _, e := range []exec.Executor{&resource.Executor{}, src, asm, ag} {
		if err := es.Register(e); err != nil {
			t.Fatal(err)
		}
	}
	list := map[string]json.RawMessage{"shape": t1Raw(`"list"`)}
	list2 := map[string]json.RawMessage{"shape": t1Raw(`"list"`)}
	res := map[string]json.RawMessage{"kind": t1Raw(`"模型"`), "value": t1Raw(`{"provider":"frozen","model":"small"}`)}
	asmP := map[string]json.RawMessage{"recipe": t1Raw(`"隔离配方@1"`)}
	agP := map[string]json.RawMessage{"output_schema": t1Raw(`"隔离答案@1"`), "max_turns": t1Raw(`1`)}
	nodes := []gen.Node{
		{ID: lineID(1), Type: gen.NodeTypeJoin, Params: &list},
		{ID: lineID(2), Type: gen.NodeTypeJoin, Params: &list2},
		{ID: lineID(3), Type: gen.NodeTypeResource, Params: &res},
		{ID: lineID(4), Type: gen.NodeTypeContextAssembly, Params: &asmP},
		{ID: lineID(5), Type: gen.NodeTypeAgent, Params: &agP},
	}
	edges := []gen.Edge{
		{ID: lineID(101), From: gen.PortRef{Node: lineID(1), Port: "collected"}, To: gen.PortRef{Node: lineID(4), Port: "in"}},
		{ID: lineID(102), From: gen.PortRef{Node: lineID(2), Port: "collected"}, To: gen.PortRef{Node: lineID(4), Port: "in"}},
		{ID: lineID(103), From: gen.PortRef{Node: lineID(4), Port: "context"}, To: gen.PortRef{Node: lineID(5), Port: "context"}},
		{ID: lineID(104), From: gen.PortRef{Node: lineID(3), Port: "ref"}, To: gen.PortRef{Node: lineID(5), Port: "model"}},
	}
	g, err := graph.FromDoc(&gen.Graph{ID: startGraphID, Version: 3, Branch: "main", SchemaVersion: "1.0", Root: gen.Subgraph{Nodes: nodes, Edges: edges}})
	if err != nil {
		t.Fatal(err)
	}
	bs, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := memstore.New()
	t.Cleanup(func() { _ = st.Close() })
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	s := &starter{store: st, blobs: bs, registry: reg, executors: es, authz: authz.Fixed{}, graphs: fakeReader{g: g},
		now: func() time.Time { return now }, newID: func() gen.Ulid { return startRunID }, owner: "test", lease: time.Minute}
	p, err := s.prepare(t.Context(), startReq())
	if err != nil {
		t.Fatal(err)
	}
	client := fake.New(llm.Caps{Window: 1000000}, fake.Step{Resp: &llm.Resp{Text: `{"ok":true}`, Finish: llm.FinishStop}})
	f := &t1Fix{loopFix: &loopFix{ctl: newControl(t.Context()), st: st, id: string(p.meta.ID), evs: make(chan gen.RunEvent, 256)}, ps: ps, client: client, es: es}
	f.deps = &runDeps{RunID: f.id, View: p.snap.View, Meta: map[string]any{}, Blobs: bs, Providers: map[string]bool{"frozen": true},
		LLM: func(_ context.Context, pr, m string) (llm.Client, error) {
			if pr != "frozen" || m != "small" {
				t.Fatal(pr, m)
			}
			return client, nil
		}}
	root, _ := p.snap.Graph.Scope(graph.RootScope)
	d := loopDeps{store: st, executors: es, now: func() time.Time { return now }, owner: "test", lease: time.Minute,
		retry: func() <-chan time.Time { return make(chan time.Time) }, packets: ps.run(f.id),
		newCtx: func(n *loopNode) exec.RunCtx {
			wired := map[string]bool{}
			if def, ok := p.snap.View.NodeDef(string(n.n.Type)); ok {
				_, outs := schema.Ports(n.n, def, p.snap.View)
				for port := range outs {
					wired[port] = len(root.Out(string(n.n.ID), port)) > 0
				}
			}
			return newRunCtx(f.ctl, n.key(), f.deps, nodeSite{Loc: n.loc, Node: n.n, Params: nodeParams(n.n), Wired: wired}, n.e)
		},
		onEvent: func(ev gen.RunEvent) error { f.evs <- ev; return nil }}
	if f.l, err = newLoop(d, p, f.ctl); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *t1Fix) events(t *testing.T) []gen.RunEvent {
	t.Helper()
	es, err := f.st.Events().RunRange(context.Background(), f.id, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func TestE1403_T1_运行发布交接(t *testing.T) {
	t.Run("原子发布并按激活边读取", func(t *testing.T) {
		f := newT1Fix(t, map[string]any{"text": "RIGHT_PRIVATE_TEXT"})
		if err := f.l.run(t.Context()); err != nil {
			t.Fatal(err)
		}
		for _, r := range f.assertFinal(t, gen.RunStatusDone) {
			if r.State != gen.NodeStateDone {
				t.Fatal(r.NodeID, r.State)
			}
		}
		es := f.events(t)
		n := 0
		for i, ev := range es {
			if ev.Kind != gen.EvCtxAssembled {
				continue
			}
			n++
			if ev.Loc == nil || ev.Loc.NodeID != lineID(4) || i+1 >= len(es) || es[i+1].Seq != ev.Seq+1 || !isNode(gen.NodeStateDone)(es[i+1]) || es[i+1].Loc.NodeID != lineID(4) {
				t.Fatal("ctx.assembled 须与装配 done 同批相邻", ev.Seq)
			}
		}
		if n != 1 {
			t.Fatal("包应恰发布一次", n)
		}
		res, ok := f.l.byID[lineID(5)].outputs["result"]
		if m, _ := res.Data.(map[string]any); !ok || m["ok"] != true {
			t.Fatal("Agent 结果", res)
		}
		reqs := f.client.Requests()
		if len(reqs) != 1 {
			t.Fatal("模型调用次数", len(reqs))
		}
		b, _ := json.Marshal(reqs[0].Messages)
		if !bytes.Contains(b, []byte("LEFT_PRIVATE_TEXT")) || !bytes.Contains(b, []byte("RIGHT_PRIVATE_TEXT")) {
			t.Fatal("模型未收到装配内容", string(b))
		}
		// 相同公开值、不同元数据不可串读；非激活边的执行位置不可读
		ctxVal := f.l.byID[lineID(4)].outputs["context"]
		agentNode := f.l.byID[lineID(5)]
		rc := newRunCtx(f.ctl, agentNode.key(), f.deps, nodeSite{Loc: agentNode.loc, Node: agentNode.n}, agentNode.e)
		if _, err := f.ps.Load(rc, ctxVal); err != nil {
			t.Fatal("激活边应可读", err)
		}
		forged := ctxVal
		forged.TaintSrc = append([]string{"other"}, ctxVal.TaintSrc...)
		if _, err := f.ps.Load(rc, forged); !errors.Is(err, exec.ErrCapDenied) {
			t.Fatal("元数据不同须拒绝", err)
		}
		other := f.l.byID[lineID(3)]
		rc2 := newRunCtx(f.ctl, other.key(), f.deps, nodeSite{Loc: other.loc, Node: other.n}, agentNode.e)
		if _, err := f.ps.Load(rc2, ctxVal); !errors.Is(err, exec.ErrCapDenied) {
			t.Fatal("无激活边的执行须拒绝", err)
		}
		rc3 := newRunCtx(f.ctl, agentNode.key(), &runDeps{RunID: "another"}, nodeSite{Loc: agentNode.loc, Node: agentNode.n}, agentNode.e)
		if _, err := f.ps.Load(rc3, ctxVal); !errors.Is(err, exec.ErrCapDenied) {
			t.Fatal("另一运行须拒绝", err)
		}
	})
	t.Run("失败不发布不激活", func(t *testing.T) {
		f := newT1Fix(t, map[string]any{})
		if err := f.l.run(t.Context()); err == nil {
			t.Fatal("缺必填段，装配应失败")
		}
		f.assertFinal(t, gen.RunStatusFailed)
		for _, ev := range f.events(t) {
			if ev.Kind == gen.EvCtxAssembled {
				t.Fatal("失败不得写 ctx.assembled", ev.Seq)
			}
		}
		if rp := f.ps.lookup(f.id); rp == nil || len(rp.pub) != 0 || len(rp.staged) != 0 || len(rp.seen) != 0 {
			t.Fatal("失败不得发布或残留暂存")
		}
		if _, ok := f.l.byID[lineID(4)].outputs["context"]; ok || len(f.client.Requests()) != 0 {
			t.Fatal("失败不得激活下游")
		}
	})
}
