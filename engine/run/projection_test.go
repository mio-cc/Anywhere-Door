package run

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/obs"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
	"github.com/mio-cc/anywhere-door/gen"
)

func testE0901T3重放一致真实循环(t *testing.T) {
	cases := map[string]func(rc exec.RunCtx) (exec.Outputs, error){
		"成功": func(exec.RunCtx) (exec.Outputs, error) { return exec.Outputs{"collected": exec.Value{}}, nil },
		"失败": func(rc exec.RunCtx) (exec.Outputs, error) {
			if rc.Node().ID == lineID(2) {
				panic("boom")
			}
			return exec.Outputs{"collected": exec.Value{}}, nil
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			f := newLoopFix(t, 3, nil, run, lineEdges()...)
			_ = f.l.run(t.Context())
			got, err := Replay(t.Context(), f.st.Events(), gen.Ulid(f.id), f.l.seq)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status() != f.l.status || !gen.RunIsTerminal(got.Status()) || got.Sequence() != f.l.seq {
				t.Fatal(got.Status(), f.l.status, got.Sequence(), f.l.seq)
			}
			states := got.States()
			if len(states) != len(f.l.ordered) {
				t.Fatal(states)
			}
			for _, n := range f.l.ordered {
				if states[n.key()] != n.state {
					t.Fatal(n.key(), states[n.key()], n.state)
				}
			}
		})
	}
}

func testE0901T3重放一致手写事件(t *testing.T) {
	const id gen.Ulid = "01JCON00000000000000000001"
	ctx := t.Context()
	s := memstore.New()
	defer func() { _ = s.Close() }()
	now := time.Unix(1234, 0).UTC()
	if _, err := s.Runs().Create(ctx, gen.RunMeta{ID: id, Status: gen.RunStatusPending, CreatedAt: gen.Timestamp{Time: now}}); err != nil {
		t.Fatal(err)
	}
	hub := obs.NewHub(256)
	sub := hub.Subscribe(obs.StreamKey{Kind: obs.StreamRun, ID: string(id)})
	defer sub.Close()
	writer := obs.NewWriter(s.Events(), hub, obs.WriterOpts{Now: func() time.Time { return now }})
	live := NewProjection(id)
	emit := func(kind gen.RunEventKind, loc *gen.Loc, data any) {
		t.Helper()
		b, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		if err := writer.EmitRun(ctx, string(id), gen.RunEvent{Actor: schedActor, Loc: loc, Kind: kind, Data: b}); err != nil {
			t.Fatal(err)
		}
		select {
		case msg := <-sub.C:
			if err := live.Apply(msg.(gen.RunEvent)); err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatal("写入返回却未广播")
		}
	}
	emit(gen.EvRunCreated, nil, gen.DataRunCreated{})
	emit(gen.EvRunStatus, nil, gen.DataRunStatus{From: gen.RunStatusPending, To: gen.RunStatusRunning})
	first := gen.Loc{NodeID: "n"}
	second := gen.Loc{NodeID: "n", Iter: &gen.Iter{Attempt: new(int64(2))}}
	emit(gen.EvNodeState, &first, gen.DataNodeState{From: gen.NodeStateIdle, To: gen.NodeStateQueued})
	emit(gen.EvNodeState, &first, gen.DataNodeState{From: gen.NodeStateQueued, To: gen.NodeStateRunning})
	emit(gen.EvNodeState, &first, gen.DataNodeState{From: gen.NodeStateRunning, To: gen.NodeStateFailed})
	for range 201 {
		emit(gen.EvNodeLog, &first, map[string]string{"msg": "记录"})
	}
	emit(gen.EvNodeState, &second, gen.DataNodeState{From: gen.NodeStateIdle, To: gen.NodeStateCached})
	emit(gen.EvRunStatus, nil, gen.DataRunStatus{From: gen.RunStatusRunning, To: gen.RunStatusFailed})
	got, err := Replay(ctx, s.Events(), id, live.Sequence())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]gen.NodeState{obs.ExecKey(first): gen.NodeStateFailed, obs.ExecKey(second): gen.NodeStateCached}
	if got.Status() != gen.RunStatusFailed || got.Sequence() != 208 || !maps.Equal(live.States(), want) || !maps.Equal(got.States(), want) {
		t.Fatal(got.Sequence(), got.Status(), got.States())
	}
	before, err := Replay(ctx, s.Events(), id, 4)
	if err != nil || before.Status() != gen.RunStatusRunning || before.States()[obs.ExecKey(first)] != gen.NodeStateRunning {
		t.Fatal(before, err)
	}
	if partial, err := Replay(ctx, s.Events(), id, 209); err == nil || partial != nil {
		t.Fatal("接受短日志")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Replay(cancelled, s.Events(), id, 2); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func testE0901T3无效事件不推进(t *testing.T) {
	id := gen.Ulid("r")
	p := NewProjection(id)
	if err := p.Apply(gen.RunEvent{RunID: id, Seq: 1, Kind: gen.EvRunCreated}); err != nil {
		t.Fatal(err)
	}
	for _, ev := range []gen.RunEvent{{RunID: id, Seq: 0}, {RunID: id, Seq: 1}, {RunID: id, Seq: 3}, {RunID: "other", Seq: 2},
		{RunID: id, Seq: 2, Kind: gen.EvRunCreated}, {RunID: id, Seq: 2, Kind: gen.EvNodeState},
		{RunID: id, Seq: 2, Kind: gen.EvRunStatus, Data: json.RawMessage(`{"from":"pending","to":"done"}`)}} {
		if p.Apply(ev) == nil || p.Sequence() != 1 || p.Status() != gen.RunStatusPending || len(p.States()) != 0 {
			t.Fatal(ev, p)
		}
	}
}

func TestE0901T3(t *testing.T) {
	t.Run("E0901-T3 重放一致_真实循环", testE0901T3重放一致真实循环)
	t.Run("E0901-T3 重放一致_手写事件", testE0901T3重放一致手写事件)
	t.Run("E0901-T3 无效事件不推进", testE0901T3无效事件不推进)
}
