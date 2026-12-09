package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/mio-cc/anywhere-door/engine"
	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/obs"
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

func sp(s string) *string { return &s }

func effs(k string, v gen.Effort) *map[string]gen.Effort {
	m := map[string]gen.Effort{k: v}
	return &m
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func dataKeys(t *testing.T, ev gen.SessionEvent) map[string]any {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal([]byte(mustJSON(t, ev.Data)), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// sessionEventSchema 从仓库 schema/ 编译冻结的会话事件 schema（只读本地文件，不联网）。
func sessionEventSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	const base = "https://anydoor.local/schema/" // 与仓库 schema 的 $id 一致
	paths, err := filepath.Glob("../../../schema/*.schema.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("找不到 schema：%v", err)
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		if err := c.AddResource(base+filepath.Base(p), doc); err != nil {
			t.Fatal(err)
		}
	}
	s, err := c.Compile(base + "session-event.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func validateEvent(t *testing.T, s *jsonschema.Schema, ev gen.SessionEvent) {
	t.Helper()
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader([]byte(mustJSON(t, ev))))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(inst); err != nil {
		t.Fatalf("事件不符合冻结 schema：%v\n%s", err, mustJSON(t, ev))
	}
}

func TestB0609(t *testing.T) {
	t.Run("B0609-T1 六字段更新与完整读取", func(t *testing.T) {
		ctx := t.Context()
		e, m, _ := setup(t)
		s, _ := m.Create(ctx, "甲")
		id := string(s.ID)
		g := gen.Ulid(mkGraph(t, e, "图"))
		if err := m.AttachGraph(ctx, id, string(g), false); err != nil {
			t.Fatal(err)
		}
		check := func(got *gen.Session, err error) *gen.Session {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			re, err := m.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if a, b := mustJSON(t, got), mustJSON(t, re); a != b {
				t.Fatalf("返回与重读不一致：\n%s\n%s", a, b)
			}
			return re
		}
		got := check(m.Update(ctx, id, SessionPatch{Title: sp("")}))
		if got.Title != "" || got.Pinned == nil || *got.Pinned {
			t.Fatalf("空标题：%+v", got)
		}
		pin, unpin := true, false
		if got = check(m.Update(ctx, id, SessionPatch{Pinned: &pin})); !*got.Pinned {
			t.Fatal("置顶未生效")
		}
		if got = check(m.Update(ctx, id, SessionPatch{Pinned: &unpin})); *got.Pinned {
			t.Fatal("pinned=false 是显式更新")
		}
		if got = check(m.Update(ctx, id, SessionPatch{ActiveGraphID: &g})); got.ActiveGraphID == nil || *got.ActiveGraphID != g {
			t.Fatalf("当前图：%+v", got.ActiveGraphID)
		}
		if got = check(m.Update(ctx, id, SessionPatch{OrchestratorModel: sp("p/m/x")})); got.OrchestratorModel == nil || *got.OrchestratorModel != "p/m/x" {
			t.Fatalf("模型：%+v", got.OrchestratorModel)
		}
		ef := map[string]gen.Effort{"a/b": gen.EffortHigh, "c/d/e": gen.EffortOff}
		check(m.Update(ctx, id, SessionPatch{OrchestratorEffort: &ef}))
		ef["a/b"] = gen.EffortLow // 调用方事后修改不影响持久化值
		if got, _ = m.Get(ctx, id); (*got.OrchestratorEffort)["a/b"] != "high" || len(*got.OrchestratorEffort) != 2 {
			t.Fatalf("effort 没有复制：%+v", *got.OrchestratorEffort)
		}
		got = check(m.Update(ctx, id, SessionPatch{OrchestratorEffort: effs("x/y", gen.EffortMax)}))
		if len(*got.OrchestratorEffort) != 1 || (*got.OrchestratorEffort)["x/y"] != "max" {
			t.Fatalf("effort 应整体替换：%+v", *got.OrchestratorEffort)
		}
		scope := "n1"
		check(m.Update(ctx, id, SessionPatch{LastLocation: &gen.SessionUpdateLastLocation{GraphID: &g, Scope: &scope}}))
		scope = "changed"
		if got, _ = m.Get(ctx, id); got.LastLocation == nil || *got.LastLocation.Scope != "n1" || *got.LastLocation.GraphID != g {
			t.Fatalf("位置没有复制：%+v", got.LastLocation)
		}
		got = check(m.Update(ctx, id, SessionPatch{LastLocation: &gen.SessionUpdateLastLocation{Scope: sp("root")}}))
		if got.LastLocation.GraphID != nil || *got.LastLocation.Scope != "root" {
			t.Fatalf("位置应整体替换：%+v", got.LastLocation)
		}
		got = check(m.Update(ctx, id, SessionPatch{Title: sp("组合"), Pinned: &pin, OrchestratorModel: sp("")}))
		if got.Title != "组合" || !*got.Pinned || got.OrchestratorModel != nil || got.ActiveGraphID == nil ||
			*got.ActiveGraphID != g || (*got.OrchestratorEffort)["x/y"] != "max" || *got.LastLocation.Scope != "root" {
			t.Fatalf("组合更新、空模型清除或 nil 不改不对：%s", mustJSON(t, got))
		}
		empty := map[string]gen.Effort{} // 非 nil 空表：清除全部旧条目
		got, err := m.Update(ctx, id, SessionPatch{OrchestratorEffort: &empty})
		if err != nil {
			t.Fatal(err)
		}
		if got.OrchestratorEffort == nil || len(*got.OrchestratorEffort) != 0 {
			t.Fatalf("空 effort 表返回应非 nil 且为空：%+v", got.OrchestratorEffort)
		}
		re, err := m.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if re.OrchestratorEffort == nil || len(*re.OrchestratorEffort) != 0 {
			t.Fatalf("空 effort 表重读应非 nil 且为空：%+v", re.OrchestratorEffort)
		}
	})

	t.Run("B0609-T2 图归属和模型引用校验", func(t *testing.T) {
		ctx := t.Context()
		e, m, _ := setup(t)
		s, _ := m.Create(ctx, "甲")
		id := string(s.ID)
		g := gen.Ulid(mkGraph(t, e, "图")) // 未挂上
		before, _ := m.Get(ctx, id)
		n0 := len(events(t, e, id))
		cases := []struct {
			name string
			p    SessionPatch
		}{
			{"空 patch", SessionPatch{}},
			{"未挂当前图", SessionPatch{Title: sp("不该写入"), ActiveGraphID: &g}},
			{"模型无斜线", SessionPatch{OrchestratorModel: sp("gpt")}},
			{"provider 为空", SessionPatch{OrchestratorModel: sp("/m")}},
			{"model 为空", SessionPatch{OrchestratorModel: sp("p/")}},
			{"effort 键无效", SessionPatch{OrchestratorEffort: effs("p", gen.EffortLow)}},
			{"effort 值无效", SessionPatch{Title: sp("不该写入"), OrchestratorEffort: effs("p/m", "turbo")}},
		}
		for _, c := range cases {
			if _, err := m.Update(ctx, id, c.p); !errors.Is(err, ErrInvalid) {
				t.Fatalf("%s：要 ErrInvalid，得到 %v", c.name, err)
			}
		}
		after, _ := m.Get(ctx, id)
		if mustJSON(t, before) != mustJSON(t, after) {
			t.Fatalf("被拒绝的 patch 改了会话：\n%s\n%s", mustJSON(t, before), mustJSON(t, after))
		}
		if n := len(events(t, e, id)); n != n0 {
			t.Fatalf("被拒绝的 patch 写了事件：%d → %d", n0, n)
		}
		got, err := m.Update(ctx, id, SessionPatch{OrchestratorModel: sp("p/a/b"), OrchestratorEffort: effs("p/a/b", gen.EffortXhigh)})
		if err != nil || *got.OrchestratorModel != "p/a/b" {
			t.Fatalf("model 部分可含斜线：%+v %v", got, err)
		}
	})

	t.Run("B0609-T3 事务事件与回滚", func(t *testing.T) {
		ctx := t.Context()
		e, m, fail := setup(t)
		s, _ := m.Create(ctx, "甲")
		id := string(s.ID)
		g := gen.Ulid(mkGraph(t, e, "图"))
		if err := m.AttachGraph(ctx, id, string(g), false); err != nil {
			t.Fatal(err)
		}
		sub := e.Hub().Subscribe(obs.StreamKey{Kind: obs.StreamSession, ID: id})
		defer sub.Close()
		n0 := len(events(t, e, id))
		pin := true
		all := SessionPatch{Title: sp("乙"), Pinned: &pin, ActiveGraphID: &g, OrchestratorModel: sp("p/m"),
			OrchestratorEffort: effs("p/m", gen.EffortHigh), LastLocation: &gen.SessionUpdateLastLocation{Scope: sp("root")}}

		before, _ := m.Get(ctx, id)
		*fail = true
		if _, err := m.Update(ctx, id, all); err == nil {
			t.Fatal("AppendSession 失败时 Update 应返回错误")
		}
		*fail = false
		if after, _ := m.Get(ctx, id); mustJSON(t, before) != mustJSON(t, after) {
			t.Fatalf("失败后六字段应整体回滚：%s", mustJSON(t, after))
		}
		if n := len(events(t, e, id)); n != n0 {
			t.Fatalf("失败时不应写事件：%d", n)
		}
		select {
		case ev := <-sub.C:
			t.Fatalf("失败时不应广播：%+v", ev)
		default:
		}

		if _, err := m.Update(ctx, id, all); err != nil {
			t.Fatal(err)
		}
		evs := events(t, e, id)
		if len(evs) != n0+1 || evs[len(evs)-1].Kind != gen.EvSessionUpdated {
			t.Fatalf("成功应只追加一条 session.updated：%d → %d", n0, len(evs))
		}
		select {
		case ev := <-sub.C:
			se, ok := ev.(gen.SessionEvent)
			if !ok || se.Seq != evs[len(evs)-1].Seq {
				t.Fatalf("广播的不是已提交的那条：%+v", ev)
			}
		default:
			t.Fatal("提交后应广播")
		}
		select {
		case ev := <-sub.C:
			t.Fatalf("只应广播一条：%+v", ev)
		default:
		}

		// 受控并发：同一起跑信号放行，不用 sleep 猜顺序。
		g2 := mkGraph(t, e, "乙图")
		start := make(chan struct{})
		errs := make([]error, 3)
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			<-start
			_, errs[0] = m.Update(ctx, id, SessionPatch{Title: sp("并发标题")})
		}()
		go func() { defer wg.Done(); <-start; errs[1] = m.AttachGraph(ctx, id, g2, false) }()
		go func() { defer wg.Done(); <-start; errs[2] = m.DetachGraph(ctx, id, string(g)) }()
		close(start)
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("并发第 %d 个失败：%v", i, err)
			}
		}
		got, _ := m.Get(ctx, id)
		if got.Title != "并发标题" || !slices.Contains(*got.GraphIDs, gen.Ulid(g2)) || slices.Contains(*got.GraphIDs, g) ||
			got.OrchestratorModel == nil || *got.OrchestratorModel != "p/m" {
			t.Fatalf("并发后丢了已提交的字段：%s", mustJSON(t, got))
		}
	})

	t.Run("B0609-T4 事件字段兼容", func(t *testing.T) {
		ctx := t.Context()
		e, m, _ := setup(t)
		sch := sessionEventSchema(t)
		s, _ := m.Create(ctx, "甲")
		id := string(s.ID)
		g := gen.Ulid(mkGraph(t, e, "图"))
		if err := m.AttachGraph(ctx, id, string(g), false); err != nil {
			t.Fatal(err)
		}
		last := func(p SessionPatch) gen.SessionEvent {
			t.Helper()
			n := len(events(t, e, id))
			if _, err := m.Update(ctx, id, p); err != nil {
				t.Fatal(err)
			}
			evs := events(t, e, id)
			if len(evs) != n+1 {
				t.Fatalf("一次 Update 应只追加一条事件：%d → %d", n, len(evs))
			}
			ev := evs[len(evs)-1]
			validateEvent(t, sch, ev)
			return ev
		}
		for _, p := range []SessionPatch{{OrchestratorModel: sp("p/m")}, {OrchestratorEffort: effs("p/m", gen.EffortLow)},
			{LastLocation: &gen.SessionUpdateLastLocation{Scope: sp("root")}}} {
			if d := dataKeys(t, last(p)); len(d) != 1 || d["updated_at"] == nil {
				t.Fatalf("单改 model/effort/位置应只发 {updated_at}：%+v", d)
			}
		}
		pin := false
		d := dataKeys(t, last(SessionPatch{Title: sp("乙"), Pinned: &pin, ActiveGraphID: &g, OrchestratorModel: sp("p/n"),
			LastLocation: &gen.SessionUpdateLastLocation{Scope: sp("root")}}))
		allowed := []string{"title", "pinned", "active_graph_id", "updated_at"}
		for k := range d {
			if !slices.Contains(allowed, k) {
				t.Fatalf("混合更新带了 schema 未定义的字段 %q：%+v", k, d)
			}
		}
		if len(d) != 4 {
			t.Fatalf("混合更新应带 title、pinned、active_graph_id、updated_at：%+v", d)
		}
	})
}
