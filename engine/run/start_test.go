package run

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine/authz"
	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/join"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
	"github.com/mio-cc/anywhere-door/gen"
)

type fakeReader struct {
	g     *graph.Graph
	diags []gen.Diag
}

func (f fakeReader) Read(context.Context, string, string, int64) (*graph.Graph, []gen.Diag, error) {
	return f.g, f.diags, nil
}

const startGraphID = "00000000000000000000000099"
const startRunID gen.Ulid = "01J00000000000000000000RUN"

func startFixture(t *testing.T, shape string, diags []gen.Diag) (*starter, store.Store) {
	t.Helper()
	reg := schema.NewRegistry(schema.Options{})
	if err := reg.LoadBuiltin(os.DirFS("../../schema")); err != nil {
		t.Fatal(err)
	}
	es := exec.NewRegistry()
	if err := es.Register(join.Executor{}); err != nil {
		t.Fatal(err)
	}
	p := map[string]json.RawMessage{"shape": json.RawMessage(`"` + shape + `"`)}
	g, err := graph.FromDoc(&gen.Graph{ID: startGraphID, Version: 3, Branch: "main", SchemaVersion: "1.0",
		Root: gen.Subgraph{Nodes: []gen.Node{{ID: "00000000000000000000000001", Type: gen.NodeTypeJoin, Params: &p}}, Edges: []gen.Edge{}}})
	if err != nil {
		t.Fatal(err)
	}
	bs, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := memstore.New()
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	return &starter{store: st, blobs: bs, registry: reg, executors: es, authz: authz.Fixed{},
		graphs: fakeReader{g: g, diags: diags}, now: func() time.Time { return now },
		newID: func() gen.Ulid { return startRunID }, owner: "test", lease: time.Minute}, st
}

func startReq() StartRequest {
	calls := int64(5)
	return StartRequest{GraphID: startGraphID, By: gen.Actor{ID: "u1", Kind: "user"}, Budget: &gen.Budget{Calls: &calls}}
}

func assertNoRun(t *testing.T, st store.Store) {
	t.Helper()
	ctx := context.Background()
	if _, err := st.Runs().Get(ctx, string(startRunID)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("不应建 run：%v", err)
	}
	es, err := st.Events().RunRange(ctx, string(startRunID), 0, 10)
	if err != nil || len(es) != 0 {
		t.Fatalf("不应写 run.created：%v %v", es, err)
	}
}

func TestE1601_T3_校验拦截_启动不建运行(t *testing.T) {
	t.Run("E1601-T3 校验拦截_启动不建运行", testE1601T3启动不建运行)
}

func testE1601T3启动不建运行(t *testing.T) {
	t.Run("预检拒绝", func(t *testing.T) {
		s, st := startFixture(t, "dict", nil)
		_, err := s.prepare(context.Background(), startReq())
		var u *UnsupportedError
		if !errors.As(err, &u) || u.Code() != gen.ErrCodeRunUnsupported || u.Reason != ReasonParamUnsupported {
			t.Fatal(err)
		}
		assertNoRun(t, st)
	})
	t.Run("全图校验失败", func(t *testing.T) {
		ds := []gen.Diag{{Code: gen.DiagV05, Level: gen.DiagLevelError, Msg: "bad"}}
		s, st := startFixture(t, "list", ds)
		_, err := s.prepare(context.Background(), startReq())
		var v *ValidationError
		if !errors.As(err, &v) || v.Code() != gen.ErrCodeInvalidGraph {
			t.Fatal(err)
		}
		assertNoRun(t, st)
	})
	t.Run("通过时恰一条 run.created", func(t *testing.T) {
		s, st := startFixture(t, "list", nil)
		p, err := s.prepare(context.Background(), startReq())
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		m, err := st.Runs().Get(ctx, string(startRunID))
		if err != nil || m.Status != gen.RunStatusPending || m.GraphVersion != 3 {
			t.Fatalf("%+v %v", m, err)
		}
		es, err := st.Events().RunRange(ctx, string(startRunID), 0, 10)
		if err != nil || len(es) != 1 || es[0].Kind != gen.EvRunCreated || p.created.Seq != es[0].Seq {
			t.Fatalf("%v %v", es, err)
		}
		var d gen.DataRunCreated
		if err = json.Unmarshal(es[0].Data, &d); err != nil {
			t.Fatal(err)
		}
		if string(d.Budget) != `{"calls":5}` {
			t.Fatalf("budget 应为调用方的值：%s", d.Budget)
		}
	})
}
