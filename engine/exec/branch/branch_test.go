package branch_test

import (
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/branch"
	"github.com/mio-cc/anywhere-door/engine/exec/exectest"
	"github.com/mio-cc/anywhere-door/gen"
	"reflect"
	"strings"
	"testing"
)

func TestBranch(t *testing.T) {
	e := branch.Executor{}
	t.Run("E1408-T1 两个方向", func(t *testing.T) {
		for _, b := range []bool{false, true} {
			v := exec.Value{Type: "T", Data: map[string]any{"achieved": b}, Ref: "ref", Taint: true, TaintSrc: []string{"外部"}, Partial: true, Inherit: map[string]any{"x": 1}}
			in := exec.Inputs{{Port: "value", Value: v}}
			run := func(f exectest.Fixture, port string) string {
				t.Helper()
				rc := exectest.New(t.Context(), e, f)
				out, err := e.Run(rc, in)
				if err != nil || len(out) != 1 || !reflect.DeepEqual(out[port], v) {
					t.Fatal(port, out, err)
				}
				k, ok := e.CacheKey(rc, in)
				if !ok {
					t.Fatal("无键")
				}
				return k
			}
			port := "no"
			if b {
				port = "yes"
			}
			run(exectest.Fixture{}, port)
			var n int64 = 3
			f := exectest.Fixture{Params: exec.Params{"when": "round == 3 && meta.flag"}, Meta: map[string]any{"flag": true}, Loc: gen.Loc{Scopes: &[]gen.LocScopesItem{{Iter: &gen.Iter{Round: &n}}}}}
			key := run(f, "yes")
			n = 1
			if key == run(f, "no") {
				t.Fatal("轮次未计入键")
			}
			n = 3
			f.Meta["flag"] = false
			if key == run(f, "no") {
				t.Fatal("元数据未计入键")
			}
		}
	})
	t.Run("E1408-T3 非布尔与禁用调用", func(t *testing.T) {
		for _, s := range []string{`"text"`, `missing == true`, `(`, `len([1]) > 0`, `foo()`, `value.run()`} {
			rc := exectest.New(t.Context(), e, exectest.Fixture{Params: exec.Params{"when": s}})
			out, err := e.Run(rc, exec.Inputs{{Port: "value", Value: exec.Value{Data: map[string]any{}}}})
			if len(out) != 0 || exec.ClassOf(err) != gen.FailureClassUserInput {
				t.Fatal(s, out, err)
			}
			if s == `"text"` && !strings.Contains(err.Error(), "不是真或假") {
				t.Fatal(err)
			}
		}
	})
}
