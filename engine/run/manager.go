package run

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/mio-cc/anywhere-door/engine/authz"
	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/agent"
	"github.com/mio-cc/anywhere-door/engine/exec/ctxassembly"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/obs"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
)

var (
	ErrRunNotFound  = errors.New("run: 没有这个活动运行")
	ErrCancelReason = errors.New("run: 取消原因只能是 user|estop|budget|timeout")
	// ErrShuttingDown 表示管理器正在关闭、不接受新的运行（E.16.08，Q75/Q77）；
	// 产品层将其归一为 app.ErrRunState / HTTP run_state，不新增错误码。
	ErrShuttingDown = errors.New("run: 管理器正在关闭，不接受新的运行")
	errNoActor      = errors.New("run: 缺少操作者")
)

const (
	pauseLimit = 24 * time.Hour // 暂停超过 24 小时自动取消（§5 第 5 条）
	retryEvery = 100 * time.Millisecond
)

// ManagerConfig 由总组装（⑦）填写。
type ManagerConfig struct {
	Store     store.Store
	Blobs     blob.Store
	Registry  *schema.Registry
	Executors *exec.Registry
	Authz     authz.Checker
	Graphs    GraphReader
	Clock     sched.Clock // nil = sched.RealClock
	NewID     func() gen.Ulid
	Owner     string
	Lease     time.Duration
	Hub       *obs.Hub
	Pools     *sched.Pools // nil：不限；每次运行取一份快照
	Seed      func() int64
	Logger    *slog.Logger
	Context   context.Context // 管理器生命周期；nil = Background
	Models    Models          // 模型服务；nil 时运行里取不到模型（auth_denied）
	Tools     Tools           // 工具服务；nil 时运行里取不到工具（auth_denied）
}

// Manager 是活动运行表（§4）。
type Manager struct {
	cfg  ManagerConfig
	st   *starter
	mu   sync.Mutex
	runs map[string]*Run // 由 mu 保护
	// closing、starting、idle 由 mu 保护（E.16.08）。
	closing  bool
	starting int           // 在途 Start 数
	idle     chan struct{} // Shutdown 等待时创建；starting 归零时关闭
}

// beginStart 登记一次在途 Start；关闭后拒绝。
func (m *Manager) beginStart() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closing {
		return ErrShuttingDown
	}
	m.starting++
	return nil
}

func (m *Manager) endStart() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.starting--
	if m.starting == 0 && m.idle != nil {
		close(m.idle)
		m.idle = nil
	}
}

// Shutdown 停止接收新启动，等在途 Start 完成，再等全部活动句柄 Done；ctx 到期返回 ctx 错误（E.16.08）。
func (m *Manager) Shutdown(ctx context.Context) error {
	m.mu.Lock()
	m.closing = true
	var wait chan struct{}
	if m.starting > 0 {
		if m.idle == nil {
			m.idle = make(chan struct{})
		}
		wait = m.idle
	}
	m.mu.Unlock()
	if wait != nil {
		select {
		case <-wait:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	m.mu.Lock()
	active := make([]*Run, 0, len(m.runs))
	for _, r := range m.runs {
		active = append(active, r)
	}
	m.mu.Unlock()
	for _, r := range active {
		select {
		case <-r.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func NewManager(c ManagerConfig) (*Manager, error) {
	if c.Clock == nil {
		c.Clock = sched.RealClock
	}
	if c.Context == nil {
		c.Context = context.Background()
	}
	st := &starter{store: c.Store, blobs: c.Blobs, registry: c.Registry, executors: c.Executors, authz: c.Authz, graphs: c.Graphs,
		now: c.Clock.Now, newID: c.NewID, owner: c.Owner, lease: c.Lease, hub: c.Hub, seed: c.Seed}
	if c.Store == nil || c.Blobs == nil || c.Registry == nil || c.Executors == nil || c.Authz == nil || c.Graphs == nil ||
		c.NewID == nil || c.Owner == "" || c.Lease <= 0 {
		return nil, ErrStartDeps
	}
	return &Manager{cfg: c, st: st, runs: map[string]*Run{}}, nil
}

func nodeParams(n *graph.Node) exec.Params {
	p := exec.Params{}
	if n.Params == nil {
		return p
	}
	for k, raw := range *n.Params {
		var v any
		if json.Unmarshal(raw, &v) == nil {
			p[k] = v
		}
	}
	return p
}

// Start 完成启动事务后启动调度 goroutine；投影与视图快照经 onEvent 接入。
func (m *Manager) Start(ctx context.Context, req StartRequest) (*gen.RunMeta, error) {
	if err := m.beginStart(); err != nil {
		return nil, err
	}
	defer m.endStart()
	p, err := m.st.prepare(ctx, req)
	if err != nil {
		return nil, err
	}
	id := string(p.meta.ID)
	proj := NewProjection(p.meta.ID)
	if err := proj.Apply(p.created); err != nil {
		return nil, err
	}
	clock := m.cfg.Clock
	views := newViewWriter(p.meta.ID, m.cfg.Store.Runs(), m.cfg.Blobs, clock.Now())
	rt := m.newRuntime(p, req)
	ctl := newControl(context.WithValue(m.cfg.Context, runtimeKey{}, rt))
	rt.ctl = ctl
	root, _ := p.snap.Graph.Scope(graph.RootScope)
	rd := &runDeps{RunID: id, View: p.snap.View, Meta: map[string]any{}, Blobs: rt.blobs, Logger: m.cfg.Logger,
		Providers: rt.providers, ToolLimits: rt.limits}
	var pools *sched.PoolSet
	if m.cfg.Pools != nil {
		pools = m.cfg.Pools.Snapshot()
	}
	d := loopDeps{store: m.cfg.Store, hub: m.cfg.Hub, executors: m.cfg.Executors, now: clock.Now, owner: m.cfg.Owner, lease: m.cfg.Lease,
		pools: pools, clock: clock, events: rt.events, packets: rt.packets.run(id),
		retry: func() <-chan time.Time { return clock.After(retryEvery) },
		newCtx: func(n *loopNode) exec.RunCtx {
			wired := map[string]bool{}
			if def, ok := p.snap.View.NodeDef(string(n.n.Type)); ok && root != nil {
				_, outs := schema.Ports(n.n, def, p.snap.View)
				for port := range outs {
					wired[port] = len(root.Out(string(n.n.ID), port)) > 0
				}
			}
			nd := *rd // 每次执行一份，LLM、Tool 带上本执行的位置
			loc, node := n.loc, n.n.ID
			if m.cfg.Models != nil {
				nd.LLM = func(_ context.Context, pr, mo string) (llm.Client, error) { return rt.llm(loc, pr, mo) }
			}
			if m.cfg.Tools != nil {
				nd.Tool = func(_ context.Context, tid string, opt exec.ToolOpts) (tools.Handle, error) {
					return rt.tool(loc, node, tid, opt)
				}
			}
			return newRunCtx(ctl, n.key(), &nd, nodeSite{Loc: n.loc, Node: n.n, Params: nodeParams(n.n), Wired: wired}, n.e)
		},
		onEvent: func(ev gen.RunEvent) error {
			if err := proj.Apply(ev); err != nil {
				return err
			}
			_, err := views.maybeSave(context.WithoutCancel(m.cfg.Context), proj, clock.Now())
			return err
		}}
	l, err := newLoop(d, p, ctl)
	if err != nil {
		return nil, err
	}
	r := &Run{id: id, ctl: ctl, done: make(chan struct{})}
	m.mu.Lock()
	m.runs[id] = r
	m.mu.Unlock()
	go func() {
		r.err = l.run(m.cfg.Context)
		ctl.close()
		close(r.done)
	}()
	meta := p.meta
	return &meta, nil
}

// newRuntime 为一次运行建接线（E.16.07 §5 第 1 条）。
func (m *Manager) newRuntime(p *prepared, req StartRequest) *Runtime {
	rt := &Runtime{runID: string(p.meta.ID), graphID: p.snap.GraphID, actor: req.By, store: m.cfg.Store, authz: m.cfg.Authz,
		blobs: newRunBlobs(m.cfg.Blobs), limits: map[string]int{}, tools: m.cfg.Tools, packets: &packetStore{},
		events: newEventPipe(), providers: map[string]bool{}, newID: m.cfg.NewID, view: p.snap.View}
	if m.cfg.Models != nil {
		ms, ok := m.cfg.Models.(*ModelService)
		if !ok {
			ms = NewModelService(m.cfg.Models, ModelOptions{})
		}
		rt.models = ms
		if pl, ok := ms.Models.(interface{ Providers() []llm.ProviderConfig }); ok {
			for _, c := range pl.Providers() {
				rt.providers[c.Name] = true
			}
		}
	}
	return rt
}

// Executors 返回配置好的 Agent 和上下文装配执行器，交给 exec/builtin.NewM1 收录。
// 钩子是进程级的，经 rc 找到本运行的 Runtime；OutputSchema 直接用 rc.View() 的 TypeSchemaJSON（K410 ①）。
func (m *Manager) Executors() (*agent.Executor, *ctxassembly.Executor, error) {
	a := &agent.Executor{LoadPacket: hookLoadPacket, OutputSchema: hookOutputSchema, RecordPrompt: hookRecordPrompt, Seen: hookSeen}
	if ms, ok := m.cfg.Models.(*ModelService); ok && ms.o.Counter != nil {
		a.Counter = ms.o.Counter
	}
	c := &ctxassembly.Executor{ResolveModel: hookResolveModel, PublishPacket: hookPublishPacket}
	return a, c, nil
}

func (m *Manager) Get(id string) (*Run, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[id]
	return r, ok
}

func (m *Manager) active(ctx context.Context, id string, by gen.Actor) (*Run, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if by.ID == "" || by.Kind == "" {
		return nil, errNoActor
	}
	r, ok := m.Get(id)
	if !ok {
		return nil, ErrRunNotFound
	}
	return r, nil
}

// Pause 停止派发；超过 24 小时未继续则按 timeout 取消。
func (m *Manager) Pause(ctx context.Context, id string, by gen.Actor) error {
	r, err := m.active(ctx, id, by)
	if err != nil {
		return err
	}
	if err := r.ctl.pause(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopPause != nil {
		return nil
	}
	stop := make(chan struct{})
	r.stopPause = stop
	t := m.cfg.Clock.NewTimer(pauseLimit)
	go func() {
		defer t.Stop()
		select {
		case <-t.C():
			_ = r.ctl.cancelRoot(&cancelRequest{by: schedActor, reason: causeTimeout})
		case <-stop:
		case <-r.done:
		}
	}()
	return nil
}

func (m *Manager) Resume(ctx context.Context, id string, by gen.Actor) error {
	r, err := m.active(ctx, id, by)
	if err != nil {
		return err
	}
	if err := r.ctl.resume(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopPause != nil {
		close(r.stopPause)
		r.stopPause = nil
	}
	return nil
}

// Cancel 硬取消：只交出带原因的根取消，事件由调度循环（单写者）写。
func (m *Manager) Cancel(ctx context.Context, id string, by gen.Actor, reason string) error {
	if !cancelReasons[reason] {
		return ErrCancelReason
	}
	r, err := m.active(ctx, id, by)
	if err != nil {
		return err
	}
	return r.ctl.cancelRoot(&cancelRequest{by: by, reason: reason})
}
