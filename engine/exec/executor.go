// Package exec 定义运行与节点实现之间的契约，不注册具体节点。
package exec

import (
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/gen"
	"time"
)

type Executor interface {
	Kind() string
	Caps() Caps
	Validate(n *graph.Node, g *graph.Graph, reg schema.View) []gen.Diag
	Run(rc RunCtx, in Inputs) (Outputs, error)
}
type Caps struct{ Model, Tools bool }
type Params map[string]any
type Outputs map[string]Value
type Cacheable interface {
	CacheKey(rc RunCtx, in Inputs) (string, bool)
}

// EarlyReady 的截止由运行层计时；执行器只计算就绪条件。
type EarlyReady interface {
	DeadlineAfter(Params) time.Duration
	Early(p Params, expired bool) func(arrived, total int) bool
}
