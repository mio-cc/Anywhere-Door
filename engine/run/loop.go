package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/obs"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/gen"
)

// loopNode 是冻结图中一个节点在本次运行的执行状态（M1 每节点一次执行）。
type loopNode struct {
	n       *graph.Node
	e       exec.Executor
	loc     gen.Loc
	ports   map[string]*gen.PortDef
	state   gen.NodeState
	outputs exec.Outputs
	started *gen.Timestamp
	armed   bool // EarlyReady 截止定时器已登记（从开始等待起计时）
	expired bool // 截止已到（E.14.15 §4）
}

func (n *loopNode) key() string { return obs.ExecKey(n.loc) }

type execResult struct {
	n       *loopNode
	out     exec.Outputs
	err     error
	release func()
}

// loopDeps 由 manager 组装。
type loopDeps struct {
	store     store.Store
	hub       *obs.Hub
	executors *exec.Registry
	now       func() time.Time
	owner     string
	lease     time.Duration
	pools     *sched.PoolSet                // nil：不限
	retry     func() <-chan time.Time       // 粗过滤全不通过且无在飞执行时的重试节拍
	newCtx    func(n *loopNode) exec.RunCtx // 经 newRunCtx 建，含 Bind
	onEvent   func(gen.RunEvent) error      // 投影 / 视图接缝，可为 nil
	packets   *runPackets                   // 本运行的可信包登记（E1403-T1），可为 nil
	clock     sched.Clock                   // 汇合截止唤醒（E.14.06 第 4 条）；nil = sched.RealClock
	events    *eventPipe                    // 执行期间的事件交回循环写（K409 ①）；nil：没有
}

// loop 是单写者调度循环（§5 第 3 条，E.15-R1）。
type loop struct {
	loopDeps
	runID    string
	ctl      *control
	scope    *graph.Scope
	ordered  []*loopNode
	byID     map[gen.Ulid]*loopNode
	seq      int64
	status   gen.RunStatus
	results  chan execResult
	inflight map[string]*loopNode
	wakes    chan *loopNode // 截止到期的节点
	stop     chan struct{}  // run 退出时关闭，回收等待定时器的 goroutine
	usage    store.Usage    // 已提交的 llm.call 用量累计（E.16.01 §5 第 6 条）
}

var (
	errLoopDeps       = errors.New("运行循环：依赖不完整")
	errUpstreamFailed = errors.New(causeUpstreamFailed)
)

func newLoop(d loopDeps, p *prepared, ctl *control) (*loop, error) {
	if d.store == nil || d.executors == nil || d.now == nil || d.owner == "" || d.lease <= 0 || d.newCtx == nil || d.retry == nil ||
		p == nil || p.snap == nil || p.snap.Graph == nil || p.snap.View == nil || ctl == nil {
		return nil, errLoopDeps
	}
	root, ok := p.snap.Graph.Scope(graph.RootScope)
	if !ok || len(p.snap.Graph.Scopes()) != 1 {
		return nil, errors.New("运行循环：M1 仅支持根图")
	}
	levels, err := root.TopoLevels()
	if err != nil {
		return nil, err
	}
	l := &loop{loopDeps: d, runID: string(p.meta.ID), ctl: ctl, scope: root, byID: map[gen.Ulid]*loopNode{},
		seq: p.created.Seq, status: p.meta.Status, inflight: map[string]*loopNode{}}
	label := func(n *graph.Node) string {
		if n.Label != nil && *n.Label != "" {
			return *n.Label
		}
		return string(n.Type)
	}
	labels := map[string]int{}
	for _, n := range root.Nodes() {
		labels[label(n)]++
	}
	for _, level := range levels {
		for _, id := range level {
			n, ok := p.snap.Graph.Node(id)
			if !ok {
				return nil, errors.New("运行循环：冻结节点不存在")
			}
			e, ok := d.executors.Lookup(string(n.Type))
			if !ok {
				return nil, fmt.Errorf("运行循环：缺少执行器 %s", n.Type)
			}
			def, ok := p.snap.View.NodeDef(string(n.Type))
			if !ok {
				return nil, errors.New("运行循环：缺少冻结的节点定义")
			}
			ip, _ := schema.Ports(n, def, p.snap.View)
			ln := &loopNode{n: n, e: e, ports: ip, state: gen.NodeStateIdle,
				loc: gen.Loc{NodeID: n.ID, Path: obs.PathOf([]obs.PathItem{{NodeID: id, Label: label(n), SameLabel: labels[label(n)] > 1}})}}
			l.ordered = append(l.ordered, ln)
			l.byID[n.ID] = ln
		}
	}
	l.results = make(chan execResult, len(l.ordered))
	l.wakes = make(chan *loopNode, len(l.ordered)) // 每节点至多登记一次，发送不阻塞
	l.stop = make(chan struct{})
	if l.clock == nil {
		l.clock = sched.RealClock
	}
	return l, nil
}

// run 跑到运行终态。取消是正常终态，返回 nil；节点失败返回该失败。
func (l *loop) run(ctx context.Context) error {
	defer l.events.close()
	if err := l.runState(ctx, gen.RunStatusRunning, "ready"); err != nil {
		return err
	}
	defer close(l.stop)
	var queued []*loopNode // K286：粗过滤不通过的停在 queued，下一轮直接再试
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if l.ctl.context().Err() != nil {
			return l.finishCancelled(ctx)
		}
		if err := l.syncPause(ctx); err != nil {
			return err
		}
		var q sched.Queue[*loopNode]
		for _, n := range l.ordered {
			if n.state != gen.NodeStateIdle {
				continue
			}
			_, edges := l.inputs(n)
			switch r, _ := sched.Judge(l.readyInput(n, edges)); r {
			case sched.Skip:
				if err := l.nodeState(ctx, n, gen.NodeStateSkipped, "inactive_edge", nil, nil); err != nil {
					return err
				}
			case sched.Ready:
				q.Push(sched.Prio{Escalation: 1, Critical: -len(l.scope.Downstream(string(n.n.ID)))}, n)
			}
		}
		for n, ok := q.Pop(); ok; n, ok = q.Pop() {
			if err := l.nodeState(ctx, n, gen.NodeStateQueued, "ready", nil, nil); err != nil {
				return err
			}
			queued = append(queued, n)
		}
		paused := l.ctl.isPaused()
		if !paused {
			rest := queued[:0]
			for _, n := range queued {
				if gen.NodeIsTerminal(n.state) { // K400：排队中已被软取消的节点不再派发
					continue
				}
				release, ok := l.acquire()
				if !ok {
					rest = append(rest, n)
					continue
				}
				if err := l.nodeState(ctx, n, gen.NodeStateRunning, "dispatched", nil, nil); err != nil {
					release()
					return err
				}
				l.dispatch(n, release)
				if err := l.softCancel(ctx, n); err != nil {
					return err
				}
			}
			queued = rest
		}
		if len(l.inflight) == 0 {
			switch {
			case paused:
				if err := l.ctl.waitPoint(ctx); err != nil && ctx.Err() != nil {
					return ctx.Err()
				}
			case len(queued) == 0 && !l.waiting():
				return l.finishDone(ctx)
			default:
				select {
				case n := <-l.wakes:
					n.expired = true
				case <-l.retry():
				case e := <-l.events.recv():
					l.writeExec(ctx, e)
				case <-l.ctl.context().Done():
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			continue
		}
		select {
		case n := <-l.wakes:
			n.expired = true
		case r := <-l.results:
			failed, err := l.settle(ctx, r)
			if err != nil {
				return err
			}
			if failed != nil {
				return l.finishFailed(ctx, failed)
			}
		case e := <-l.events.recv():
			l.writeExec(ctx, e)
		case <-l.ctl.context().Done():
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// readyInput：EarlyReady 节点首次判定时按 DeadlineAfter 用调度时钟登记截止，到点经 wakes 重新判定（E.14.15 §4）。
// 每收一个结果就重判一次，首次满足即在同一轮派发，入选集合不会混入后到项。
func (l *loop) readyInput(n *loopNode, edges []sched.InEdge) sched.ReadyInput {
	in := sched.ReadyInput{State: n.state, ScopeActive: true, In: edges}
	er, ok := n.e.(exec.EarlyReady)
	if !ok {
		return in
	}
	p := nodeParams(n.n)
	if d := er.DeadlineAfter(p); d > 0 && !n.armed {
		n.armed = true
		c := l.clock.After(d)
		go func() {
			select {
			case <-c:
				l.wakes <- n
			case <-l.stop:
			}
		}()
	}
	in.Early = er.Early(p, n.expired)
	return in
}

// waiting：还有 idle 节点在等截止唤醒，不能按无就绪项收尾。
func (l *loop) waiting() bool {
	for _, n := range l.ordered {
		if n.state == gen.NodeStateIdle && n.armed && !n.expired {
			return true
		}
	}
	return false
}

func (l *loop) acquire() (func(), bool) {
	if l.pools == nil {
		return func() {}, true
	}
	return l.pools.Global().TryAcquire()
}

func (l *loop) dispatch(n *loopNode, release func()) {
	in, _ := l.inputs(n)
	for _, it := range in {
		if it.Port == "context" { // 按激活边记下生产者执行/出口，供 LoadPacket 反查
			l.packets.bind(n.key(), packetKey{l.byID[it.From.Node].key(), it.From.Port})
		}
	}
	rc := l.newCtx(n)
	l.inflight[n.key()] = n
	go func() {
		out, err := runIsolated(n.e, rc, in)
		l.results <- execResult{n: n, out: out, err: err, release: release}
	}()
}

// runIsolated：执行器 panic 只让该节点失败（internal，G.05.01-R7）。
func runIsolated(e exec.Executor, rc exec.RunCtx, in exec.Inputs) (out exec.Outputs, err error) {
	defer func() {
		if recover() != nil {
			out, err = nil, exec.Fail(gen.FailureClassInternal, errors.New("执行器异常终止"))
		}
	}()
	return e.Run(rc, in)
}

// settle 收一个执行结果；迟到结果（control ⑤）丢弃，不激活下游。
func (l *loop) settle(ctx context.Context, r execResult) (failed error, err error) {
	delete(l.inflight, r.n.key())
	rec, staged := l.packets.take(r.n.key()) // 迟到、失败或事务失败时暂存一律丢弃
	if r.release != nil {
		r.release()
	}
	if !l.ctl.accept(r.n.key()) {
		return nil, nil
	}
	if r.err != nil {
		return r.err, l.nodeState(ctx, r.n, gen.NodeStateFailed, "error", nil, r.err)
	}
	var pre []evItem
	if staged {
		pre = []evItem{{gen.EvCtxAssembled, &r.n.loc, rec.ev}}
	}
	if err := l.nodeStateWith(ctx, r.n, gen.NodeStateDone, "ok", r.out, nil, pre); err != nil {
		return nil, err
	}
	if staged { // ctx.assembled 与 done 同事务提交后才可见
		l.packets.commit(r.n.key(), rec)
	}
	r.n.outputs = r.out
	return nil, nil
}

func (l *loop) drain() {
	for len(l.inflight) > 0 {
		var r execResult
		select {
		case r = <-l.results:
		case e := <-l.events.recv():
			rejectExec(e)
			continue
		}
		delete(l.inflight, r.n.key())
		l.packets.take(r.n.key())
		if r.release != nil {
			r.release()
		}
		l.ctl.accept(r.n.key())
	}
}

func (l *loop) cancelRest(ctx context.Context, cause string) error {
	for _, n := range l.ordered {
		if !gen.NodeIsTerminal(n.state) {
			if err := l.nodeState(ctx, n, gen.NodeStateCancelled, cause, nil, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func (l *loop) syncPause(ctx context.Context) error {
	p := l.ctl.isPaused()
	switch {
	case p && l.status == gen.RunStatusRunning:
		return l.runState(ctx, gen.RunStatusPaused, "pause")
	case !p && l.status == gen.RunStatusPaused:
		return l.runState(ctx, gen.RunStatusRunning, "resume")
	}
	return nil
}

func (l *loop) finishDone(ctx context.Context) error {
	for _, n := range l.ordered {
		if !gen.NodeIsTerminal(n.state) {
			return fmt.Errorf("运行循环：无就绪项，节点 %s 未终止", n.n.ID)
		}
	}
	return l.runState(ctx, gen.RunStatusDone, "ok")
}

// finishFailed：软取消在飞执行，收束其余节点（upstream_failed，K279），运行 failed。
func (l *loop) finishFailed(ctx context.Context, failure error) error {
	for k := range l.inflight {
		_ = l.ctl.cancelExec(k, errUpstreamFailed)
	}
	l.drain()
	if err := l.cancelRest(ctx, causeUpstreamFailed); err != nil {
		return errors.Join(failure, err)
	}
	if l.status == gen.RunStatusPaused { // paused → failed 不合法
		if err := l.runState(ctx, gen.RunStatusRunning, "upstream_failed"); err != nil {
			return errors.Join(failure, err)
		}
	}
	if err := l.runState(ctx, gen.RunStatusFailed, "error"); err != nil {
		return errors.Join(failure, err)
	}
	return failure
}

// inputs 按 C.04.04 排序组装输入（端口、插口数字、源 pos.y、pos.x、边 ID）。
func (l *loop) inputs(n *loopNode) (exec.Inputs, []sched.InEdge) {
	var in exec.Inputs
	var edges []sched.InEdge
	slot := func(s string) (string, int) {
		if i := strings.LastIndexByte(s, '['); i > 0 && strings.HasSuffix(s, "]") {
			if d := n.ports[s[:i]]; d != nil && d.Dynamic != nil && *d.Dynamic {
				if v, err := strconv.Atoi(s[i+1 : len(s)-1]); err == nil && v >= 0 {
					return s[:i], v
				}
			}
		}
		return s, -1
	}
	es := l.scope.InAll(string(n.n.ID))
	sort.SliceStable(es, func(i, j int) bool {
		a, b := es[i], es[j]
		pa, sa := slot(a.To.Port)
		pb, sb := slot(b.To.Port)
		if pa != pb {
			return pa < pb
		}
		if sa != sb {
			return sa < sb
		}
		x, y := l.byID[a.From.Node].n.Pos, l.byID[b.From.Node].n.Pos
		if x.Y != y.Y {
			return x.Y < y.Y
		}
		if x.X != y.X {
			return x.X < y.X
		}
		return a.ID < b.ID
	})
	for _, e := range es {
		u := l.byID[e.From.Node]
		v, active := u.outputs[e.From.Port]
		port, sn := slot(e.To.Port)
		pd := n.ports[port]
		edges = append(edges, sched.InEdge{Port: port, Required: pd != nil && pd.Required != nil && *pd.Required, From: u.state, Active: active})
		if active {
			item := exec.Input{Port: port, EdgeID: e.ID, From: e.From, Value: v}
			if sn >= 0 {
				item.Slot = e.To.Port
			}
			in = append(in, item)
		}
	}
	return in, edges
}

func (l *loop) nodeState(ctx context.Context, n *loopNode, to gen.NodeState, cause string, out exec.Outputs, failure error) error {
	return l.nodeStateWith(ctx, n, to, cause, out, failure, nil)
}

// nodeStateWith：pre 中的事件与本次 node.state 同一事务写入（同成同败）。
func (l *loop) nodeStateWith(ctx context.Context, n *loopNode, to gen.NodeState, cause string, out exec.Outputs, failure error, pre []evItem) error {
	if !gen.NodeCanTransition(n.state, to) {
		return fmt.Errorf("非法节点状态转换 %s → %s", n.state, to)
	}
	d := gen.DataNodeState{From: n.state, To: to, Attempt: 1, Cause: rawJSON(cause)}
	if failure != nil {
		d.Error = &gen.NodeError{Class: exec.ClassOf(failure), Code: "node_failed", Message: "节点执行失败"}
	}
	if to == gen.NodeStateDone {
		d.ActiveOuts = rawJSON(slices.Sorted(maps.Keys(out)))
	}
	var ts gen.Timestamp
	if err := l.recordBatch(ctx, append(pre, evItem{gen.EvNodeState, &n.loc, d}), func(tx store.Store, evs []gen.RunEvent) error {
		ev := evs[len(evs)-1]
		ts = ev.Ts
		row := gen.NodeStateRow{ExecKey: n.key(), Loc: n.loc, NodeID: n.n.ID, State: to, StartedAt: n.started, LastSeq: ev.Seq, Attempt: 1, Error: d.Error}
		if to == gen.NodeStateRunning {
			row.StartedAt = &ev.Ts
		}
		if gen.NodeIsTerminal(to) {
			row.EndedAt = &ev.Ts
		}
		return tx.Runs().PutNodeStates(ctx, string(ev.RunID), []gen.NodeStateRow{row})
	}); err != nil {
		return err
	}
	if to == gen.NodeStateRunning {
		n.started = &ts
	}
	n.state = to
	return nil
}

func (l *loop) runState(ctx context.Context, to gen.RunStatus, cause string) error {
	from := l.status
	if !gen.RunCanTransition(from, to) {
		return fmt.Errorf("非法运行状态转换 %s → %s", from, to)
	}
	d := gen.DataRunStatus{From: from, To: to, Cause: rawJSON(cause)}
	if gen.RunIsTerminal(to) { // 只有终态带 cost；tokens 不含缓存命中
		d.Cost = rawJSON(runCost{Tokens: l.usage.In + l.usage.Out, CostMicros: l.usage.CostMicros})
	}
	if err := l.record(ctx, gen.EvRunStatus, nil, d, func(tx store.Store, ev gen.RunEvent) error {
		var end *time.Time
		if gen.RunIsTerminal(to) {
			end = &ev.Ts.Time
		}
		return tx.Runs().SetStatus(ctx, string(ev.RunID), to, end)
	}); err != nil {
		return err
	}
	l.status = to
	return nil
}

// record：一个事务内续租 → 写事件 → 校验单写者游标 → 更新行；提交后才广播并交给投影接缝。
// 运行终态时把租约收到当前时刻（释放）。
func (l *loop) record(ctx context.Context, kind gen.RunEventKind, loc *gen.Loc, payload any, update func(store.Store, gen.RunEvent) error) error {
	return l.recordBatch(ctx, []evItem{{kind, loc, payload}}, func(tx store.Store, evs []gen.RunEvent) error { return update(tx, evs[0]) })
}

type evItem struct {
	kind    gen.RunEventKind
	loc     *gen.Loc
	payload any
}

// runCost 是终态 run.status 的 cost 内容。
type runCost struct {
	Tokens     int64 `json:"tokens"`
	CostMicros int64 `json:"cost_micros"`
}

// llmUsageOf 汇总一批事件里 llm.call 的 usage 与 cost_micros。
func llmUsageOf(items []evItem) (store.Usage, bool, error) {
	var sum store.Usage
	found := false
	for _, it := range items {
		if it.kind != gen.EvLLMCall {
			continue
		}
		d, ok := it.payload.(gen.DataLlmCall)
		if !ok {
			return store.Usage{}, false, fmt.Errorf("llm.call 载荷类型不符：%T", it.payload)
		}
		var u llmUsage
		if len(d.Usage) > 0 {
			if err := json.Unmarshal(d.Usage, &u); err != nil {
				return store.Usage{}, false, fmt.Errorf("llm.call usage 解析失败：%w", err)
			}
		}
		sum.In += u.In
		sum.Out += u.Out
		sum.Cached += u.Cached
		sum.CostMicros += d.CostMicros
		found = true
	}
	return sum, found, nil
}

// recordBatch：同一事务写多条事件，序号须连续且逐条对上；运行终态只看最后一条。
func (l *loop) recordBatch(ctx context.Context, items []evItem, update func(store.Store, []gen.RunEvent) error) error {
	raw := make([]gen.RunEvent, len(items))
	for i, it := range items {
		b, err := json.Marshal(it.payload)
		if err != nil {
			return err
		}
		raw[i] = gen.RunEvent{Actor: schedActor, Loc: it.loc, Kind: it.kind, Data: b}
	}
	add, hasLLM, err := llmUsageOf(items)
	if err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	now := l.now().UTC()
	var evs []gen.RunEvent
	err = l.store.Tx(ctx, func(tx store.Store) error {
		if err := tx.Runs().RenewLease(ctx, l.runID, l.owner, now.Add(l.lease)); err != nil {
			return err
		}
		w := obs.NewWriter(tx.Events(), nil, obs.WriterOpts{Now: func() time.Time { return now }})
		if err := w.EmitRun(ctx, l.runID, raw...); err != nil {
			return err
		}
		es, err := tx.Events().RunRange(ctx, l.runID, l.seq, len(raw)+1)
		if err != nil {
			return err
		}
		if len(es) != len(raw) {
			return errors.New("单写者事件游标不一致")
		}
		for i, e := range es {
			if e.Kind != raw[i].Kind || e.Seq != l.seq+int64(i)+1 {
				return errors.New("单写者事件游标不一致")
			}
		}
		evs = es
		if err := update(tx, evs); err != nil {
			return err
		}
		if hasLLM {
			if err := tx.Runs().AddUsage(ctx, l.runID, add); err != nil {
				return err
			}
		}
		last := items[len(items)-1]
		if last.kind == gen.EvRunStatus && gen.RunIsTerminal(last.payload.(gen.DataRunStatus).To) {
			return tx.Runs().RenewLease(ctx, l.runID, l.owner, now)
		}
		return nil
	})
	if err != nil {
		return err
	}
	l.seq = evs[len(evs)-1].Seq
	l.usage.In += add.In
	l.usage.Out += add.Out
	l.usage.Cached += add.Cached
	l.usage.CostMicros += add.CostMicros
	for _, ev := range evs {
		if l.hub != nil {
			l.hub.Publish(obs.StreamKey{Kind: obs.StreamRun, ID: l.runID}, ev)
		}
		if l.onEvent != nil {
			if err := l.onEvent(ev); err != nil {
				return err
			}
		}
	}
	return nil
}
