// Package tool implements the 工具 node. The run supplies the policy-bound handle;
// this package neither invokes an implementation directly nor stores cached results.
package tool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/mio-cc/anywhere-door/engine/ctxasm"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
	js "github.com/santhosh-tekuri/jsonschema/v6"
)

// Executor is stateless; the zero value is ready to register.
type Executor struct{}

var _ exec.Executor = (*Executor)(nil)
var _ exec.Cacheable = (*Executor)(nil)

func (Executor) Kind() string    { return string(gen.NodeTypeTool) }
func (Executor) Caps() exec.Caps { return exec.Caps{Tools: true} }

// ReuseAuthorizer is optional on the *bound handle*, not on the unbound tool.
// On every lookup the runtime must positively authorize this actor, location,
// exact args and taint, and guarantee that reusing the complete output (including
// all refs) is safe in this run. The opaque, non-secret stamp must change when
// dependencies, tool version, policy or reference visibility invalidate reuse.
// This check must not execute the tool. Uncertainty means ("", false).
type ReuseAuthorizer interface {
	AuthorizeReuse(ctx context.Context, args json.RawMessage, taint bool) (stamp string, ok bool)
}

type settings struct {
	id   string
	opts exec.ToolOpts
	args map[string]any
	typ  *schema.Type
}

func bad(format string, args ...any) error {
	return exec.Fail(gen.FailureClassUserInput, fmt.Errorf(format, args...))
}
func text(p exec.Params, key, fallback string) (string, error) {
	v, ok := p[key]
	if !ok {
		return fallback, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", bad("%s 必须是字符串", key)
	}
	if s == "" {
		return fallback, nil
	}
	return s, nil
}
func parse(p exec.Params, view schema.View) (s settings, err error) {
	if s.id, err = text(p, "tool", "builtin:search"); err != nil {
		return s, err
	}
	risk, err := text(p, "risk", "L0")
	if err != nil {
		return s, err
	}
	if s.opts.MinRisk, err = tools.ParseRisk(risk); err != nil {
		return s, exec.Fail(gen.FailureClassUserInput, err)
	}
	s.opts.Rate = 10
	if v, ok := p["rate"]; ok {
		// Marshal numeric Go representations alike, but never coerce strings,
		// booleans or fractional values into a more permissive integer.
		raw, e := json.Marshal(v)
		if e != nil || len(raw) == 0 || raw[0] < '0' || raw[0] > '9' {
			return s, bad("rate 必须是 1–120 的整数")
		}
		n, ok := new(big.Rat).SetString(string(raw))
		if !ok || !n.IsInt() || !n.Num().IsInt64() || n.Sign() <= 0 || n.Num().Int64() > 120 {
			return s, bad("rate 必须是 1–120 的整数")
		}
		s.opts.Rate = int(n.Num().Int64())
	}
	trim, err := text(p, "trim", string(tools.TrimRelevant))
	if err != nil {
		return s, err
	}
	s.opts.Trim.Mode = tools.TrimMode(trim)
	switch s.opts.Trim.Mode {
	case tools.TrimRelevant, tools.TrimHead, tools.TrimNone:
	default:
		return s, bad("不支持的 trim 策略 %q", trim)
	}
	if v, ok := p["keep_pointer"]; ok && v != true {
		return s, bad("keep_pointer 已由内核锁定为 true")
	}
	if v, ok := p["args"]; ok {
		var valid bool
		s.args, valid = v.(map[string]any)
		if !valid || s.args == nil {
			return s, bad("args 必须是对象")
		}
	}
	ref, err := text(p, "result_type", "任意")
	if err != nil {
		return s, err
	}
	s.typ, err = schema.Parse(ref)
	if err != nil || s.typ.HasVar() {
		return s, bad("result_type 不是具体类型：%q", ref)
	}
	leaf := s.typ
	for leaf.Kind == schema.List {
		leaf = leaf.Elem
	}
	if leaf.Kind == schema.Named {
		if view == nil {
			return s, bad("没有 result_type %s 的类型定义", leaf)
		}
		if sch, ok := view.TypeSchema(leaf.String()); !ok || sch == nil {
			return s, bad("result_type %s 未注册", leaf)
		}
	}
	return s, nil
}

func (Executor) Validate(n *graph.Node, _ *graph.Graph, v schema.View) []gen.Diag {
	diag := gen.Diag{Code: gen.DiagV03, Level: gen.DiagLevelError}
	if n == nil {
		diag.Msg = "缺少工具节点"
		return []gen.Diag{diag}
	}
	diag.Node = &n.ID
	p := exec.Params{}
	if n.Params != nil {
		for k, b := range *n.Params {
			val, err := decode(b)
			if err != nil {
				diag.Msg = "参数不是 JSON：" + k
				diag.Param = &k
				return []gen.Diag{diag}
			}
			p[k] = val
		}
	}
	if _, err := parse(p, v); err != nil {
		diag.Msg = err.Error()
		return []gen.Diag{diag}
	}
	return nil
}
func decode(b json.RawMessage) (any, error) {
	if !json.Valid(b) {
		return nil, errors.New("不是合法 JSON")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	err := d.Decode(&v)
	return v, err
}

type invocation struct {
	settings
	handle           tools.Handle
	def              tools.Def
	endpoint, result bool
	final            json.RawMessage
	metadata         exec.Value
}

func prepare(rc exec.RunCtx, in exec.Inputs) (c invocation, err error) {
	c.endpoint, c.result = rc.HasOutput("endpoint"), rc.HasOutput("result")
	if !c.endpoint && !c.result {
		return c, nil
	}
	if c.settings, err = parse(rc.Params(), rc.View()); err != nil {
		return c, err
	}
	switch limit := rc.ToolRateLimit(c.id); {
	case limit < 0:
		return c, exec.Fail(gen.FailureClassAuthDenied, fmt.Errorf("工具 %q 的运行速率上限无效：%w", c.id, exec.ErrCapDenied))
	case limit > 0:
		c.opts.Rate = min(limit, c.opts.Rate)
	}
	c.handle, err = rc.Tool(c.id, c.opts)
	if err != nil {
		return c, exec.Fail(exec.ClassOf(err), fmt.Errorf("工具 %q：%w", c.id, err))
	}
	if c.handle == nil {
		return c, bad("工具 %q 未注册", c.id)
	}
	c.def = c.handle.Def()
	c.def.Input = slices.Clone(c.def.Input)
	if c.def.ID != c.id || c.def.Risk < c.opts.MinRisk || c.def.Risk > tools.RiskL3 {
		return c, exec.Fail(gen.FailureClassAuthDenied, fmt.Errorf("工具 %q 的句柄不符合所请求的身份或风险下限：%w", c.id, exec.ErrCapDenied))
	}
	if c.result {
		c.final, c.metadata, err = arguments(c, rc.View(), in)
		if err == nil {
			err = validateArguments(c.def.Input, c.final)
		}
	}
	return c, err
}

// validateArguments 校验最终 JSON，不加载外部资源，不将定义或参数原文放进错误。
func validateArguments(input, final json.RawMessage) error {
	if !json.Valid(input) {
		return bad("工具入参定义不是完整 JSON")
	}
	doc, err := js.UnmarshalJSON(bytes.NewReader(input))
	if err != nil {
		return bad("工具入参定义无效")
	}
	const uri = "urn:anydoor:tool-input"
	c := js.NewCompiler()
	c.DefaultDraft(js.Draft2020)
	c.UseLoader(js.SchemeURLLoader{})
	if err := c.AddResource(uri, doc); err != nil {
		return bad("工具入参定义无效")
	}
	s, err := c.Compile(uri)
	if err != nil {
		return bad("工具入参定义无效或依赖未提供资源")
	}
	v, err := decode(final)
	if err != nil {
		return bad("工具最终参数不是完整 JSON")
	}
	if err := s.Validate(v); err != nil {
		return bad("工具最终参数不符合入参定义")
	}
	return nil
}

// Use exactly the reserved static names in 工具.yaml, as schema.Ports does.
func arguments(c invocation, view schema.View, in exec.Inputs) (json.RawMessage, exec.Value, error) {
	_, fields := schema.ExpandSchema(c.def.Input, []string{"request", "endpoint", "result", "tool", "risk", "rate", "args", "result_type", "trim", "keep_pointer"})
	ports := make(map[string]string, len(fields))
	for _, f := range fields {
		ports[f.Port] = f.Key
	}
	args := make(map[string]any, len(c.args))
	var request *exec.Value
	used := make([]bool, len(in))
	reqIndex := -1
	for i, x := range in {
		if x.Port == "request" {
			if request != nil {
				return nil, exec.Value{}, bad("request 重复接线")
			}
			request = &in[i].Value
			reqIndex = i
			continue
		}
		key, ok := ports[x.Port]
		if !ok {
			return nil, exec.Value{}, bad("工具 %q 没有输入端口 %q", c.id, x.Port)
		}
		if _, dup := args[key]; dup {
			return nil, exec.Value{}, bad("端口 %q 重复接线", x.Port)
		}
		args[key] = x.Value.Data
		used[i] = true
	}
	resolver := requestResolver{request: request}
	for k, v := range c.args {
		if _, wired := args[k]; wired {
			continue
		}
		val, err := resolver.expand(v)
		if err != nil {
			return nil, exec.Value{}, err
		}
		args[k] = val
	}
	if resolver.used {
		used[reqIndex] = true
	}
	b, err := json.Marshal(args)
	if err != nil {
		return nil, exec.Value{}, bad("工具 %q 的最终参数不能编码为 JSON", c.id)
	}
	var meta exec.Value
	var carried []ctxasm.Value
	for i, x := range in {
		if !used[i] {
			continue
		}
		v := x.Value
		meta.Taint = meta.Taint || v.Taint
		meta.TaintSrc = mergeSources(meta.TaintSrc, v.TaintSrc)
		a := v.AssemblyValue()
		if view == nil && a.Type != "" {
			t, e := schema.Parse(a.Type)
			if e == nil {
				for t.Kind == schema.List {
					t = t.Elem
				}
				if t.Kind == schema.Named {
					return nil, exec.Value{}, exec.Fail(gen.FailureClassInternal, errors.New("缺少用于传播输入约束的冻结类型视图"))
				}
			}
		}
		carried = append(carried, a)
	}
	meta.Inherit = ctxasm.Carry(carried, view)
	return b, meta, nil
}
func mergeSources(dst, src []string) []string {
	for _, s := range src {
		if s != "" && !slices.Contains(dst, s) {
			dst = append(dst, s)
		}
	}
	return dst
}

type requestResolver struct {
	request *exec.Value
	used    bool
}

func (r *requestResolver) expand(v any) (any, error) {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			v, err := r.expand(item)
			if err != nil {
				return nil, err
			}
			out[k] = v
		}
		return out, nil
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			v, err := r.expand(item)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	case string:
		return r.interpolate(x)
	default:
		return v, nil
	}
}
func (r *requestResolver) interpolate(s string) (any, error) {
	var out strings.Builder
	whole := true
	for {
		before, rest, ok := strings.Cut(s, "{{")
		if !ok {
			out.WriteString(s)
			return out.String(), nil
		}
		out.WriteString(before)
		expr, after, ok := strings.Cut(rest, "}}")
		if !ok {
			return nil, bad("args 中的模板没有闭合")
		}
		parts := strings.Split(strings.TrimSpace(expr), ".")
		if len(parts) < 2 || parts[0] != "inputs" || parts[1] != "request" || r.request == nil {
			return nil, bad("args 模板需要有效的 inputs.request 输入")
		}
		r.used = true
		val := r.request.Data
		for _, k := range parts[2:] {
			obj, _ := val.(map[string]any)
			val, ok = obj[k]
			if !ok || k == "" {
				return nil, bad("args 模板找不到 request 字段 %q", k)
			}
		}
		if whole && before == "" && after == "" {
			return val, nil
		}
		whole = false
		if text, ok := val.(string); ok {
			out.WriteString(text)
		} else {
			b, e := json.Marshal(val)
			if e != nil {
				return nil, bad("request 字段不是 JSON")
			}
			out.Write(b)
		}
		s = after
	}
}

func (Executor) Run(rc exec.RunCtx, in exec.Inputs) (exec.Outputs, error) {
	c, err := prepare(rc, in)
	if err != nil {
		return nil, err
	}
	out := exec.Outputs{}
	if c.endpoint {
		out["endpoint"] = exec.Value{Type: "工具端点@1", Data: map[string]any{"tool": c.id, "schema_ref": c.id, "risk": c.def.Risk.String(), "rate": c.opts.Rate}}
	}
	if c.result {
		r, err := c.handle.Call(rc, c.final, c.metadata.Taint)
		if err != nil {
			return nil, exec.Fail(exec.ClassOf(err), err)
		}
		v, err := c.output(r, rc.View())
		if err != nil {
			return nil, err
		}
		out["result"] = v
	}
	return out, nil
}
func (c invocation) output(r tools.Result, view schema.View) (exec.Value, error) {
	v := c.metadata
	if r.Ref == "" {
		return exec.Value{}, exec.Fail(gen.FailureClassInternal, errors.New("工具句柄未返回原文引用"))
	}
	v.Ref = r.Ref
	v.Type = c.typ.String()
	v.Taint = v.Taint || r.Taint || c.def.TaintsResult
	v.TaintSrc = mergeSources(v.TaintSrc, r.TaintSrc)
	// Data is the structured result. With text-only/large results retain the
	// wrapper's selected text, never read the untrimmed workspace blob here.
	v.Data = r.Summary
	if len(r.Data) > 0 {
		var err error
		v.Data, err = decode(r.Data)
		if err != nil {
			return exec.Value{}, exec.Fail(gen.FailureClassFormatInvalid, err)
		}
	} else if len(r.Snippets) > 0 {
		parts := make([]string, len(r.Snippets))
		for i, s := range r.Snippets {
			parts[i] = s.Text
		}
		v.Data = strings.Join(parts, "\n")
	}
	if !matches(c.typ, v.Data, view) {
		return exec.Value{}, exec.Fail(gen.FailureClassFormatInvalid, fmt.Errorf("工具 %q 的结果不符合 %s", c.id, c.typ))
	}
	return v, nil
}
func matches(t *schema.Type, v any, view schema.View) bool {
	switch t.Kind {
	case schema.Any:
		return true
	case schema.List:
		xs, ok := v.([]any)
		if !ok {
			return false
		}
		for _, x := range xs {
			if !matches(t.Elem, x, view) {
				return false
			}
		}
		return true
	case schema.Named:
		s, ok := view.TypeSchema(t.String())
		return ok && s != nil && s.Validate(v) == nil
	}
	return false
}

func (e Executor) CacheKey(rc exec.RunCtx, in exec.Inputs) (string, bool) {
	if !rc.HasOutput("result") || rc.RunID() == "" || rc.Loc().NodeID == "" || rc.Err() != nil {
		return "", false
	}
	c, err := prepare(rc, in)
	if err != nil || c.def.Risk != tools.RiskL0 {
		return "", false
	}
	auth, ok := c.handle.(ReuseAuthorizer)
	if !ok {
		return "", false
	}
	stamp, ok := auth.AuthorizeReuse(rc, slices.Clone(c.final), c.metadata.Taint)
	if !ok || stamp == "" || rc.Err() != nil {
		return "", false
	}
	p := exec.Params{"tool": c.id, "risk": c.def.Risk.String(), "rate": c.opts.Rate, "trim": string(c.opts.Trim.Mode), "result_type": c.typ.String(), "keep_pointer": true, "args": c.args}
	// Keep the exact encoded args too: graph.Canonical normalizes numbers via
	// float64; distinct large integers in args or propagated constraints must
	// never share a result. Marshal orders JSON object keys deterministically.
	inherit, err := json.Marshal(c.metadata.Inherit)
	if err != nil {
		return "", false
	}
	return exec.Key(e.Kind(), p, in, []any{rc.RunID(), rc.Loc(), stamp, string(c.final), string(inherit), c.endpoint, c.result})
}
