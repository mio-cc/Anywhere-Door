package run

import (
	"context"
	"errors"

	"github.com/mio-cc/anywhere-door/gen"
)

// softCancel：汇合 first / k_of_n 提前就绪并派发后调用（E.16.06 §5，P.09 K297）。
// 只取消独占（Scope.Dominated）且未完成的上游；共享上游、已终态节点不动。
// 先写 cancelled 事件再取消执行；被取消执行的迟到结果由 accept 丢弃。
func (l *loop) softCancel(ctx context.Context, n *loopNode) error {
	var cause string
	switch w, _ := nodeParams(n.n)["wait"].(string); w {
	case "first":
		cause = causeFirstSatisfied
	case "k_of_n":
		cause = causeKOfNSatisfied
	default:
		return nil
	}
	for _, id := range l.scope.Dominated(string(n.n.ID)) {
		u := l.byID[gen.Ulid(id)]
		if u == nil || gen.NodeIsTerminal(u.state) {
			continue
		}
		if err := l.nodeState(ctx, u, gen.NodeStateCancelled, cause, nil, nil); err != nil {
			return err
		}
		if _, running := l.inflight[u.key()]; running {
			if err := l.ctl.cancelExec(u.key(), errors.New(cause)); err != nil {
				return err
			}
		}
	}
	return nil
}

// node.state 为 cancelled 时的 cause 取值（C.06.02 §3；P.09 K299）。
// 与 schema/run-event.schema.json 中 DataNodeState 的枚举逐一对照，见 cancel_test.go。
const (
	causeUser           = "user"
	causeEstop          = "estop"
	causeKOfNSatisfied  = "k_of_n_satisfied"
	causeFirstSatisfied = "first_satisfied"
	causeTimeout        = "timeout"
	causeBudget         = "budget"
	causeUpstreamFailed = "upstream_failed"
)
