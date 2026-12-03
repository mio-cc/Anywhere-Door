package builtin_test

import (
	"encoding/json"
	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/ctxasm"
	"github.com/mio-cc/anywhere-door/engine/ctxasm/prompt"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/agent"
	"github.com/mio-cc/anywhere-door/engine/exec/builtin"
	"github.com/mio-cc/anywhere-door/engine/exec/ctxassembly"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/gen"
	"testing"
)

func TestM1(t *testing.T) {
	t.Run("E1403-T3 完整内核注册", func(t *testing.T) {
		a := &agent.Executor{Base: "base", LoadPacket: func(exec.RunCtx, exec.Value) (ctxasm.Packet, error) { panic("注册不能读取包") }, OutputSchema: func(schema.View, string) (json.RawMessage, error) { panic("注册不能读取契约") }, RecordPrompt: func(exec.RunCtx, prompt.Rendered) error { panic("注册不能写事件") }, Seen: func(exec.RunCtx, blob.Ref) bool { panic("注册不能读取引用") }}
		c := &ctxassembly.Executor{ResolveModel: func(exec.RunCtx, *exec.Value) (ctxassembly.Model, error) { panic("注册不能选模型") }, PublishPacket: func(exec.RunCtx, exec.Value, ctxasm.Packet, gen.DataCtxAssembled) error {
			panic("注册不能发布包")
		}}
		for _, tc := range []struct {
			a *agent.Executor
			c *ctxassembly.Executor
		}{{nil, c}, {a, nil}, {&agent.Executor{}, c}, {a, &ctxassembly.Executor{}}} {
			if r, err := builtin.NewM1(tc.a, tc.c); err == nil || r != nil {
				t.Fatal("不得返回半张表")
			}
		}
		r, err := builtin.NewM1(a, c)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Kinds()) != 6 {
			t.Fatal(r.Kinds())
		}
		for _, k := range []gen.NodeTypeRef{gen.NodeTypeResource, gen.NodeTypeTool, gen.NodeTypeBranch, gen.NodeTypeJoin, gen.NodeTypeAgent, gen.NodeTypeContextAssembly} {
			e, ok := r.Lookup(string(k))
			if !ok || e.Kind() != string(k) || e.Caps().Model != (k == gen.NodeTypeAgent) {
				t.Fatal(k, e)
			}
			if k == gen.NodeTypeAgent && e != a || k == gen.NodeTypeContextAssembly && e != c {
				t.Fatal("未保留调用方实例")
			}
		}
		other, err := builtin.NewM1(a, c)
		if err != nil || other == r {
			t.Fatal("注册表未隔离", err)
		}
	})
}
