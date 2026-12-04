// Package branch 按纯布尔条件选中一个出口。
package branch

import (
	"encoding/json"
	"fmt"
	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/gen"
	"maps"
)

type Executor struct{}

func (Executor) Kind() string    { return string(gen.NodeTypeBranch) }
func (Executor) Caps() exec.Caps { return exec.Caps{} }

const defaultWhen = "achieved == true"

type guard struct{ call bool }

func (g *guard) Visit(n *ast.Node) {
	switch (*n).(type) {
	case *ast.CallNode, *ast.BuiltinNode:
		g.call = true
	}
}
func check(s string) error {
	tree, err := parser.Parse(s)
	if err != nil {
		return err
	}
	var g guard
	ast.Walk(&tree.Node, &g)
	if g.call {
		return fmt.Errorf("条件中禁止调用函数")
	}
	return nil
}
func (Executor) Validate(n *graph.Node, _ *graph.Graph, _ schema.View) []gen.Diag {
	if n == nil || n.Params == nil {
		return nil
	}
	raw, ok := (*n.Params)["when"]
	if !ok {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) != nil || check(s) != nil {
		p := "when"
		return []gen.Diag{{Code: gen.DiagV03, Level: gen.DiagLevelError, Node: &n.ID, Param: &p, Msg: "分支条件应为合法表达式且不能调用函数"}}
	}
	return nil
}
func round(rc exec.RunCtx) int64 {
	scopes := rc.Loc().Scopes
	if scopes != nil {
		for i := len(*scopes) - 1; i >= 0; i-- {
			it := (*scopes)[i].Iter
			if it != nil && it.Round != nil {
				return *it.Round
			}
		}
	}
	return 0
}
func (e Executor) CacheKey(rc exec.RunCtx, in exec.Inputs) (string, bool) {
	p, r, m := rc.Params(), round(rc), rc.Meta()
	// 图哈希按 JS 数值规范化；附加原始 JSON 摘要，避免透传值或约束丢失整数精度。
	b, err := json.Marshal([]any{p, in, r, m})
	if err != nil {
		return "", false
	}
	return exec.Key(e.Kind(), p, in, []any{r, m, graph.HashBytes(b)})
}
func (Executor) Run(rc exec.RunCtx, in exec.Inputs) (exec.Outputs, error) {
	xs := in.Port("value")
	if len(xs) != 1 {
		return nil, exec.Fail(gen.FailureClassUserInput, fmt.Errorf("分支需要一个 value 输入"))
	}
	v := xs[0].Value
	s := defaultWhen
	if a, ok := rc.Params()["when"]; ok {
		s, _ = a.(string)
	}
	if err := check(s); err != nil {
		return nil, exec.Fail(gen.FailureClassUserInput, err)
	}
	env := map[string]any{}
	if fields, ok := v.Data.(map[string]any); ok {
		maps.Copy(env, fields)
	}
	env["value"] = v.Data
	env["meta"] = rc.Meta()
	env["round"] = round(rc)
	program, err := expr.Compile(s, expr.Env(env), expr.DisableAllBuiltins())
	if err != nil {
		return nil, exec.Fail(gen.FailureClassUserInput, err)
	}
	out, err := expr.Run(program, env)
	if err != nil {
		return nil, exec.Fail(gen.FailureClassUserInput, err)
	}
	b, ok := out.(bool)
	if !ok {
		return nil, exec.Fail(gen.FailureClassUserInput, fmt.Errorf("条件「%s」的结果不是真或假", s))
	}
	port := "no"
	if b {
		port = "yes"
	}
	return exec.Outputs{port: v}, nil
}
