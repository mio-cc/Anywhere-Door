package exec_test

import (
	"context"
	"errors"
	"github.com/mio-cc/anywhere-door/engine/ctxasm"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
	"testing"
)

func TestErrors(t *testing.T) {
	t.Run("E1415-T7 失败分类", func(t *testing.T) {
		if exec.Fail(gen.FailureClassInternal, nil) != nil || exec.ClassOf(nil) != "" {
			t.Fatal("nil 被包装")
		}
		inner := errors.New("inner")
		e := exec.Fail(gen.FailureClassAuthDenied, inner)
		if !errors.Is(e, inner) {
			t.Fatal(e)
		}
		for _, c := range []struct {
			e    error
			want gen.FailureClass
		}{{inner, gen.FailureClassInternal}, {e, gen.FailureClassAuthDenied}, {context.DeadlineExceeded, gen.FailureClassTimeout}, {context.Canceled, gen.FailureClassCancelled}, {&ctxasm.Error{Class: gen.FailureClassUserInput}, gen.FailureClassUserInput}, {&tools.Error{Class: gen.FailureClassTimeout}, gen.FailureClassTimeout}, {&llm.Error{Class: gen.FailureClassTransient}, gen.FailureClassTransient}} {
			if got := exec.ClassOf(c.e); got != c.want {
				t.Errorf("%T: %s != %s", c.e, got, c.want)
			}
		}
	})
}
