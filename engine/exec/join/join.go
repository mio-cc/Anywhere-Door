// Package join 收集运行已选中并按动态插口编号排好的输入。
package join

import (
	"encoding/json"
	"fmt"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/gen"
	"math"
	"time"
)

type Executor struct{}

func (Executor) Kind() string    { return string(gen.NodeTypeJoin) }
func (Executor) Caps() exec.Caps { return exec.Caps{} }
func text(p exec.Params, k, d string) string {
	v, ok := p[k]
	if !ok {
		return d
	}
	s, _ := v.(string)
	return s
}
func positive(p exec.Params, k string, d int64) int64 {
	v, ok := p[k]
	if !ok {
		return d
	}
	b, err := json.Marshal(v)
	var n int64
	if err != nil || json.Unmarshal(b, &n) != nil || n < 1 {
		return 0
	}
	return n
}
func issue(p exec.Params) (string, string) {
	if text(p, "shape", "list") != "list" {
		return "shape", fmt.Sprintf("汇合 shape=%v，M1 只支持 list", p["shape"])
	}
	switch text(p, "wait", "all") {
	case "all", "first":
	case "k_of_n":
		if positive(p, "k", 2) == 0 {
			return "k", "k 必须是正整数"
		}
	case "timeout":
		n := positive(p, "timeout_ms", 300000)
		if n == 0 || n > math.MaxInt64/int64(time.Millisecond) {
			return "timeout_ms", "timeout_ms 超出可用范围"
		}
	default:
		return "wait", "未知汇合等待模式"
	}
	return "", ""
}
func (Executor) Validate(n *graph.Node, _ *graph.Graph, _ schema.View) []gen.Diag {
	if n == nil || n.Params == nil {
		return nil
	}
	p := exec.Params{}
	for _, k := range []string{"shape", "wait", "k", "timeout_ms"} {
		if raw, ok := (*n.Params)[k]; ok {
			var v any
			if json.Unmarshal(raw, &v) != nil {
				v = nil
			}
			p[k] = v
		}
	}
	k, msg := issue(p)
	if msg != "" {
		return []gen.Diag{{Code: gen.DiagV03, Level: gen.DiagLevelError, Node: &n.ID, Param: &k, Msg: msg}}
	}
	return nil
}
func (Executor) DeadlineAfter(p exec.Params) time.Duration {
	if _, err := issue(p); err != "" || text(p, "wait", "all") != "timeout" {
		return 0
	}
	return time.Duration(positive(p, "timeout_ms", 300000)) * time.Millisecond
}
func (Executor) Early(p exec.Params, expired bool) func(int, int) bool {
	switch text(p, "wait", "all") {
	case "first":
		return func(a, _ int) bool { return a >= 1 }
	case "k_of_n":
		k := positive(p, "k", 2)
		return func(a, _ int) bool { return k > 0 && int64(a) >= k }
	case "timeout":
		return func(_, _ int) bool { return expired }
	}
	return nil
}
func (Executor) Run(rc exec.RunCtx, in exec.Inputs) (exec.Outputs, error) {
	p := rc.Params()
	if _, msg := issue(p); msg != "" {
		return nil, exec.Fail(gen.FailureClassUserInput, fmt.Errorf("%s", msg))
	}
	items := in.Port("in")
	if len(items) == 0 && text(p, "wait", "all") == "timeout" {
		return nil, exec.Fail(gen.FailureClassTimeout, fmt.Errorf("汇合超时且没有输入到达"))
	}
	values := make([]any, 0, len(items))
	for _, x := range items {
		values = append(values, x.Value.Data)
	}
	return exec.Outputs{"collected": {Type: "列表[任意]", Data: values}}, nil
}
