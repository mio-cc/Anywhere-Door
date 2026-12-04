package ctxassembly_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/ctxasm"
	"github.com/mio-cc/anywhere-door/engine/ctxasm/prompt"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/agent"
	"github.com/mio-cc/anywhere-door/engine/exec/ctxassembly"
	"github.com/mio-cc/anywhere-door/engine/exec/exectest"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/llm/fake"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
	"html"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// E1403-T5 uses a test-local publication/active-edge fixture, not engine/run.
// The real group runs Assemble twice and feeds the captured packets to Agent.Run.
// The contract group deliberately constructs colliding public projections; its
// Locked/Pointers combinations are not claimed to be natural Assemble results.
func TestPacketIsolation(t *testing.T) {
	t.Run("E1403-T5 多迭代可信包交接", func(t *testing.T) {
		for _, large := range []bool{false, true} {
			for _, reverse := range []bool{false, true} {
				t.Run(fmt.Sprintf("real/ref=%t/reverse=%t", large, reverse), func(t *testing.T) {
					s := packetRealScenario(t, large, reverse)
					packetCheckConsumers(t, s)
					packetCheckRejected(t, s)
				})
			}
		}
		t.Run("explicit-packet-contract-fixture", func(t *testing.T) {
			s := packetContractScenario(t)
			packetCheckConsumers(t, s)
			packetCheckRejected(t, s)
			packetCheckCopies(t, s)
		})
	})
}

const (
	packetRun      = "01JDN0000000000000000000R1"
	packetOtherRun = "01JDN0000000000000000000R2"
	packetProducer = gen.Ulid("01JDN0000000000000000000A1")
	packetConsumer = gen.Ulid("01JDN0000000000000000000C1")
	packetEdgeID   = gen.Ulid("01JDN0000000000000000000E1")
	packetSource   = "fixture:shared"
	packetWire     = `{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}`
)

type packetKey struct{ run, loc, port string }
type packetRecord struct {
	value  exec.Value
	packet ctxasm.Packet
	event  gen.DataCtxAssembled
}
type packetEdge struct {
	id   gen.Ulid
	from packetKey
}
type packetFixture struct {
	records map[packetKey]packetRecord
	active  map[packetKey]packetEdge
	order   []packetKey
}

func packetLocation(node gen.Ulid, label string, round int64) gen.Loc {
	attempt := int64(1)
	return gen.Loc{NodeID: node, Path: fmt.Sprintf("根图/闭环#r%d/%s", round, label),
		Scopes: &[]gen.LocScopesItem{{NodeID: "01JDN0000000000000000000K1", Iter: &gen.Iter{Round: &round}}}, Iter: &gen.Iter{Attempt: &attempt}}
}

// These exact, fixed Loc values are fixture identities, not a replacement for
// the production C.06.05 execution-key normalizer or a claim of M2 scheduling.
func packetIdentity(run string, loc gen.Loc, port string) packetKey {
	b, err := json.Marshal(loc)
	if err != nil {
		panic(err) // gen.Loc contains only JSON-safe scalar fields.
	}
	return packetKey{run, string(b), port}
}
func packetValueCopy(v exec.Value) exec.Value {
	a := v.AssemblyValue()
	v.Data, v.Inherit, v.TaintSrc = a.Data, a.Inherit, a.TaintSrc
	return v
}
func packetCopy(p ctxasm.Packet) ctxasm.Packet {
	p.Sections = slices.Clone(p.Sections)
	for i := range p.Sections {
		p.Sections[i].TaintSrc = slices.Clone(p.Sections[i].TaintSrc)
	}
	p.Dropped = slices.Clone(p.Dropped)
	p.Vars = maps.Clone(p.Vars)
	p.Inherit = (exec.Value{Inherit: p.Inherit}).AssemblyValue().Inherit
	p.TaintSrc, p.Warnings = slices.Clone(p.TaintSrc), slices.Clone(p.Warnings)
	return p
}
func (f *packetFixture) publish(rc exec.RunCtx, v exec.Value, p ctxasm.Packet, ev gen.DataCtxAssembled) error {
	key := packetIdentity(rc.RunID(), rc.Loc(), "context")
	if _, duplicate := f.records[key]; duplicate {
		return exec.ErrCapDenied
	}
	ev.Sections, ev.Dropped = slices.Clone(ev.Sections), slices.Clone(ev.Dropped)
	f.records[key] = packetRecord{packetValueCopy(v), packetCopy(p), ev}
	f.order = append(f.order, key)
	return nil
}
func (f *packetFixture) load(rc exec.RunCtx, v exec.Value) (ctxasm.Packet, error) {
	edge, active := f.active[packetIdentity(rc.RunID(), rc.Loc(), "context")]
	if !active || edge.id != packetEdgeID || edge.from.run != rc.RunID() || edge.from.port != "context" {
		return ctxasm.Packet{}, exec.Fail(gen.FailureClassAuthDenied, exec.ErrCapDenied)
	}
	record, exists := f.records[edge.from]
	if !exists || !reflect.DeepEqual(v, record.value) {
		return ctxasm.Packet{}, exec.Fail(gen.FailureClassAuthDenied, exec.ErrCapDenied)
	}
	return packetCopy(record.packet), nil
}

type packetScenario struct {
	fixture              *packetFixture
	view                 schema.View
	blobs                blob.Store
	producers, consumers [2]gen.Loc
	values               [2]exec.Value
	packets              [2]ctxasm.Packet
	visible              map[blob.Ref]bool
}

func packetNewScenario(t *testing.T) *packetScenario {
	t.Helper()
	reg := schema.NewRegistry(schema.Options{})
	yes := true
	leftVar, rightVar := "left", "right"
	err := reg.Install(&schema.Package{Name: "packet-fixture", Types: []*gen.TypeDef{
		{Name: "左资料", Major: 1, Fields: &[]gen.Field{{Name: "text", Type: "string", Required: &yes}}},
		{Name: "右资料", Major: 1, Fields: &[]gen.Field{{Name: "text", Type: "string", Required: &yes}}},
		{Name: "隔离答案", Major: 1, Fields: &[]gen.Field{{Name: "ok", Type: "boolean", Required: &yes}}},
	}, Recipes: []*gen.Recipe{{Name: "隔离配方", Version: 1, Budget: gen.RecipeBudget{Ratio: 0.1}, OnOverflow: "reject",
		Inputs:   &map[string]gen.TypeRef{"left": "左资料@1", "right": "右资料@1"},
		Sections: []gen.Section{{Name: "甲段", From: "in.left.text", Required: &yes, Var: &leftVar}, {Name: "乙段", From: "in.right.text", Required: &yes, Var: &rightVar}}}}})
	if err != nil {
		t.Fatal(err)
	}
	store, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &packetScenario{fixture: &packetFixture{records: map[packetKey]packetRecord{}, active: map[packetKey]packetEdge{}}, view: reg.Snapshot(), blobs: store, visible: map[blob.Ref]bool{}}
	for i := range 2 {
		s.producers[i] = packetLocation(packetProducer, "装配", int64(i+1))
		s.consumers[i] = packetLocation(packetConsumer, "消费者", int64(i+1))
		s.fixture.active[packetIdentity(packetRun, s.consumers[i], "context")] = packetEdge{packetEdgeID, packetIdentity(packetRun, s.producers[i], "context")}
	}
	return s
}
func packetJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func packetReadBlob(t *testing.T, store blob.Store, ref blob.Ref) []byte {
	t.Helper()
	rd, _, err := store.Get(t.Context(), ref)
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
func packetInheritance() map[string]any {
	return map[string]any{"guard": map[string]any{"regions": []any{"local"}}}
}
func packetRealScenario(t *testing.T, large, reverse bool) *packetScenario {
	t.Helper()
	s := packetNewScenario(t)
	e := &ctxassembly.Executor{PublishPacket: s.fixture.publish, ResolveModel: func(exec.RunCtx, *exec.Value) (ctxassembly.Model, error) {
		return ctxassembly.Model{Caps: llm.Caps{Window: 1000000}, Counter: counter{}}, nil
	}}
	order := []int{0, 1}
	if reverse {
		order = []int{1, 0}
	}
	text := []string{"LEFT_PRIVATE_TEXT", "RIGHT_PRIVATE_TEXT"}
	if large {
		text[0] += strings.Repeat("甲", 2000)
		text[1] += strings.Repeat("乙", 2000)
	}
	for _, i := range order {
		inputs := exec.Inputs{{Port: "in", Value: exec.Value{Type: "左资料@1", Data: map[string]any{"text": text[0]}, Inherit: packetInheritance()}}, {Port: "in", Value: exec.Value{Type: "右资料@1", Data: map[string]any{"text": text[1]}}}}
		inputs[i].Value.Taint, inputs[i].Value.TaintSrc = true, []string{packetSource}
		before := packetJSON(t, inputs)
		f := exectest.Fixture{RunID: packetRun, Loc: s.producers[i], Params: exec.Params{"recipe": "隔离配方@1"}, View: s.view, Blobs: s.blobs,
			LLM: func(string, string) (llm.Client, error) { t.Fatal("装配取得模型客户端"); return nil, nil }}
		out, err := e.Run(exectest.New(t.Context(), e, f), inputs)
		if err != nil || len(out) != 2 || !bytes.Equal(before, packetJSON(t, inputs)) {
			t.Fatalf("真实装配/输入只读失败：out=%v err=%v", out, err)
		}
		record, exists := s.fixture.records[packetIdentity(packetRun, s.producers[i], "context")]
		if !exists || !reflect.DeepEqual(record.value, out["context"]) || !reflect.DeepEqual(record.event, record.packet.Event()) {
			t.Fatal("发布位置、输出或完整事件不符")
		}
		p := record.packet
		left, right, locked := find(t, p, "甲段"), find(t, p, "乙段"), find(t, p, "约束")
		if left.Taint != (i == 0) || right.Taint != (i == 1) || !locked.Locked || locked.Taint || p.Pointers || !p.Taint || !reflect.DeepEqual(p.TaintSrc, []string{packetSource}) || !reflect.DeepEqual(p.Inherit, packetInheritance()) {
			t.Fatalf("真实逐段元数据丢失：%+v", p)
		}
		for _, section := range []ctxasm.PacketSection{left, right} {
			if section.Taint && !reflect.DeepEqual(section.TaintSrc, []string{packetSource}) || !section.Taint && len(section.TaintSrc) != 0 {
				t.Fatalf("段污染来源错误：%+v", section)
			}
		}
		if bytes.Contains(record.event.Sections, []byte("PRIVATE_TEXT")) || bytes.Contains(record.event.Sections, []byte(`"content"`)) {
			t.Fatal("装配事件泄漏业务内容")
		}
		s.values[i], s.packets[i] = packetValueCopy(out["context"]), packetCopy(p)
		data := packetJSON(t, p.Value())
		if large {
			if len(data) <= 8192 || out["context"].Data != nil || out["context"].Ref == "" || !bytes.Equal(packetReadBlob(t, s.blobs, out["context"].Ref), data) {
				t.Fatal("大包没有真实内容寻址引用")
			}
		} else if len(data) > 8192 || out["context"].Ref != "" || !bytes.Equal(packetJSON(t, out["context"].Data), data) {
			t.Fatal("小包未按原JSON内联")
		}
	}
	if len(s.fixture.order) != 2 || len(s.fixture.records) != 2 || s.fixture.order[0] != packetIdentity(packetRun, s.producers[order[0]], "context") || s.fixture.order[1] != packetIdentity(packetRun, s.producers[order[1]], "context") {
		t.Fatal("两次真实发布被覆盖或位置错误")
	}
	packetCheckCollision(t, s)
	return s
}
func packetCheckCollision(t *testing.T, s *packetScenario) {
	t.Helper()
	if !reflect.DeepEqual(s.values[0], s.values[1]) || !bytes.Equal(packetJSON(t, s.packets[0].Value()), packetJSON(t, s.packets[1].Value())) || reflect.DeepEqual(s.packets[0], s.packets[1]) {
		t.Fatal("必须是公开JSON及完整Value相同、完整可信Packet不同的对照")
	}
}

type packetReadHandle struct{ calls int }

func (*packetReadHandle) Def() tools.Def {
	return tools.Def{ID: "builtin:ws_read", Name: "ws_read", Risk: tools.RiskL0, Input: json.RawMessage(`{"type":"object","properties":{"ref":{"type":"string"}},"required":["ref"]}`)}
}
func (h *packetReadHandle) Call(context.Context, json.RawMessage, bool) (tools.Result, error) {
	h.calls++
	return tools.Result{}, exec.ErrCapDenied
}

type packetConsumption struct {
	out      exec.Outputs
	err      error
	loaded   ctxasm.Packet
	requests []llm.Req
	prompts  []prompt.Rendered
	calls    int
}

func packetConsume(t *testing.T, s *packetScenario, run string, loc gen.Loc, value exec.Value) packetConsumption {
	t.Helper()
	var result packetConsumption
	client := fake.New(llm.Caps{Tools: true, NativeSchema: true, Window: 1000000}, fake.Step{Resp: &llm.Resp{Structured: json.RawMessage(`{"ok":true}`), Finish: llm.FinishStop}})
	tool := &packetReadHandle{}
	e := &agent.Executor{Base: "测试固定底座", Counter: counter{}, LoadPacket: func(rc exec.RunCtx, v exec.Value) (ctxasm.Packet, error) {
		p, err := s.fixture.load(rc, v)
		result.loaded = packetCopy(p)
		return p, err
	}, OutputSchema: func(v schema.View, typ string) (json.RawMessage, error) {
		if v != s.view || typ != "隔离答案@1" {
			t.Fatal("消费者未使用相同冻结视图/类型")
		}
		return json.RawMessage(packetWire), nil
	}, RecordPrompt: func(_ exec.RunCtx, p prompt.Rendered) error { result.prompts = append(result.prompts, p); return nil },
		Seen: func(rc exec.RunCtx, ref blob.Ref) bool { return rc.RunID() == packetRun && s.visible[ref] }}
	f := exectest.Fixture{RunID: run, Loc: loc, View: s.view, Blobs: s.blobs, Params: exec.Params{"output_schema": "隔离答案@1", "max_turns": 1}, Providers: map[string]bool{"fixture": true},
		LLM: func(provider, model string) (llm.Client, error) {
			if provider != "fixture" || model != "frozen" {
				t.Fatal("非冻结模型")
			}
			return client, nil
		}, Tool: func(id string, _ exec.ToolOpts) (tools.Handle, error) {
			if id != "builtin:ws_read" {
				t.Fatal("非指针工具")
			}
			return tool, nil
		}}
	inputs := exec.Inputs{{Port: "context", EdgeID: packetEdgeID, From: gen.PortRef{Node: packetProducer, Port: "context"}, Value: packetValueCopy(value)}, {Port: "model", Value: exec.Value{Type: "资源引用@1", Data: map[string]any{"kind": "模型", "ref": map[string]any{"provider": "fixture", "model": "frozen"}}}}}
	result.out, result.err = e.Run(exectest.New(t.Context(), e, f), inputs)
	result.requests, result.calls = client.Requests(), tool.calls
	return result
}
func packetCheckConsumption(t *testing.T, got packetConsumption, want ctxasm.Packet) {
	t.Helper()
	if got.err != nil || !reflect.DeepEqual(got.loaded, want) || len(got.requests) != 1 || len(got.prompts) != 1 || got.calls != 0 {
		t.Fatalf("消费者未取完整指定包：err=%v requests=%d prompts=%d calls=%d", got.err, len(got.requests), len(got.prompts), got.calls)
	}
	v, ok := got.out["result"]
	if !ok || v.Type != "隔离答案@1" || !v.Taint || !reflect.DeepEqual(v.TaintSrc, want.TaintSrc) || !reflect.DeepEqual(v.Inherit, want.Inherit) || v.Data.(map[string]any)["ok"] != true {
		t.Fatalf("消费者结果传播错误：%+v", v)
	}
	tools := got.requests[0].Tools
	if want.Pointers {
		if len(tools) != 1 || tools[0].Name != "ws_read" {
			t.Fatal("可信指针未声明唯一ws_read", tools)
		}
	} else if len(tools) != 0 {
		t.Fatal("从文本或存在的blob推断了指针权限", tools)
	}
	var taskText string
	for _, message := range got.requests[0].Messages {
		if message.Role == llm.RoleUser {
			for _, part := range message.Parts {
				taskText += part.Text
			}
		}
	}
	for _, section := range want.Sections {
		_, block, present := strings.Cut(taskText, "## "+section.Name+"\n")
		block = strings.SplitN(block, "\n## ", 2)[0]
		if !present || strings.Contains(block, "<外部内容 来源=") != section.Taint {
			t.Fatalf("段污染封套串读：%s", section.Name)
		}
		text := section.Text
		if section.Taint {
			text = html.EscapeString(text)
		}
		if !strings.Contains(block, text) {
			t.Fatalf("段内容来自错误包：%s", section.Name)
		}
	}
}
func packetCheckConsumers(t *testing.T, s *packetScenario) {
	t.Helper()
	for _, i := range []int{1, 0, 1, 0} {
		packetCheckConsumption(t, packetConsume(t, s, packetRun, s.consumers[i], s.values[i]), s.packets[i])
	}
	// A different trusted activation may legitimately select the other record.
	// Identical Value alone cannot tell these publications apart.
	key := packetIdentity(packetRun, s.consumers[0], "context")
	old := s.fixture.active[key]
	s.fixture.active[key] = s.fixture.active[packetIdentity(packetRun, s.consumers[1], "context")]
	packetCheckConsumption(t, packetConsume(t, s, packetRun, s.consumers[0], s.values[0]), s.packets[1])
	s.fixture.active[key] = old
}
func packetCheckRejected(t *testing.T, s *packetScenario) {
	t.Helper()
	reject := func(run string, loc gen.Loc, v exec.Value) {
		t.Helper()
		got := packetConsume(t, s, run, loc, v)
		if got.err == nil || got.out != nil || len(got.requests) != 0 || len(got.prompts) != 0 || got.calls != 0 {
			t.Fatalf("非法读取触达模型/工具：err=%v requests=%d calls=%d", got.err, len(got.requests), got.calls)
		}
	}
	for _, mutate := range []func(*exec.Value){
		func(v *exec.Value) { v.Data = map[string]any{"sections": "tampered"} },
		func(v *exec.Value) {
			v.Ref = "ws://sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		},
		func(v *exec.Value) { v.Taint = !v.Taint },
		func(v *exec.Value) { v.TaintSrc = []string{"forged"} },
		func(v *exec.Value) { v.Partial = true },
		func(v *exec.Value) { v.Inherit["guard"].(map[string]any)["regions"].([]any)[0] = "forged" },
	} {
		v := packetValueCopy(s.values[0])
		mutate(&v)
		reject(packetRun, s.consumers[0], v)
	}
	reject(packetOtherRun, s.consumers[0], s.values[0])
	reject(packetRun, packetLocation(packetConsumer, "消费者", 3), s.values[0])
	key := packetIdentity(packetRun, s.consumers[0], "context")
	original := s.fixture.active[key]
	delete(s.fixture.active, key)
	reject(packetRun, s.consumers[0], s.values[0])
	for _, change := range []func(*packetEdge){
		func(e *packetEdge) { e.id = "01JDN0000000000000000000E9" },
		func(e *packetEdge) { e.from.port = "dropped" },
		func(e *packetEdge) { e.from.run = packetOtherRun },
		func(e *packetEdge) {
			e.from = packetIdentity(packetRun, packetLocation(packetProducer, "装配", 3), "context")
		},
		func(e *packetEdge) {
			loc := packetLocation(packetProducer, "装配", 1)
			attempt := int64(2)
			loc.Iter.Attempt = &attempt
			loc.Path += "@2"
			e.from = packetIdentity(packetRun, loc, "context")
		},
	} {
		edge := original
		change(&edge)
		s.fixture.active[key] = edge
		reject(packetRun, s.consumers[0], s.values[0])
	}
	s.fixture.active[key] = original
	// Rejections and mutations must not damage either stored publication.
	packetCheckConsumers(t, s)
}

func packetContractScenario(t *testing.T) *packetScenario {
	t.Helper()
	s := packetNewScenario(t)
	ref, err := s.blobs.Put(t.Context(), strings.NewReader("契约夹具的真实原文"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	s.visible[ref] = true
	e := &ctxassembly.Executor{PublishPacket: s.fixture.publish}
	for i := range 2 {
		// Synthetic contract packets, intentionally NOT outputs of Assemble.
		p := ctxasm.Packet{Recipe: "隔离配方@1", Budget: 10000, Tokens: 100, Taint: true, TaintSrc: []string{packetSource}, Pointers: i == 0,
			Inherit: packetInheritance(), Vars: map[string]string{"kept": "same"}, Warnings: []string{"fixture-only"},
			Dropped:  []ctxasm.Dropped{{Section: "甲段", Ref: ref, Mode: "truncate", Saved: 1}},
			Sections: []ctxasm.PacketSection{{Name: "甲段", Text: "同一指针文案 [原文: " + string(ref) + "]", Tokens: 50, Source: "in.left.text", Locked: i == 0, Taint: i == 0}, {Name: "乙段", Text: "相同另一段", Tokens: 50, Source: "in.right.text", Locked: i == 1, Taint: i == 1}}}
		p.Sections[i].TaintSrc = []string{packetSource}
		if i == 0 {
			p.Sections[0].Ref = ref
		}
		v := packetValueCopy(exec.Value{Type: "上下文包@1", Data: p.Value(), Taint: p.Taint, TaintSrc: p.TaintSrc, Inherit: p.Inherit})
		ev := p.Event()
		s.values[i], s.packets[i] = packetValueCopy(v), packetCopy(p)
		rc := exectest.New(t.Context(), e, exectest.Fixture{RunID: packetRun, Loc: s.producers[i]})
		if err := e.PublishPacket(rc, v, p, ev); err != nil {
			t.Fatal(err)
		}
		// Mutate only caller-owned copies after publication, never stored data.
		p.Sections[i].Text, p.Sections[i].TaintSrc[0] = "changed", "changed"
		p.Vars["kept"] = "changed"
		p.Inherit["guard"].(map[string]any)["regions"].([]any)[0] = "changed"
		v.Data.(map[string]any)["sections"].([]any)[0].(map[string]any)["content"] = "changed"
		ev.Sections[0] = '!'
		record := s.fixture.records[packetIdentity(packetRun, s.producers[i], "context")]
		if !reflect.DeepEqual(record.value, s.values[i]) || !reflect.DeepEqual(record.packet, s.packets[i]) || !reflect.DeepEqual(record.event, s.packets[i].Event()) {
			t.Fatal("发布副本共享了可变容器")
		}
	}
	packetCheckCollision(t, s)
	return s
}
func packetCheckCopies(t *testing.T, s *packetScenario) {
	t.Helper()
	reader := &agent.Executor{}
	rc := exectest.New(t.Context(), reader, exectest.Fixture{RunID: packetRun, Loc: s.consumers[0]})
	p, err := s.fixture.load(rc, s.values[0])
	if err != nil {
		t.Fatal(err)
	}
	p.Sections[0].Text, p.Sections[0].TaintSrc[0] = "changed", "changed"
	p.TaintSrc[0], p.Warnings[0], p.Dropped[0].Mode = "changed", "changed", "changed"
	p.Vars["kept"] = "changed"
	p.Inherit["guard"].(map[string]any)["regions"].([]any)[0] = "changed"
	packetCheckConsumers(t, s)
}
