package exec

import (
	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/ctxasm"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/gen"
	"slices"
)

type Value struct {
	Type           string
	Data           any
	Ref            blob.Ref
	Taint, Partial bool
	TaintSrc       []string
	Inherit        map[string]any
}
type Input struct {
	Port, Slot string
	EdgeID     gen.Ulid
	From       gen.PortRef
	Value      Value
}
type Inputs []Input

// Port 不重新排序；调用方已按快照确定各条激活连线的次序。
func (in Inputs) Port(name string) Inputs {
	var out Inputs
	for _, x := range in {
		if x.Port == name {
			x.Value = x.Value.clone()
			out = append(out, x)
		}
	}
	return out
}
func cloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	o := make(map[string]any, len(m))
	for k, v := range m {
		o[k] = cloneJSON(v)
	}
	return o
}
func cloneJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneMap(x)
	case []any:
		y := slices.Clone(x)
		for i := range y {
			y[i] = cloneJSON(y[i])
		}
		return y
	default:
		return v
	}
}
func (v Value) clone() Value {
	v.Data = cloneJSON(v.Data)
	v.TaintSrc = slices.Clone(v.TaintSrc)
	v.Inherit = cloneMap(v.Inherit)
	return v
}
func (v Value) AssemblyValue() ctxasm.Value {
	v = v.clone()
	return ctxasm.Value{Type: v.Type, Data: v.Data, Ref: v.Ref, Taint: v.Taint, TaintSrc: v.TaintSrc, Inherit: v.Inherit}
}
func Key(kind string, p Params, in Inputs, extra any) (string, bool) {
	b, err := graph.Canonical([]any{kind, p, in, extra})
	if err != nil {
		return "", false
	}
	return graph.HashBytes(b), true
}
