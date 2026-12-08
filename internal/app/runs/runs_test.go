package runs_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine/authz"
	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/obs"
	"github.com/mio-cc/anywhere-door/engine/run"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
	"github.com/mio-cc/anywhere-door/gen"
	"github.com/mio-cc/anywhere-door/internal/app"
	"github.com/mio-cc/anywhere-door/internal/app/runs"
)

var (
	t0   = time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	user = gen.Actor{Kind: gen.ActorKindUser, ID: "local"}
)

type noSecrets struct{}

func (noSecrets) Resolve(context.Context, string) (string, error) {
	return "", errors.New("测试不发请求")
}

// deny 拒绝指定动作，或拒绝指定图上的全部动作。
type deny struct {
	acts  map[gen.Action]bool
	graph string
}

func (d deny) Check(_ context.Context, r authz.Request) authz.Result {
	if d.acts[r.Action] || (d.graph != "" && r.Target.Graph == d.graph) {
		return authz.Result{Effect: "deny"}
	}
	return authz.Result{Effect: authz.EffectAllow}
}

func openApp(t *testing.T) (*app.App, store.Store) {
	t.Helper()
	bs, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := memstore.New()
	t.Cleanup(func() { _ = st.Close() })
	a, err := app.Open(t.Context(), app.Options{Store: st, Blobs: bs, Clock: sched.NewVirtualClock(t0),
		Secrets: noSecrets{}, Instance: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close(context.Background()) })
	// 最后注册、最先执行：取消所有活动运行并等 Done，再关 app / store / blob。
	t.Cleanup(func() {
		ctx := context.Background()
		for _, s := range []gen.RunStatus{gen.RunStatusPending, gen.RunStatusRunning, gen.RunStatusPaused} {
			cur := ""
			for {
				p, err := st.Runs().List(ctx, store.RunQuery{Status: s, Cursor: cur})
				if err != nil {
					t.Errorf("清理时列运行失败：%v", err)
					break
				}
				for _, m := range p.Items {
					h, ok := a.Engine().Runs().Get(string(m.ID))
					if !ok {
						continue
					}
					_ = a.Engine().Runs().Cancel(ctx, string(m.ID), user, "user")
					select {
					case <-h.Done():
					case <-time.After(10 * time.Second):
						t.Errorf("清理时运行 %s 未退出", m.ID)
					}
				}
				if p.NextCursor == "" {
					break
				}
				cur = p.NextCursor
			}
		}
	})
	return a, st
}

func ulid(n int) gen.Ulid { return gen.Ulid(fmt.Sprintf("01JZ%022d", n)) }

func ref(n int) gen.WsRef { return gen.WsRef(fmt.Sprintf("ws://sha256:%064x", n)) }

func raw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fakeRun 写一条持久化运行（本进程没有活动句柄）。
func fakeRun(t *testing.T, st store.Store, id, graphID gen.Ulid, status gen.RunStatus, at time.Time) {
	t.Helper()
	if _, err := st.Runs().Create(t.Context(), gen.RunMeta{ID: id, GraphID: graphID, Branch: "main", GraphVersion: 1,
		CreatedAt: gen.Timestamp{Time: at}, StartedBy: user, Status: status, Kind: "run"}); err != nil {
		t.Fatal(err)
	}
}

func expect(t *testing.T, name string, err, want error, is func(error) bool) {
	t.Helper()
	if !errors.Is(err, want) || !is(err) {
		t.Errorf("%s 应归一为 %v：%v", name, want, err)
	}
}

const (
	blockPkg  = "b0600-t5-fixture"
	blockName = "测试阻塞"
	// 扩展节点按 包名/名称@主版本 登记与查找；执行器按节点类型原样查找。
	blockKind = blockPkg + "/" + blockName + "@1"
)

// blockExec 是仅测试的执行器：首次进入时关闭 entered，之后只在运行上下文取消后返回。
type blockExec struct {
	entered chan struct{}
	once    *sync.Once
}

func (blockExec) Kind() string                                               { return blockKind }
func (blockExec) Caps() exec.Caps                                            { return exec.Caps{} }
func (blockExec) Validate(*graph.Node, *graph.Graph, schema.View) []gen.Diag { return nil }
func (b blockExec) Run(rc exec.RunCtx, _ exec.Inputs) (exec.Outputs, error) {
	b.once.Do(func() { close(b.entered) })
	<-rc.Done()
	return nil, rc.Err()
}

// installBlockNode 经公开接口装仅测试扩展节点定义并注册阻塞执行器；必须早于任何 Start。
// 失败路径由 openApp 的 Cleanup 先取消活动运行并等 Done。
func installBlockNode(t *testing.T, a *app.App) blockExec {
	t.Helper()
	e := a.Engine()
	entry := blockName
	impl := raw(t, gen.ImplBuiltin{Type: "builtin", Entry: &entry})
	if err := e.Registry().Install(&schema.Package{Name: blockPkg, Version: "1.0.0", NodeDefs: []*gen.NodeDef{{
		Name: blockName, Version: "1.0", Kind: "extension", Category: "控制",
		Impl:   gen.Impl{Type: "builtin", Raw: impl},
		Params: map[string]gen.ParamDef{},
		Ports:  gen.NodeDefPorts{Inputs: map[string]gen.PortDef{}, Outputs: map[string]gen.PortDef{}},
	}}}); err != nil {
		t.Fatal(err)
	}
	reg, err := e.Executors()
	if err != nil {
		t.Fatal(err)
	}
	b := blockExec{entered: make(chan struct{}), once: &sync.Once{}}
	if err := reg.Register(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestB0600T5(t *testing.T) {
	t.Run("B0600-T5 RunService 行为与错误出口", func(t *testing.T) {
		a, st := openApp(t)
		ctx := t.Context()
		svc := a.Runs()

		// ---- 真实活动运行：仅测试阻塞节点，执行器进入后只在取消时返回，控制不与运行自行结束竞争 ----
		blk := installBlockNode(t, a) // 早于任何 Start
		g, err := a.Graphs().Create(ctx, gen.GraphCreate{})
		if err != nil {
			t.Fatal(err)
		}
		p := map[string]json.RawMessage{}
		res, err := a.Ops().Submit(ctx, string(g.Graph.ID), user, gen.OpsRequest{BaseVersion: g.Graph.Version, Branch: "main",
			Ops: []gen.Op{{Kind: gen.OpAddNode, Payload: raw(t, gen.PayloadAddNode{Scope: "root",
				Node: gen.Node{ID: ulid(900), Type: gen.NodeTypeRef(blockKind), Params: &p}})}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Run("B0607-T1 活动运行控制确定性", func(t *testing.T) {
			started, err := svc.Start(ctx, user, gen.RunStart{GraphID: g.Graph.ID})
			if err != nil {
				t.Fatal("Start 缺省 branch/version/inputs 应成功：", err)
			}
			if started.RunID == "" || started.GraphVersion != res.Version {
				t.Errorf("Start 返回不对：%+v（head=%d）", started, res.Version)
			}
			select {
			case <-blk.entered:
			case <-time.After(10 * time.Second):
				t.Fatal("阻塞节点应开始执行")
			}
			m, err := st.Runs().Get(ctx, string(started.RunID))
			if err != nil || m.Branch != "main" || m.StartedBy != user || m.Status == "" {
				t.Errorf("Start 应按缺省 main 和显式 actor 建运行：%+v %v", m, err)
			}
			h, ok := a.Engine().Runs().Get(string(started.RunID))
			if !ok {
				t.Fatal("运行应有活动句柄")
			}
			// 固定顺序 Pause→Resume，不经 map 遍历。
			for _, c := range []struct {
				name string
				f    func(context.Context, gen.Actor, string) (gen.RunMeta, error)
			}{{"pause", svc.Pause}, {"resume", svc.Resume}} {
				got, err := c.f(ctx, user, string(started.RunID))
				if err != nil || got.ID != started.RunID {
					t.Errorf("%s 应成功并返回持久化 RunMeta：%+v %v", c.name, got, err)
				}
			}
			if _, err := svc.Pause(ctx, gen.Actor{}, string(started.RunID)); !app.IsBadRequest(err) {
				t.Errorf("缺 actor 应是 ErrBadRequest：%v", err)
			}
			got, err := svc.Cancel(ctx, user, string(started.RunID))
			if err != nil || got.ID != started.RunID {
				t.Fatalf("cancel 应成功：%+v %v", got, err)
			}
			select {
			case <-h.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("取消后运行应退出")
			}
			if fin, err := st.Runs().Get(ctx, string(started.RunID)); err != nil || fin.Status != gen.RunStatusCancelled {
				t.Errorf("取消后应持久化 cancelled：%+v %v", fin.Status, err)
			}
			for name, f := range map[string]func(context.Context, gen.Actor, string) (gen.RunMeta, error){
				"pause": svc.Pause, "resume": svc.Resume, "cancel": svc.Cancel} {
				_, err := f(ctx, user, string(started.RunID))
				expect(t, "已终态 "+name, err, app.ErrRunState, app.IsRunState)
			}
		})
		if _, err := svc.Start(ctx, user, gen.RunStart{}); !app.IsBadRequest(err) {
			t.Errorf("缺 graph_id 应是 ErrBadRequest：%v", err)
		}
		neg := int64(-1)
		if _, err := svc.Start(ctx, user, gen.RunStart{GraphID: g.Graph.ID, Version: &neg}); !app.IsBadRequest(err) {
			t.Errorf("负 version 应是 ErrBadRequest：%v", err)
		}

		// run.start 由产品层 checker 拒绝：ErrForbidden，且不建运行（无 run.created）。
		noStart := runs.New(a.Engine(), runs.Options{Authz: deny{acts: map[gen.Action]bool{gen.ActRunStart: true}}})
		before, err := st.Runs().List(ctx, store.RunQuery{GraphID: string(g.Graph.ID)})
		if err != nil {
			t.Fatal(err)
		}
		_, err = noStart.Start(ctx, user, gen.RunStart{GraphID: g.Graph.ID})
		expect(t, "未授权 Start", err, app.ErrForbidden, app.IsForbidden)
		after, err := st.Runs().List(ctx, store.RunQuery{GraphID: string(g.Graph.ID)})
		if err != nil || len(after.Items) != len(before.Items) {
			t.Errorf("拒绝 run.start 后不应新建运行：before=%d after=%d %v", len(before.Items), len(after.Items), err)
		}

		// ---- 假运行：持久化但无活动句柄 ----
		gA, gB := ulid(1), ulid(2)
		rA1, rA2, rB := ulid(11), ulid(12), ulid(13)
		fakeRun(t, st, rA1, gA, gen.RunStatusRunning, t0.Add(1*time.Second))
		fakeRun(t, st, rA2, gA, gen.RunStatusDone, t0.Add(2*time.Second))
		fakeRun(t, st, rB, gB, gen.RunStatusRunning, t0.Add(3*time.Second))

		for name, f := range map[string]func(context.Context, gen.Actor, string) (gen.RunMeta, error){
			"pause": svc.Pause, "resume": svc.Resume, "cancel": svc.Cancel} {
			_, err := f(ctx, user, string(rA1))
			expect(t, "无活动句柄 "+name, err, app.ErrRunState, app.IsRunState)
			if m, _ := st.Runs().Get(ctx, string(rA1)); m.Status != gen.RunStatusRunning {
				t.Errorf("%s 不应修改持久化状态：%s", name, m.Status)
			}
		}

		// List：过滤、分页。
		page, err := svc.List(ctx, user, runs.RunQuery{GraphID: string(gA)})
		if err != nil || len(page.Items) != 2 {
			t.Fatalf("graph_id 过滤应得 2 条：%+v %v", page, err)
		}
		page, err = svc.List(ctx, user, runs.RunQuery{GraphID: string(gA), Status: string(gen.RunStatusDone)})
		if err != nil || len(page.Items) != 1 || page.Items[0].ID != rA2 {
			t.Errorf("status 过滤不对：%+v %v", page, err)
		}
		p1, err := svc.List(ctx, user, runs.RunQuery{GraphID: string(gA), Limit: 1})
		if err != nil || len(p1.Items) != 1 || p1.NextCursor == nil {
			t.Fatalf("limit=1 应有下一页：%+v %v", p1, err)
		}
		p2, err := svc.List(ctx, user, runs.RunQuery{GraphID: string(gA), Limit: 1, Cursor: *p1.NextCursor})
		if err != nil || len(p2.Items) != 1 || p2.Items[0].ID == p1.Items[0].ID {
			t.Errorf("第二页不对：%+v %v", p2, err)
		}
		for name, q := range map[string]runs.RunQuery{"status": {Status: "bogus"}, "limit": {Limit: -1},
			"limit 过大": {Limit: store.MaxLimit + 1}, "cursor": {Cursor: "x"}} {
			_, err := svc.List(ctx, user, q)
			expect(t, "无效查询 "+name, err, app.ErrBadRequest, app.IsBadRequest)
		}
		if _, err := svc.List(ctx, gen.Actor{}, runs.RunQuery{}); !app.IsBadRequest(err) {
			t.Errorf("缺 actor 应是 ErrBadRequest：%v", err)
		}

		// run.read：按图拒绝时列表只剩可读的运行，Get 归一为 ErrForbidden。
		noB := runs.New(a.Engine(), runs.Options{Authz: deny{graph: string(gB)}})
		all, err := noB.List(ctx, user, runs.RunQuery{})
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range all.Items {
			if m.GraphID == gB {
				t.Errorf("列表不应返回不可读的运行 %s", m.ID)
			}
		}
		_, err = noB.Get(ctx, user, string(rB))
		expect(t, "未授权 Get", err, app.ErrForbidden, app.IsForbidden)

		// K432：授权过滤后允许短页/空页，游标沿用原始页；顺游标走到底无重复、漏项或停滞。
		full, err := svc.List(ctx, user, runs.RunQuery{Limit: store.MaxLimit})
		if err != nil || full.NextCursor != nil {
			t.Fatalf("全量列表：%+v %v", full, err)
		}
		want := map[gen.Ulid]bool{}
		for _, m := range full.Items {
			if m.GraphID != gB {
				want[m.ID] = true
			}
		}
		seen := map[gen.Ulid]bool{}
		cur, emptyWithCursor, pages := "", false, 0
		for {
			pages++
			if pages > len(full.Items)+1 {
				t.Fatal("游标不推进")
			}
			pg, err := noB.List(ctx, user, runs.RunQuery{Limit: 1, Cursor: cur})
			if err != nil {
				t.Fatal(err)
			}
			if len(pg.Items) == 0 && pg.NextCursor != nil {
				emptyWithCursor = true
			}
			for _, m := range pg.Items {
				if seen[m.ID] || m.GraphID == gB {
					t.Errorf("翻页重复或返回不可读运行：%s", m.ID)
				}
				seen[m.ID] = true
			}
			if pg.NextCursor == nil {
				break
			}
			if *pg.NextCursor == cur {
				t.Fatal("游标停滞")
			}
			cur = *pg.NextCursor
		}
		if !emptyWithCursor {
			t.Error("不可读记录占满原始页时应返回空 items 并保留游标")
		}
		if len(seen) != len(want) {
			t.Errorf("顺游标走到底应得全部可读运行：got=%d want=%d", len(seen), len(want))
		}
		for id := range want {
			if !seen[id] {
				t.Errorf("漏掉可读运行 %s", id)
			}
		}

		// 节点投影与事件。
		n1, n2 := ulid(101), ulid(102)
		at := func(n int64) *gen.Iter { return &gen.Iter{Attempt: &n} }
		locA := gen.Loc{NodeID: n1, Path: "root/a", Iter: at(2)}
		locA2 := gen.Loc{NodeID: n1, Path: "root/a2", Iter: at(3)}
		locB := gen.Loc{NodeID: n2, Path: "root/b/c"}
		// 同一执行（同规范键）但显示 Path 变化；以及同节点同 attempt 但多一层 Scopes（不同执行）。
		locARenamed := gen.Loc{NodeID: n1, Path: "root/a-renamed", Iter: at(2)}
		round := int64(2)
		locAScoped := gen.Loc{NodeID: n1, Path: "root/a", Iter: at(2),
			Scopes: &[]gen.LocScopesItem{{NodeID: ulid(103), Iter: &gen.Iter{Round: &round}}}}
		kA, kA2, kB := obs.ExecKey(locA), obs.ExecKey(locA2), obs.ExecKey(locB)
		if kA == obs.ExecKey(locAScoped) || kA != obs.ExecKey(locARenamed) || kA >= kA2 || kA2 >= kB {
			t.Fatalf("夹具执行键不符合预期：%s %s %s", kA, kA2, kB)
		}
		cost := int64(1000) // 投影费用：NodeDetail 不得叠加（K432）
		st1, en1 := gen.Timestamp{Time: t0.Add(time.Second)}, gen.Timestamp{Time: t0.Add(2 * time.Second)}
		nerr := &gen.NodeError{Class: gen.FailureClassCancelled, Code: "x", Message: "m"}
		rows := []gen.NodeStateRow{
			{ExecKey: kB, NodeID: n2, Loc: locB, State: gen.NodeStateWaiting},
			{ExecKey: kA, NodeID: n1, Loc: locA, State: gen.NodeStateFailed, Attempt: 2, CostMicros: &cost,
				StartedAt: &st1, EndedAt: &en1, Error: nerr},
			{ExecKey: kA2, NodeID: n1, Loc: locA2, State: gen.NodeStateRunning},
		}
		if err := st.Runs().PutNodeStates(ctx, string(rA1), rows); err != nil {
			t.Fatal(err)
		}
		ev := func(loc gen.Loc, k gen.RunEventKind, d any) gen.RunEvent {
			l := loc
			return gen.RunEvent{RunID: rA1, Kind: k, Loc: &l, Actor: user, Ts: gen.Timestamp{Time: t0}, Data: raw(t, d)}
		}
		evs := []gen.RunEvent{
			ev(locA, gen.EvNodeInput, gen.DataNodeInput{Port: raw(t, "in"), ValueRef: ref(1)}),
			ev(locA, gen.EvNodeInput, gen.DataNodeInput{Port: raw(t, "context"), ValueRef: ref(2)}),
			ev(locA, gen.EvPromptRendered, gen.DataPromptRendered{Ref: ref(3), Segments: raw(t, []any{})}),
			ev(locA, gen.EvPromptRendered, gen.DataPromptRendered{Ref: ref(4), Segments: raw(t, []any{})}),
			ev(locA, gen.EvLLMCall, gen.DataLlmCall{ReqRef: ref(5), RespRef: ref(6), Model: raw(t, "large-model"), Pool: raw(t, "default"),
				Provider: raw(t, "fake"), Usage: raw(t, map[string]int{"in": 10, "out": 5, "cached": 0}), CostMicros: 30, LatencyMs: 7,
				Strategy: "native_schema"}),
			ev(locARenamed, gen.EvLLMCall, gen.DataLlmCall{ReqRef: ref(10), RespRef: ref(11), Model: raw(t, "large-model"), Pool: raw(t, "default"),
				Provider: raw(t, "fake"), Usage: raw(t, map[string]int{"in": 4, "out": 2, "cached": 0}), CostMicros: 12, LatencyMs: 3,
				Strategy: "text"}),
			ev(locAScoped, gen.EvLLMCall, gen.DataLlmCall{ReqRef: ref(12), RespRef: ref(13), Model: raw(t, "large-model"), Pool: raw(t, "default"),
				Provider: raw(t, "fake"), Usage: raw(t, map[string]int{"in": 1, "out": 1, "cached": 0}), CostMicros: 500, LatencyMs: 1,
				Strategy: "tool_call"}),
			ev(locA2, gen.EvLLMCall, gen.DataLlmCall{ReqRef: ref(14), RespRef: ref(15), Model: raw(t, "large-model"), Pool: raw(t, "default"),
				Provider: raw(t, "fake"), Usage: raw(t, map[string]int{"in": 1, "out": 1, "cached": 0}), CostMicros: 700, LatencyMs: 1,
				Strategy: "text_repair"}),
			ev(locA, gen.EvToolCall, gen.DataToolCall{ReqRef: ref(7), ResultRef: ref(8), Tool: raw(t, "search"), IdemKey: raw(t, "idem-1"),
				Risk: raw(t, 1), Status: "ok"}),
			ev(locA, gen.EvNodeOutput, gen.DataNodeOutput{Port: raw(t, "out"), ValueRef: ref(9), Partial: true}),
			ev(locA2, gen.EvNodeOutput, gen.DataNodeOutput{Port: raw(t, "out"), ValueRef: ref(99)}),
		}
		last, err := st.Events().AppendRun(ctx, string(rA1), evs)
		if err != nil {
			t.Fatal(err)
		}

		// Get：current_path 取 running/waiting，按 exec_key 排序。
		v, err := svc.Get(ctx, user, string(rA1))
		if err != nil || v.PendingApprovals != 0 || len(v.CurrentPath) != 2 ||
			v.CurrentPath[0].Path != "root/a2" || v.CurrentPath[1].Path != "root/b/c" {
			t.Errorf("Get current_path 不对：%+v %v", v, err)
		}

		// Nodes：seq、排序、scope 只匹配完整段、node_id、交集、空结果。
		snap, err := svc.Nodes(ctx, user, string(rA1), runs.NodeQuery{})
		if err != nil || snap.Seq != last || len(snap.Items) != 3 || snap.Items[0].ExecKey != kA || snap.Items[2].ExecKey != kB {
			t.Errorf("Nodes 全量不对：%+v %v（last=%d）", snap, err, last)
		}
		check := func(name string, q runs.NodeQuery, want ...string) {
			t.Helper()
			s, err := svc.Nodes(ctx, user, string(rA1), q)
			if err != nil || s.Items == nil || len(s.Items) != len(want) {
				t.Errorf("%s：%+v %v", name, s, err)
				return
			}
			for i, k := range want {
				if s.Items[i].ExecKey != k {
					t.Errorf("%s 第 %d 项应为 %s：%s", name, i, k, s.Items[i].ExecKey)
				}
			}
		}
		check("scope root/a", runs.NodeQuery{Scope: "root/a"}, kA)
		check("scope root/b", runs.NodeQuery{Scope: "root/b"}, kB)
		check("node_id", runs.NodeQuery{NodeID: string(n1)}, kA, kA2)
		check("交集", runs.NodeQuery{NodeID: string(n1), Scope: "root/a2"}, kA2)
		check("空交集", runs.NodeQuery{NodeID: string(n2), Scope: "root/a"})

		// NodeDetail：按完整 exec_key 聚合同运行同 Loc 的事件，只给引用（引用的 blob 不存在，仍成功）。
		d, err := svc.NodeDetail(ctx, user, string(rA1), kA)
		if err != nil {
			t.Fatal(err)
		}
		if d.ExecKey != kA || d.NodeID != n1 || d.State != gen.NodeStateFailed || d.Attempt != 2 || d.CostMicros != 42 ||
			d.Error == nil || d.Error.Code != "x" || d.StartedAt == nil || !d.StartedAt.Equal(st1.Time) || d.EndedAt == nil {
			t.Errorf("详情状态/错误/费用/时间不对：%+v", d)
		}
		if len(d.Inputs) != 2 || d.Inputs[0].Port != "in" || d.Inputs[0].ValueRef != ref(1) {
			t.Errorf("inputs 不对：%+v", d.Inputs)
		}
		if d.CtxRef == nil || *d.CtxRef != ref(2) {
			t.Errorf("ctx_ref 应取 context 输入：%v", d.CtxRef)
		}
		if d.PromptRef == nil || *d.PromptRef != ref(4) {
			t.Errorf("prompt_ref 应取最近一次：%v", d.PromptRef)
		}
		// 夹具更正：同执行有两条模型调用（其一显示 Path 不同），跨 Scopes/attempt 的不串入。
		if len(d.LLMCalls) != 2 || d.LLMCalls[0].RespRef != ref(6) || d.LLMCalls[1].RespRef != ref(11) ||
			len(d.ToolCalls) != 1 || d.ToolCalls[0].ResultRef != ref(8) {
			t.Errorf("llm/tool 调用不对：%+v %+v", d.LLMCalls, d.ToolCalls)
		}
		if d.CostMicros != 30+12 {
			t.Errorf("费用应只累加同执行 llm.call（30+12），不含投影 1000、Scopes 500、其他 attempt 700：%d", d.CostMicros)
		}
		if len(d.Outputs) != 1 || d.Outputs[0].ValueRef != ref(9) || !d.Outputs[0].Partial {
			t.Errorf("outputs 应只含同 Loc 的事件：%+v", d.Outputs)
		}
		if d2, err := svc.NodeDetail(ctx, user, string(rA1), kA2); err != nil || len(d2.Outputs) != 1 || d2.Outputs[0].ValueRef != ref(99) ||
			len(d2.Inputs) != 0 || d2.Inputs == nil || d2.LLMCalls == nil || d2.ToolCalls == nil ||
			len(d2.LLMCalls) != 1 || d2.CostMicros != 700 {
			t.Errorf("k2 详情不对：%+v %v", d2, err)
		}
		_, err = svc.NodeDetail(ctx, user, string(rA1), string(n1))
		expect(t, "exec_key 前缀不算匹配", err, app.ErrRunNotFound, app.IsRunNotFound)
		_, err = svc.NodeDetail(ctx, user, string(rA1), "nope")
		expect(t, "缺失 exec_key", err, app.ErrRunNotFound, app.IsRunNotFound)
		_, err = svc.NodeDetail(ctx, user, string(rA1), "")
		expect(t, "空 exec_key", err, app.ErrBadRequest, app.IsBadRequest)

		// 缺失运行。
		missing := string(ulid(999))
		_, err = svc.Get(ctx, user, missing)
		expect(t, "缺失运行 Get", err, app.ErrRunNotFound, app.IsRunNotFound)
		_, err = svc.Nodes(ctx, user, missing, runs.NodeQuery{})
		expect(t, "缺失运行 Nodes", err, app.ErrRunNotFound, app.IsRunNotFound)
		_, err = svc.NodeDetail(ctx, user, missing, kA)
		expect(t, "缺失运行 NodeDetail", err, app.ErrRunNotFound, app.IsRunNotFound)
		_, err = svc.Cancel(ctx, user, missing)
		expect(t, "缺失运行 Cancel", err, app.ErrRunNotFound, app.IsRunNotFound)
		_, err = svc.Get(ctx, user, " ")
		expect(t, "空运行 ID", err, app.ErrBadRequest, app.IsBadRequest)

		// 按动作拒绝：trace.read、run.pause、run.cancel。
		noAct := runs.New(a.Engine(), runs.Options{Authz: deny{acts: map[gen.Action]bool{
			gen.ActTraceRead: true, gen.ActRunPause: true, gen.ActRunCancel: true}}})
		if _, err := noAct.Get(ctx, user, string(rA1)); err != nil {
			t.Errorf("run.read 放行时 Get 应成功：%v", err)
		}
		_, err = noAct.Nodes(ctx, user, string(rA1), runs.NodeQuery{})
		expect(t, "未授权 Nodes", err, app.ErrForbidden, app.IsForbidden)
		_, err = noAct.NodeDetail(ctx, user, string(rA1), kA)
		expect(t, "未授权 NodeDetail", err, app.ErrForbidden, app.IsForbidden)
		for name, f := range map[string]func(context.Context, gen.Actor, string) (gen.RunMeta, error){
			"pause": noAct.Pause, "resume": noAct.Resume, "cancel": noAct.Cancel} {
			_, err := f(ctx, user, string(rA1))
			expect(t, "未授权 "+name, err, app.ErrForbidden, app.IsForbidden)
		}

		// 损坏事件（K8）：memstore 只编码不按 schema 校验 Data，坏数据必须能写入；
		// 写入被拒绝即测试前提不成立，直接失败上报，不静默通过。
		bad := gen.RunEvent{RunID: rA1, Kind: gen.EvLLMCall, Loc: &locA, Actor: user, Ts: gen.Timestamp{Time: t0},
			Data: json.RawMessage(`{"cost_micros":"x"}`)}
		badSeq, err := st.Events().AppendRun(ctx, string(rA1), []gen.RunEvent{bad})
		if err != nil {
			t.Fatalf("测试前提：memstore 应接受 Data 不合 schema 的事件以构造损坏记录，实际拒绝：%v", err)
		}
		_, err = svc.NodeDetail(ctx, user, string(rA1), kA)
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("seq=%d", badSeq)) ||
			!strings.Contains(err.Error(), string(gen.EvLLMCall)) {
			t.Errorf("损坏事件应返回带 seq=%d 和事件种类的解码错误：%v", badSeq, err)
		}

		// Normalize：保留原错误链。
		for _, c := range []struct {
			name string
			in   error
			want error
			is   func(error) bool
		}{
			{"forbidden", fmt.Errorf("x：%w", run.ErrForbidden), app.ErrForbidden, app.IsForbidden},
			{"not_found", fmt.Errorf("x：%w", run.ErrRunNotFound), app.ErrRunNotFound, app.IsRunNotFound},
			{"store_not_found", fmt.Errorf("x：%w", store.ErrNotFound), app.ErrRunNotFound, app.IsRunNotFound},
			{"unsupported", &run.UnsupportedError{Node: "n", Reason: "r"}, app.ErrRunUnsupported, app.IsRunUnsupported},
			{"invalid", &run.ValidationError{}, app.ErrRunInvalid, app.IsRunInvalid},
			{"bad_cursor", store.ErrBadCursor, app.ErrBadRequest, app.IsBadRequest},
		} {
			got := runs.Normalize(c.in)
			expect(t, "Normalize "+c.name, got, c.want, c.is)
			if !errors.Is(got, c.in) {
				t.Errorf("%s 归一后原错误不在链上：%v", c.name, got)
			}
		}
		other := errors.New("别的错误")
		if runs.Normalize(other) != other || runs.Normalize(nil) != nil {
			t.Error("其他错误原样、nil 返回 nil")
		}
	})
}
