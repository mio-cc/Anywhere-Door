package exec_test

import (
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/gen"
	"slices"
	"testing"
)

func TestValues(t *testing.T) {
	t.Run("E1415-T2 有序输入与投影", func(t *testing.T) {
		v := exec.Value{Type: "T", Ref: "ref", Taint: true, Partial: true, Data: []any{"one"}, TaintSrc: []string{"a"}, Inherit: map[string]any{"x": []any{"y"}}}
		in := exec.Inputs{{Port: "in", Slot: "in[2]", EdgeID: "1", From: gen.PortRef{Port: "p"}, Value: v}, {Port: "other"}, {Port: "in", Slot: "in[10]", EdgeID: "2"}}
		m := in.Port("in")
		if len(m) != 2 || m[0].EdgeID != "1" || m[0].From.Port != "p" || m[1].Slot != "in[10]" || m[1].Value.Data != nil || len(in.Port("missing")) != 0 {
			t.Fatal(m)
		}
		a := m[0].Value.AssemblyValue()
		if a.Ref != v.Ref || !a.Taint || a.Type != "T" || !slices.Equal(a.TaintSrc, v.TaintSrc) {
			t.Fatal(a)
		}
		a.Inherit["x"].([]any)[0] = "z"
		a.TaintSrc[0] = "b"
		a.Data.([]any)[0] = "two"
		if v.Inherit["x"].([]any)[0] != "y" || m[0].Value.Inherit["x"].([]any)[0] != "y" || v.TaintSrc[0] != "a" || v.Data.([]any)[0] != "one" {
			t.Fatal("复制修改了输入")
		}
	})
	t.Run("E1415-T3 缓存键", func(t *testing.T) {
		p := exec.Params{"a": 1, "b": 2}
		in := exec.Inputs{{Port: "x"}, {Port: "y"}}
		key, ok := exec.Key("k", p, in, nil)
		if !ok {
			t.Fatal("缺键")
		}
		same, _ := exec.Key("k", exec.Params{"b": 2, "a": 1}, in, nil)
		if same != key {
			t.Fatal("对象顺序影响键")
		}
		for _, tc := range []struct {
			p     exec.Params
			in    exec.Inputs
			extra any
		}{{p, exec.Inputs{in[1], in[0]}, nil}, {exec.Params{}, in, nil}, {p, in, 1}, {p, exec.Inputs{{Port: "x", Value: exec.Value{Data: 1}}, in[1]}, nil}, {p, exec.Inputs{{Port: "x", Value: exec.Value{Taint: true}}, in[1]}, nil}, {p, exec.Inputs{{Port: "x", Value: exec.Value{Inherit: map[string]any{"x": true}}}, in[1]}, nil}} {
			other, ok := exec.Key("k", tc.p, tc.in, tc.extra)
			if !ok || other == key {
				t.Fatal(tc)
			}
		}
		if k, ok := exec.Key("k", p, in, make(chan int)); ok || k != "" {
			t.Fatal(k)
		}
	})
}
