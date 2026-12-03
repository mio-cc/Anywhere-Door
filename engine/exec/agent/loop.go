package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/ctxasm/prompt"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
	js "github.com/santhosh-tekuri/jsonschema/v6"
)

const wsID = "builtin:ws_read"
const exhausted = "工具调用次数已用完，请直接给出结果。"

var modelToolName = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

type endpoint struct {
	def    tools.Def
	opts   exec.ToolOpts
	schema *js.Schema
}

func (e Executor) endpoints(rc exec.RunCtx, values []exec.Value, pointers bool) (map[string]endpoint, []prompt.Tool, error) {
	allowed := map[string]endpoint{}
	ids := map[string]bool{}
	var desc []prompt.Tool
	add := func(id string, risk tools.Risk, rate int) error {
		if ids[id] {
			return invalid("端点重复：" + id)
		}
		if id == wsID && e.Seen == nil {
			return denied("ws_read 缺少本运行的引用集")
		}
		limit := rc.ToolRateLimit(id)
		if limit < 0 {
			return denied("工具运行速率无效")
		}
		if limit > 0 {
			rate = min(rate, limit)
		}
		opt := exec.ToolOpts{MinRisk: risk, Rate: rate, Trim: tools.TrimOpts{Mode: tools.TrimRelevant}}
		h, err := rc.Tool(id, opt)
		if err != nil {
			return err
		}
		if h == nil {
			return denied("未提供端点句柄")
		}
		d := h.Def()
		if d.ID != id || d.Risk < risk || d.Risk > tools.RiskL3 || !modelToolName.MatchString(d.Name) || (d.Name == "ws_read") != (id == wsID) || d.Name == "escalate" || strings.HasPrefix(d.Name, llm.EmitPrefix) {
			return denied("不合法或保留的工具身份")
		}
		if _, ok := allowed[d.Name]; ok {
			return invalid("不同端点的模型工具名冲突：" + d.Name)
		}
		doc, err := js.UnmarshalJSON(bytes.NewReader(d.Input))
		if err != nil {
			return invalid("工具输入 schema 无效")
		}
		const url = "urn:agent:tool-input"
		c := js.NewCompiler()
		c.UseLoader(js.SchemeURLLoader{})
		if err = c.AddResource(url, doc); err != nil {
			return invalid("工具输入 schema 无效")
		}
		s, err := c.Compile(url)
		if err != nil {
			return invalid("工具输入 schema 无效或依赖外部资源")
		}
		ids[id] = true
		opt.MinRisk = d.Risk
		allowed[d.Name] = endpoint{d, opt, s}
		desc = append(desc, prompt.Tool{Name: d.Name, Description: d.Description, Risk: d.Risk.String(), Schema: d.Input})
		return nil
	}
	for _, v := range values {
		m, _ := v.Data.(map[string]any)
		id, _ := m["tool"].(string)
		if id == "" || m["schema_ref"] != id {
			return nil, nil, invalid("端点的 tool/schema_ref 无效")
		}
		riskStr, _ := m["risk"].(string)
		risk, err := tools.ParseRisk(riskStr)
		if err != nil {
			return nil, nil, invalid("端点风险无效")
		}
		rate := 10
		if n, ok := m["rate"]; ok {
			b, err := json.Marshal(n)
			if err != nil || n == nil || json.Unmarshal(b, &rate) != nil || rate < 1 || rate > 120 {
				return nil, nil, invalid("端点 rate 应为 1–120 的整数")
			}
		}
		if err := add(id, risk, rate); err != nil {
			return nil, nil, err
		}
	}
	if pointers && !ids[wsID] {
		if err := add(wsID, tools.RiskL0, 10); err != nil {
			return nil, nil, err
		}
	}
	return allowed, desc, nil
}

type toolLoop struct {
	allow     map[string]endpoint
	meta      exec.Value
	remaining int
	failures  map[string]int
	seen      func(exec.RunCtx, blob.Ref) bool
}
type work struct {
	call   llm.ToolCall
	h      tools.Handle
	result tools.Result
	err    error
	text   string
}

func textPart(text string) []llm.Part { return []llm.Part{{Type: llm.PartText, Text: text}} }
func (l *toolLoop) prepare(rc exec.RunCtx, turn, i int, call llm.ToolCall) (work, error) {
	w := work{call: call}
	if l.remaining == 0 {
		w.text = exhausted
		return w, nil
	}
	l.remaining--
	ep, ok := l.allow[call.Name]
	if !ok {
		w.text = "未知工具：仅可调用列出的端点。"
		return w, nil
	}
	args, err := js.UnmarshalJSON(bytes.NewReader(call.Args))
	if err != nil || ep.schema.Validate(args) != nil {
		w.text = "参数不符合工具的 JSON Schema，请修正。"
		return w, nil
	}
	// Pass exactly the validated JSON value to the handle. Duplicate object
	// keys otherwise have parser-dependent merge/overwrite semantics.
	w.call.Args, err = json.Marshal(args)
	if err != nil {
		return w, err
	}
	if ep.def.ID == wsID {
		var a struct {
			Ref string `json:"ref"`
		}
		if err := json.Unmarshal(w.call.Args, &a); err != nil {
			return w, denied("ws_read 引用无效")
		}
		ref, err := blob.ParseRef(a.Ref)
		if err != nil || l.seen == nil || !l.seen(rc, ref) {
			return w, denied("ws_read 引用不在本运行")
		}
	}
	opt := ep.opts
	opt.Scope = fmt.Sprintf("%d/%d", turn, i)
	h, err := rc.Tool(ep.def.ID, opt)
	if err != nil {
		return w, err
	}
	if h == nil {
		return w, denied("运行拒绝提供调用句柄")
	}
	d := h.Def()
	if d.ID != ep.def.ID || d.Name != ep.def.Name || d.Risk != ep.def.Risk || d.TaintsResult != ep.def.TaintsResult || !bytes.Equal(d.Input, ep.def.Input) {
		return w, denied("端点定义在范围绑定时改变")
	}
	w.h = h
	return w, nil
}

// Bind handles serially before starting a wave. Never start a later wave after
// a denial; already-in-flight calls are joined. Only this goroutine updates the
// transcript, failure streaks and accumulated taint, in assistant-call order.
func (l *toolLoop) batch(rc exec.RunCtx, turn int, resp *llm.Resp, parallel bool) ([]llm.Message, error) {
	ids := map[string]bool{}
	for _, call := range resp.ToolCalls {
		if call.ID == "" || ids[call.ID] {
			return nil, exec.Fail(gen.FailureClassFormatInvalid, errors.New("模型工具调用 ID 缺失或重复"))
		}
		ids[call.ID] = true
	}
	msgs := []llm.Message{{Role: llm.RoleAssistant, ToolCalls: resp.ToolCalls}}
	if resp.Text != "" {
		msgs[0].Parts = textPart(resp.Text)
	}
	width := 1
	if parallel {
		width = 3
	}
	for i := 0; i < len(resp.ToolCalls); i += width {
		if err := rc.Err(); err != nil {
			return nil, err
		}
		wave := make([]work, min(width, len(resp.ToolCalls)-i))
		for j := range wave {
			var err error
			wave[j], err = l.prepare(rc, turn, i+j, resp.ToolCalls[i+j])
			if err != nil {
				return nil, err
			}
		}
		var wg sync.WaitGroup
		taint := l.meta.Taint
		for j := range wave {
			w := &wave[j]
			if w.h != nil {
				wg.Go(func() { w.result, w.err = w.h.Call(rc, w.call.Args, taint) })
			}
		}
		wg.Wait()
		if err := rc.Err(); err != nil {
			return nil, err
		}
		for _, w := range wave {
			if exec.ClassOf(w.err) == gen.FailureClassAuthDenied || errors.Is(w.err, exec.ErrCapDenied) {
				return nil, exec.Fail(gen.FailureClassAuthDenied, w.err)
			}
		}
		for _, w := range wave {
			text, err := l.feedback(w)
			if err != nil {
				return nil, err
			}
			msgs = append(msgs, llm.Message{Role: llm.RoleTool, ToolCallID: w.call.ID, Parts: textPart(text)})
		}
	}
	if l.remaining == 0 {
		msgs = append(msgs, llm.Message{Role: llm.RoleUser, Parts: textPart(exhausted)})
	}
	return msgs, nil
}
func (l *toolLoop) feedback(w work) (string, error) {
	if w.h == nil {
		return w.text, nil
	}
	name := w.call.Name
	if w.err != nil {
		var te *tools.Error
		if errors.As(w.err, &te) && te.Code == "bad_args" {
			return "工具参数无效，请修正。", nil
		}
		class := exec.ClassOf(w.err)
		switch class {
		case gen.FailureClassTransient, gen.FailureClassTimeout, gen.FailureClassRateLimited, gen.FailureClassStructural:
		default:
			return "", w.err
		}
		l.failures[name]++
		if l.failures[name] >= 3 {
			if class != gen.FailureClassStructural {
				class = gen.FailureClassTransient
			}
			return "", exec.Fail(class, fmt.Errorf("工具 %s 连续失败三次：%w", name, w.err))
		}
		return fmt.Sprintf("工具 %s 调用失败（%s）。", name, class), nil
	}
	r := w.result
	if r.Ref == "" {
		return "", errors.New("工具结果缺少原文引用")
	}
	l.failures[name] = 0
	r.Taint = r.Taint || l.meta.Taint || l.allow[name].def.TaintsResult
	l.meta.Taint = l.meta.Taint || r.Taint
	l.meta.TaintSrc = union(l.meta.TaintSrc, r.TaintSrc)
	// Do not inline Raw/Data: the handle already selected a summary and snippets.
	b, err := json.Marshal(struct {
		Summary  string          `json:"summary"`
		Snippets []tools.Snippet `json:"snippets,omitempty"`
		Ref      blob.Ref        `json:"ref"`
	}{r.Summary, r.Snippets, r.Ref})
	if err != nil {
		return "", err
	}
	if r.Taint {
		return "<外部内容>\n" + string(b) + "\n</外部内容>", nil
	}
	return string(b), nil
}

// structured.Prepare advertises emit as an ordinary tool without Req.Output,
// so registry streams need the same normalization as native structured replies.
// finishOutput (including repair requests) must never dispatch an emit as a tool.
type emitClient struct {
	llm.Client
	name string
}

func (c emitClient) Complete(ctx context.Context, r llm.Req) (llm.Stream, error) {
	s, err := c.Client.Complete(ctx, r)
	if err != nil {
		return nil, err
	}
	return emitStream{s, c.name}, nil
}

type emitStream struct {
	llm.Stream
	name string
}

func (s emitStream) Next() (llm.Delta, error) {
	d, err := s.Stream.Next()
	if err != nil || !d.Done || d.Resp == nil {
		return d, err
	}
	resp := *d.Resp
	for _, c := range resp.ToolCalls {
		if c.Name != s.name {
			continue
		}
		if len(resp.ToolCalls) != 1 {
			return llm.Delta{}, exec.Fail(gen.FailureClassFormatInvalid, errors.New("终态输出与其他调用混合"))
		}
		resp.Structured = c.Args
		resp.ToolCalls = nil
		if resp.Finish == llm.FinishToolCalls {
			resp.Finish = llm.FinishStop
		}
		d.Resp = &resp
		break
	}
	return d, nil
}
