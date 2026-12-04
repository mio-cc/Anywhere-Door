package tool_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/exectest"
	"github.com/mio-cc/anywhere-door/engine/exec/tool"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
)

const reader = "skill:reader"
const inputSchema = `{"type":"object","properties":{"rowCount":{"type":"integer"},"request":{"type":"boolean"}}}`

var executor = tool.Executor{}

type handle struct {
	def   tools.Def
	calls int
	args  json.RawMessage
	taint bool
	reply tools.Result
	err   error
}

func (h *handle) Def() tools.Def { return h.def }
func (h *handle) Call(_ context.Context, b json.RawMessage, t bool) (tools.Result, error) {
	h.calls++
	h.args = slices.Clone(b)
	h.taint = t
	return h.reply, h.err
}

type permit struct {
	*handle
	stamp  string
	allow  bool
	checks int
	args   string
	taint  bool
}

func (h *permit) AuthorizeReuse(_ context.Context, b json.RawMessage, taint bool) (string, bool) {
	h.checks++
	h.args = string(b)
	h.taint = taint
	return h.stamp, h.allow
}
func newHandle(id string, r tools.Risk) *handle {
	return &handle{def: tools.Def{ID: id, Risk: r, Input: json.RawMessage(inputSchema)}, reply: tools.Result{Ref: "ws://original", Data: json.RawMessage(`true`)}}
}

type rig struct {
	exectest.Fixture
	registered map[string]tools.Handle
	lookups    []string
	opts       []exec.ToolOpts
}

func setup(h tools.Handle) *rig {
	r := &rig{registered: map[string]tools.Handle{h.Def().ID: h}, Fixture: exectest.Fixture{RunID: "run-a", Loc: gen.Loc{NodeID: "node-a", Path: "root"}, Params: exec.Params{"tool": h.Def().ID}, Wired: map[string]bool{"result": true}, ToolLimits: map[string]int{}}}
	r.Tool = func(id string, o exec.ToolOpts) (tools.Handle, error) {
		r.lookups = append(r.lookups, id)
		r.opts = append(r.opts, o)
		h, ok := r.registered[id]
		if !ok {
			return nil, tools.Errorf(gen.FailureClassUserInput, "tool_missing", "工具未注册")
		}
		return h, nil
	}
	return r
}
func (r *rig) ctx() exec.RunCtx { return exectest.New(context.Background(), &executor, r.Fixture) }
func typeView(t *testing.T) schema.View {
	t.Helper()
	reg := schema.NewRegistry(schema.Options{})
	integer := "integer"
	yes := true
	if err := reg.Install(&schema.Package{Name: "test", Types: []*gen.TypeDef{{Name: "计数", Major: 1, Scalar: &integer}, {Name: "报告", Major: 1, Fields: &[]gen.Field{{Name: "rules", Type: "string", Required: &yes, Inherit: &yes}}}}}); err != nil {
		t.Fatal(err)
	}
	return reg.Snapshot()
}
func checkErr(t *testing.T, e error, want gen.FailureClass) {
	t.Helper()
	if exec.ClassOf(e) != want {
		t.Fatalf("class=%q, want %q; err=%v", exec.ClassOf(e), want, e)
	}
}

// E1404-T1: inspect both the request to the run and the exported descriptor.
func checkEndpoint(t *testing.T) {
	if executor.Kind() != string(gen.NodeTypeTool) || executor.Caps() != (exec.Caps{Tools: true}) {
		t.Fatal("incorrect registration contract")
	}
	for _, tc := range []struct {
		name                   string
		declared, floor        tools.Risk
		nodeRate, global, want int
	}{{"no downgrade", tools.RiskL2, tools.RiskL0, 120, 4, 4}, {"raised floor", tools.RiskL0, tools.RiskL3, 3, 50, 3}, {"no global cap", tools.RiskL1, tools.RiskL1, 7, 0, 7}} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHandle(reader, tc.declared)
			r := setup(h)
			r.Wired = map[string]bool{"endpoint": true}
			r.Params["risk"] = tc.floor.String()
			r.Params["rate"] = float64(tc.nodeRate)
			r.Params["args"] = map[string]any{"x": "{{inputs.request.absent}}"}
			r.ToolLimits[reader] = tc.global
			get := r.Tool
			r.Tool = func(id string, o exec.ToolOpts) (tools.Handle, error) {
				h, err := get(id, o)
				if err != nil {
					return nil, err
				}
				bound := *h.(*handle)
				bound.def.Risk = max(bound.def.Risk, o.MinRisk)
				return &endpointOnly{Handle: &bound, t: t}, nil
			}
			out, err := executor.Run(r.ctx(), nil)
			want := exec.Value{Type: "工具端点@1", Data: map[string]any{"tool": reader, "schema_ref": reader, "risk": max(tc.declared, tc.floor).String(), "rate": tc.want}}
			if err != nil || !reflect.DeepEqual(out, exec.Outputs{"endpoint": want}) {
				t.Fatalf("out=%#v err=%v", out, err)
			}
			if !reflect.DeepEqual(r.opts, []exec.ToolOpts{{MinRisk: tc.floor, Rate: tc.want, Trim: tools.TrimOpts{Mode: tools.TrimRelevant}}}) {
				t.Fatalf("opts=%+v", r.opts)
			}
		})
	}
}

type endpointOnly struct {
	tools.Handle
	t *testing.T
}

func (h *endpointOnly) Call(context.Context, json.RawMessage, bool) (tools.Result, error) {
	h.t.Fatal("endpoint called the tool")
	return tools.Result{}, nil
}

// E1404-T2/T5: feed frozen input order, not schema order. Do not interpret data as templates.
func checkWiringAndDirectCall(t *testing.T) {
	v := typeView(t)
	for _, both := range []bool{false, true} {
		h := newHandle(reader, tools.RiskL2)
		r := setup(h)
		r.View = v
		r.Wired["endpoint"] = both
		r.Params["trim"] = "head"
		r.Params["risk"] = "L2"
		r.ToolLimits[reader] = 6
		r.Params["result_type"] = "列表[计数@1]"
		inline := map[string]any{"rowCount": 4, "request": "{{inputs.request.enabled}}", "nested": []any{map[string]any{"q": "{{inputs.request.verbatim}}", "text": "n={{inputs.request.n}}"}}}
		r.Params["args"] = inline
		h.reply = tools.Result{Data: json.RawMessage(`[3,7]`), Ref: "ws://result", Taint: true, TaintSrc: []string{"wire", "tool"}}
		in := exec.Inputs{{Port: "request", Value: exec.Value{Type: "报告@1", Data: map[string]any{"enabled": false, "n": 3, "verbatim": "{{inputs.request.secret}}", "rules": "first"}, Taint: true, TaintSrc: []string{"req"}}}, {Port: "row_count", Value: exec.Value{Data: json.Number("9007199254740993"), TaintSrc: []string{"wire"}, Inherit: map[string]any{"rules": "second"}}}}
		out, err := executor.Run(r.ctx(), in)
		if err != nil {
			t.Fatal(err)
		}
		wantArgs := `{"nested":[{"q":"{{inputs.request.secret}}","text":"n=3"}],"request":false,"rowCount":9007199254740993}`
		if string(h.args) != wantArgs || !h.taint || h.calls != 1 {
			t.Fatalf("args=%s taint=%t calls=%d", h.args, h.taint, h.calls)
		}
		_, ep := out["endpoint"]
		if ep != both || len(out) != 1+btoi(both) {
			t.Fatal(out)
		}
		if both && out["endpoint"].Data.(map[string]any)["rate"] != 6 {
			t.Fatal(out)
		}
		want := exec.Value{Type: "列表[计数@1]", Data: []any{json.Number("3"), json.Number("7")}, Ref: "ws://result", Taint: true, TaintSrc: []string{"req", "wire", "tool"}, Inherit: map[string]any{"rules": []any{"first", "second"}}}
		if !reflect.DeepEqual(out["result"], want) {
			t.Fatalf("result=%#v", out["result"])
		}
		if !reflect.DeepEqual(r.opts, []exec.ToolOpts{{MinRisk: tools.RiskL2, Rate: 6, Trim: tools.TrimOpts{Mode: tools.TrimHead}}}) {
			t.Fatal(r.opts)
		}
		// Disconnect the override; the original inline integer must still be available.
		if _, err := executor.Run(r.ctx(), in[:1]); err != nil || h.calls != 2 || !strings.HasSuffix(string(h.args), `"rowCount":4}`) || inline["request"] != "{{inputs.request.enabled}}" {
			t.Fatalf("restored=%s, err=%v", h.args, err)
		}
	}
	h := newHandle(reader, tools.RiskL0)
	r := setup(h)
	r.Wired = nil
	out, err := executor.Run(r.ctx(), nil)
	if err != nil || len(out) != 0 || len(r.lookups) != 0 || h.calls != 0 {
		t.Fatalf("unwired: %v %v", out, err)
	}
}
func btoi(v bool) int {
	if v {
		return 1
	}
	return 0
}
func checkOnlyParticipatingInputs(t *testing.T) {
	h := newHandle(reader, tools.RiskL0)
	r := setup(h)
	r.Params["args"] = map[string]any{"request": "{{inputs.request.missing}}"}
	in := exec.Inputs{{Port: "request", Value: exec.Value{Taint: true, TaintSrc: []string{"unused"}}}, {Port: "request_2", Value: exec.Value{Data: nil}}}
	// K282/R8：原 boolean/null 成功预期违反 C.03.02-R8；保留同一反例并收紧。
	out, err := executor.Run(r.ctx(), in)
	checkErr(t, err, gen.FailureClassUserInput)
	if out != nil || h.calls != 0 {
		t.Fatalf("non-nullable input reached tool: out=%v calls=%d", out, h.calls)
	}
	// 合法 false 继续承担原全部覆盖/污染断言，不能改宽共享 inputSchema。
	in[1].Value.Data = false
	out, err = executor.Run(r.ctx(), in)
	if err != nil || h.calls != 1 || h.taint || string(h.args) != `{"request":false}` || out["result"].Taint || len(out["result"].TaintSrc) != 0 {
		t.Fatalf("args=%s out=%v err=%v calls=%d", h.args, out, err, h.calls)
	}
	in[1].Value.Taint = true
	out, err = executor.Run(r.ctx(), in)
	if err != nil || h.calls != 2 || !h.taint || !out["result"].Taint {
		t.Fatalf("input taint lost: %v %v", out, err)
	}
	in[1].Value.Taint = false
	h.reply.Taint = true
	out, err = executor.Run(r.ctx(), in)
	if err != nil || h.calls != 3 || h.taint || !out["result"].Taint {
		t.Fatalf("tool taint lost: %v %v", out, err)
	}
}

// E1404-T3: a bound handle by itself is not authorization to reuse its output.
func checkCacheKey(t *testing.T) {
	h := &permit{handle: newHandle(reader, tools.RiskL0), allow: true, stamp: "visible-set-A"}
	r := setup(h)
	r.Params["args"] = map[string]any{"request": "{{inputs.request.flag}}", "rowCount": 9}
	in := exec.Inputs{{Port: "request", Value: exec.Value{Data: map[string]any{"flag": true}, Taint: true}}}
	key := func() string {
		t.Helper()
		k, ok := executor.CacheKey(r.ctx(), in)
		if !ok || k == "" {
			t.Fatal("expected cache key")
		}
		return k
	}
	bypass := func() {
		t.Helper()
		if k, ok := executor.CacheKey(r.ctx(), in); ok || k != "" {
			t.Fatalf("unexpected reuse %q", k)
		}
	}
	base := key()
	if h.args != `{"request":true,"rowCount":9}` || !h.taint {
		t.Fatalf("reuse authorized wrong call: %s %t", h.args, h.taint)
	}
	r.Params["args"] = map[string]any{"rowCount": 9, "request": "{{inputs.request.flag}}"}
	if key() != base {
		t.Fatal("equivalent JSON differs")
	}
	changes := []struct {
		name    string
		on, off func()
	}{
		{"final args", func() { in[0].Value.Data.(map[string]any)["flag"] = false }, func() { in[0].Value.Data.(map[string]any)["flag"] = true }},
		{"tool", func() { h.def.ID = "skill:other"; r.registered[h.def.ID] = h; r.Params["tool"] = h.def.ID }, func() { h.def.ID = reader; r.Params["tool"] = reader }},
		{"both ports", func() { r.Wired["endpoint"] = true }, func() { delete(r.Wired, "endpoint") }},
		{"trim", func() { r.Params["trim"] = "none" }, func() { delete(r.Params, "trim") }},
		{"effective rate", func() { r.ToolLimits[reader] = 3 }, func() { delete(r.ToolLimits, reader) }},
		{"result type", func() { r.Params["result_type"] = "列表[任意]" }, func() { delete(r.Params, "result_type") }},
		{"run", func() { r.RunID = "run-b" }, func() { r.RunID = "run-a" }},
		{"actor", func() { r.Loc.NodeID = "node-b" }, func() { r.Loc.NodeID = "node-a" }},
		{"visibility epoch", func() { h.stamp = "visible-set-B" }, func() { h.stamp = "visible-set-A" }},
	}
	for _, c := range changes {
		t.Run(c.name, func(t *testing.T) {
			c.on()
			defer c.off()
			if key() == base {
				t.Fatal("unsafe shared key")
			}
		})
	}
	for _, risk := range []tools.Risk{tools.RiskL1, tools.RiskL2, tools.RiskL3} {
		h.def.Risk = risk
		n := h.checks
		bypass()
		if h.checks != n {
			t.Fatal("queried reuse for side-effecting tool")
		}
	}
	h.def.Risk = tools.RiskL0
	r.Params["risk"] = "L2"
	bypass()
	delete(r.Params, "risk")
	h.allow = false
	bypass()
	h.allow = true
	h.stamp = ""
	bypass()
	h.stamp = "ok"
	r.Wired["result"] = false
	r.Wired["endpoint"] = true
	bypass()
	r.Wired["result"] = true
	r.registered[reader] = h.handle
	bypass()
	if h.calls != 0 {
		t.Fatal("cache check executed the tool")
	}
}

// E1404-T4: auth decisions and retries belong to the handle, never the node.
func checkDenied(t *testing.T) {
	for _, decision := range []string{"deny", "ask", "propose"} {
		t.Run(decision, func(t *testing.T) {
			h := newHandle(reader, tools.RiskL2)
			r := setup(h)
			r.Wired["endpoint"] = true
			h.err = tools.Errorf(gen.FailureClassAuthDenied, "auth_denied", "%s", decision)
			out, err := executor.Run(r.ctx(), nil)
			checkErr(t, err, gen.FailureClassAuthDenied)
			if !errors.Is(err, h.err) || out != nil || h.calls != 1 {
				t.Fatalf("out=%v err=%v calls=%d", out, err, h.calls)
			}
		})
	}
	h := newHandle(reader, tools.RiskL0)
	r := setup(h)
	ctx := exec.Bind(r.ctx(), nil)
	out, err := executor.Run(ctx, nil)
	checkErr(t, err, gen.FailureClassAuthDenied)
	if !errors.Is(err, exec.ErrCapDenied) || out != nil || len(r.lookups) != 0 || h.calls != 0 {
		t.Fatal("capability gate bypassed")
	}
	r.Tool = func(string, exec.ToolOpts) (tools.Handle, error) {
		return nil, exec.Fail(gen.FailureClassAuthDenied, exec.ErrCapDenied)
	}
	out, err = executor.Run(r.ctx(), nil)
	checkErr(t, err, gen.FailureClassAuthDenied)
	if !errors.Is(err, exec.ErrCapDenied) || out != nil || h.calls != 0 {
		t.Fatal("run gate bypassed")
	}
}
func TestInvalidGlobalRateFailsClosed(t *testing.T) {
	h := newHandle(reader, tools.RiskL0)
	r := setup(h)
	r.ToolLimits[reader] = -1
	out, err := executor.Run(r.ctx(), nil)
	checkErr(t, err, gen.FailureClassAuthDenied)
	if out != nil || len(r.lookups) != 0 || h.calls != 0 {
		t.Fatal("invalid limit became unlimited")
	}
}

func TestExactNumbersDoNotCollide(t *testing.T) {
	h := &permit{handle: newHandle(reader, tools.RiskL0), allow: true, stamp: "same"}
	r := setup(h)
	in := exec.Inputs{{Port: "row_count", Value: exec.Value{Data: json.Number("9007199254740992"), Inherit: map[string]any{"bound": json.Number("9007199254740992")}}}}
	key := func() string {
		t.Helper()
		k, ok := executor.CacheKey(r.ctx(), in)
		if !ok {
			t.Fatal("expected key")
		}
		return k
	}
	a := key()
	in[0].Value.Data = json.Number("9007199254740993")
	b := key()
	if a == b {
		t.Fatal("arguments rounded in cache key")
	}
	in[0].Value.Inherit["bound"] = json.Number("9007199254740993")
	if key() == b {
		t.Fatal("inherited limit rounded in cache key")
	}
}

func TestUntrustworthyHandle(t *testing.T) {
	for _, mode := range []string{"too low", "wrong tool", "invalid risk"} {
		for _, port := range []string{"endpoint", "result"} {
			h := newHandle(reader, tools.RiskL0)
			r := setup(h)
			r.Wired = map[string]bool{port: true}
			switch mode {
			case "too low":
				r.Params["risk"] = "L3"
			case "wrong tool":
				h.def.ID = "skill:other"
			case "invalid risk":
				h.def.Risk = 8
			}
			out, err := executor.Run(r.ctx(), nil)
			checkErr(t, err, gen.FailureClassAuthDenied)
			if out != nil || h.calls != 0 {
				t.Fatalf("%s/%s: %v", mode, port, out)
			}
		}
	}
}

// E1404-T6: a registered ws_read is not a fallback for the default search tool.
func checkDefaultToolMissing(t *testing.T) {
	h := newHandle("builtin:ws_read", tools.RiskL0)
	r := setup(h)
	delete(r.Params, "tool")
	for _, p := range []string{"result", "endpoint"} {
		r.Wired = map[string]bool{p: true}
		out, err := executor.Run(r.ctx(), nil)
		checkErr(t, err, gen.FailureClassUserInput)
		if out != nil || !strings.Contains(err.Error(), "builtin:search") {
			t.Fatalf("out=%v err=%v", out, err)
		}
	}
	if h.calls != 0 || !reflect.DeepEqual(r.lookups, []string{"builtin:search", "builtin:search"}) {
		t.Fatal(r.lookups)
	}
	r.Params["tool"] = "builtin:ws_read"
	r.Wired = map[string]bool{"result": true}
	if _, err := executor.Run(r.ctx(), nil); err != nil || h.calls != 1 {
		t.Fatal(err)
	}
}

func TestResultConversion(t *testing.T) {
	v := typeView(t)
	for _, tc := range []struct {
		typ, data string
		valid     bool
	}{{"报告@1", `{"rules":"stay"}`, true}, {"报告@1", `{}`, false}, {"计数@1", `"12"`, false}, {"列表[计数@1]", `[1,2.1]`, false}, {"列表[计数@1]", `null`, false}, {"任意", `null`, true}, {"任意", `1 2`, false}} {
		t.Run(tc.typ+tc.data, func(t *testing.T) {
			h := newHandle(reader, tools.RiskL0)
			r := setup(h)
			r.View = v
			r.Params["result_type"] = tc.typ
			h.reply.Data = json.RawMessage(tc.data)
			out, err := executor.Run(r.ctx(), nil)
			if tc.valid {
				if err != nil || out["result"].Type != tc.typ {
					t.Fatal(out, err)
				}
				if tc.data == "null" && out["result"].Data != nil {
					t.Fatal("lost null")
				}
			} else {
				checkErr(t, err, gen.FailureClassFormatInvalid)
				if out != nil {
					t.Fatal(out)
				}
			}
		})
	}
	h := newHandle(reader, tools.RiskL0)
	r := setup(h)
	h.reply = tools.Result{Ref: "ws://raw", Summary: "intro", Snippets: []tools.Snippet{{Text: "selected"}, {Text: "passages"}}}
	out, err := executor.Run(r.ctx(), nil)
	if err != nil || out["result"].Data != "selected\npassages" || out["result"].Ref != "ws://raw" {
		t.Fatal(out, err)
	}
	h.reply.Ref = ""
	if out, err = executor.Run(r.ctx(), nil); err == nil || out != nil {
		t.Fatal("accepted missing original pointer")
	}
}
func TestInvalidParameters(t *testing.T) {
	for _, tc := range []struct {
		k string
		v any
	}{{"risk", "L-1"}, {"rate", 0}, {"rate", 121}, {"rate", 1.9}, {"rate", "2"}, {"trim", "weaker"}, {"keep_pointer", false}, {"args", []any{}}, {"result_type", "$T"}, {"result_type", "unknown@1"}, {"tool", false}} {
		h := newHandle(reader, tools.RiskL0)
		r := setup(h)
		r.Params[tc.k] = tc.v
		out, err := executor.Run(r.ctx(), nil)
		checkErr(t, err, gen.FailureClassUserInput)
		if out != nil || len(r.lookups) != 0 {
			t.Fatalf("%s did not fail closed", tc.k)
		}
		raw, err := json.Marshal(tc.v)
		if err != nil {
			t.Fatal(err)
		}
		n := &graph.Node{Node: gen.Node{ID: "bad", Params: &map[string]json.RawMessage{tc.k: raw}}}
		ds := executor.Validate(n, nil, nil)
		if len(ds) != 1 || ds[0].Level != gen.DiagLevelError || ds[0].Node == nil || *ds[0].Node != "bad" {
			t.Fatalf("%s: %#v", tc.k, ds)
		}
	}
	if ds := executor.Validate(&graph.Node{}, nil, nil); len(ds) != 0 {
		t.Fatal(ds)
	}
}
func TestInvalidArgumentsNeverCall(t *testing.T) {
	for _, tc := range []struct {
		args string
		in   exec.Inputs
	}{{"{{inputs.request.missing}}", exec.Inputs{{Port: "request", Value: exec.Value{Data: map[string]any{}}}}}, {"{{inputs.request.x}}", nil}, {"{{inputs.request.x", nil}, {"ok", exec.Inputs{{Port: "row_count"}, {Port: "row_count"}}}, {"ok", exec.Inputs{{Port: "wrong"}}}} {
		h := newHandle(reader, tools.RiskL0)
		r := setup(h)
		r.Params["args"] = map[string]any{"request": tc.args}
		out, err := executor.Run(r.ctx(), tc.in)
		checkErr(t, err, gen.FailureClassUserInput)
		if out != nil || h.calls != 0 {
			t.Fatalf("args=%q out=%v", tc.args, out)
		}
	}
}

func TestLeaf(t *testing.T) {
	t.Run("E1404-T1 Endpoint", checkEndpoint)
	t.Run("E1404-T2 WiringAndDirectCall", checkWiringAndDirectCall)
	t.Run("E1404-T5 OnlyParticipatingInputs", checkOnlyParticipatingInputs)
	t.Run("E1404-T3 CacheKey", checkCacheKey)
	t.Run("E1404-T4 Denied", checkDenied)
	t.Run("E1404-T6 DefaultToolMissing", checkDefaultToolMissing)
}

// K282 的输入验证发生在实际调用和复用授权之前。
func assertToolArgs(t *testing.T, raw string, args map[string]any, in exec.Inputs, valid bool) *handle {
	t.Helper()
	h := newHandle(reader, tools.RiskL0)
	h.def.Input = json.RawMessage(raw)
	r := setup(h)
	if args != nil {
		r.Params["args"] = args
	}
	before, marshalErr := json.Marshal([]any{args, in})
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	out, err := executor.Run(r.ctx(), in)
	after, marshalErr := json.Marshal([]any{args, in})
	if marshalErr != nil || string(before) != string(after) {
		t.Fatal("校验改变了原始输入", marshalErr)
	}
	if valid {
		if err != nil || h.calls != 1 || len(out) != 1 {
			t.Fatalf("合法输入被拒：out=%v err=%v calls=%d", out, err, h.calls)
		}
	} else {
		checkErr(t, err, gen.FailureClassUserInput)
		if out != nil || h.calls != 0 {
			t.Fatalf("非法输入触达工具：out=%v calls=%d", out, h.calls)
		}
	}
	return h
}

func TestToolFinalSchema(t *testing.T) {
	t.Run("E1404-T7 最终参数原始schema校验", func(t *testing.T) {
		for _, tc := range []struct {
			name, property string
			good, bad      any
		}{
			{"integer-string", `{"type":"integer","minimum":1}`, 2, "2"},
			{"integer-null", `{"type":"integer","minimum":1}`, 2, nil},
			{"integer-minimum", `{"type":"integer","minimum":1}`, 2, -1},
			{"integer-fraction", `{"type":"integer","minimum":1}`, 2, 1.5},
			{"maximum", `{"type":"number","maximum":3}`, 2, 4},
			{"multipleOf", `{"type":"number","multipleOf":0.5}`, 1.5, 1.1},
			{"enum", `{"enum":["good","other"]}`, "good", "bad"},
			{"nested", `{"type":"object","required":["n"],"properties":{"n":{"type":"integer"}},"additionalProperties":false}`, map[string]any{"n": 1}, map[string]any{"n": "1"}},
			{"items", `{"type":"array","items":{"type":"integer"}}`, []any{1, 2}, []any{1, "2"}},
			{"oneOf", `{"oneOf":[{"type":"integer"},{"type":"string","enum":["one"]}]}`, "one", true},
			{"anyOf", `{"anyOf":[{"type":"integer"},{"type":"boolean"}]}`, false, "false"},
			{"allOf", `{"allOf":[{"type":"integer"},{"minimum":2}]}`, 3, 1},
			{"large-minimum", `{"type":"integer","minimum":9007199254740993}`, json.Number("9007199254740993"), json.Number("9007199254740992")},
		} {
			t.Run(tc.name, func(t *testing.T) {
				raw := `{"type":"object","required":["value"],"properties":{"value":` + tc.property + `},"additionalProperties":false}`
				for _, source := range []string{"inline", "wired", "request"} {
					for _, valid := range []bool{false, true} {
						v := tc.bad
						if valid {
							v = tc.good
						}
						args := map[string]any{"value": v}
						var in exec.Inputs
						switch source {
						case "wired":
							args["value"] = "{{inputs.request.missing}}"
							in = exec.Inputs{{Port: "value", Value: exec.Value{Data: v}}}
						case "request":
							args["value"] = "{{inputs.request.payload}}"
							in = exec.Inputs{{Port: "request", Value: exec.Value{Data: map[string]any{"payload": v}}}}
						}
						h := assertToolArgs(t, raw, args, in, valid)
						if valid {
							want, err := json.Marshal(map[string]any{"value": v})
							if err != nil || string(want) != string(h.args) {
								t.Fatalf("%s 校验和发送参数不同：%s vs %s", source, want, h.args)
							}
						}
					}
				}
			})
		}
		required := `{"type":"object","required":["value"],"properties":{"value":{"type":"integer"}},"additionalProperties":false}`
		assertToolArgs(t, required, map[string]any{}, nil, false)
		assertToolArgs(t, required, map[string]any{"value": 1, "other": 2}, nil, false)
		assertToolArgs(t, `{"type":"object","properties":{"value":{"type":"integer"}}}`, map[string]any{"value": 1, "other": 2}, nil, true)
		local := `{"type":"object","$defs":{"n":{"type":"integer","minimum":1}},"properties":{"value":{"$ref":"#/$defs/n"}}}`
		assertToolArgs(t, local, map[string]any{"value": 2}, nil, true)
		assertToolArgs(t, local, map[string]any{"value": "2"}, nil, false)
		draft7 := `{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","properties":{"value":{"type":"integer"}}}`
		assertToolArgs(t, draft7, map[string]any{"value": 2}, nil, true)
		assertToolArgs(t, draft7, map[string]any{"value": "2"}, nil, false)
	})
}

func TestToolNullAndModes(t *testing.T) {
	t.Run("E1404-T8 空值与模式边界", func(t *testing.T) {
		for _, prop := range []string{`{"type":["boolean","null"]}`, `{"anyOf":[{"type":"boolean"},{"type":"null"}]}`, `{"oneOf":[{"type":"boolean"},{"type":"null"}]}`} {
			raw := `{"type":"object","required":["request"],"properties":{"request":` + prop + `}}`
			h := assertToolArgs(t, raw, nil, exec.Inputs{{Port: "request_2", Value: exec.Value{Data: nil}}}, true)
			if string(h.args) != `{"request":null}` {
				t.Fatalf("合法null丢失：%s", h.args)
			}
			assertToolArgs(t, raw, nil, nil, false)
		}
		h := newHandle(reader, tools.RiskL0)
		r := setup(h)
		r.Params["args"] = map[string]any{"rowCount": "bad"}
		in := exec.Inputs{{Port: "row_count", Value: exec.Value{Data: 3}}}
		out, err := executor.Run(r.ctx(), in)
		if err != nil || h.calls != 1 || string(h.args) != `{"rowCount":3}` {
			t.Fatalf("合法覆盖失败：%v %v", out, err)
		}
		out, err = executor.Run(r.ctx(), nil)
		checkErr(t, err, gen.FailureClassUserInput)
		if out != nil || h.calls != 1 {
			t.Fatal("断线后非法内联仍调用")
		}
		r.Wired["endpoint"] = true
		out, err = executor.Run(r.ctx(), nil)
		checkErr(t, err, gen.FailureClassUserInput)
		if out != nil || h.calls != 1 {
			t.Fatal("双出口非法参数交付了半个结果")
		}
		r.Wired = map[string]bool{"endpoint": true}
		r.Params["args"] = map[string]any{"rowCount": "{{inputs.request.missing}}"}
		out, err = executor.Run(r.ctx(), nil)
		if err != nil || len(out) != 1 || h.calls != 1 {
			t.Fatal("端点模式执行了参数或工具", out, err)
		}
		r.Wired = nil
		r.lookups = nil
		out, err = executor.Run(r.ctx(), nil)
		if err != nil || len(out) != 0 || len(r.lookups) != 0 || h.calls != 1 {
			t.Fatal("无出口不应查找或调用")
		}
		assertToolArgs(t, `true`, map[string]any{"arbitrary": nil}, nil, true)
		assertToolArgs(t, `false`, nil, nil, false)
		// 无properties时UI无法展开，但最终整个对象仍要受schema约束。
		assertToolArgs(t, `{"type":"object","maxProperties":0}`, map[string]any{"x": 1}, nil, false)
		assertToolArgs(t, `{"type":"object","maxProperties":0}`, map[string]any{}, nil, true)
		assertToolArgs(t, `{"type":"object","required":["n"],"properties":{"n":{"type":"integer","default":2}}}`, map[string]any{}, nil, false)
	})
}

func TestToolCacheSchema(t *testing.T) {
	t.Run("E1404-T9 缓存前校验", func(t *testing.T) {
		h := &permit{handle: newHandle(reader, tools.RiskL0), allow: true, stamp: "visible"}
		r := setup(h)
		for _, v := range []any{"bad", nil, 1.5} {
			r.Params["args"] = map[string]any{"rowCount": v}
			if k, ok := executor.CacheKey(r.ctx(), nil); ok || k != "" {
				t.Fatal("非法参数获得缓存键")
			}
			if h.checks != 0 || h.calls != 0 {
				t.Fatal("校验前查询授权或调用")
			}
		}
		r.Params["args"] = map[string]any{"rowCount": 2}
		if k, ok := executor.CacheKey(r.ctx(), nil); !ok || k == "" || h.checks != 1 || h.calls != 0 {
			t.Fatal("合法缓存查验失败")
		}
		h.def.Input = json.RawMessage(`{"$ref":"file:///not-provided.json"}`)
		if k, ok := executor.CacheKey(r.ctx(), nil); ok || k != "" || h.checks != 1 || h.calls != 0 {
			t.Fatal("坏定义未在复用授权前拒绝")
		}
	})
}

func TestToolSchemaOffline(t *testing.T) {
	t.Run("E1404-T10 无效schema与离线边界", func(t *testing.T) {
		local := filepath.Join(t.TempDir(), "external.json")
		if err := os.WriteFile(local, []byte(`{"type":"object"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		fileURL := (&url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(local)}).String()
		fileRef, err := json.Marshal(map[string]string{"$ref": fileURL})
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range []string{"", `{`, `{} {}`, `{"type":7}`, `{"$ref":"#/$defs/missing"}`, `{"$ref":"https://fixture.invalid/private-schema.json"}`, string(fileRef), `{"$id":"file:///not-provided.json","$ref":"another.json"}`, `{"$schema":"https://fixture.invalid/meta"}`} {
			h := &permit{handle: newHandle(reader, tools.RiskL0), allow: true, stamp: "visible"}
			h.def.Input = json.RawMessage(raw)
			r := setup(h)
			out, err := executor.Run(r.ctx(), nil)
			checkErr(t, err, gen.FailureClassUserInput)
			if out != nil || h.calls != 0 {
				t.Fatal("坏定义触达工具")
			}
			if k, ok := executor.CacheKey(r.ctx(), nil); ok || k != "" || h.checks != 0 || h.calls != 0 {
				t.Fatal("坏定义允许复用")
			}
		}
		const secret = "PRIVATE_SENTINEL_VALUE"
		for _, raw := range []string{
			`{"type":"object","properties":{"value":{"type":"integer","description":"` + secret + `"}}}`,
			`{"$ref":"https://user:` + secret + `@fixture.invalid/schema"}`,
			`{"type":7,"description":"` + secret + `"}`,
		} {
			h := newHandle(reader, tools.RiskL0)
			h.def.Input = json.RawMessage(raw)
			r := setup(h)
			r.Params["args"] = map[string]any{"value": secret}
			out, err := executor.Run(r.ctx(), nil)
			checkErr(t, err, gen.FailureClassUserInput)
			if out != nil || h.calls != 0 || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "fixture.invalid") {
				t.Fatal("错误回显敏感内容或调用了工具")
			}
		}
	})
}
