package session

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/mio-cc/anywhere-door/engine"
	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
	"github.com/mio-cc/anywhere-door/gen"
)

type fakeSecrets struct{}

func (fakeSecrets) Resolve(context.Context, string) (string, error) {
	return "", errors.New("不发请求")
}

// failStore 让事务里的 AppendSession 失败，用来验证回调失败时修改和事件都不写入。
type failStore struct {
	store.Store
	fail *bool
}

func (f failStore) Events() store.EventRepo { return failEvents{f.Store.Events(), f.fail} }
func (f failStore) Tx(ctx context.Context, fn func(store.Store) error) error {
	return f.Store.Tx(ctx, func(s store.Store) error { return fn(failStore{s, f.fail}) })
}

type failEvents struct {
	store.EventRepo
	fail *bool
}

func (f failEvents) AppendSession(ctx context.Context, id string, evs []gen.SessionEvent) (int64, error) {
	if *f.fail {
		return 0, errors.New("注入的失败")
	}
	return f.EventRepo.AppendSession(ctx, id, evs)
}

var t0 = time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)

func setup(t *testing.T) (*engine.Engine, Sessions, *bool) {
	t.Helper()
	bs, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ms := memstore.New()
	t.Cleanup(func() { _ = ms.Close() })
	fail := new(bool)
	e, err := engine.New(engine.Deps{Store: failStore{ms, fail}, Blobs: bs, Clock: sched.NewVirtualClock(t0),
		Secrets: fakeSecrets{}, Assets: os.DirFS("../../../schema"), Instance: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	return e, New(e, Options{Now: func() time.Time { return t0 }, NewID: func() string { return ulid.Make().String() }}), fail
}

func mkGraph(t *testing.T, e *engine.Engine, title string) string {
	t.Helper()
	id := ulid.Make().String()
	now := gen.Timestamp{Time: t0}
	doc := &gen.Graph{ID: gen.Ulid(id), Branch: "main", SchemaVersion: "1.0", Root: gen.Subgraph{Nodes: []gen.Node{}, Edges: []gen.Edge{}}}
	meta := gen.GraphMeta{ID: gen.Ulid(id), Title: title, Stats: gen.GraphMetaStats{Layers: 1}, CreatedAt: now, UpdatedAt: now}
	if err := e.Store().Graphs().Create(t.Context(), meta, doc, gen.Actor{Kind: gen.ActorKindUser, ID: "local"}); err != nil {
		t.Fatal(err)
	}
	return id
}

func events(t *testing.T, e *engine.Engine, id string) []gen.SessionEvent {
	t.Helper()
	evs, err := e.Store().Events().SessionRange(t.Context(), id, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	return evs
}

func TestB0601(t *testing.T) {
	t.Run("B0601-T1 增删改", func(t *testing.T) {
		ctx := t.Context()
		e, m, _ := setup(t)
		s, err := m.Create(ctx, "调研")
		if err != nil {
			t.Fatal(err)
		}
		id := string(s.ID)
		if got, err := m.Get(ctx, id); err != nil || got.Title != "调研" {
			t.Fatalf("读取：%+v %v", got, err)
		}
		if p, err := m.List(ctx, SessionQuery{}); err != nil || len(p.Items) != 1 {
			t.Fatalf("列表：%+v %v", p, err)
		}
		title, pin := "新标题", true
		if got, err := m.Update(ctx, id, SessionPatch{Title: &title, Pinned: &pin}); err != nil || got.Title != title || got.Pinned == nil || !*got.Pinned {
			t.Fatalf("改标题和置顶：%+v %v", got, err)
		}
		g1, g2 := mkGraph(t, e, "甲"), mkGraph(t, e, "乙")
		if err := m.AttachGraph(ctx, id, g1, true); err != nil {
			t.Fatal(err)
		}
		if err := m.AttachGraph(ctx, id, g2, false); err != nil {
			t.Fatal(err)
		}
		got, _ := m.Get(ctx, id)
		if got.GraphIDs == nil || len(*got.GraphIDs) != 2 || got.ActiveGraphID == nil || string(*got.ActiveGraphID) != g1 {
			t.Fatalf("挂图后：%+v", got)
		}
		if err := m.AttachGraph(ctx, id, g2, true); err != nil { // 切换当前图
			t.Fatal(err)
		}
		if got, _ = m.Get(ctx, id); got.ActiveGraphID == nil || string(*got.ActiveGraphID) != g2 {
			t.Fatalf("切换当前图后：%+v", got.ActiveGraphID)
		}
		if err := m.DetachGraph(ctx, id, g2); err != nil {
			t.Fatal(err)
		}
		if got, _ = m.Get(ctx, id); got.ActiveGraphID != nil || len(*got.GraphIDs) != 1 {
			t.Fatalf("取下当前图后当前图应为空：%+v", got)
		}
		if _, err := m.Get(ctx, ulid.Make().String()); !errors.Is(err, ErrNotFound) {
			t.Fatalf("不存在的会话应返回 ErrNotFound：%v", err)
		}
	})

	t.Run("B0601-T2 事件", func(t *testing.T) {
		ctx := t.Context()
		e, m, fail := setup(t)
		s, _ := m.Create(ctx, "甲")
		id := string(s.ID)
		if n := len(events(t, e, id)); n != 0 {
			t.Fatalf("新建会话不写会话流（C.06.04-R1），得到 %d 条", n)
		}
		g := mkGraph(t, e, "图")
		title := "乙"
		if _, err := m.Update(ctx, id, SessionPatch{Title: &title}); err != nil {
			t.Fatal(err)
		}
		if err := m.AttachGraph(ctx, id, g, true); err != nil {
			t.Fatal(err)
		}
		if err := m.DetachGraph(ctx, id, g); err != nil {
			t.Fatal(err)
		}
		want := []gen.SessionEventKind{gen.EvSessionUpdated, gen.EvSessionGraphAttached, gen.EvSessionUpdated,
			gen.EvSessionGraphDetached, gen.EvSessionUpdated}
		evs := events(t, e, id)
		if len(evs) != len(want) {
			t.Fatalf("事件 %d 条，要 %d 条：%+v", len(evs), len(want), evs)
		}
		for i, ev := range evs {
			if ev.Kind != want[i] || ev.Seq != int64(i+1) {
				t.Fatalf("第 %d 条：kind=%s seq=%d，要 %s seq=%d", i+1, ev.Kind, ev.Seq, want[i], i+1)
			}
		}
		// Q64①：清空当前图靠 graph_detached 表达；随后的 session.updated 不带 active_graph_id。
		var det map[string]any
		if b, err := json.Marshal(evs[3].Data); err != nil || json.Unmarshal(b, &det) != nil || det["graph_id"] != g {
			t.Fatalf("graph_detached 的 graph_id 应是 %s：%+v %v", g, det, err)
		}
		var upd map[string]any
		if b, err := json.Marshal(evs[4].Data); err != nil || json.Unmarshal(b, &upd) != nil {
			t.Fatalf("解析 session.updated 失败：%v", err)
		}
		if _, has := upd["active_graph_id"]; has {
			t.Fatalf("detach 后的 session.updated 不应带 active_graph_id：%+v", upd)
		}

		// 回调失败：修改和事件都不写入。
		*fail = true
		bad := "不该写入"
		if _, err := m.Update(ctx, id, SessionPatch{Title: &bad}); err == nil {
			t.Fatal("事件写入失败时 Update 应返回错误")
		}
		if err := m.AttachGraph(ctx, id, g, true); err == nil {
			t.Fatal("事件写入失败时 AttachGraph 应返回错误")
		}
		*fail = false
		got, _ := m.Get(ctx, id)
		if got.Title != "乙" || got.ActiveGraphID != nil || len(*got.GraphIDs) != 0 {
			t.Fatalf("失败的修改被写入了：%+v", got)
		}
		if n := len(events(t, e, id)); n != len(want) {
			t.Fatalf("失败时不应写事件：%d 条", n)
		}
	})

	t.Run("B0601-T4 软删除", func(t *testing.T) {
		ctx := t.Context()
		e, m, _ := setup(t)
		s, _ := m.Create(ctx, "甲")
		id := string(s.ID)
		g := mkGraph(t, e, "图")
		if err := m.AttachGraph(ctx, id, g, true); err != nil {
			t.Fatal(err)
		}
		if err := m.Delete(ctx, id); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Get(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("删除后应读不到：%v", err)
		}
		if p, _ := m.List(ctx, SessionQuery{}); len(p.Items) != 0 {
			t.Fatalf("删除后列表里还有：%+v", p.Items)
		}
		if _, err := e.Store().Graphs().Meta(ctx, g); err != nil {
			t.Fatalf("删除会话不应删图：%v", err)
		}
	})
}
