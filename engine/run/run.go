package run

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/gen"
)

// cancelRequest 作为根取消的 cause，带取消请求的发起者与原因（C.06.02 §2）。
type cancelRequest struct {
	by     gen.Actor
	reason string // user | estop | budget | timeout
}

func (c *cancelRequest) Error() string { return "运行已取消：" + c.reason }

var cancelReasons = map[string]bool{causeUser: true, causeEstop: true, causeBudget: true, causeTimeout: true}

// Run 是一次活动运行的句柄。
type Run struct {
	id        string
	ctl       *control
	mu        sync.Mutex
	stopPause chan struct{}
	done      chan struct{}
	err       error
}

func (r *Run) ID() string            { return r.id }
func (r *Run) Done() <-chan struct{} { return r.done }

// Err 是调度循环的返回；运行未结束时为 nil。
func (r *Run) Err() error {
	select {
	case <-r.done:
		return r.err
	default:
		return nil
	}
}

// finishCancelled：硬取消收尾（E.16.06 §5）。单写者顺序：run.cancel_requested →
// 等在飞执行返回（迟到结果丢弃）→ 其余节点 cancelled{cause=reason} → run.status cancelled。
func (l *loop) finishCancelled(ctx context.Context) error {
	req := &cancelRequest{by: schedActor, reason: causeUser}
	var cr *cancelRequest
	if errors.As(context.Cause(l.ctl.context()), &cr) && cancelReasons[cr.reason] {
		req = cr
	}
	by, err := json.Marshal(req.by)
	if err != nil {
		return err
	}
	if err := l.record(ctx, gen.EvRunCancelRequested, nil, gen.DataRunCancelRequested{By: by, Reason: req.reason},
		func(store.Store, gen.RunEvent) error { return nil }); err != nil {
		return err
	}
	l.drain() // 子 context 派生自根，已随根取消
	if err := l.cancelRest(ctx, req.reason); err != nil {
		return err
	}
	return l.runState(ctx, gen.RunStatusCancelled, req.reason)
}
