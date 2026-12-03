package builtin_test

import (
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/builtin"
	"github.com/mio-cc/anywhere-door/gen"
	"testing"
)

func TestRegister(t *testing.T) {
	t.Run("E1406-T4 本片注册", func(t *testing.T) {
		r := exec.NewRegistry()
		if err := builtin.Register(r); err != nil {
			t.Fatal(err)
		}
		if len(r.Kinds()) != 4 {
			t.Fatal(r.Kinds())
		}
		for _, k := range []gen.NodeTypeRef{gen.NodeTypeResource, gen.NodeTypeTool, gen.NodeTypeBranch, gen.NodeTypeJoin} {
			e, ok := r.Lookup(string(k))
			if !ok || e.Kind() != string(k) {
				t.Fatal(k, e)
			}
		}
		if _, ok := r.Lookup(string(gen.NodeTypeAgent)); ok || len(exec.NewRegistry().Kinds()) != 0 || builtin.Register(r) == nil {
			t.Fatal("注册未隔离或重复未拒绝")
		}
	})
}
