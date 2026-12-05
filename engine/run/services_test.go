package run

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine/authz"
	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/agent"
	"github.com/mio-cc/anywhere-door/engine/exec/builtin"
	"github.com/mio-cc/anywhere-door/engine/exec/ctxassembly"
	"github.com/mio-cc/anywhere-door/engine/exec/resource"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/llm/fake"
	"github.com/mio-cc/anywhere-door/engine/llm/structured"
	"github.com/mio-cc/anywhere-door/engine/obs"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
)

// wireTool 是经注册表登记的假工具（ID 须合注册表的写法）。
type wireTool struct{}

func (wireTool) Def() tools.Def {
	return tools.Def{ID: "mcp:test/reader", Name: "reader", Risk: tools.RiskL1} // L1 起才写 tool.intent
}
func (wireTool) Invoke(context.Context, tools.Call) (tools.Raw, error) {
	return tools.Raw{Text: "done"}, nil
}

// pipeSink 代替调度循环：收管道里的事件、记下来、回 nil。
type pipeSink struct {
	mu  sync.Mutex
	evs []execEvent
}

func (s *pipeSink) serve(p *eventPipe, stop <-chan struct{}) {
	for {
		select {
		case e := <-p.recv():
			s.mu.Lock()
			s.evs = append(s.evs, e)
			s.mu.Unlock()
			e.done <- nil
		case <-stop:
			return
		}
	}
}

func (s *pipeSink) kinds() []gen.RunEventKind {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ks []gen.RunEventKind
	for _, e := range s.evs {
		ks = append(ks, e.kind)
	}
	return ks
}

// wireSource 是测试用的模型服务：只认 frozen，所有调用共用一个 fake 客户端。
type wireSource struct{ c llm.Client }

func (s wireSource) Client(string, string) (llm.Client, error)                { return s.c, nil }
func (s wireSource) ClientWithKey(string, string, string) (llm.Client, error) { return s.c, nil }
func (wireSource) Keys(string) []string                                       { return nil }
func (wireSource) Fallbacks(string) []string                                  { return nil }
func (wireSource) Providers() []llm.ProviderConfig                            { return []llm.ProviderConfig{{Name: "frozen"}} }

// newWireManager 照 newT1Fix 搭「资料 → 装配 → Agent ← 资源」，经 Manager 跑；models、tools 可为 nil。
func newWireManager(t *testing.T, models Models, tl Tools, agents int, overflow ...bool) (*Manager, store.Store) {
	t.Helper()
	reg := schema.NewRegistry(schema.Options{})
	if err := reg.LoadBuiltin(os.DirFS("../../schema")); err != nil {
		t.Fatal(err)
	}
	yes := true
	v := "left"
	secReq := &yes
	if len(overflow) > 0 {
		secReq = nil // 必需段不可收缩；溢出模式下改为非必需，才会走内部摘要
	}
	if err := reg.Install(&schema.Package{Name: "e1607-fixture", Types: []*gen.TypeDef{
		{Name: "接线资料", Major: 1, Fields: &[]gen.Field{{Name: "text", Type: "string", Required: &yes}}},
		{Name: "接线答案", Major: 1, Fields: &[]gen.Field{{Name: "ok", Type: "boolean", Required: &yes}}},
	}, Recipes: []*gen.Recipe{{Name: "接线配方", Version: 1, Budget: gen.RecipeBudget{Ratio: 0.1}, OnOverflow: "reject",
		Inputs:   &map[string]gen.TypeRef{"left": "接线资料@1"},
		Sections: []gen.Section{{Name: "甲段", From: "in.left.text", Required: secReq, Var: &v}}}}}); err != nil {
		t.Fatal(err)
	}
	es := exec.NewRegistry()
	text := "资料正文"
	if len(overflow) > 0 {
		text = strings.Repeat("资料正文。", 200) // 1000 字，窗口 4000 时预算 400，触发溢出
	}
	src := loopExec{run: func(rc exec.RunCtx) (exec.Outputs, error) {
		return exec.Outputs{"collected": exec.Value{Type: "接线资料@1", Data: map[string]any{"text": text}}}, nil
	}}
	asm := &ctxassembly.Executor{PublishPacket: hookPublishPacket, ResolveModel: func(exec.RunCtx, *exec.Value) (ctxassembly.Model, error) {
		return ctxassembly.Model{Caps: llm.Caps{Window: 1000000}, Counter: t1Counter{}}, nil
	}}
	if models != nil {
		asm.ResolveModel = hookResolveModel // 有模型服务时走生产钩子（T5 靠模型窗口触发内部摘要）
	}
	ag := &agent.Executor{Base: "fixed base", LoadPacket: hookLoadPacket, Seen: hookSeen, RecordPrompt: hookRecordPrompt,
		OutputSchema: func(schema.View, string) (json.RawMessage, error) { return json.RawMessage(t1Wire), nil }}
	if wireExecs != nil { // T1：换成 Executors() 交出的生产执行器
		ag, asm = wireExecs(t)
	}
	for _, e := range []exec.Executor{&resource.Executor{}, src, asm, ag} {
		if err := es.Register(e); err != nil {
			t.Fatal(err)
		}
	}
	list := map[string]json.RawMessage{"shape": t1Raw(`"list"`)}
	res := map[string]json.RawMessage{"kind": t1Raw(`"模型"`), "value": t1Raw(`{"provider":"frozen","model":"small"}`)}
	asmP := map[string]json.RawMessage{"recipe": t1Raw(`"接线配方@1"`)}
	if len(overflow) > 0 {
		asmP["on_overflow"] = t1Raw(`"summarize"`)
	}
	agP := map[string]json.RawMessage{"output_schema": t1Raw(`"接线答案@1"`), "max_turns": t1Raw(`1`)}
	nodes := []gen.Node{
		{ID: lineID(1), Type: gen.NodeTypeJoin, Params: &list},
		{ID: lineID(3), Type: gen.NodeTypeResource, Params: &res},
		{ID: lineID(4), Type: gen.NodeTypeContextAssembly, Params: &asmP},
	}
	edges := []gen.Edge{
		{ID: lineID(101), From: gen.PortRef{Node: lineID(1), Port: "collected"}, To: gen.PortRef{Node: lineID(4), Port: "in"}},
	}
	if models != nil {
		edges = append(edges, gen.Edge{ID: lineID(102), From: gen.PortRef{Node: lineID(3), Port: "ref"}, To: gen.PortRef{Node: lineID(4), Port: "model"}})
	}
	for i := 0; i < agents; i++ {
		id := lineID(5 + i)
		nodes = append(nodes, gen.Node{ID: id, Type: gen.NodeTypeAgent, Params: &agP})
		edges = append(edges,
			gen.Edge{ID: lineID(110 + i), From: gen.PortRef{Node: lineID(4), Port: "context"}, To: gen.PortRef{Node: id, Port: "context"}},
			gen.Edge{ID: lineID(120 + i), From: gen.PortRef{Node: lineID(3), Port: "ref"}, To: gen.PortRef{Node: id, Port: "model"}})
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
	n := 0
	m, err := NewManager(ManagerConfig{Store: wireStore(st), Blobs: bs, Registry: reg, Executors: es, Authz: authz.Fixed{}, Graphs: fakeReader{g: g},
		NewID: func() gen.Ulid {
			n++
			if n == 1 {
				return startRunID
			}
			return lineID(900 + n)
		},
		Owner: "test", Lease: time.Minute, Context: t.Context(), Models: models, Tools: tl})
	if err != nil {
		t.Fatal(err)
	}
	return m, st
}

func runEvents(t *testing.T, st store.Store) []gen.RunEvent {
	t.Helper()
	es, err := st.Events().RunRange(context.Background(), string(startRunID), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func TestE1607_T4_未组装服务(t *testing.T) {
	t.Run("E1607-T4 未组装服务", func(t *testing.T) {
		m, st := newWireManager(t, nil, nil, 1)
		r := startRun(t, m)
		select {
		case <-r.done:
		case <-time.After(10 * time.Second):
			t.Fatal("运行没有结束")
		}
		var resFailed, agentCancelled bool
		for _, ev := range runEvents(t, st) {
			if ev.Kind == gen.EvLLMCall {
				t.Fatal("未组装模型服务时不应有 llm.call", ev.Seq)
			}
			if ev.Kind != gen.EvNodeState || ev.Loc == nil {
				continue
			}
			var d gen.DataNodeState
			if json.Unmarshal(ev.Data, &d) != nil {
				continue
			}
			switch {
			case ev.Loc.NodeID == lineID(3) && d.To == gen.NodeStateFailed:
				if d.Error == nil || d.Error.Class != gen.FailureClassUserInput {
					t.Fatal("资源节点应失败在 user_input", d.Error)
				}
				resFailed = true
			case ev.Loc.NodeID == lineID(5) && d.To == gen.NodeStateCancelled:
				if !strings.Contains(string(d.Cause), "upstream_failed") {
					t.Fatal("Agent 应以 upstream_failed 取消", string(d.Cause))
				}
				agentCancelled = true
			}
		}
		if !resFailed || !agentCancelled {
			t.Fatal("资源节点应失败、Agent 应取消", resFailed, agentCancelled)
		}
		var rt *Runtime
		_, err := rt.llm(gen.Loc{NodeID: lineID(5)}, "p", "m")
		if !errors.Is(err, exec.ErrCapDenied) || exec.ClassOf(err) != gen.FailureClassAuthDenied {
			t.Fatal("未组装模型服务时应返回 auth_denied + ErrCapDenied", err)
		}
		if meta, err := st.Runs().Get(context.Background(), string(startRunID)); err != nil || meta.Status != gen.RunStatusFailed {
			t.Fatal(meta.Status, err)
		}
	})
}

func TestE1607_services(t *testing.T) {
	t.Run("E1607-T3 工具句柄与记录", func(t *testing.T) {
		st := memstore.New()
		t.Cleanup(func() { _ = st.Close() })
		bs, err := fsblob.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		reg := tools.NewRegistry()
		if err := reg.Register(wireTool{}); err != nil {
			t.Fatal(err)
		}
		p := newEventPipe()
		sink := &pipeSink{}
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		go sink.serve(p, stop)
		rt := &Runtime{runID: "r1", graphID: startGraphID, actor: gen.Actor{ID: "u1", Kind: "user"}, store: st, authz: authz.Fixed{},
			blobs: newRunBlobs(bs), limits: map[string]int{}, events: p,
			tools: NewToolService(ToolOptions{Registry: reg, Now: time.Now})}
		loc := gen.Loc{NodeID: lineID(1), Path: "根图/工具"}

		if _, err := rt.tool(loc, lineID(1), "test:missing", exec.ToolOpts{}); !errors.Is(err, exec.ErrCapDenied) {
			t.Fatal("未注册的工具应返回 ErrCapDenied", err)
		}
		h, err := rt.tool(loc, lineID(1), "mcp:test/reader", exec.ToolOpts{Scope: "s"})
		if err != nil {
			t.Fatal(err)
		}
		args := json.RawMessage(`{"q":1}`)
		if _, err := h.Call(t.Context(), args, false); err != nil {
			t.Fatal(err)
		}
		ks := sink.kinds()
		if len(ks) < 2 || ks[0] != gen.EvToolIntent || ks[len(ks)-1] != gen.EvToolCall {
			t.Fatal("tool.intent 应在前、tool.call 在后", ks)
		}
		key, err := tools.IdemKey("r1", obs.ExecKey(loc), "s", args)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.ToolCalls().Get(context.Background(), key); err != nil {
			t.Fatal("账本里应有这次调用", err)
		}
	})

	t.Run("E1607-T3 未组装工具服务", func(t *testing.T) {
		var rt *Runtime
		if _, err := rt.tool(gen.Loc{}, lineID(1), "mcp:test/reader", exec.ToolOpts{}); !errors.Is(err, exec.ErrCapDenied) {
			t.Fatal(err)
		}
	})

	t.Run("E1607-T6 循环退出后等待的写入拿到错误", func(t *testing.T) {
		p := newEventPipe()
		res := make(chan error, 1)
		go func() { res <- p.send(gen.EvLLMCall, nil, nil) }()
		time.Sleep(10 * time.Millisecond)
		p.close()
		select {
		case err := <-res:
			if !errors.Is(err, errLoopClosed) {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("等待中的写入没有返回")
		}
		if err := p.send(gen.EvLLMCall, nil, nil); !errors.Is(err, errLoopClosed) {
			t.Fatal("关闭后再写应立即失败", err)
		}
		var nilPipe *eventPipe
		if err := nilPipe.send(gen.EvLLMCall, nil, nil); !errors.Is(err, errLoopClosed) {
			t.Fatal(err)
		}
	})
}

func TestE1607_T5_内部摘要的子执行(t *testing.T) {
	t.Run("E1607-T5 内部摘要的子执行", func(t *testing.T) {
		client := fake.New(llm.Caps{Window: 4000},
			fake.Step{Resp: &llm.Resp{Text: "摘要", Finish: llm.FinishStop, Usage: llm.Usage{In: 3, Out: 1}}},
			fake.Step{Resp: &llm.Resp{Text: `{"ok":true}`, Finish: llm.FinishStop, Usage: llm.Usage{In: 10, Out: 5}}})
		m, st := newWireManager(t, wireSource{c: client}, nil, 1, true)
		r := startRun(t, m)
		select {
		case <-r.done:
		case <-time.After(10 * time.Second):
			t.Fatal("运行没有结束")
		}
		var child, agentCalls int
		for _, ev := range runEvents(t, st) {
			if ev.Kind != gen.EvLLMCall {
				continue
			}
			switch {
			case ev.Loc == nil:
				t.Fatal("llm.call 缺少位置", ev.Seq)
			case ev.Loc.NodeID == lineID(4):
				t.Fatal("父执行（装配）下不应有 llm.call", ev.Seq)
			case strings.HasSuffix(ev.Loc.Path, "/摘要"):
				child++
			case ev.Loc.NodeID == lineID(5):
				agentCalls++
			default:
				t.Fatal("llm.call 位置不符", ev.Loc)
			}
		}
		if child != 1 || agentCalls != 1 {
			t.Fatal("摘要和 Agent 应各恰一条 llm.call", child, agentCalls)
		}
		if meta, err := st.Runs().Get(context.Background(), string(startRunID)); err != nil || meta.Status != gen.RunStatusDone {
			t.Fatal(meta.Status, err)
		}
	})
}

// wireExecs 为 nil 时用测试钩子；T1 换成 Manager.Executors() 的生产执行器（用例不并行）。
var wireExecs func(t *testing.T) (*agent.Executor, *ctxassembly.Executor)

func TestE1607_T1_真实执行器跑通直线图(t *testing.T) {
	t.Run("E1607-T1 真实执行器跑通直线图", func(t *testing.T) {
		client := fake.New(llm.Caps{Window: 1000000}, fake.Step{Resp: &llm.Resp{Text: `{"ok":true}`, Finish: llm.FinishStop, Usage: llm.Usage{In: 10, Out: 5}}})
		src := wireSource{c: client}
		wireExecs = func(t *testing.T) (*agent.Executor, *ctxassembly.Executor) {
			a, c, err := (&Manager{cfg: ManagerConfig{Models: src}}).Executors()
			if err != nil {
				t.Fatal(err)
			}
			a.Base = "fixed base" // 底座由总组装注入
			if _, err := builtin.NewM1(a, c); err != nil {
				t.Fatal("NewM1 应收录 Executors() 交出的执行器", err)
			}
			return a, c
		}
		t.Cleanup(func() { wireExecs = nil })
		m, st := newWireManager(t, src, nil, 1)
		r := startRun(t, m)
		select {
		case <-r.done:
		case <-time.After(10 * time.Second):
			t.Fatal("运行没有结束")
		}
		has := map[gen.RunEventKind]bool{}
		var sum, final int64 = 0, -1
		for _, ev := range runEvents(t, st) {
			has[ev.Kind] = true
			if ev.Kind == gen.EvLLMCall {
				var d struct {
					ReqRef  string                  `json:"req_ref"`
					RespRef string                  `json:"resp_ref"`
					Usage   struct{ In, Out int64 } `json:"usage"`
				}
				if err := json.Unmarshal(ev.Data, &d); err != nil {
					t.Fatal(err)
				}
				sum += d.Usage.In + d.Usage.Out
				for _, ref := range []string{d.ReqRef, d.RespRef} {
					rc, _, err := m.cfg.Blobs.Get(context.Background(), blob.Ref(ref))
					if err != nil {
						t.Fatal("工作区读不出调用记录", ref, err)
					}
					b, err := io.ReadAll(rc)
					_ = rc.Close()
					if err != nil || len(b) == 0 {
						t.Fatal("调用记录为空", ref, err)
					}
				}
			}
			var c struct {
				Cost *struct {
					Tokens int64 `json:"tokens"`
				} `json:"cost"`
			}
			if ev.Kind == gen.EvRunStatus && json.Unmarshal(ev.Data, &c) == nil && c.Cost != nil {
				final = c.Cost.Tokens
			}
		}
		for _, k := range []gen.RunEventKind{gen.EvCtxAssembled, gen.EvPromptRendered, gen.EvLLMCall} {
			if !has[k] {
				t.Fatal("事件流缺少", k)
			}
		}
		if sum != 15 || final != sum {
			t.Fatal("终态 cost.tokens 应等于各次 in+out 之和", final, sum)
		}
		if meta, err := st.Runs().Get(context.Background(), string(startRunID)); err != nil || meta.Status != gen.RunStatusDone {
			t.Fatal(meta.Status, err)
		}
	})
}

// failoverSource：主提供方 frozen 的调用都返回 transient，备用 spare 成功。
type failoverSource struct{ primary, spare llm.Client }

func (s failoverSource) Client(p, _ string) (llm.Client, error) {
	if p == "spare" {
		return s.spare, nil
	}
	return s.primary, nil
}
func (s failoverSource) ClientWithKey(p, m, _ string) (llm.Client, error) { return s.Client(p, m) }
func (failoverSource) Keys(string) []string                               { return nil }
func (failoverSource) Fallbacks(p string) []string {
	if p == "frozen" {
		return []string{"spare"}
	}
	return nil
}
func (failoverSource) Providers() []llm.ProviderConfig {
	return []llm.ProviderConfig{{Name: "frozen"}, {Name: "spare"}}
}

func TestE1607_T2_模型故障转移的记录(t *testing.T) {
	t.Run("E1607-T2 模型故障转移的记录", func(t *testing.T) {
		max := llm.DefaultRetry.Max // K418：主提供方按缺省重试次数各记一条
		bad := fake.Step{Err: &llm.Error{Class: gen.FailureClassTransient, Provider: "frozen", Code: "upstream"}}
		steps := make([]fake.Step, max)
		for i := range steps {
			steps[i] = bad
		}
		primary := fake.New(llm.Caps{Window: 1000000}, steps...)
		spare := fake.New(llm.Caps{Window: 1000000}, fake.Step{Resp: &llm.Resp{Text: `{"ok":true}`, Finish: llm.FinishStop, Usage: llm.Usage{In: 10, Out: 5}}})
		svc := NewModelService(failoverSource{primary: primary, spare: spare}, ModelOptions{
			Sleep: func(context.Context, time.Duration) error { return nil }}) // 不真等退避
		m, st := newWireManager(t, svc, nil, 1)
		r := startRun(t, m)
		select {
		case <-r.done:
		case <-time.After(10 * time.Second):
			t.Fatal("运行没有结束")
		}
		calls := map[string]int{}
		var fallbacks int
		for _, ev := range runEvents(t, st) {
			switch ev.Kind {
			case gen.EvLLMCall:
				var d struct {
					Provider string `json:"provider"`
				}
				if err := json.Unmarshal(ev.Data, &d); err != nil {
					t.Fatal(err)
				}
				calls[d.Provider]++
			case gen.EvLLMFallback:
				var g map[string]json.RawMessage
				if err := json.Unmarshal(ev.Data, &g); err != nil {
					t.Fatal(err)
				}
				if string(g["kind"]) != `"target"` {
					t.Fatal("llm.fallback 的 kind 应为 target", string(g["kind"]))
				}
				fallbacks++
			}
		}
		if calls["frozen"] != max || calls["spare"] != 1 || len(calls) != 2 {
			t.Fatal("主提供方应有 DefaultRetry.Max 条、备用 1 条 llm.call", calls)
		}
		if fallbacks != 1 {
			t.Fatal("应恰有一条 llm.fallback", fallbacks)
		}
		if len(primary.Requests()) != max || len(spare.Requests()) != 1 {
			t.Fatal("模型调用次数不符", len(primary.Requests()), len(spare.Requests()))
		}
		if meta, err := st.Runs().Get(context.Background(), string(startRunID)); err != nil || meta.Status != gen.RunStatusDone {
			t.Fatal(meta.Status, err)
		}
	})
}

// wireStore 默认原样返回；T6 换成写 llm.call 必失败的包装（用例不并行）。
var wireStore = func(s store.Store) store.Store { return s }

// failLLMStore：写入含 llm.call 的事件批次时返回错误；事务里交出的 tx 同样包装。
type failLLMStore struct{ store.Store }

func (s failLLMStore) Events() store.EventRepo { return failLLMEvents{s.Store.Events()} }
func (s failLLMStore) Tx(ctx context.Context, fn func(store.Store) error) error {
	return s.Store.Tx(ctx, func(tx store.Store) error { return fn(failLLMStore{tx}) })
}

type failLLMEvents struct{ store.EventRepo }

func (e failLLMEvents) AppendRun(ctx context.Context, id string, evs []gen.RunEvent) (int64, error) {
	for _, ev := range evs {
		if ev.Kind == gen.EvLLMCall {
			return 0, errors.New("注入：事件存储写入失败")
		}
	}
	return e.EventRepo.AppendRun(ctx, id, evs)
}

func TestE1607_T6_写记录失败(t *testing.T) {
	t.Run("E1607-T6 写记录失败", func(t *testing.T) {
		wireStore = func(s store.Store) store.Store { return failLLMStore{s} }
		t.Cleanup(func() { wireStore = func(s store.Store) store.Store { return s } })
		client := fake.New(llm.Caps{Window: 1000000}, fake.Step{Resp: &llm.Resp{Text: `{"ok":true}`, Finish: llm.FinishStop, Usage: llm.Usage{In: 10, Out: 5}}})
		m, st := newWireManager(t, wireSource{c: client}, nil, 1)
		r := startRun(t, m)
		select {
		case <-r.done:
		case <-time.After(10 * time.Second):
			t.Fatal("运行没有结束")
		}
		var agentDone bool
		for _, ev := range runEvents(t, st) {
			if ev.Kind == gen.EvLLMCall {
				t.Fatal("写入失败时不应留下 llm.call", ev.Seq)
			}
			var d gen.DataNodeState
			if ev.Kind == gen.EvNodeState && ev.Loc != nil && ev.Loc.NodeID == lineID(5) && json.Unmarshal(ev.Data, &d) == nil && d.To == gen.NodeStateDone {
				agentDone = true
			}
		}
		if agentDone {
			t.Fatal("调了模型却没有记录：Agent 不应完成")
		}
		if len(client.Requests()) != 1 {
			t.Fatal("模型应恰被调用一次", len(client.Requests()))
		}
		if meta, err := st.Runs().Get(context.Background(), string(startRunID)); err != nil || meta.Status != gen.RunStatusFailed {
			t.Fatal(meta.Status, err)
		}
	})
}

func TestE1607_T7_事件由循环写入(t *testing.T) {
	t.Run("E1607-T7 事件由循环写入", func(t *testing.T) {
		step := fake.Step{Resp: &llm.Resp{Text: `{"ok":true}`, Finish: llm.FinishStop, Usage: llm.Usage{In: 10, Out: 5}}}
		client := fake.New(llm.Caps{Window: 1000000}, step, step, step)
		m, st := newWireManager(t, wireSource{c: client}, nil, 3)
		r := startRun(t, m)
		select {
		case <-r.done:
		case <-time.After(10 * time.Second):
			t.Fatal("运行没有结束")
		}
		evs := runEvents(t, st)
		seen := map[int64]bool{}
		var calls int
		var final int64 = -1
		for i, ev := range evs {
			if i > 0 && ev.Seq != evs[i-1].Seq+1 {
				t.Fatal("事件序号不连续", evs[i-1].Seq, ev.Seq)
			}
			if ev.Kind == gen.EvLLMCall {
				if seen[ev.Seq] {
					t.Fatal("llm.call 序号重复", ev.Seq)
				}
				seen[ev.Seq] = true
				calls++
			}
			var c struct {
				Cost *struct {
					Tokens int64 `json:"tokens"`
				} `json:"cost"`
			}
			if ev.Loc == nil && json.Unmarshal(ev.Data, &c) == nil && c.Cost != nil {
				final = c.Cost.Tokens
			}
		}
		if calls != 3 {
			t.Fatal("应有三条 llm.call", calls)
		}
		if final != 45 {
			t.Fatal("终态 cost.tokens 应等于三次之和", final)
		}
		if meta, err := st.Runs().Get(context.Background(), string(startRunID)); err != nil || meta.Status != gen.RunStatusDone {
			t.Fatal(meta.Status, err)
		}
	})
}

// waitLimiter：每次 Acquire 都先报告排队 2 个，再放行。
type waitLimiter struct{}

func (waitLimiter) Acquire(_ context.Context, onWait func(int64)) (func(), error) {
	if onWait != nil {
		onWait(2)
	}
	return func() {}, nil
}
func (waitLimiter) Penalize(float64, time.Duration) {}

func drainStream(t *testing.T, s llm.Stream) {
	t.Helper()
	defer func() { _ = s.Close() }()
	for {
		d, err := s.Next()
		if errors.Is(err, io.EOF) || d.Done {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestE1607_接线辅助_排队与策略降级(t *testing.T) {
	t.Run("E1607-T2 辅助 OnWait 与策略降级事件", func(t *testing.T) {
		bs, err := fsblob.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		step := fake.Step{Resp: &llm.Resp{Text: `{"ok":true}`, Finish: llm.FinishStop, Usage: llm.Usage{In: 1, Out: 1}}}
		client := fake.New(llm.Caps{Window: 1000000}, step, step)
		p := newEventPipe()
		sink := &pipeSink{}
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		go sink.serve(p, stop)
		rt := &Runtime{runID: "r1", blobs: newRunBlobs(bs), events: p,
			models: NewModelService(wireSource{c: client}, ModelOptions{Pools: func(llm.Target) llm.Limiter { return waitLimiter{} }})}
		c, err := rt.llm(gen.Loc{NodeID: lineID(5)}, "frozen", "small")
		if err != nil {
			t.Fatal(err)
		}
		for _, req := range []llm.Req{{Model: "small", Output: &llm.OutputSpec{}}, {Model: "small"}} {
			s, err := c.Complete(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			drainStream(t, s)
		}
		sink.mu.Lock()
		defer sink.mu.Unlock()
		var throttled, strat int
		wantPool := string(rawJSON(llm.Target{Provider: "frozen", Model: "small"}.Pool()))
		for _, e := range sink.evs {
			switch d := e.data.(type) {
			case gen.DataNodeThrottled:
				if e.kind != gen.EvNodeThrottled || string(d.Pool) != wantPool || d.Waiting != 2 {
					t.Fatal("node.throttled 内容不符", e.kind, string(d.Pool), d.Waiting)
				}
				throttled++
			case gen.DataLlmFallback:
				if d.Kind == nil || *d.Kind != "strategy" {
					continue
				}
				if string(d.FromStrategy) != string(rawJSON(string(structured.Native))) || string(d.ToStrategy) != `"text"` {
					t.Fatal("策略降级的 from/to 不符", string(d.FromStrategy), string(d.ToStrategy))
				}
				strat++
			}
		}
		if throttled != 2 || strat != 1 {
			t.Fatal("应有两条 node.throttled、一条 kind=strategy 的 llm.fallback", throttled, strat)
		}
	})

	t.Run("E1607-T6 辅助 策略事件写失败则调用失败", func(t *testing.T) {
		bs, err := fsblob.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		step := fake.Step{Resp: &llm.Resp{Text: `{"ok":true}`, Finish: llm.FinishStop}}
		client := fake.New(llm.Caps{Window: 1000000}, step, step)
		p := newEventPipe()
		sink := &pipeSink{}
		stop := make(chan struct{})
		go sink.serve(p, stop)
		rt := &Runtime{runID: "r1", blobs: newRunBlobs(bs), events: p, models: NewModelService(wireSource{c: client}, ModelOptions{})}
		c, err := rt.llm(gen.Loc{NodeID: lineID(5)}, "frozen", "small")
		if err != nil {
			t.Fatal(err)
		}
		s, err := c.Complete(t.Context(), llm.Req{Model: "small", Output: &llm.OutputSpec{}})
		if err != nil {
			t.Fatal(err)
		}
		drainStream(t, s)
		close(stop)
		p.close()
		if _, err := c.Complete(t.Context(), llm.Req{Model: "small"}); exec.ClassOf(err) != gen.FailureClassInternal {
			t.Fatal("策略事件写不进去时调用应失败在 internal", err)
		}
		if len(client.Requests()) != 1 {
			t.Fatal("写失败时不应再调用模型", len(client.Requests()))
		}
	})
}
