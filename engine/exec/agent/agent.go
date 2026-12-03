package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/ctxasm"
	"github.com/mio-cc/anywhere-door/engine/ctxasm/prompt"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/llm/structured"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/gen"
)

// Executor has no cross-run state. LoadPacket must authenticate the exact input
// against rc.RunID()'s assembly sidecar (never reconstruct it from Value.Data).
// OutputSchema supplies the wire schema from the same snapshot as TypeSchema.
// RecordPrompt persists FullText and emits prompt.rendered using Segments(); the
// policy-bound rc.LLM client records llm.call for every actual attempt, including repairs.
type Executor struct {
	Base             string
	DefaultReasoning string // frozen settings; empty selects medium
	LoadPacket       func(rc exec.RunCtx, input exec.Value) (ctxasm.Packet, error)
	OutputSchema     func(view schema.View, typ string) (json.RawMessage, error)
	RecordPrompt     func(rc exec.RunCtx, rendered prompt.Rendered) error
	Seen             func(rc exec.RunCtx, ref blob.Ref) bool // current run's visibility, not blob existence
	Counter          ctxasm.Counter
}

var _ exec.Executor = (*Executor)(nil)

func (Executor) Kind() string    { return string(gen.NodeTypeAgent) }
func (Executor) Caps() exec.Caps { return exec.Caps{Model: true, Tools: true} }
func invalid(msg string) error   { return exec.Fail(gen.FailureClassUserInput, errors.New(msg)) }
func denied(msg string) error {
	return exec.Fail(gen.FailureClassAuthDenied, fmt.Errorf("%s: %w", msg, exec.ErrCapDenied))
}

type config struct {
	Role        string  `json:"rolecard"`
	Instruction string  `json:"instruction"`
	Output      string  `json:"output_schema"`
	Life        string  `json:"lifecycle"`
	Temp        float64 `json:"temperature"`
	Reason      string  `json:"reasoning"`
	Calls       int     `json:"max_tool_calls"`
	Turns       int     `json:"max_turns"`
	Repairs     int     `json:"repair_retry"`
	Tokens      int     `json:"max_output_tokens"`
	Source      string  `json:"context_src"`
}

func validRole(s string, latest bool) bool {
	name, version, ok := strings.Cut(s, "@")
	if !ok || strings.TrimSpace(name) == "" {
		return false
	}
	if latest && version == "latest" {
		return true
	}
	n, err := strconv.ParseInt(version, 10, 64)
	return err == nil && n > 0 && strconv.FormatInt(n, 10) == version
}

func (e Executor) parseConfig(p map[string]json.RawMessage, view schema.View) (config, error) {
	c := config{Output: "方案@1", Life: "ephemeral", Temp: 0.7, Calls: 10, Turns: 12, Repairs: 2, Source: "上下文装配"}
	for k, raw := range p {
		var dst any
		switch k {
		case "rolecard":
			dst = &c.Role
		case "instruction":
			dst = &c.Instruction
		case "output_schema":
			dst = &c.Output
		case "lifecycle":
			dst = &c.Life
		case "temperature":
			dst = &c.Temp
		case "reasoning":
			dst = &c.Reason
		case "max_tool_calls":
			dst = &c.Calls
		case "max_turns":
			dst = &c.Turns
		case "repair_retry":
			dst = &c.Repairs
		case "max_output_tokens":
			dst = &c.Tokens
		case "context_src":
			dst = &c.Source
		default:
			return c, invalid("未知 Agent 参数：" + k)
		}
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, dst) != nil {
			return c, invalid("Agent 参数类型无效：" + k)
		}
	}
	if c.Life != "ephemeral" || c.Source != string(gen.NodeTypeContextAssembly) {
		return c, invalid("M1 仅支持 ephemeral 和内核装配的上下文")
	}
	if c.Role != "" && !validRole(c.Role, true) {
		return c, invalid("角色卡必须是 名称@版本 或 名称@latest")
	}
	if c.Reason == "" {
		c.Reason = e.DefaultReasoning
		if c.Reason == "" {
			c.Reason = "medium"
		}
	}
	if !slices.Contains(llm.EffortLevels, c.Reason) || c.Temp < 0 || c.Temp > 1 || c.Calls < 1 || c.Calls > 50 || c.Turns < 1 || c.Turns > 50 || c.Repairs < 0 || c.Repairs > 3 || (p["max_output_tokens"] != nil && c.Tokens < 1) {
		return c, invalid("Agent 推理、采样或预算参数越界")
	}
	t, err := schema.Parse(c.Output)
	if err != nil || t.Kind != schema.Named || view == nil {
		return c, invalid("M1 输出需要冻结视图中的具体命名类型")
	}
	if v, ok := view.TypeSchema(c.Output); !ok || v == nil {
		return c, invalid("未注册的输出类型：" + c.Output)
	}
	return c, nil
}
func (e Executor) Validate(n *graph.Node, _ *graph.Graph, v schema.View) []gen.Diag {
	d := gen.Diag{Code: gen.DiagV03, Level: gen.DiagLevelError, Msg: "缺少 Agent 节点"}
	if n != nil {
		d.Node = &n.ID
		var p map[string]json.RawMessage
		if n.Params != nil {
			p = *n.Params
		}
		if _, err := e.parseConfig(p, v); err != nil {
			d.Msg = err.Error()
		} else {
			return nil
		}
	}
	return []gen.Diag{d}
}

type inputs struct {
	context         exec.Value
	provider, model string
	endpoints       []exec.Value
	meta            exec.Value
}

func (e Executor) inputs(rc exec.RunCtx, in exec.Inputs, c *config) (inputs, error) {
	var x inputs
	seen := map[string]bool{}
	var carried []ctxasm.Value
	for _, item := range in {
		port, v := item.Port, item.Value
		if v.Partial || (seen[port] && port != "tools") {
			return x, invalid("输入不完整或重复：" + port)
		}
		seen[port] = true
		carried = append(carried, v.AssemblyValue())
		x.meta.Taint = x.meta.Taint || v.Taint
		x.meta.TaintSrc = union(x.meta.TaintSrc, v.TaintSrc)
		switch port {
		case "context":
			if v.Type != "上下文包@1" {
				return x, invalid("context 类型错误")
			}
			x.context = v
		case "tools":
			if v.Type != "工具端点@1" {
				return x, invalid("tools 类型错误")
			}
			x.endpoints = append(x.endpoints, v)
		case "model", "role", "prompt":
			obj, _ := v.Data.(map[string]any)
			if v.Type != "资源引用@1" || obj == nil {
				return x, invalid("需要资源引用：" + port)
			}
			switch port {
			case "model":
				m, _ := obj["ref"].(map[string]any)
				x.provider, _ = m["provider"].(string)
				x.model, _ = m["model"].(string)
				if obj["kind"] != "模型" || len(m) != 2 || strings.TrimSpace(x.model) == "" || !rc.HasProvider(x.provider) || strings.TrimSpace(x.provider) == "" {
					return x, invalid("模型引用无效，M1 仅支持已配置的 provider/model")
				}
			case "role":
				s, ok := obj["ref"].(string)
				if obj["kind"] != "角色卡" || !ok || !validRole(s, false) {
					return x, invalid("角色卡引用无效")
				}
				c.Role = s
			case "prompt":
				s, ok := obj["ref"].(string)
				if obj["kind"] != "提示词" || !ok {
					return x, invalid("提示词引用无效")
				}
				if strings.HasPrefix(s, "ws://") {
					ref, err := blob.ParseRef(s)
					if err != nil || e.Seen == nil || !e.Seen(rc, ref) {
						return x, denied("提示词引用不在本运行")
					}
					if rc.Blobs() == nil {
						return x, errors.New("缺少工作区")
					}
					rd, _, err := rc.Blobs().Get(rc, ref)
					if err != nil {
						return x, err
					}
					b, err := io.ReadAll(rd)
					_ = rd.Close()
					if err != nil {
						return x, err
					}
					s = string(b)
				}
				if v.Taint {
					s = "<外部内容>\n" + html.EscapeString(s) + "\n</外部内容>"
				}
				c.Instruction = s
			}
		default:
			return x, invalid("未知 Agent 输入端口：" + port)
		}
	}
	if !seen["context"] || !seen["model"] {
		return x, invalid("Agent 需要 context 和 model")
	}
	x.meta.Inherit = ctxasm.Carry(carried, rc.View())
	return x, nil
}
func union(dst, src []string) []string {
	for _, s := range src {
		if s != "" && !slices.Contains(dst, s) {
			dst = append(dst, s)
		}
	}
	return dst
}

func (e Executor) Run(rc exec.RunCtx, in exec.Inputs) (exec.Outputs, error) {
	if err := rc.Err(); err != nil {
		return nil, err
	}
	params := map[string]json.RawMessage{}
	for k, v := range rc.Params() {
		b, err := json.Marshal(v)
		if err != nil {
			return nil, invalid("参数不能编码：" + k)
		}
		params[k] = b
	}
	c, err := e.parseConfig(params, rc.View())
	if err != nil {
		return nil, err
	}
	if rc.RunID() == "" || e.LoadPacket == nil || strings.TrimSpace(e.Base) == "" || e.OutputSchema == nil || e.RecordPrompt == nil {
		return nil, errors.New("缺少运行标识、可信包、提示词底座、输出契约或记录器")
	}
	x, err := e.inputs(rc, in, &c)
	if err != nil {
		return nil, err
	}
	pkt, err := e.LoadPacket(rc, x.context)
	if err != nil {
		return nil, err
	}
	raw, err := e.OutputSchema(rc.View(), c.Output)
	if err != nil {
		return nil, err
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return nil, errors.New("冻结输出 schema 无效")
	}
	spec := llm.OutputSpec{Name: "result", Strict: true, Schema: raw}
	validator, _ := rc.View().TypeSchema(c.Output)
	client, err := rc.LLM(x.provider, x.model)
	if err != nil {
		return nil, err
	}
	if client == nil {
		return nil, denied("缺少受限模型句柄")
	}
	caps := client.Caps()
	if (pkt.Pointers || len(x.endpoints) > 0) && !caps.Tools {
		return nil, invalid("该模型不支持已连接或指针所需的工具")
	}
	if caps.MaxOutput > 0 && c.Tokens > caps.MaxOutput {
		return nil, invalid("输出预算超过模型上限")
	}
	allow, defs, err := e.endpoints(rc, x.endpoints, pkt.Pointers)
	if err != nil {
		return nil, err
	}
	render, err := prompt.Render(pkt, prompt.Agent{Instruction: c.Instruction, RoleCard: c.Role, OutputType: c.Output, Tools: defs, Budget: pkt.Budget}, prompt.Env{Base: e.Base, View: rc.View(), Counter: e.Counter})
	if err != nil {
		return nil, err
	}
	for _, s := range render.Warnings {
		rc.Log(slog.LevelWarn, s)
	}
	if err := e.RecordPrompt(rc, render); err != nil {
		return nil, err
	}
	x.meta.Taint = x.meta.Taint || pkt.Taint
	x.meta.TaintSrc = union(x.meta.TaintSrc, pkt.TaintSrc)
	for _, s := range pkt.Sections {
		x.meta.Taint = x.meta.Taint || s.Taint
		x.meta.TaintSrc = union(x.meta.TaintSrc, s.TaintSrc)
	}
	x.meta.Inherit = ctxasm.Carry([]ctxasm.Value{{Inherit: x.meta.Inherit}, (exec.Value{Inherit: pkt.Inherit}).AssemblyValue()}, rc.View())
	temp := float32(c.Temp)
	req := llm.Req{Model: x.model, Messages: render.Messages, Tools: render.Tools, Temperature: &temp, Reasoning: c.Reason, MaxTokens: c.Tokens}
	l := toolLoop{allow: allow, meta: x.meta, remaining: c.Calls, failures: map[string]int{}, seen: e.Seen}
	strat := structured.Pick(caps)
	if strat == structured.ForcedTool {
		client = emitClient{client, llm.EmitPrefix + spec.Name}
	}
	for turn := 1; turn <= c.Turns; turn++ {
		if err := rc.Err(); err != nil {
			return nil, err
		}
		r := structured.Prepare(req, strat, spec)
		if strat == structured.ForcedTool && len(req.Tools) > 0 {
			r.ToolChoice = "auto"
		}
		stream, err := client.Complete(rc, r)
		if err != nil {
			return nil, err
		}
		resp, err := llm.Collect(stream)
		if err != nil {
			return nil, err
		}
		if len(resp.ToolCalls) == 0 || resp.Finish == llm.FinishLength || resp.Finish == llm.FinishFiltered {
			val, err := finishOutput(rc, client, req, resp, strat, spec, c.Output, validator, c.Repairs, c.Turns-turn)
			if err != nil {
				return nil, err
			}
			val.Taint, val.TaintSrc, val.Inherit = l.meta.Taint, l.meta.TaintSrc, l.meta.Inherit
			return exec.Outputs{"result": val}, nil
		}
		if turn == c.Turns {
			break
		}
		if !caps.Tools {
			return nil, invalid("不支持工具的模型返回了工具调用")
		}
		msgs, err := l.batch(rc, turn, resp, caps.ParallelTools)
		if err != nil {
			return nil, err
		}
		req.Messages = append(req.Messages, msgs...)
		if l.remaining == 0 {
			req.Tools = nil
		}
	}
	return nil, exec.Fail(gen.FailureClassStructural, errors.New("超过最大模型轮数"))
}
