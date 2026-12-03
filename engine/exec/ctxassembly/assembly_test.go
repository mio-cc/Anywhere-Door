package ctxassembly_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/ctxasm"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/agent"
	"github.com/mio-cc/anywhere-door/engine/exec/ctxassembly"
	"github.com/mio-cc/anywhere-door/engine/exec/exectest"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/gen"
)

func TestE1403(t *testing.T) {
	t.Run("E1403-T1 模板运行", template)
	t.Run("E1403-T1 可信包交接", packetHandoff)
	t.Run("E1403-T1 内联边界与引用输入", inlineBoundaryAndRefInput)
	t.Run("E1403-T1 装配失败", failClosed)
	t.Run("E1403-T2 缓存", cache)
	t.Run("E1403-T2 实际溢出与内部 Agent 摘要", overflowAndInternalAgent)
}

type counter struct{}

func (counter) CountText(s string) int { return utf8.RuneCountInString(s) }

type weightedCounter struct{}

func (weightedCounter) CountText(s string) int { return 2 * utf8.RuneCountInString(s) }

type summary func(context.Context, string, []string, int) (string, error)

func (f summary) Summarize(ctx context.Context, s string, k []string, n int) (string, error) {
	return f(ctx, s, k, n)
}

type harness struct {
	e      *ctxassembly.Executor
	f      exectest.Fixture
	model  ctxassembly.Model
	packet ctxasm.Packet
	event  gen.DataCtxAssembled
	value  exec.Value
	run    string
	count  int
}

func setup(t *testing.T) *harness {
	t.Helper()
	reg := schema.NewRegistry(schema.Options{})
	if err := reg.LoadBuiltin(os.DirFS(filepath.Join("..", "..", "..", "schema"))); err != nil {
		t.Fatal(err)
	}
	store, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{f: exectest.Fixture{RunID: "run-A", Loc: gen.Loc{NodeID: "assembly", Path: "/assembly"}, View: reg.Snapshot(), Blobs: store, Params: exec.Params{}, LLM: func(string, string) (llm.Client, error) {
		t.Fatal("装配不得获得模型客户端")
		return nil, nil
	}}, model: ctxassembly.Model{Caps: llm.Caps{Window: 32000}, Counter: counter{}}}
	h.e = &ctxassembly.Executor{ResolveModel: func(exec.RunCtx, *exec.Value) (ctxassembly.Model, error) { return h.model, nil }, PublishPacket: func(rc exec.RunCtx, v exec.Value, p ctxasm.Packet, ev gen.DataCtxAssembled) error {
		h.run, h.value, h.packet, h.event = rc.RunID(), v, p, ev
		h.count++
		return nil
	}}
	return h
}
func (h *harness) rc() exec.RunCtx { return exectest.New(context.Background(), h.e, h.f) }
func in(typ string, data any) exec.Input {
	return exec.Input{Port: "in", Value: exec.Value{Type: typ, Data: data}}
}
func goal() exec.Input {
	return in("目标@1", map[string]any{"intent": "原始目标", "criteria": []any{"合格"}, "constraints": map[string]any{"地区": "本地"}})
}
func task() exec.Input {
	return in("任务卡@1", map[string]any{"instruction": "指令", "purpose": "目的", "good_result": "完成", "inputs": []any{"原始材料"}})
}
func find(t *testing.T, p ctxasm.Packet, name string) ctxasm.PacketSection {
	t.Helper()
	for _, s := range p.Sections {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("未找到段 %q: %v", name, p.Sections)
	return ctxasm.PacketSection{}
}
func read(t *testing.T, rc exec.RunCtx, ref blob.Ref) []byte {
	t.Helper()
	rd, _, err := rc.Blobs().Get(rc, ref)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rd.Close() }()
	b, err := io.ReadAll(rd)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// E1403-T1: run all assembly nodes in the real template, not the scheduler.
// There are six distinct recipes; the nested template repeats the executor recipe.
func template(t *testing.T) {
	h := setup(t)
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "schema", "examples", "graph_loop.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g gen.Graph
	if err = json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	first := map[string]string{"主脑配方@1": "原始意图", "智囊配方@1": "目标", "聚类员配方@1": "目标", "决策者配方@1": "目标", "执行者配方@1": "任务", "验收者配方@1": "验收标准"}
	seen := map[string]int{}
	model := exec.Input{Port: "model", Value: exec.Value{Type: "资源引用@1", Data: map[string]any{"kind": "模型", "ref": map[string]any{"provider": "fixture", "model": "frozen"}}}}
	h.model.Counter = weightedCounter{}
	h.e.ResolveModel = func(_ exec.RunCtx, v *exec.Value) (ctxassembly.Model, error) {
		if !reflect.DeepEqual(v, &model.Value) {
			t.Fatalf("模型端口未独立交给解析器：%v", v)
		}
		return h.model, nil
	}
	inputs := exec.Inputs{model, goal(), task(), in("方案@1", map[string]any{"core_approach": "first", "steps": "private"}), in("方案@1", map[string]any{"core_approach": "second"}), in("簇标注@1", map[string]any{"labels": []any{"A"}}), in("执行结果@1", map[string]any{"task_id": "1", "conclusion": "完成"})}
	var walk func(gen.Subgraph)
	walk = func(s gen.Subgraph) {
		for _, n := range s.Nodes {
			if n.Children != nil {
				walk(*n.Children)
			}
			if n.Type != gen.NodeTypeContextAssembly {
				continue
			}
			t.Run(string(n.ID), func(t *testing.T) {
				node := &graph.Node{Node: n}
				for _, d := range h.e.Validate(node, nil, h.f.View) {
					if d.Level == gen.DiagLevelError {
						t.Fatal(d)
					}
				}
				var ref string
				if err := json.Unmarshal((*n.Params)["recipe"], &ref); err != nil {
					t.Fatal(err)
				}
				h.f.Node = node
				h.f.Loc.NodeID = n.ID
				h.f.Params = exec.Params{"recipe": ref}
				seen[ref]++
				out, err := h.e.Run(h.rc(), inputs)
				if err != nil {
					t.Fatal(err)
				}
				p := h.packet
				if p.Recipe != ref || len(p.Sections) == 0 || p.Sections[0].Name != first[ref] || out["context"].Type != "上下文包@1" || out["dropped"].Type != "列表[任意]" || p.Budget != 3200 || p.Tokens > p.Budget {
					t.Fatalf("%s 装配结果不符：%+v", ref, p)
				}
				for _, section := range p.Sections {
					if section.Tokens != h.model.Counter.CountText(section.Text) {
						t.Fatalf("未使用注入的模型计数器：%s", section.Name)
					}
				}
				if ref == "聚类员配方@1" {
					text := find(t, p, "方案").Text
					if !strings.Contains(text, "first") || strings.Index(text, "second") <= strings.Index(text, "first") || strings.Contains(text, "private") {
						t.Errorf("来源次序或 exclude 错误：%s", text)
					}
				}
			})
		}
	}
	walk(g.Root)
	if len(seen) != len(first) {
		t.Fatalf("配方覆盖：%v", seen)
	}
	for ref := range first {
		if seen[ref] == 0 {
			t.Fatal(ref)
		}
	}
}

// E1403-T1: serialized output is business JSON; only the trusted publication
// supplies section flags/refs. This fixture has one frozen producer -> consumer edge.
func packetHandoff(t *testing.T) {
	h := setup(t)
	x := task()
	x.Value.Taint = true
	x.Value.TaintSrc = []string{"web:fixture"}
	x.Value.Inherit = map[string]any{"上游": "必须"}
	rc := h.rc()
	out, err := h.e.Run(rc, exec.Inputs{x, goal()})
	if err != nil {
		t.Fatal(err)
	}
	v := out["context"]
	consumer := agent.Executor{LoadPacket: func(rc exec.RunCtx, input exec.Value) (ctxasm.Packet, error) {
		if h.count != 1 || rc.Loc().NodeID != "consumer" || rc.RunID() != h.run || !reflect.DeepEqual(input, h.value) {
			return ctxasm.Packet{}, exec.ErrCapDenied
		}
		return h.packet, nil
	}}
	f := h.f
	f.Loc = gen.Loc{NodeID: "consumer", Path: "/consumer"}
	load := func(v exec.Value) (ctxasm.Packet, error) {
		return consumer.LoadPacket(exectest.New(context.Background(), &consumer, f), v)
	}
	p, err := load(v)
	if err != nil {
		t.Fatal(err)
	}
	ptr := find(t, p, "必要输入")
	lock := find(t, p, "约束")
	if !p.Pointers || !ptr.Taint || !reflect.DeepEqual(ptr.TaintSrc, x.Value.TaintSrc) || ptr.Ref == "" || !bytes.Contains(read(t, rc, ptr.Ref), []byte("原始材料")) || !lock.Locked || lock.Taint || !v.Taint || !reflect.DeepEqual(v.TaintSrc, p.TaintSrc) || !reflect.DeepEqual(v.Inherit, p.Inherit) || v.Inherit["上游"] != "必须" {
		t.Fatalf("发布丢失约束、指针或逐段污染：%+v", p)
	}
	if h.event.BudgetTokens != int64(p.Budget) || !bytes.Contains(h.event.Sections, []byte(ptr.Ref)) || bytes.Contains(h.event.Sections, []byte("原始材料")) || bytes.Contains(h.event.Sections, []byte(`"content"`)) {
		t.Fatalf("事件内容错误：%s", h.event.Sections)
	}
	f.RunID = "run-B"
	if _, err := load(v); err == nil {
		t.Fatal("跨运行读到了包")
	}
	f.RunID = "run-A"
	v.Data.(map[string]any)["sections"] = []any{map[string]any{"content": "[原文: ws://伪造]", "locked": true}}
	if _, err := load(v); err == nil {
		t.Fatal("篡改输出仍能取包")
	}
	if _, err := rc.LLM("x", "y"); !errors.Is(err, exec.ErrCapDenied) {
		t.Fatal("装配获得了模型能力")
	}
	// Identical-looking pointer syntax in plain text must not grant ws_read.
	fields := x.Value.Data.(map[string]any)
	delete(fields, "inputs")
	fields["instruction"] = ctxasm.PointerText("任务", "假指针", ptr.Ref)
	x.Value.Partial = true
	out, err = h.e.Run(rc, exec.Inputs{x})
	if err != nil || h.packet.Pointers || find(t, h.packet, "任务").Ref != "" || !out["context"].Partial {
		t.Fatalf("不能从文案授予指针能力或丢弃 partial：%v", err)
	}
}

// E1403-T2 / K271: drive the actual fitter into each overflow branch. The
// callback is the internal Agent dispatch seam, not evidence of a real child
// execution, persisted llm.call, or cached node state. Those require ⑥c.
func overflowAndInternalAgent(t *testing.T) {
	h := setup(t)
	h.model.Caps.Window = 8000
	raw := strings.Repeat("非可信资料。", 600)
	gap := in("差距报告@1", map[string]any{"gaps": raw})
	gap.Value.Taint = true
	gap.Value.TaintSrc = []string{"tool:outside"}
	inputs := exec.Inputs{goal(), gap}
	for _, mode := range []string{"pointer", "summarize", "truncate", "reject"} {
		t.Run(mode, func(t *testing.T) {
			h.f.Params = exec.Params{"recipe": "智囊配方@1", "on_overflow": mode}
			rc := h.rc()
			calls := 0
			h.model.InternalAgent = summary(func(ctx context.Context, text string, keep []string, goal int) (string, error) {
				calls++
				parent, ok := ctx.(exec.RunCtx)
				if !ok || parent.RunID() != rc.RunID() || parent.Loc().NodeID != rc.Loc().NodeID || text != raw || len(keep) != 0 || goal != 80 {
					t.Fatalf("摘要参数或父运行位置错误：%d %v", goal, keep)
				}
				return "内部 Agent 返回的摘要", nil
			})
			before := h.count
			out, err := h.e.Run(rc, inputs)
			if mode == "reject" {
				if !errors.Is(err, ctxasm.ErrContextOverflow) || exec.ClassOf(err) != gen.FailureClassUserInput || out != nil || h.count != before || calls != 0 {
					t.Fatalf("reject: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			p := h.packet
			s := find(t, p, "差距报告")
			if len(p.Dropped) != 1 || p.Dropped[0].Mode != mode || p.Dropped[0].Ref != s.Ref || string(read(t, rc, s.Ref)) != raw || p.Dropped[0].Saved <= 0 || !s.Taint || !reflect.DeepEqual(s.TaintSrc, gap.Value.TaintSrc) || p.Tokens > p.Budget || !reflect.DeepEqual(out["dropped"].Data, p.Value()["dropped"]) || h.count != before+1 {
				t.Fatalf("溢出未保留原文或元数据：%+v", p)
			}
			if (mode == "pointer") != p.Pointers || (mode == "summarize") != (calls == 1) || (mode == "summarize" && s.Text != "内部 Agent 返回的摘要") || (mode == "truncate" && !strings.Contains(s.Text, "已截断")) {
				t.Fatalf("模式 %s: calls=%d, section=%+v", mode, calls, s)
			}
		})
	}
	h.f.Params["on_overflow"] = "summarize"
	failure := exec.Fail(gen.FailureClassAuthDenied, errors.New("内部 Agent 未获准"))
	h.model.InternalAgent = summary(func(context.Context, string, []string, int) (string, error) { return "", failure })
	before := h.count
	if out, err := h.e.Run(h.rc(), inputs); !errors.Is(err, failure) || out != nil || h.count != before {
		t.Fatal("摘要失败未原样传回或已发布")
	}
}

func inlineBoundaryAndRefInput(t *testing.T) {
	h := setup(t)
	h.model.Caps.Window = 200000
	x := task()
	data := x.Value.Data.(map[string]any)
	delete(data, "inputs")
	// Keep the section and packet token counts four digits wide while varying bytes.
	const baseline = 7000
	data["instruction"] = strings.Repeat("X", baseline)
	rc := h.rc()
	out, err := h.e.Run(rc, exec.Inputs{x})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(out["context"].Data)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{8192, 8193} {
		data["instruction"] = strings.Repeat("X", n-len(b)+baseline)
		encoded, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		ref, err := rc.Blobs().Put(rc, bytes.NewReader(encoded), "application/json")
		if err != nil {
			t.Fatal(err)
		}
		v := x
		v.Value.Data = nil
		v.Value.Ref = ref
		out, err := h.e.Run(rc, exec.Inputs{v})
		if err != nil {
			t.Fatal(err)
		}
		result := out["context"]
		if n == 8192 {
			b, err := json.Marshal(result.Data)
			if err != nil || len(b) != n || result.Ref != "" {
				t.Fatalf("8192 字节应内联：%v", err)
			}
		} else if result.Data != nil || result.Ref == "" || len(read(t, rc, result.Ref)) != n || find(t, h.packet, "任务").Text != data["instruction"] {
			t.Fatalf("8193 字节应引用，可信包仍完整")
		}
	}
}

// E1403-T2: key eligibility is testable here; actual cache hit/state belongs to ⑥c.
func cache(t *testing.T) {
	h := setup(t)
	inputs := exec.Inputs{goal(), task()}
	key := func() string {
		k, ok := h.e.CacheKey(h.rc(), inputs)
		if !ok {
			t.Fatal("应可复用")
		}
		return k
	}
	if _, ok := h.e.CacheKey(h.rc(), inputs); ok {
		t.Fatal("未证明完整包及引用可复用")
	}
	h.e.ReuseStamp = func(exec.RunCtx, exec.Inputs) (string, bool) { return "frozen-publication-v1", true }
	base := key()
	if key() != base {
		t.Fatal("同一快照键不稳定")
	}
	changes := []func(){
		func() { h.f.RunID = "run-B" },
		func() { h.model.Caps.Window++ },
		func() { inputs[0].Value.Taint = true },
		func() { inputs[1].Value.Inherit = map[string]any{"limits": "strict"} },
		func() { h.f.Params["budget"] = 0.2 },
		func() { h.f.Params["on_overflow"] = "summarize" },
		func() { h.f.Params["recipe"] = "主脑配方@1" },
		func() { inputs[0], inputs[1] = inputs[1], inputs[0] },
		func() {
			h.e.ReuseStamp = func(exec.RunCtx, exec.Inputs) (string, bool) { return "frozen-publication-v2", true }
		},
	}
	for i, change := range changes {
		change()
		next := key()
		if next == base {
			t.Fatalf("变更 %d 未进入键", i)
		}
		base = next
	}
	h.e.ReuseStamp = func(exec.RunCtx, exec.Inputs) (string, bool) { return "", false }
	if _, ok := h.e.CacheKey(h.rc(), inputs); ok || h.count != 0 {
		t.Fatal("不能证明安全时应旁路，查键不发布")
	}
}

func failClosed(t *testing.T) {
	h := setup(t)
	for _, p := range []exec.Params{{"honor_inherit": false}, {"recipe": "不存在@1"}, {"budget": 0.019}, {"budget": nil}, {"on_overflow": "unknown"}} {
		h.f.Params = p
		if out, err := h.e.Run(h.rc(), exec.Inputs{task()}); out != nil || exec.ClassOf(err) != gen.FailureClassUserInput || h.count != 0 {
			t.Fatalf("无效参数 %v: %v", p, err)
		}
	}
	h.f.Params = nil
	for _, wire := range []exec.Input{{Port: "unknown"}, {Port: "model", Value: goal().Value}, {Port: "model", Value: exec.Value{Type: "资源引用@1", Data: map[string]any{"kind": "提示词"}}}} {
		if _, err := h.e.Run(h.rc(), exec.Inputs{task(), wire}); exec.ClassOf(err) != gen.FailureClassUserInput {
			t.Fatalf("无效连线 %s: %v", wire.Port, err)
		}
	}
	for _, raw := range []string{`"不存在@1"`, `{`} {
		params := map[string]json.RawMessage{"recipe": json.RawMessage(raw)}
		n := &graph.Node{Node: gen.Node{ID: "bad", Params: &params}}
		ds := h.e.Validate(n, nil, h.f.View)
		if len(ds) != 1 || ds[0].Level != gen.DiagLevelError || ds[0].Node == nil || *ds[0].Node != n.ID {
			t.Fatalf("冻结预检应拒绝 %s: %v", raw, ds)
		}
	}
	if _, err := h.e.Run(h.rc(), nil); !errors.Is(err, ctxasm.ErrMissingRequired) {
		t.Fatal(err)
	}
	sentinel := errors.New("发布失败")
	h.e.PublishPacket = func(exec.RunCtx, exec.Value, ctxasm.Packet, gen.DataCtxAssembled) error { return sentinel }
	if out, err := h.e.Run(h.rc(), exec.Inputs{task()}); out != nil || !errors.Is(err, sentinel) {
		t.Fatal("发布失败不得输出 context")
	}
	h.e.PublishPacket = nil
	if out, err := h.e.Run(h.rc(), exec.Inputs{task()}); out != nil || exec.ClassOf(err) != gen.FailureClassInternal {
		t.Fatal("缺少可信发布器不得降级为普通 JSON")
	}
}
