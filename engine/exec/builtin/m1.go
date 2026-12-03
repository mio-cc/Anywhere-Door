package builtin

import (
	"errors"
	"strings"

	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/agent"
	"github.com/mio-cc/anywhere-door/engine/exec/ctxassembly"
)

// NewM1 组装独立的六项表；第五、六项的服务由调用方绑定到运行，而非隐式建全局服务。
func NewM1(a *agent.Executor, c *ctxassembly.Executor) (*exec.Registry, error) {
	if a == nil || strings.TrimSpace(a.Base) == "" || a.OutputSchema == nil || a.LoadPacket == nil || a.RecordPrompt == nil || a.Seen == nil {
		return nil, errors.New("M1 Agent 缺少系统底座、契约、提示记录或运行内引用服务")
	}
	if c == nil || c.ResolveModel == nil || c.PublishPacket == nil {
		return nil, errors.New("M1 装配器缺少模型规格或上下文包发布服务")
	}
	r := exec.NewRegistry()
	if err := Register(r); err != nil {
		return nil, err
	}
	for _, e := range []exec.Executor{a, c} {
		if err := r.Register(e); err != nil {
			return nil, err
		}
	}
	return r, nil
}
