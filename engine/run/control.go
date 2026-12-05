package run

import (
	"context"
	"errors"
	"sync"
)

// control 是单次运行的包内控制接缝（Q4，全部不导出）：
// ① 带原因的根取消；② 暂停/继续闸门；③ 安全点等待；
// ④ 按执行的子 context 取消（带 cause）；⑤ 迟到结果丢弃。
// 它不写事件、不改持久状态；事件与节点状态由单写者负责。
type control struct {
	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelCauseFunc
	paused  bool
	closed  bool
	changed chan struct{}
	execs   map[string]*execCtl
}

type execCtl struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
}

var errControlClosed = errors.New("运行控制已关闭")
var errNilCause = errors.New("取消原因不能为空")

func newControl(parent context.Context) *control {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancelCause(parent)
	return &control{ctx: ctx, cancel: cancel, changed: make(chan struct{}), execs: map[string]*execCtl{}}
}

func (c *control) context() context.Context { return c.ctx }

// signal 须持锁调用。
func (c *control) signal() { close(c.changed); c.changed = make(chan struct{}) }

// ① 根取消：幂等，首个原因生效；取消同时解除暂停。
func (c *control) cancelRoot(cause error) error {
	if cause == nil {
		return errNilCause
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errControlClosed
	}
	if c.ctx.Err() != nil {
		return nil
	}
	c.cancel(cause)
	c.paused = false
	c.signal()
	return nil
}

// ② 暂停/继续闸门。
func (c *control) setPaused(p bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errControlClosed
	}
	if c.ctx.Err() != nil {
		return context.Cause(c.ctx)
	}
	if c.paused != p {
		c.paused = p
		c.signal()
	}
	return nil
}

func (c *control) pause() error  { return c.setPaused(true) }
func (c *control) resume() error { return c.setPaused(false) }
func (c *control) isPaused() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.paused
}

// ③ 安全点等待：rc.LLM / Tool / Emit / Checkpoint 经它阻塞。
// 暂停时等待继续；根取消时返回 cause；调用方 ctx 结束时返回其错误。
func (c *control) waitPoint(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return errControlClosed
		}
		if c.ctx.Err() != nil {
			c.mu.Unlock()
			return context.Cause(c.ctx)
		}
		paused, ch := c.paused, c.changed
		c.mu.Unlock()
		if !paused {
			if err := ctx.Err(); err != nil {
				return err
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.ctx.Done():
			return context.Cause(c.ctx)
		case <-ch:
		}
	}
}

// ④ 按执行的子 context：派生自根 context，可单独带 cause 取消（软取消用）。
// 同一执行重复申请返回同一 context。
func (c *control) execContext(execID string) context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.execs[execID]; ok {
		return e.ctx
	}
	ctx, cancel := context.WithCancelCause(c.ctx)
	c.execs[execID] = &execCtl{ctx: ctx, cancel: cancel}
	return ctx
}

func (c *control) cancelExec(execID string, cause error) error {
	if cause == nil {
		return errNilCause
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.execs[execID]; ok {
		e.cancel(cause) // 幂等，首个原因生效
	}
	return nil
}

// ⑤ 迟到结果丢弃：执行结果到达时调用。根或该执行已取消则返回 false，
// 结果不激活下游（K274 收尾不变）。无论结果是否采纳，都释放该执行的子 context。
func (c *control) accept(execID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	ok := c.ctx.Err() == nil
	if e, found := c.execs[execID]; found {
		if e.ctx.Err() != nil {
			ok = false
		}
		e.cancel(context.Canceled)
		delete(c.execs, execID)
	}
	return ok
}

// close 只关闭控制器本身，不把正常关闭伪装成取消；释放所有子 context。
func (c *control) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.closed = true
	for id, e := range c.execs {
		e.cancel(context.Canceled)
		delete(c.execs, id)
	}
	c.signal()
}
