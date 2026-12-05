package run

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/mio-cc/anywhere-door/engine/sched"

	"github.com/mio-cc/anywhere-door/engine/authz"
	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
)

// gateTool 不响应取消：等 gate 关闭才返回（"不可中断的工具等它返回但丢弃结果"）。
type gateTool struct{ started, gate chan struct{} }

func (gateTool) Def() tools.Def { return tools.Def{ID: "test:gate", Name: "gate", Risk: tools.RiskL0} }
func (g gateTool) Invoke(context.Context, tools.Call) (tools.Raw, error) {
	g.started <- struct{}{}
	<-g.gate
	return tools.Raw{Text: "late"}, nil
}

func TestE1606_T1_硬取消(t *testing.T) {
	t.Run("E1606-T1 硬取消_真实工具账本恰一次_迟到输出不激活", testE1606T1硬取消)
}

func testE1606T1硬取消(t *testing.T) {
	base, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	view := newRunBlobs(base)
	em := &capEmit{}
	g := gateTool{started: make(chan struct{}, 1), gate: make(chan struct{})}
	var f *loopFix
	var rec *toolRecorder
	callErr := make(chan error, 1)
	run := func(rc exec.RunCtx) (exec.Outputs, error) {
		if rc.Node().ID != lineID(1) {
			return exec.Outputs{}, nil // 下游：不应被派发
		}
		l, err := newCallLedger(f.st.ToolCalls(), f.id, obs0(rc), g.Def().ID)
		if err != nil {
			return nil, err
		}
		h := tools.NewHandle(g, tools.Env{Authz: authz.Fixed{}, RunID: f.id, ExecKey: obs0(rc), Ledger: l, Blobs: view,
			Actor: gen.Actor{Kind: gen.ActorKindRuntime, ID: "node:1"}, Hooks: rec.hooks()})
		_, err = h.Call(rc, json.RawMessage(`{"a":1}`), false)
		callErr <- err
		return gVal("late"), nil
	}
	f = newLoopFix(t, 2, nil, run, gEdge(101, 1, "collected", 2, "in[0]"))
	rec = &toolRecorder{w: em, runID: f.id, blobs: view}
	errc := make(chan error, 1)
	go func() { errc <- f.l.run(t.Context()) }()
	<-g.started
	if err := f.ctl.cancelRoot(&cancelRequest{by: testUser, reason: "user"}); err != nil {
		t.Fatal(err)
	}
	close(g.gate) // 取消之后工具才返回
	if err := <-errc; err != nil {
		t.Fatal("取消是正常终态", err)
	}
	if err := <-callErr; err != nil { // 取消后工具返回值不作断言：迟到结果由 accept 丢弃，下面核对账本与事件
		t.Log("取消后工具调用返回", err)
	}

	reasons, causes, final := cancelTrail(t, f.st)
	if len(reasons) != 1 || reasons[0] != "user" || len(causes) != 2 || final != gen.RunStatusCancelled {
		t.Fatal(reasons, causes, final)
	}
	for _, r := range f.assertFinal(t, gen.RunStatusCancelled) {
		if r.State != gen.NodeStateCancelled {
			t.Fatal("迟到输出不得激活或改终态", r.NodeID, r.State)
		}
	}
	if f.l.byID[lineID(1)].outputs != nil {
		t.Fatal("迟到结果被采纳")
	}

	// 恰一次 tool.call，且账本记录与之对应；存储失败不可声称成功。
	var calls []gen.DataToolCall
	for _, ev := range em.evs {
		if ev.Kind == gen.EvToolCall {
			calls = append(calls, toolData(t, ev))
		}
	}
	if len(calls) != 1 {
		t.Fatal("tool.call 应恰一条", len(calls), rec.err())
	}
	var key string
	if err := json.Unmarshal(calls[0].IdemKey, &key); err != nil {
		t.Fatal(err)
	}
	row, err := f.st.ToolCalls().Get(context.Background(), key)
	if err != nil {
		t.Fatal("账本应有记录", err)
	}
	if calls[0].Status == "ok" && row.Status != tools.StatusSucceeded {
		t.Fatal("账本未落成功却声称 ok", calls[0].Status, row.Status)
	}
	if calls[0].ResultRef != "" {
		if _, err := readRef(t, view, calls[0].ResultRef); err != nil {
			t.Fatal("结果/失败引用应可读", err)
		}
	}
}

func obs0(rc exec.RunCtx) string { return string(rc.Loc().NodeID) }

// K299：7 个 cause 常量与 schema 中 DataNodeState（to=cancelled）的 cause 枚举完全一致。
func TestE1606_cancelled原因常量与schema一致(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "schema", "run-event.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	defs, _ := doc["$defs"].(map[string]any)
	enum := cancelledCauseEnum(defs["DataNodeState"])
	if enum == nil {
		t.Fatal("schema 中找不到 DataNodeState 的 cancelled cause 枚举")
	}
	consts := map[string]bool{causeUser: true, causeEstop: true, causeKOfNSatisfied: true, causeFirstSatisfied: true,
		causeTimeout: true, causeBudget: true, causeUpstreamFailed: true}
	if len(consts) != 7 {
		t.Fatal("常量有重复取值", len(consts))
	}
	inEnum := map[string]bool{}
	for _, v := range enum {
		inEnum[v] = true
		if !consts[v] {
			t.Error("枚举取值没有对应常量", v)
		}
	}
	for c := range consts {
		if !inEnum[c] {
			t.Error("常量不在枚举中", c)
		}
	}
}

// cancelledCauseEnum 在 schema 片段里找 if.properties.to.const == "cancelled" 对应的 then.properties.cause.enum。
func cancelledCauseEnum(v any) []string {
	switch x := v.(type) {
	case map[string]any:
		if cond, ok := x["if"].(map[string]any); ok {
			if to, _ := dig(cond, "properties", "to").(map[string]any); to != nil && to["const"] == "cancelled" {
				if list, ok := dig(x["then"], "properties", "cause", "enum").([]any); ok {
					out := make([]string, 0, len(list))
					for _, e := range list {
						s, _ := e.(string)
						out = append(out, s)
					}
					return out
				}
			}
		}
		for _, c := range x {
			if r := cancelledCauseEnum(c); r != nil {
				return r
			}
		}
	case []any:
		for _, c := range x {
			if r := cancelledCauseEnum(c); r != nil {
				return r
			}
		}
	}
	return nil
}

func dig(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func TestE1606_T2_软取消(t *testing.T) {
	t.Run("E1606-T2 软取消", testE1606T2软取消)
	t.Run("E1406-T2 汇合提前就绪的软取消", testE1606T2软取消)
	t.Run("E1606-T2 k_of_n 软取消", testE1606T2KofN)
	t.Run("E1606-T2 wait=all 不软取消", testE1606T2All)
}

// 汇合 4（wait=k_of_n，k=2）：1、2 完成即满足；3 独占未完成，应以 k_of_n_satisfied 取消。
func testE1606T2KofN(t *testing.T) {
	causeCh := make(chan error, 1)
	fake := func(rc exec.RunCtx) (exec.Outputs, bool, error) {
		switch rc.Node().ID {
		case lineID(1):
			return gVal("a"), true, nil
		case lineID(2):
			return gVal("b"), true, nil
		case lineID(3):
			<-rc.Done()
			causeCh <- context.Cause(rc)
			return nil, true, rc.Err()
		}
		return nil, false, nil
	}
	f := newGraphFix(t, sched.NewVirtualClock(time.Unix(0, 0)), fake,
		[]gNode{{1, gen.NodeTypeJoin, listP}, {2, gen.NodeTypeJoin, listP}, {3, gen.NodeTypeJoin, listP},
			{4, gen.NodeTypeJoin, map[string]any{"shape": "list", "wait": "k_of_n", "k": 2}}},
		gEdge(101, 1, "collected", 4, "in[0]"), gEdge(102, 2, "collected", 4, "in[1]"), gEdge(103, 3, "collected", 4, "in[2]"))
	if err := f.l.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if c := <-causeCh; c == nil || c.Error() != causeKOfNSatisfied {
		t.Fatal("独占未完成上游应以 k_of_n_satisfied 软取消", c)
	}
	for _, r := range f.assertFinal(t, gen.RunStatusDone) {
		want := gen.NodeStateDone
		if r.NodeID == lineID(3) {
			want = gen.NodeStateCancelled
		}
		if r.State != want {
			t.Fatal(r.NodeID, r.State, want)
		}
	}
	if got := collected(f, 4); got != "[a b]" {
		t.Fatal("汇合输出受影响", got)
	}
}

// 汇合 3（wait=all）：不做软取消，没有任何节点被取消。
func testE1606T2All(t *testing.T) {
	cancelled := make(chan struct{}, 2)
	fake := func(rc exec.RunCtx) (exec.Outputs, bool, error) {
		switch rc.Node().ID {
		case lineID(1), lineID(2):
			if rc.Err() != nil {
				cancelled <- struct{}{}
			}
			return gVal(string(rc.Node().ID)[25:]), true, nil
		}
		return nil, false, nil
	}
	f := newGraphFix(t, sched.NewVirtualClock(time.Unix(0, 0)), fake,
		[]gNode{{1, gen.NodeTypeJoin, listP}, {2, gen.NodeTypeJoin, listP}, {3, gen.NodeTypeJoin, listP}},
		gEdge(101, 1, "collected", 3, "in[0]"), gEdge(102, 2, "collected", 3, "in[1]"))
	if err := f.l.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(cancelled) != 0 {
		t.Fatal("wait=all 不应取消上游")
	}
	for _, r := range f.assertFinal(t, gen.RunStatusDone) {
		if r.State == gen.NodeStateCancelled {
			t.Fatal("wait=all 不应有节点被取消", r.NodeID)
		}
	}
}

// 汇合 4（wait=first）三类上游：1 独占已完成；2 独占未完成（应软取消）；3 共享未完成（还连着 5，不取消）。
func testE1606T2软取消(t *testing.T) {
	release := make(chan struct{})
	causeCh := make(chan error, 1)
	fake := func(rc exec.RunCtx) (exec.Outputs, bool, error) {
		switch rc.Node().ID {
		case lineID(1):
			return gVal("a"), true, nil
		case lineID(2):
			<-rc.Done()
			causeCh <- context.Cause(rc)
			return nil, true, rc.Err()
		case lineID(3):
			<-release
			return gVal("c"), true, nil
		}
		return nil, false, nil
	}
	f := newGraphFix(t, sched.NewVirtualClock(time.Unix(0, 0)), fake,
		[]gNode{{1, gen.NodeTypeJoin, listP}, {2, gen.NodeTypeJoin, listP}, {3, gen.NodeTypeJoin, listP},
			{4, gen.NodeTypeJoin, map[string]any{"shape": "list", "wait": "first"}}, {5, gen.NodeTypeJoin, listP}},
		gEdge(101, 1, "collected", 4, "in[0]"), gEdge(102, 2, "collected", 4, "in[1]"),
		gEdge(103, 3, "collected", 4, "in[2]"), gEdge(104, 3, "collected", 5, "in[0]"))
	errc := make(chan error, 1)
	go func() { errc <- f.l.run(t.Context()) }()
	f.waitFor(t, isNode(gen.NodeStateDone)) // 上游 1
	f.waitFor(t, isNode(gen.NodeStateDone)) // 汇合 4：2、3 仍阻塞
	if c := <-causeCh; c == nil || c.Error() != causeFirstSatisfied {
		t.Fatal("独占未完成上游应以 first_satisfied 软取消", c)
	}
	close(release) // 共享上游继续执行至完成
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	want := map[gen.Ulid]gen.NodeState{lineID(1): gen.NodeStateDone, lineID(2): gen.NodeStateCancelled,
		lineID(3): gen.NodeStateDone, lineID(4): gen.NodeStateDone, lineID(5): gen.NodeStateDone}
	for _, r := range f.assertFinal(t, gen.RunStatusDone) {
		if r.State != want[r.NodeID] {
			t.Fatal(r.NodeID, r.State, want[r.NodeID])
		}
	}
	if got := collected(f, 4); got != "[a]" {
		t.Fatal("汇合输出受影响", got)
	}
	if got := collected(f, 5); got != "[c]" {
		t.Fatal("共享上游下游输出受影响", got)
	}
}

func TestE1606_T4_goroutine泄漏(t *testing.T) {
	t.Run("E1606-T4 goroutine 泄漏_硬取消后无遗留", testE1606T4泄漏)
}

func testE1606T4泄漏(t *testing.T) {
	base := goleak.IgnoreCurrent()
	started := make(chan struct{})
	run := func(rc exec.RunCtx) (exec.Outputs, error) {
		if rc.Node().ID != lineID(1) {
			return exec.Outputs{}, nil
		}
		close(started)
		<-rc.Done() // 阻塞到硬取消传播进来
		return nil, context.Cause(rc)
	}
	f := newLoopFix(t, 2, nil, run, gEdge(101, 1, "collected", 2, "in[0]"))
	errc := make(chan error, 1)
	go func() { errc <- f.l.run(t.Context()) }()
	<-started
	if err := f.ctl.cancelRoot(&cancelRequest{by: testUser, reason: "user"}); err != nil {
		t.Fatal(err)
	}
	if err := <-errc; err != nil {
		t.Fatal("取消是正常终态", err)
	}
	f.assertFinal(t, gen.RunStatusCancelled)
	goleak.VerifyNone(t, base)
}
