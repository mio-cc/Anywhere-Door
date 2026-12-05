package run

import (
	"context"
	"log/slog"
	"reflect"
	"sync"

	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/ctxasm"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/obs"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
)

// runDeps 是本次运行注入的外部能力（由 manager 组装），同一运行的所有执行共享。
type runDeps struct {
	RunID      string
	View       schema.View // 冻结时的 Registry.Snapshot()
	Meta       map[string]any
	Providers  map[string]bool // 只查冻结配置
	Blobs      blob.Store      // 运行限定视图
	Logger     *slog.Logger
	LLM        func(ctx context.Context, provider, model string) (llm.Client, error)
	ToolLimits map[string]int
	Tool       func(ctx context.Context, id string, opt exec.ToolOpts) (tools.Handle, error)
}

// nodeSite 是单次执行所在节点的只读信息。
type nodeSite struct {
	Loc    gen.Loc
	Node   *graph.Node
	Params exec.Params
	Wired  map[string]bool // 冻结图中出口有线
}

// runCtx 是 exec.RunCtx 的运行层实现（E.01 §4 方法集，不扩接口）。
// M1 接口无 Emit / Checkpoint，安全点挂在 LLM 与 Tool 上。
type runCtx struct {
	context.Context // 本执行的子 context（control ④）
	ctl             *control
	d               *runDeps
	s               nodeSite
}

// newRunCtx 为一次执行建 RunCtx，并经 exec.Bind 只收紧到执行器声明的能力。
func newRunCtx(ctl *control, execID string, d *runDeps, s nodeSite, e exec.Executor) exec.RunCtx {
	return exec.Bind(&runCtx{Context: ctl.execContext(execID), ctl: ctl, d: d, s: s}, e)
}

func (r *runCtx) RunID() string             { return r.d.RunID }
func (r *runCtx) Loc() gen.Loc              { return r.s.Loc }
func (r *runCtx) Node() *graph.Node         { return r.s.Node }
func (r *runCtx) Params() exec.Params       { return r.s.Params }
func (r *runCtx) Meta() map[string]any      { return r.d.Meta }
func (r *runCtx) View() schema.View         { return r.d.View }
func (r *runCtx) HasOutput(p string) bool   { return r.s.Wired[p] }
func (r *runCtx) HasProvider(n string) bool { return r.d.Providers[n] }
func (r *runCtx) Blobs() blob.Store         { return r.d.Blobs }
func (r *runCtx) ToolRateLimit(id string) int {
	return r.d.ToolLimits[id]
}

func (r *runCtx) Log(level slog.Level, msg string, kv ...any) {
	if r.d.Logger == nil {
		return
	}
	r.d.Logger.Log(r.Context, level, msg, append([]any{"run_id", r.d.RunID, "path", r.s.Loc.Path}, kv...)...)
}

// safePoint：暂停时阻塞到继续；取消时返回原因（优先本执行的 cause）。
func (r *runCtx) safePoint() error {
	if err := r.ctl.waitPoint(r.Context); err != nil {
		if r.Err() != nil {
			return context.Cause(r.Context)
		}
		return err
	}
	return nil
}

func (r *runCtx) LLM(provider, model string) (llm.Client, error) {
	if err := r.safePoint(); err != nil {
		return nil, err
	}
	if r.d.LLM == nil {
		return nil, exec.Fail(gen.FailureClassAuthDenied, exec.ErrCapDenied)
	}
	return r.d.LLM(r.Context, provider, model)
}

func (r *runCtx) Tool(id string, opt exec.ToolOpts) (tools.Handle, error) {
	if err := r.safePoint(); err != nil {
		return nil, err
	}
	if r.d.Tool == nil {
		return nil, exec.Fail(gen.FailureClassAuthDenied, exec.ErrCapDenied)
	}
	return r.d.Tool(r.Context, id, opt)
}

// newChildRunCtx 为父执行内部的子执行（如内部摘要）建 RunCtx：context 派生自父执行，
// 父执行取消或根取消都传到子执行；能力仍经 exec.Bind 收紧。
func newChildRunCtx(ctl *control, parent context.Context, d *runDeps, s nodeSite, e exec.Executor) exec.RunCtx {
	return exec.Bind(&runCtx{Context: parent, ctl: ctl, d: d, s: s}, e)
}

// ---- 可信包交接（E1403-T1）：执行内暂存，done 同事务提交后才可见，按激活边读取 ----

// packetKey 是生产者执行（ExecKey）与出口。
type packetKey struct{ exec, port string }

type packetRec struct {
	value  exec.Value
	packet ctxasm.Packet
	ev     gen.DataCtxAssembled
}

// packetStore 由组装方随执行器表一起建（非进程全局）；Publish/Load/Seen 即装配与 Agent 的三个钩子。
type packetStore struct {
	mu   sync.Mutex
	runs map[string]*runPackets
}

// runPackets 是一次运行的登记；未登记的运行一律拒绝。
type runPackets struct {
	mu     sync.Mutex
	staged map[string]packetRec    // 执行键 → 本次执行暂存
	pub    map[packetKey]packetRec // 已提交
	seen   map[blob.Ref]bool
	src    map[string]packetKey // 消费者执行 → context 激活边的生产者执行/出口
}

func packetDenied() error { return exec.Fail(gen.FailureClassAuthDenied, exec.ErrCapDenied) }

func (s *packetStore) run(id string) *runPackets {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runs == nil {
		s.runs = map[string]*runPackets{}
	}
	p := s.runs[id]
	if p == nil {
		p = &runPackets{staged: map[string]packetRec{}, pub: map[packetKey]packetRec{}, seen: map[blob.Ref]bool{}, src: map[string]packetKey{}}
		s.runs[id] = p
	}
	return p
}

func (s *packetStore) lookup(id string) *runPackets {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runs[id]
}

// Publish 只暂存到本执行；同一执行重复发布拒绝。
func (s *packetStore) Publish(rc exec.RunCtx, v exec.Value, p ctxasm.Packet, ev gen.DataCtxAssembled) error {
	rp := s.lookup(rc.RunID())
	if rp == nil {
		return packetDenied()
	}
	k := obs.ExecKey(rc.Loc())
	rp.mu.Lock()
	defer rp.mu.Unlock()
	if _, dup := rp.staged[k]; dup {
		return packetDenied()
	}
	if _, dup := rp.pub[packetKey{k, "context"}]; dup {
		return packetDenied()
	}
	rp.staged[k] = packetRec{value: v, packet: p, ev: ev}
	return nil
}

// Load 只按本执行 context 激活边的生产者执行/出口读取，并核对收到的值（含元数据）。
func (s *packetStore) Load(rc exec.RunCtx, v exec.Value) (ctxasm.Packet, error) {
	rp := s.lookup(rc.RunID())
	if rp == nil {
		return ctxasm.Packet{}, packetDenied()
	}
	rp.mu.Lock()
	defer rp.mu.Unlock()
	src, ok := rp.src[obs.ExecKey(rc.Loc())]
	if !ok {
		return ctxasm.Packet{}, packetDenied()
	}
	rec, ok := rp.pub[src]
	if !ok || !reflect.DeepEqual(v, rec.value) {
		return ctxasm.Packet{}, packetDenied()
	}
	return rec.packet, nil
}

// Seen 是本运行已提交的引用可见性，不是 blob 是否存在。
func (s *packetStore) Seen(rc exec.RunCtx, ref blob.Ref) bool {
	rp := s.lookup(rc.RunID())
	if rp == nil {
		return false
	}
	rp.mu.Lock()
	defer rp.mu.Unlock()
	return rp.seen[ref]
}

// 以下由单写者循环调用；nil 接收者为无登记。
func (p *runPackets) bind(consumer string, src packetKey) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.src[consumer] = src
}

func (p *runPackets) take(k string) (packetRec, bool) {
	if p == nil {
		return packetRec{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	r, ok := p.staged[k]
	delete(p.staged, k)
	return r, ok
}

func (p *runPackets) commit(k string, r packetRec) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pub[packetKey{k, "context"}] = r
	if r.value.Ref != "" {
		p.seen[r.value.Ref] = true
	}
}
