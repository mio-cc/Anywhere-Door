package exec_test

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/exectest"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
	"testing"
	"time"
)

type handle struct {
	got   string
	taint bool
}

func (*handle) Def() tools.Def { return tools.Def{ID: "reader"} }
func (h *handle) Call(_ context.Context, b json.RawMessage, taint bool) (tools.Result, error) {
	h.got = string(b)
	h.taint = taint
	return tools.Result{}, nil
}

type earlyStub struct{ stub }

func (earlyStub) DeadlineAfter(exec.Params) time.Duration { return time.Second }
func (earlyStub) Early(p exec.Params, expired bool) func(int, int) bool {
	return func(arrived, total int) bool { return expired || arrived >= p["k"].(int) }
}
func TestContext(t *testing.T) {
	t.Run("E01-T3 未声明模型能力", func(t *testing.T) {
		var calls int
		f := exectest.Fixture{LLM: func(p, m string) (llm.Client, error) {
			calls++
			if p != "p" || m != "m" {
				t.Fatal(p, m)
			}
			return nil, nil
		}}
		for _, e := range []*stub{{k: "other"}, {k: "other", c: exec.Caps{Model: true}}, {k: string(gen.NodeTypeAgent)}} {
			_, err := exectest.New(t.Context(), e, f).LLM("p", "m")
			if !errors.Is(err, exec.ErrCapDenied) || exec.ClassOf(err) != gen.FailureClassAuthDenied || calls != 0 {
				t.Fatal(err, calls)
			}
		}
		_, err := exectest.New(t.Context(), &stub{k: string(gen.NodeTypeAgent), c: exec.Caps{Model: true}}, f).LLM("p", "m")
		if err != nil || calls != 1 {
			t.Fatal(err, calls)
		}
	})
	t.Run("E1415-T4 运行级工具能力", func(t *testing.T) {
		calls := 0
		hd := &handle{}
		opts := exec.ToolOpts{Scope: "1/2", Rate: 3, MinRisk: tools.RiskL1, Trim: tools.TrimOpts{Mode: tools.TrimHead}}
		f := exectest.Fixture{RunID: "A", ToolLimits: map[string]int{"reader": 3}, Tool: func(id string, o exec.ToolOpts) (tools.Handle, error) {
			calls++
			if id != "reader" || o != opts {
				t.Fatal(id, o)
			}
			return hd, nil
		}}
		ctx := t.Context()
		if _, err := exectest.New(ctx, &stub{}, f).Tool("reader", opts); !errors.Is(err, exec.ErrCapDenied) || calls != 0 {
			t.Fatal(err, calls)
		}
		e := &stub{c: exec.Caps{Tools: true}}
		rc := exectest.New(ctx, e, f)
		h, err := rc.Tool("reader", opts)
		if err != nil || calls != 1 || rc.ToolRateLimit("reader") != 3 {
			t.Fatal(err, calls)
		}
		_, err = h.Call(ctx, json.RawMessage(`{"ref":"A"}`), true)
		if err != nil || hd.got != `{"ref":"A"}` || !hd.taint {
			t.Fatal(hd, err)
		}
		other := exectest.New(ctx, e, exectest.Fixture{RunID: "B"})
		if _, err := other.Tool("reader", opts); !errors.Is(err, exec.ErrCapDenied) || other.ToolRateLimit("reader") != 0 || calls != 1 {
			t.Fatal(err, calls)
		}
	})
	t.Run("E1415-T6 可选提前就绪", func(t *testing.T) {
		var normal exec.Executor = &stub{}
		if _, ok := normal.(exec.EarlyReady); ok {
			t.Fatal("普通节点提前就绪")
		}
		var e exec.EarlyReady = earlyStub{}
		p := exec.Params{"k": 2}
		ready := e.Early(p, false)
		if ready(1, 3) || !ready(2, 3) || e.DeadlineAfter(p) <= 0 || !e.Early(p, true)(0, 3) {
			t.Fatal("提前就绪或截止条件错误")
		}
	})
}
