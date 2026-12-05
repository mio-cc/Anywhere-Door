package run

import (
	"context"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/gen"
)

func TestE1601_视图快照(t *testing.T) {
	f := newLoopFix(t, 3, nil, func(exec.RunCtx) (exec.Outputs, error) {
		return exec.Outputs{"collected": exec.Value{}}, nil
	}, lineEdges()...)
	if err := f.l.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	bs, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id := gen.Ulid(f.id)
	t0 := time.Unix(0, 0)
	w := newViewWriter(id, f.st.Runs(), bs, t0)

	mid, err := Replay(t.Context(), f.st.Events(), id, 3)
	if err != nil || gen.RunIsTerminal(mid.Status()) {
		t.Fatal(mid, err)
	}
	if ok, err := w.maybeSave(t.Context(), mid, t0.Add(time.Second)); ok || err != nil {
		t.Fatal("未满 2 秒、不足 200 条不应保存", ok, err)
	}
	if ok, err := w.maybeSave(t.Context(), mid, t0.Add(viewInterval)); !ok || err != nil {
		t.Fatal("满 2 秒应保存", ok, err)
	}
	full, err := Replay(t.Context(), f.st.Events(), id, f.l.seq)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := w.maybeSave(t.Context(), full, t0.Add(viewInterval)); !ok || err != nil {
		t.Fatal("终态必存", ok, err)
	}
	if _, err := w.maybeSave(t.Context(), mid, t0.Add(time.Hour)); err == nil {
		t.Fatal("序号回退应报错")
	}

	got, err := replayAt(t.Context(), f.st.Events(), f.st.Runs(), bs, id, f.l.seq)
	if err != nil || got.Status() != full.Status() || got.Sequence() != full.Sequence() || !maps.Equal(got.States(), full.States()) {
		t.Fatal(got, err)
	}

	// 索引指向内容不符的快照：报错，不伪装成空视图。
	bad, err := bs.Put(context.Background(), strings.NewReader(`{"version":1,"run_id":"other","seq":1,"status":"done","nodes":{}}`), "application/json")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.Runs().PutView(context.Background(), f.id, f.l.seq+1, string(bad)); err != nil {
		t.Fatal(err)
	}
	if _, err := replayAt(t.Context(), f.st.Events(), f.st.Runs(), bs, id, f.l.seq+1); err == nil {
		t.Fatal("损坏快照应报错")
	}
}
