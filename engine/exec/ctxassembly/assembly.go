// Package ctxassembly adapts the context assembly node to the run's frozen services.
package ctxassembly

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/mio-cc/anywhere-door/engine/ctxasm"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/gen"
)

const inlineLimit = 8 << 10

// Model is a frozen specification, never a model client. InternalAgent, when
// supplied, runs an internal Agent under the current run/parent location. It
// owns the child execution path and model events; assembly cannot call LLM.
type Model struct {
	Caps          llm.Caps
	Counter       ctxasm.Counter
	Overhead      int
	InternalAgent ctxasm.Summarizer
}

// Executor must not be copied after use. Its only cache contains compiled plans.
type Executor struct {
	// ResolveModel looks up the model resource (nil = run default). It may be
	// called during cache lookup: it must not acquire a client or run a summary.
	ResolveModel func(exec.RunCtx, *exec.Value) (Model, error)
	// PublishPacket is the successful assembly/event hook. Stage the full packet
	// and ctx.assembled together under this run, producer execution and context
	// port. Bind its refs to this run's Seen set, and use the activated edge's
	// producer execution and value to answer agent.LoadPacket(rc,input). Never
	// key by public JSON/ref alone: identical values can have different metadata.
	// On error nothing should become visible. No process-global packet registry.
	PublishPacket func(exec.RunCtx, exec.Value, ctxasm.Packet, gen.DataCtxAssembled) error
	// ReuseStamp is optional, checked at each lookup. Attest that this run can
	// reuse the *complete* published output + trusted packet, refs/permissions,
	// counter and internal-summary provenance. Change stamp when that guarantee
	// changes; uncertainty, including no way to restore the publication, is false.
	ReuseStamp func(exec.RunCtx, exec.Inputs) (string, bool)
	plans      ctxasm.Cache
}

var _ exec.Executor = (*Executor)(nil)
var _ exec.Cacheable = (*Executor)(nil)

func (*Executor) Kind() string    { return string(gen.NodeTypeContextAssembly) }
func (*Executor) Caps() exec.Caps { return exec.Caps{} }

type options struct {
	recipe, mode string
	budget       float64
}

func optionsFor(p exec.Params) (options, error) {
	o := options{recipe: "执行者配方@1", mode: ctxasm.OverflowPointer, budget: 0.1}
	if v, ok := p["recipe"]; ok {
		s, ok := v.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return o, errors.New("recipe 必须是配方引用")
		}
		o.recipe = s
	}
	if v, ok := p["budget"]; ok {
		var budget float64
		b, err := json.Marshal(v)
		if err != nil || json.Unmarshal(b, &budget) != nil || budget < 0.02 || budget > 0.5 {
			return o, errors.New("budget 必须是 0.02–0.5 之间的数值")
		}
		o.budget = budget
	}
	if v, ok := p["on_overflow"]; ok {
		o.mode, _ = v.(string)
		switch o.mode {
		case ctxasm.OverflowPointer, ctxasm.OverflowSummarize, ctxasm.OverflowTruncate, ctxasm.OverflowReject:
		default:
			return o, errors.New("on_overflow 策略无效")
		}
	}
	if v, ok := p["honor_inherit"]; ok && v != true {
		return o, errors.New("honor_inherit 锁定为 true")
	}
	return o, nil
}

func diag(msg string) []gen.Diag {
	return []gen.Diag{{Code: gen.DiagV03, Level: gen.DiagLevelError, Msg: msg}}
}
func (e *Executor) compile(ref string, view schema.View) (*ctxasm.Plan, []gen.Diag) {
	if view == nil {
		return nil, diag("缺少冻结配方视图")
	}
	if view.Hash() == "" {
		r, ok := view.Recipe(ref)
		if !ok || r == nil {
			return nil, diag("找不到配方：" + ref)
		}
		return ctxasm.Compile(r, view)
	}
	return e.plans.Compile(ref, view)
}
func (e *Executor) Validate(n *graph.Node, _ *graph.Graph, view schema.View) []gen.Diag {
	if n == nil {
		return diag("缺少装配节点")
	}
	p := exec.Params{}
	if n.Params != nil {
		for k, v := range *n.Params {
			var x any
			if err := json.Unmarshal(v, &x); err != nil {
				return []gen.Diag{{Node: &n.ID, Param: &k, Code: gen.DiagV03, Level: gen.DiagLevelError, Msg: "参数不是 JSON"}}
			}
			p[k] = x
		}
	}
	o, err := optionsFor(p)
	var ds []gen.Diag
	if err != nil {
		ds = diag(err.Error())
	} else {
		_, ds = e.compile(o.recipe, view)
	}
	out := append([]gen.Diag(nil), ds...)
	for i := range out {
		out[i].Node = &n.ID
	}
	return out
}

func user(err error) error { return exec.Fail(gen.FailureClassUserInput, err) }

func detached(v exec.Value) exec.Value {
	a := v.AssemblyValue()
	v.Data, v.Inherit, v.TaintSrc = a.Data, a.Inherit, a.TaintSrc
	return v
}
func (e *Executor) prepare(rc exec.RunCtx, in exec.Inputs) (options, *ctxasm.Plan, Model, error) {
	o, err := optionsFor(rc.Params())
	if err != nil {
		return o, nil, Model{}, user(err)
	}
	if rc.View() == nil {
		return o, nil, Model{}, errors.New("缺少冻结配方视图")
	}
	plan, ds := e.compile(o.recipe, rc.View())
	for _, d := range ds {
		if d.Level == gen.DiagLevelError {
			return o, nil, Model{}, user(errors.New(d.Msg))
		}
	}
	if e.ResolveModel == nil || e.PublishPacket == nil || rc.RunID() == "" || rc.Loc().NodeID == "" {
		return o, nil, Model{}, errors.New("缺少运行位置、模型规格解析器或可信发布钩子")
	}
	var model *exec.Value
	for _, x := range in {
		switch x.Port {
		case "in":
		case "model":
			resource, _ := x.Value.Data.(map[string]any)
			if model != nil || x.Value.Partial || x.Value.Type != "资源引用@1" || resource["kind"] != "模型" {
				return o, nil, Model{}, user(errors.New("model 必须是单个完整的模型资源引用"))
			}
			// ResolveModel validates the ref against the frozen provider configuration.
			v := detached(x.Value)
			model = &v
		default:
			return o, nil, Model{}, user(fmt.Errorf("未知装配输入端口 %q", x.Port))
		}
	}
	spec, err := e.ResolveModel(rc, model)
	if err == nil && spec.Counter == nil {
		err = errors.New("缺少模型计数器")
	}
	return o, plan, spec, err
}

// Only hydrate an execution-layer spill. A ref mentioned in business data
// (including pointer text) is not authority to read a workspace blob.
func assemblyInput(rc exec.RunCtx, v exec.Value) (ctxasm.Value, error) {
	a := v.AssemblyValue()
	if a.Data != nil || a.Ref == "" {
		return a, nil
	}
	if rc.Blobs() == nil {
		return a, errors.New("无法读取引用输入：缺少工作区")
	}
	rd, _, err := rc.Blobs().Get(rc, a.Ref)
	if err != nil {
		return a, err
	}
	defer func() { _ = rd.Close() }()
	d := json.NewDecoder(rd)
	d.UseNumber()
	if err = d.Decode(&a.Data); err != nil {
		return a, err
	}
	if err = d.Decode(new(any)); err != io.EOF {
		if err == nil {
			err = errors.New("输入引用含多份 JSON")
		}
		return a, err
	}
	return a, nil
}

func output(rc exec.RunCtx, typ string, data any, p ctxasm.Packet, partial bool) (exec.Value, error) {
	b, err := json.Marshal(data)
	if err != nil {
		return exec.Value{}, err
	}
	// Detach metadata AND inline business data from the trusted packet.
	a := (exec.Value{Inherit: p.Inherit, TaintSrc: p.TaintSrc}).AssemblyValue()
	v := exec.Value{Type: typ, Taint: p.Taint, TaintSrc: a.TaintSrc, Inherit: a.Inherit, Partial: partial}
	if len(b) <= inlineLimit {
		v.Data = (exec.Value{Data: data}).AssemblyValue().Data
		return v, nil
	}
	if rc.Blobs() == nil {
		return v, errors.New("大输出缺少工作区")
	}
	v.Ref, err = rc.Blobs().Put(rc, bytes.NewReader(b), "application/json")
	return v, err
}

func (e *Executor) Run(rc exec.RunCtx, in exec.Inputs) (exec.Outputs, error) {
	if err := rc.Err(); err != nil {
		return nil, err
	}
	o, plan, m, err := e.prepare(rc, in)
	if err != nil {
		return nil, err
	}
	var vals []ctxasm.Value
	partial := false
	for _, x := range in {
		if x.Port != "in" {
			continue
		}
		a, err := assemblyInput(rc, x.Value)
		if err != nil {
			return nil, fmt.Errorf("读取装配输入：%w", err)
		}
		vals = append(vals, a)
		partial = partial || x.Value.Partial
	}
	pkt, err := ctxasm.Assemble(rc, plan, vals, ctxasm.Env{View: rc.View(), Blobs: rc.Blobs(), Counter: m.Counter, Caps: m.Caps, Overhead: m.Overhead, Summarizer: m.InternalAgent, Budget: &o.budget, OnOverflow: o.mode})
	if err != nil {
		return nil, err
	}
	data := pkt.Value()
	v, err := output(rc, "上下文包@1", data, pkt, partial)
	if err != nil {
		return nil, err
	}
	d, err := output(rc, "列表[任意]", data["dropped"], pkt, partial)
	if err != nil {
		return nil, err
	}
	if err = rc.Err(); err != nil {
		return nil, err
	}
	if err = e.PublishPacket(rc, detached(v), pkt, pkt.Event()); err != nil {
		return nil, err
	}
	for _, w := range pkt.Warnings {
		rc.Log(slog.LevelWarn, w)
	}
	return exec.Outputs{"context": v, "dropped": d}, nil
}

func (e *Executor) CacheKey(rc exec.RunCtx, in exec.Inputs) (string, bool) {
	if e.ReuseStamp == nil || rc.Err() != nil || rc.View() == nil || rc.View().Hash() == "" {
		return "", false
	}
	o, p, m, err := e.prepare(rc, in)
	if err != nil {
		return "", false
	}
	stamp, ok := e.ReuseStamp(rc, in)
	if !ok || stamp == "" || rc.Err() != nil {
		return "", false
	}
	// Include the lossless input digest too: graph.Canonical normalizes JSON numbers.
	b, err := json.Marshal(in)
	if err != nil {
		return "", false
	}
	return exec.Key(e.Kind(), exec.Params{"recipe": p.Ref, "budget": o.budget, "on_overflow": o.mode}, in, []any{rc.RunID(), rc.Loc(), rc.View().Hash(), m.Caps.Window, m.Caps.MaxOutput, m.Overhead, m.Caps.Tokenizer, stamp, graph.HashBytes(b)})
}
