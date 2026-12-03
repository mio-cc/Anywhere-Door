package exec

import (
	"context"
	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
	"log/slog"
)

type RunCtx interface {
	context.Context
	RunID() string
	Loc() gen.Loc
	Node() *graph.Node
	Params() Params
	Meta() map[string]any
	View() schema.View
	HasOutput(port string) bool
	HasProvider(name string) bool
	Blobs() blob.Store
	Log(level slog.Level, msg string, kv ...any)
	LLM(provider, model string) (llm.Client, error)
	ToolRateLimit(id string) int
	Tool(id string, opt ToolOpts) (tools.Handle, error)
}
type ToolOpts struct {
	Scope   string
	MinRisk tools.Risk
	Rate    int
	Trim    tools.TrimOpts
}
type bound struct {
	RunCtx
	caps Caps
}

// Bind 只能收紧 base 的权限；授权目标及工具句柄仍由本次运行提供。
func Bind(base RunCtx, e Executor) RunCtx {
	var c Caps
	if !nilExecutor(e) {
		c = e.Caps()
		c.Model = c.Model && e.Kind() == string(gen.NodeTypeAgent)
	}
	return bound{base, c}
}
func (b bound) LLM(provider, model string) (llm.Client, error) {
	if !b.caps.Model {
		return nil, Fail(gen.FailureClassAuthDenied, ErrCapDenied)
	}
	return b.RunCtx.LLM(provider, model)
}
func (b bound) Tool(id string, opt ToolOpts) (tools.Handle, error) {
	if !b.caps.Tools {
		return nil, Fail(gen.FailureClassAuthDenied, ErrCapDenied)
	}
	return b.RunCtx.Tool(id, opt)
}
