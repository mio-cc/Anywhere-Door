// Package exectest 用显式注入的替身运行单个执行器，不启动调度器。
package exectest

import (
	"context"
	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
	"log/slog"
)

type Fixture struct {
	RunID      string
	Loc        gen.Loc
	Node       *graph.Node
	Params     exec.Params
	Meta       map[string]any
	View       schema.View
	Wired      map[string]bool
	Providers  map[string]bool
	Blobs      blob.Store
	LLM        func(provider, model string) (llm.Client, error)
	ToolLimits map[string]int
	Tool       func(id string, opt exec.ToolOpts) (tools.Handle, error)
	Log        func(level slog.Level, msg string, kv ...any)
}
type base struct {
	context.Context
	f Fixture
}

func New(ctx context.Context, e exec.Executor, f Fixture) exec.RunCtx {
	return exec.Bind(base{ctx, f}, e)
}
func (b base) RunID() string             { return b.f.RunID }
func (b base) Loc() gen.Loc              { return b.f.Loc }
func (b base) Node() *graph.Node         { return b.f.Node }
func (b base) Params() exec.Params       { return b.f.Params }
func (b base) Meta() map[string]any      { return b.f.Meta }
func (b base) View() schema.View         { return b.f.View }
func (b base) HasOutput(s string) bool   { return b.f.Wired[s] }
func (b base) HasProvider(s string) bool { return b.f.Providers[s] }
func (b base) Blobs() blob.Store         { return b.f.Blobs }
func (b base) Log(l slog.Level, m string, kv ...any) {
	if b.f.Log != nil {
		b.f.Log(l, m, kv...)
	}
}
func (b base) LLM(p, m string) (llm.Client, error) {
	if b.f.LLM == nil {
		return nil, exec.Fail(gen.FailureClassAuthDenied, exec.ErrCapDenied)
	}
	return b.f.LLM(p, m)
}
func (b base) ToolRateLimit(id string) int { return b.f.ToolLimits[id] }
func (b base) Tool(id string, opt exec.ToolOpts) (tools.Handle, error) {
	if b.f.Tool == nil {
		return nil, exec.Fail(gen.FailureClassAuthDenied, exec.ErrCapDenied)
	}
	return b.f.Tool(id, opt)
}
