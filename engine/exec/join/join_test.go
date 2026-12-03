package join_test

import (
	"encoding/json"
	"github.com/goccy/go-yaml"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/exectest"
	"github.com/mio-cc/anywhere-door/engine/exec/join"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/gen"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestJoin(t *testing.T) {
	e := join.Executor{}
	t.Run("E1406-T1 四种等待与收集", func(t *testing.T) {
		for _, tc := range []struct {
			mode          string
			before, after bool
			data          []any
		}{{"all", false, false, []any{nil, "two", []any{10}}}, {"first", true, true, []any{[]any{10}}}, {"k_of_n", false, true, []any{"two", []any{10}}}, {"timeout", false, false, []any{"two"}}} {
			p := exec.Params{"wait": tc.mode, "k": 2, "timeout_ms": 15}
			cb := e.Early(p, false)
			if tc.mode == "all" {
				if cb != nil {
					t.Fatal(tc.mode)
				}
			} else if cb(1, 3) != tc.before || cb(2, 3) != tc.after {
				t.Fatal(tc.mode)
			}
			if tc.mode == "timeout" && (!e.Early(p, true)(0, 3) || e.DeadlineAfter(p) != 15*time.Millisecond) {
				t.Fatal("截止条件错误")
			}
			rc := exectest.New(t.Context(), e, exectest.Fixture{Params: p})
			var in exec.Inputs
			for _, v := range tc.data {
				slot := "in[2]"
				switch v.(type) {
				case nil:
					slot = "in[0]"
				case []any:
					slot = "in[10]"
				}
				in = append(in, exec.Input{Port: "in", Slot: slot, Value: exec.Value{Data: v}})
			}
			out, err := e.Run(rc, in)
			if err != nil || !reflect.DeepEqual(out["collected"].Data, tc.data) {
				t.Fatal(tc.mode, out, err)
			}
			if tc.mode == "timeout" {
				out, err = e.Run(rc, nil)
				if len(out) != 0 || exec.ClassOf(err) != gen.FailureClassTimeout {
					t.Fatal(out, err)
				}
			}
		}
	})
	t.Run("E1406-T3 dict 编辑与运行预检", func(t *testing.T) {
		b, err := os.ReadFile("../../../schema/builtin/nodedefs/汇合.yaml")
		if err != nil {
			t.Fatal(err)
		}
		var def struct {
			Params map[string]struct{ Enum []string }
			Ports  struct {
				Outputs map[string]struct{ Type string }
			}
		}
		if err = yaml.Unmarshal(b, &def); err != nil || !slices.Contains(def.Params["shape"].Enum, "dict") || def.Ports.Outputs["collected"].Type != "列表[任意]" {
			t.Fatal(def, err)
		}
		for _, shape := range []string{"dict", "list"} {
			encoded, _ := json.Marshal(shape)
			params := map[string]json.RawMessage{"shape": encoded}
			n := graph.Node{Node: gen.Node{ID: "join", Params: &params}}
			b, err := json.Marshal(n)
			if err != nil {
				t.Fatal(err)
			}
			var saved graph.Node
			if err = json.Unmarshal(b, &saved); err != nil {
				t.Fatal(err)
			}
			ds := e.Validate(&saved, nil, nil)
			if shape == "dict" {
				if len(ds) != 1 || ds[0].Node == nil || *ds[0].Node != n.ID || !strings.Contains(ds[0].Msg, "shape=dict") {
					t.Fatal(ds)
				}
			} else if len(ds) != 0 {
				t.Fatal(ds)
			}
			if string((*saved.Params)["shape"]) != string(encoded) {
				t.Fatal("预检修改了参数")
			}
		}
	})
}
