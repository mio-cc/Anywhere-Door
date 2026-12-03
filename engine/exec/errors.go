package exec

import (
	"context"
	"errors"
	"github.com/mio-cc/anywhere-door/engine/ctxasm"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
)

var ErrCapDenied = errors.New("exec: 未授予能力")

type failure struct {
	class gen.FailureClass
	cause error
}

func (f *failure) Error() string { return f.cause.Error() }
func (f *failure) Unwrap() error { return f.cause }
func Fail(class gen.FailureClass, err error) error {
	if err == nil {
		return nil
	}
	return &failure{class, err}
}
func ClassOf(err error) gen.FailureClass {
	if err == nil {
		return ""
	}
	var f *failure
	var t *tools.Error
	var a *ctxasm.Error
	var l *llm.Error
	switch {
	case errors.As(err, &f):
		return f.class
	case errors.As(err, &t) && t.Class != "":
		return t.Class
	case errors.As(err, &a) && a.Class != "":
		return a.Class
	case errors.As(err, &l) && l.Class != "":
		return l.Class
	case errors.Is(err, context.DeadlineExceeded):
		return gen.FailureClassTimeout
	case errors.Is(err, context.Canceled):
		return gen.FailureClassCancelled
	default:
		return gen.FailureClassInternal
	}
}
