package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/llm/fake"
	"github.com/mio-cc/anywhere-door/engine/op"
	"github.com/mio-cc/anywhere-door/engine/run"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
	"github.com/mio-cc/anywhere-door/gen"
)

type fakeSecrets struct{}

func (fakeSecrets) Resolve(context.Context, string) (string, error) {
	return "", errors.New("测试不发请求")
}

var tUser = gen.Actor{Kind: gen.ActorKindUser, ID: "local"}

func testDeps(t *testing.T) Deps {
	t.Helper()
	bs, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := memstore.New()
	t.Cleanup(func() { _ = st.Close() })
	return Deps{Store: st, Blobs: bs, Clock: sched.NewVirtualClock(time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)),
		Secrets: fakeSecrets{}, Assets: os.DirFS("../schema"), Instance: "test"}
}

func mustNew(t *testing.T, d Deps) *Engine {
	t.Helper()
	e, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	return e
}

func TestE01(t *testing.T) {
	t.Run("E01-T1 组装可用", func(t *testing.T) {
		ctx := t.Context()
		e := mustNew(t, testDeps(t))
		if n := len(e.Registry().Snapshot().NodeDefs()); n != 13 {
			t.Fatalf("内置节点定义 %d 个，要 13 个", n)
		}
		es, err := e.Executors()
		if err != nil {
			t.Fatal(err)
		}
		if n := len(es.Kinds()); n != 6 {
			t.Fatalf("执行器 %d 项，要 6 项", n)
		}
		// Demo=false：模型源是普通 llm.Registry，没有默认模型（E.01.01 §5 第 3 条）。
		if _, ok := e.Models().(*llm.Registry); !ok {
			t.Fatalf("Demo=false 时 Models() 是 %T，要 *llm.Registry", e.Models())
		}
		if _, isDemo := e.Models().(fake.DemoSource); isDemo {
			t.Fatal("Demo=false 时 Models() 不应是 DemoSource")
		}
		if tg, ok := e.DefaultModel(); ok || tg != (llm.Target{}) {
			t.Fatalf("Demo=false 时 DefaultModel() 应返回零值和 false，得到 %+v %v", tg, ok)
		}

		// Demo=true：模型源是 DemoSource，默认模型 fake/large-model，可拿到不联网的客户端。
		dd := testDeps(t)
		dd.Models.Demo = true
		de := mustNew(t, dd)
		ds, ok := de.Models().(fake.DemoSource)
		if !ok {
			t.Fatalf("Demo=true 时 Models() 是 %T，要 fake.DemoSource", de.Models())
		}
		tg, ok := de.DefaultModel()
		if !ok || tg.Provider != fake.DemoProvider || tg.Model != fake.DemoModel {
			t.Fatalf("Demo=true 时 DefaultModel() = %+v %v，要 fake/large-model true", tg, ok)
		}
		if ds.DefaultModel() != tg {
			t.Fatalf("Engine.DefaultModel() 与 DemoSource.DefaultModel() 不一致：%+v vs %+v", tg, ds.DefaultModel())
		}
		if c, err := ds.Client(tg.Provider, tg.Model); err != nil || c == nil {
			t.Fatalf("演示模型取客户端失败：%v", err)
		}
		if ps := ds.Providers(); len(ps) == 0 || ps[0].Name != fake.DemoProvider {
			t.Fatalf("DemoSource 的提供方列表第一项不是 fake：%+v", ps)
		}

		gid := "01JCG00000000000000000000001"[:26]
		now := gen.Timestamp{Time: time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)}
		doc := &gen.Graph{ID: gen.Ulid(gid), Branch: "main", SchemaVersion: "1.0", Root: gen.Subgraph{Nodes: []gen.Node{}, Edges: []gen.Edge{}}}
		meta := gen.GraphMeta{ID: gen.Ulid(gid), Stats: gen.GraphMetaStats{Layers: 1}, CreatedAt: now, UpdatedAt: now}
		if err := e.Store().Graphs().Create(ctx, meta, doc, tUser); err != nil {
			t.Fatal(err)
		}
		p := map[string]json.RawMessage{"shape": json.RawMessage(`"list"`)}
		pl, _ := json.Marshal(gen.PayloadAddNode{Scope: "root", Node: gen.Node{ID: gen.Ulid("01JCN00000000000000000000001"[:26]), Type: gen.NodeTypeJoin, Params: &p}})
		if _, err := e.Ops().Submit(ctx, op.Batch{GraphID: gid, Branch: "main", BaseVersion: 0, Actor: tUser,
			Ops: []gen.Op{{Kind: gen.OpAddNode, Payload: pl}}}); err != nil {
			t.Fatal(err)
		}
		g, _, err := e.Ops().Read(ctx, gid, "main", op.Head)
		if err != nil {
			t.Fatal(err)
		}
		rm, err := e.Runs().Start(ctx, run.StartRequest{GraphID: gid, Branch: "main", Version: g.Version(), By: tUser})
		if err != nil {
			t.Fatal(err)
		}
		r, ok := e.Runs().Get(string(rm.ID))
		if !ok {
			t.Fatal("活动运行表缺少该运行")
		}
		select {
		case <-r.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("运行没有结束")
		}
		m, err := e.Store().Runs().Get(ctx, string(rm.ID))
		if err != nil {
			t.Fatal(err)
		}
		if m.Status != gen.RunStatusDone {
			t.Fatalf("运行状态 %s，要 done（err=%v）", m.Status, r.Err())
		}
		evs, err := e.Store().Events().RunRange(ctx, string(rm.ID), 0, 1000)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[gen.RunEventKind]bool{}
		for _, ev := range evs {
			seen[ev.Kind] = true
		}
		for _, k := range []gen.RunEventKind{"run.created", "run.status"} {
			if !seen[k] {
				t.Fatalf("事件流里没有 %s", k)
			}
		}
	})

	t.Run("E01-T2 缺必需依赖", func(t *testing.T) {
		cases := map[string]func(*Deps){
			"Store":    func(d *Deps) { d.Store = nil },
			"Blobs":    func(d *Deps) { d.Blobs = nil },
			"Clock":    func(d *Deps) { d.Clock = nil },
			"Secrets":  func(d *Deps) { d.Secrets = nil },
			"Assets":   func(d *Deps) { d.Assets = nil },
			"Instance": func(d *Deps) { d.Instance = "" },
		}
		for name, mod := range cases {
			d := testDeps(t)
			mod(&d)
			e, err := New(d)
			if err == nil || e != nil {
				t.Fatalf("缺 %s 时 New 应返回错误", name)
			}
			if !strings.Contains(err.Error(), name) {
				t.Fatalf("缺 %s 的错误没写明缺哪一项：%v", name, err)
			}
		}
	})

	t.Run("E01-T4 关闭等在飞运行退出", func(t *testing.T) {
		ctx := t.Context()
		e := mustNew(t, testDeps(t))
		gid := "01JCG00000000000000000000002"[:26]
		now := gen.Timestamp{Time: time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)}
		doc := &gen.Graph{ID: gen.Ulid(gid), Branch: "main", SchemaVersion: "1.0", Root: gen.Subgraph{Nodes: []gen.Node{}, Edges: []gen.Edge{}}}
		meta := gen.GraphMeta{ID: gen.Ulid(gid), Stats: gen.GraphMetaStats{Layers: 1}, CreatedAt: now, UpdatedAt: now}
		if err := e.Store().Graphs().Create(ctx, meta, doc, tUser); err != nil {
			t.Fatal(err)
		}
		p := map[string]json.RawMessage{"shape": json.RawMessage(`"list"`)}
		pl, _ := json.Marshal(gen.PayloadAddNode{Scope: "root", Node: gen.Node{ID: gen.Ulid("01JCN00000000000000000000002"[:26]), Type: gen.NodeTypeJoin, Params: &p}})
		if _, err := e.Ops().Submit(ctx, op.Batch{GraphID: gid, Branch: "main", BaseVersion: 0, Actor: tUser,
			Ops: []gen.Op{{Kind: gen.OpAddNode, Payload: pl}}}); err != nil {
			t.Fatal(err)
		}
		g, _, err := e.Ops().Read(ctx, gid, "main", op.Head)
		if err != nil {
			t.Fatal(err)
		}
		rm, err := e.Runs().Start(ctx, run.StartRequest{GraphID: gid, Branch: "main", Version: g.Version(), By: tUser})
		if err != nil {
			t.Fatal(err)
		}
		r, ok := e.Runs().Get(string(rm.ID))
		if !ok {
			t.Fatal("活动运行表缺少该运行")
		}
		if err := e.Close(context.Background()); err != nil {
			t.Fatalf("Close 返回错误：%v", err)
		}
		select {
		case <-r.Done():
		default:
			t.Fatal("Close 返回时运行的调度循环还没退出")
		}
	})

	t.Run("E01-T4 两次组装互不影响", func(t *testing.T) {
		da := testDeps(t)
		da.Models.Demo = true
		a := mustNew(t, da)
		b := mustNew(t, testDeps(t))
		if a.Registry() == b.Registry() || a.Hub() == b.Hub() || a.Runs() == b.Runs() {
			t.Fatal("两次组装共用了部件")
		}
		// 一个是演示模式、一个不是，模型源和默认模型互不影响。
		if _, ok := a.Models().(fake.DemoSource); !ok {
			t.Fatalf("a（Demo=true）的 Models() 是 %T", a.Models())
		}
		if _, ok := b.Models().(*llm.Registry); !ok {
			t.Fatalf("b（Demo=false）的 Models() 是 %T", b.Models())
		}
		if _, ok := b.DefaultModel(); ok {
			t.Fatal("a 的演示模式影响了 b 的 DefaultModel")
		}
		if err := a.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
		if n := len(b.Registry().Snapshot().NodeDefs()); n != 13 {
			t.Fatalf("关闭 a 后 b 的注册表变了：%d", n)
		}
		if b.Runs() == nil || b.Ops() == nil {
			t.Fatal("关闭 a 影响了 b")
		}
	})

	t.Run("E01-T5 内置资产从 Assets 读", func(t *testing.T) {
		d := testDeps(t)
		d.Assets = fstest.MapFS{"builtin/nodedefs/坏.json": {Data: []byte("{")}}
		e, err := New(d)
		if err == nil || e != nil {
			t.Fatal("资产不全时 New 应返回错误且不返回 Engine")
		}
		if !strings.Contains(err.Error(), ".json") && !strings.Contains(err.Error(), "builtin/") {
			t.Fatalf("错误里没有文件名：%v", err)
		}
	})
}
