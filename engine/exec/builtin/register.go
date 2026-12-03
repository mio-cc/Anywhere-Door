// Package builtin 显式装配本片可运行的节点；其他定义仍可编辑。
package builtin

import (
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/branch"
	"github.com/mio-cc/anywhere-door/engine/exec/join"
	"github.com/mio-cc/anywhere-door/engine/exec/resource"
	"github.com/mio-cc/anywhere-door/engine/exec/tool"
)

func Register(r *exec.Registry) error {
	for _, e := range []exec.Executor{&resource.Executor{}, tool.Executor{}, branch.Executor{}, join.Executor{}} {
		if err := r.Register(e); err != nil {
			return err
		}
	}
	return nil
}
