package exec_test

import (
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/gen"
	"slices"
	"testing"
)

type stub struct {
	k string
	c exec.Caps
}

func (s *stub) Kind() string                                             { return s.k }
func (s *stub) Caps() exec.Caps                                          { return s.c }
func (*stub) Validate(*graph.Node, *graph.Graph, schema.View) []gen.Diag { return nil }
func (*stub) Run(exec.RunCtx, exec.Inputs) (exec.Outputs, error)         { panic("unexpected dispatch") }
func TestRegistry(t *testing.T) {
	t.Run("E1415-T1 空注册与隔离", func(t *testing.T) {
		r := exec.NewRegistry()
		other := exec.NewRegistry()
		a := &stub{k: "a"}
		for _, e := range []exec.Executor{&stub{k: "b"}, a} {
			if err := r.Register(e); err != nil {
				t.Fatal(err)
			}
		}
		for _, bad := range []exec.Executor{nil, (*stub)(nil), &stub{k: " "}, &stub{k: "a"}} {
			if r.Register(bad) == nil {
				t.Fatalf("接受了 %T", bad)
			}
		}
		got, ok := r.Lookup("a")
		if !ok || got != a {
			t.Fatal(got)
		}
		ks := r.Kinds()
		if !slices.Equal(ks, []string{"a", "b"}) {
			t.Fatal(ks)
		}
		ks[0] = "c"
		if r.Kinds()[0] != "a" || len(other.Kinds()) != 0 {
			t.Fatal("注册表未隔离")
		}
		if _, ok := other.Lookup("a"); ok {
			t.Fatal("跨实例命中")
		}
	})
	t.Run("E0301-T11 Caps.Model 限制", func(t *testing.T) {
		r := exec.NewRegistry()
		if r.Register(&stub{k: "other", c: exec.Caps{Model: true}}) == nil || len(r.Kinds()) != 0 {
			t.Fatal("允许非 Agent 申请模型")
		}
		if err := r.Register(&stub{k: string(gen.NodeTypeAgent), c: exec.Caps{Model: true}}); err != nil {
			t.Fatal(err)
		}
	})
}
