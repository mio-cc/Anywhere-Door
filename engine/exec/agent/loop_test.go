package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/ctxasm"
	"github.com/mio-cc/anywhere-door/engine/ctxasm/prompt"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/exectest"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/llm/fake"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
)

const (
	readID = "skill:lookup"
	wire   = `{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}`
	runRef = blob.Ref("ws://sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
)

type scriptHandle struct {
	def  tools.Def
	call func(context.Context, json.RawMessage, bool) (tools.Result, error)
}

func (h scriptHandle) Def() tools.Def { return h.def }
func (h scriptHandle) Call(c context.Context, b json.RawMessage, t bool) (tools.Result, error) {
	return h.call(c, b, t)
}
func tc(id, name, args string) llm.ToolCall {
	return llm.ToolCall{ID: id, Name: name, Args: json.RawMessage(args)}
}
func calls(cs ...llm.ToolCall) fake.Step {
	return fake.Step{Resp: &llm.Resp{ToolCalls: cs, Finish: llm.FinishToolCalls}}
}
func done(text string) fake.Step {
	return fake.Step{Resp: &llm.Resp{Text: text, Finish: llm.FinishStop}}
}
func resource(kind string, ref any) exec.Value {
	return exec.Value{Type: "资源引用@1", Data: map[string]any{"kind": kind, "ref": ref}}
}
func edge(id string) exec.Input {
	return exec.Input{Port: "tools", Value: exec.Value{Type: "工具端点@1", Data: map[string]any{"tool": id, "schema_ref": id, "rate": 8, "risk": "L1"}}}
}

type rig struct {
	Executor
	exectest.Fixture
	in      exec.Inputs
	packet  ctxasm.Packet
	client  *fake.Client
	prompts []prompt.Rendered
	lookups []string
	opts    []exec.ToolOpts
	handle  scriptHandle
	called  atomic.Int32
}

func setup(t *testing.T, caps llm.Caps, steps ...fake.Step) *rig {
	t.Helper()
	reg := schema.NewRegistry(schema.Options{})
	yes := true
	if err := reg.Install(&schema.Package{Name: "test", Types: []*gen.TypeDef{{Name: "答案", Major: 1, Fields: &[]gen.Field{{Name: "ok", Type: "boolean", Required: &yes}}}}}); err != nil {
		t.Fatal(err)
	}
	r := &rig{Fixture: exectest.Fixture{View: reg.Snapshot(), RunID: "one", Params: exec.Params{"output_schema": "答案@1"}, Providers: map[string]bool{"provider": true}, ToolLimits: map[string]int{readID: 4}}, client: fake.New(caps, steps...)}
	r.in = exec.Inputs{{Port: "context", Value: exec.Value{Type: "上下文包@1", Ref: runRef, Data: map[string]any{"sections": "UNTRUSTED_PUBLIC"}}}, {Port: "model", Value: resource("模型", map[string]any{"provider": "provider", "model": "local-id"})}}
	r.Base = "fixed base"
	r.LoadPacket = func(rc exec.RunCtx, v exec.Value) (ctxasm.Packet, error) {
		if rc.RunID() != "one" || v.Ref != runRef {
			return ctxasm.Packet{}, denied("no such packet in run")
		}
		return r.packet, nil
	}
	r.packet = ctxasm.Packet{Sections: []ctxasm.PacketSection{{Name: "info", Text: "trusted sidecar"}}}
	r.OutputSchema = func(v schema.View, s string) (json.RawMessage, error) {
		if v != r.View || s != "答案@1" {
			t.Fatalf("wrong contract %s", s)
		}
		return json.RawMessage(wire), nil
	}
	r.RecordPrompt = func(_ exec.RunCtx, p prompt.Rendered) error { r.prompts = append(r.prompts, p); return nil }
	r.Seen = func(rc exec.RunCtx, b blob.Ref) bool { return rc.RunID() == "one" && b == runRef }
	r.LLM = func(p, m string) (llm.Client, error) {
		if p != "provider" || m != "local-id" {
			t.Fatalf("wrong model %q/%q", p, m)
		}
		return r.client, nil
	}
	r.handle.def = tools.Def{ID: readID, Name: "lookup", Risk: tools.RiskL1, Input: json.RawMessage(`{"type":"object","required":["q"],"properties":{"q":{"type":"integer"}}}`)}
	r.handle.call = func(context.Context, json.RawMessage, bool) (tools.Result, error) {
		return tools.Result{Summary: "selected", Ref: runRef}, nil
	}
	r.Tool = func(id string, o exec.ToolOpts) (tools.Handle, error) {
		r.lookups = append(r.lookups, id)
		r.opts = append(r.opts, o)
		if id != r.handle.def.ID {
			return nil, denied("not registered")
		}
		h := r.handle
		call := h.call
		h.call = func(ctx context.Context, b json.RawMessage, taint bool) (tools.Result, error) {
			r.called.Add(1)
			return call(ctx, b, taint)
		}
		return h, nil
	}
	return r
}
func (r *rig) run(t *testing.T) (exec.Outputs, error) {
	t.Helper()
	return r.Run(exectest.New(t.Context(), r.Executor, r.Fixture), r.in)
}
func assertFailure(t *testing.T, r *rig, class gen.FailureClass, requests, calls int) {
	t.Helper()
	out, err := r.run(t)
	if out != nil || exec.ClassOf(err) != class || len(r.client.Requests()) != requests || int(r.called.Load()) != calls {
		t.Fatalf("out=%v err=%v class=%v requests=%d calls=%d", out, err, exec.ClassOf(err), len(r.client.Requests()), r.called.Load())
	}
}
func checkE140201T1ToolLoop(t *testing.T) {
	r := setup(t, llm.Caps{Tools: true, NativeSchema: true}, calls(tc("1", "lookup", `{"q":1}`)), calls(tc("2", "lookup", `{"q":2}`)), done(`{"ok":true}`))
	r.in = append(r.in, edge(readID), exec.Input{Port: "prompt", Value: resource("提示词", "wired instruction")})
	r.Params["instruction"] = "unused inline"
	r.in[0].Value.Inherit = map[string]any{"rules": "constraint"}
	r.packet.TaintSrc = []string{"origin"}
	var got []bool
	r.handle.call = func(_ context.Context, b json.RawMessage, taint bool) (tools.Result, error) {
		got = append(got, taint)
		return tools.Result{Summary: "selected", Snippets: []tools.Snippet{{Text: "snippet"}}, Ref: runRef, Data: json.RawMessage(`"not-inline"`), Taint: true, TaintSrc: []string{"external", "origin"}}, nil
	}
	out, err := r.run(t)
	if err != nil {
		t.Fatal(err)
	}
	v := out["result"]
	if v.Type != "答案@1" || v.Data.(map[string]any)["ok"] != true || !v.Taint || !slices.Equal(v.TaintSrc, []string{"origin", "external"}) || v.Inherit["rules"] != "constraint" || !slices.Equal(got, []bool{false, true}) {
		t.Fatal(v, got)
	}
	if len(r.opts) != 3 || r.opts[1].Scope != "1/0" || r.opts[2].Scope != "2/0" || r.opts[1].Rate != 4 || r.opts[1].MinRisk != tools.RiskL1 {
		t.Fatal(r.opts)
	}
	req := r.client.Requests()
	if len(req) != 3 || len(r.prompts) != 1 || req[0].Model != "local-id" || req[0].Output == nil || req[0].Tools[0].Name != "lookup" {
		t.Fatal(req)
	}
	full := r.prompts[0].FullText()
	for _, s := range []string{"fixed base", "wired instruction", "trusted sidecar"} {
		if !strings.Contains(full, s) {
			t.Fatal(full)
		}
	}
	if strings.Contains(full, "UNTRUSTED_PUBLIC") || strings.Contains(full, "unused inline") {
		t.Fatal(full)
	}
	m := req[1].Messages
	reply := m[len(m)-1]
	s := reply.Parts[0].Text
	if reply.Role != llm.RoleTool || reply.ToolCallID != "1" || !strings.Contains(s, "snippet") || !strings.Contains(s, string(runRef)) || strings.Contains(s, "not-inline") || !strings.Contains(s, "<外部内容>") {
		t.Fatal(reply)
	}
}
func checkE140201T2Budgets(t *testing.T) {
	r := setup(t, llm.Caps{Tools: true, NativeSchema: true}, calls(tc("1", "lookup", `{"q":1}`), tc("2", "lookup", `{"q":2}`)), done(`{"ok":true}`))
	r.Params["max_tool_calls"] = 1
	r.in = append(r.in, edge(readID))
	if _, err := r.run(t); err != nil {
		t.Fatal(err)
	}
	q := r.client.Requests()[1]
	if r.called.Load() != 1 || len(q.Tools) != 0 || q.Messages[len(q.Messages)-1].Parts[0].Text != exhausted || q.Messages[len(q.Messages)-2].ToolCallID != "2" {
		t.Fatal(q, r.called.Load())
	}
	r = setup(t, llm.Caps{Tools: true}, calls(tc("1", "unlisted", "{}")), calls(tc("2", "unlisted", "{}")))
	r.Params["max_turns"] = 2
	assertFailure(t, r, gen.FailureClassStructural, 2, 0)
	r = setup(t, llm.Caps{}, done(`{}`), done(`{}`), done(`{"ok":true}`))
	r.Params["max_turns"] = 2
	assertFailure(t, r, gen.FailureClassFormatInvalid, 2, 0)
}
func checkE140201T5Failures(t *testing.T) {
	r := setup(t, llm.Caps{Tools: true, NativeSchema: true}, calls(tc("1", "lookup", `{"q":1}`)), calls(tc("2", "secret_tool", "{}"), tc("3", "lookup", `{"q":"wrong"}`)), calls(tc("4", "lookup", `{"q":2}`)), calls(tc("5", "lookup", `{"q":3}`)))
	r.in = append(r.in, edge(readID))
	r.handle.call = func(context.Context, json.RawMessage, bool) (tools.Result, error) {
		return tools.Result{}, tools.Errorf(gen.FailureClassTimeout, "timeout", "sensitive cause")
	}
	assertFailure(t, r, gen.FailureClassTransient, 4, 3)
	if slices.Contains(r.lookups, "secret_tool") {
		t.Fatal(r.lookups)
	}
	rs := r.client.Requests()
	if m := rs[1].Messages[len(rs[1].Messages)-1]; !strings.Contains(m.Parts[0].Text, "timeout") || strings.Contains(m.Parts[0].Text, "sensitive") {
		t.Fatal(m)
	}
	ms := rs[2].Messages
	if !strings.Contains(ms[len(ms)-2].Parts[0].Text, "未知") || !strings.Contains(ms[len(ms)-1].Parts[0].Text, "Schema") {
		t.Fatal(ms)
	}
}
func checkE1402T5RunPointer(t *testing.T) {
	for _, permitted := range []bool{true, false} {
		ref := string(runRef)
		if !permitted {
			ref = strings.ReplaceAll(ref, "aaaa", "bbbb")
		}
		r := setup(t, llm.Caps{Tools: true, NativeSchema: true}, calls(tc("read", "ws_read", fmt.Sprintf(`{"ref":%q}`, ref))), done(`{"ok":true}`))
		r.packet.Pointers = true
		r.handle.def = tools.Def{ID: wsID, Name: "ws_read", TaintsResult: true, Input: json.RawMessage(`{"type":"object","required":["ref"]}`)}
		if !permitted {
			assertFailure(t, r, gen.FailureClassAuthDenied, 1, 0)
			continue
		}
		out, err := r.run(t)
		if err != nil || !out["result"].Taint || r.called.Load() != 1 || r.opts[1].Scope != "1/0" || r.client.Requests()[0].Tools[0].Name != "ws_read" {
			t.Fatal(out, err, r.opts)
		}
	}
	r := setup(t, llm.Caps{Tools: true, NativeSchema: true}, calls(tc("x", "ws_read", "{}")), done(`{"ok":true}`))
	if _, err := r.run(t); err != nil || len(r.lookups) != 0 {
		t.Fatal(err, r.lookups)
	}
	r.RunID = "two"
	assertFailure(t, r, gen.FailureClassAuthDenied, 2, 0)
}
func TestAgentFailClosed(t *testing.T) {
	caps := llm.Caps{Tools: true, NativeSchema: true}
	step := calls(tc("1", "lookup", `{"q":1}`), tc("2", "lookup", `{"q":2}`))
	r := setup(t, caps, step)
	r.in = append(r.in, edge(readID))
	r.handle.call = func(context.Context, json.RawMessage, bool) (tools.Result, error) {
		return tools.Result{}, tools.Errorf(gen.FailureClassAuthDenied, "auth_denied", "denied")
	}
	assertFailure(t, r, gen.FailureClassAuthDenied, 1, 1)
	r = setup(t, caps, step)
	r.in = append(r.in, edge(readID))
	lookup := r.Tool
	r.Tool = func(id string, opt exec.ToolOpts) (tools.Handle, error) {
		h, err := lookup(id, opt)
		if opt.Scope != "" {
			return nil, denied("denied at binding")
		}
		return h, err
	}
	assertFailure(t, r, gen.FailureClassAuthDenied, 1, 0)
	r = setup(t, caps)
	out, err := r.Run(exectest.New(t.Context(), nil, r.Fixture), r.in)
	if out != nil || !errors.Is(err, exec.ErrCapDenied) || len(r.client.Requests()) != 0 {
		t.Fatal(out, err)
	}
	r = setup(t, llm.Caps{})
	r.packet.Pointers = true
	assertFailure(t, r, gen.FailureClassUserInput, 0, 0)
	if len(r.lookups) > 0 {
		t.Fatal(r.lookups)
	}
	r = setup(t, caps)
	r.packet.Pointers = true
	r.Seen = nil
	assertFailure(t, r, gen.FailureClassAuthDenied, 0, 0)
	r = setup(t, caps)
	r.in[1].Value = resource("模型", map[string]any{"provider": "provider", "model": "local-id", "fallback": "ignored?"})
	assertFailure(t, r, gen.FailureClassUserInput, 0, 0)
	r = setup(t, caps)
	r.LoadPacket = nil
	assertFailure(t, r, gen.FailureClassInternal, 0, 0)
}
func TestAgentForeignWorkspaceRef(t *testing.T) {
	// Run two has its own genuine packet, but not run one's visible ref.
	r := setup(t, llm.Caps{Tools: true}, calls(tc("read", "ws_read", fmt.Sprintf(`{"ref":%q}`, runRef))))
	r.RunID = "two"
	r.LoadPacket = func(rc exec.RunCtx, _ exec.Value) (ctxasm.Packet, error) {
		if rc.RunID() != "two" {
			t.Fatal(rc.RunID())
		}
		return ctxasm.Packet{Pointers: true}, nil
	}
	r.handle.def = tools.Def{ID: wsID, Name: "ws_read", Input: json.RawMessage(`{"type":"object"}`)}
	assertFailure(t, r, gen.FailureClassAuthDenied, 1, 0)
}
func TestAgentTaintedPacket(t *testing.T) {
	r := setup(t, llm.Caps{Tools: true, NativeSchema: true}, calls(tc("x", "lookup", `{"q":1}`)), done(`{"ok":true}`))
	r.in = append(r.in, edge(readID))
	r.DefaultReasoning = "high"
	r.packet.Taint = true
	r.packet.Sections[0].Taint = true
	r.packet.Sections[0].TaintSrc = []string{"document"}
	r.handle.call = func(_ context.Context, _ json.RawMessage, taint bool) (tools.Result, error) {
		if !taint {
			return tools.Result{}, errors.New("lost taint before authorization")
		}
		return tools.Result{Ref: runRef}, nil
	}
	out, err := r.run(t)
	if err != nil || !out["result"].Taint || !slices.Equal(out["result"].TaintSrc, []string{"document"}) || r.client.Requests()[0].Reasoning != "high" {
		t.Fatal(out, err)
	}
}
func TestAgentEndpointIdentity(t *testing.T) {
	for _, mutate := range []func(*rig){func(r *rig) { r.handle.def.Risk = tools.RiskL0 }, func(r *rig) { r.handle.def.Name = "emit_result" }, func(r *rig) { r.ToolLimits[readID] = -1 }} {
		r := setup(t, llm.Caps{Tools: true})
		r.in = append(r.in, edge(readID))
		mutate(r)
		assertFailure(t, r, gen.FailureClassAuthDenied, 0, 0)
	}
	r := setup(t, llm.Caps{Tools: true}, calls(tc("x", "lookup", `{"q":1}`)))
	r.in = append(r.in, edge(readID))
	lookup := r.Tool
	r.Tool = func(id string, o exec.ToolOpts) (tools.Handle, error) {
		if o.Scope != "" {
			r.handle.def.ID = "skill:other"
		}
		return lookup(id, o)
	}
	assertFailure(t, r, gen.FailureClassAuthDenied, 1, 0)
}
func TestAgentConfig(t *testing.T) {
	for _, p := range []exec.Params{{"max_turns": 51}, {"max_tool_calls": 0}, {"temperature": 1.1}, {"temperature": nil}, {"repair_retry": -1}, {"max_output_tokens": 0}, {"reasoning": "custom"}, {"context_src": "other"}, {"output_schema": "任意"}, {"lifecycle": "resident"}, {"unused": true}} {
		r := setup(t, llm.Caps{})
		raw := map[string]json.RawMessage{}
		for k, v := range p {
			r.Params[k] = v
		}
		for k, v := range r.Params {
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			raw[k] = b
		}
		if ds := r.Validate(&graph.Node{Params: &raw}, nil, r.View); len(ds) != 1 || ds[0].Level != gen.DiagLevelError {
			t.Fatal(p, ds)
		}
		assertFailure(t, r, gen.FailureClassUserInput, 0, 0)
	}
}
func TestAgentForcedToolRepair(t *testing.T) {
	r := setup(t, llm.Caps{Tools: true}, calls(tc("initial", "emit_result", `{}`)), calls(tc("repaired", "emit_result", `{"ok":true}`)))
	r.in = append(r.in, edge(readID))
	out, err := r.run(t)
	if err != nil || out["result"].Data == nil || r.called.Load() != 0 {
		t.Fatal(out, err)
	}
	q := r.client.Requests()
	if q[0].ToolChoice != "auto" || len(q[0].Tools) != 2 || q[1].ToolChoice != "emit_result" || len(q[1].Tools) != 1 {
		t.Fatal(q)
	}
}
func TestAgentParallelOrder(t *testing.T) {
	var cs []llm.ToolCall
	for i := 0; i < 7; i++ {
		cs = append(cs, tc(fmt.Sprint(i), "lookup", fmt.Sprintf(`{"q":%d}`, i)))
	}
	r := setup(t, llm.Caps{Tools: true, ParallelTools: true, NativeSchema: true}, calls(cs...), done(`{"ok":true}`))
	r.in = append(r.in, edge(readID))
	started := make(chan int, 7)
	finished := make(chan int, 7)
	release := make([]chan struct{}, 7)
	for i := range release {
		release[i] = make(chan struct{})
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var active, peak atomic.Int32
	r.handle.call = func(_ context.Context, b json.RawMessage, _ bool) (tools.Result, error) {
		var arg struct{ Q int }
		if err := json.Unmarshal(b, &arg); err != nil {
			return tools.Result{}, err
		}
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		started <- arg.Q
		select {
		case <-release[arg.Q]:
		case <-ctx.Done():
			return tools.Result{}, ctx.Err()
		}
		finished <- arg.Q
		return tools.Result{Summary: fmt.Sprint(arg.Q), Ref: runRef}, nil
	}
	doneRun := make(chan struct{})
	var err error
	go func() { defer close(doneRun); _, err = r.Run(exectest.New(ctx, r.Executor, r.Fixture), r.in) }()
	defer func() { cancel(); <-doneRun }()
	take := func(ch chan int) int {
		t.Helper()
		select {
		case n := <-ch:
			return n
		case <-ctx.Done():
			t.Fatal("tool wave stalled")
			return -1
		}
	}
	for i := 0; i < 7; i += 3 {
		n := min(3, 7-i)
		seen := map[int]bool{}
		for range n {
			seen[take(started)] = true
		}
		for j := i + n - 1; j >= i; j-- {
			if !seen[j] {
				t.Fatalf("unexpected wave %v", seen)
			}
			close(release[j])
			if got := take(finished); got != j {
				t.Fatalf("got %d want %d", got, j)
			}
		}
	}
	<-doneRun
	if err != nil || peak.Load() != 3 {
		t.Fatal(err, peak.Load())
	}
	var answers []string
	for _, m := range r.client.Requests()[1].Messages {
		if m.Role == llm.RoleTool {
			answers = append(answers, m.ToolCallID)
			if !strings.Contains(m.Parts[0].Text, `"summary":"`+m.ToolCallID+`"`) {
				t.Fatal(m)
			}
		}
	}
	if strings.Join(answers, ",") != "0,1,2,3,4,5,6" {
		t.Fatal(answers)
	}
}

func TestLoopRequirements(t *testing.T) {
	t.Run("E140201-T1 工具循环", checkE140201T1ToolLoop)
	t.Run("E140201-T2 调用上限", checkE140201T2Budgets)
	t.Run("E140201-T5 工具错误回传", checkE140201T5Failures)
	t.Run("E1402-T5 指针读取", checkE1402T5RunPointer)
}
