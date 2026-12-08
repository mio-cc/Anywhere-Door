package blob

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine/authz"
	eblob "github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
	"github.com/mio-cc/anywhere-door/gen"
)

var (
	userLocal = gen.Actor{Kind: gen.ActorKindUser, ID: "local"}
	t0        = time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
)

// fakeChecker 记录每次请求；deny 里的动作拒绝，err 非空时返回非放行效果。
type fakeChecker struct {
	mu   sync.Mutex
	reqs []authz.Request
	deny map[gen.Action]bool
}

func (f *fakeChecker) Check(_ context.Context, r authz.Request) authz.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, r)
	if f.deny[r.Action] {
		return authz.Result{Effect: authz.EffectDeny}
	}
	return authz.Result{Effect: authz.EffectAllow}
}

func (f *fakeChecker) saw(act gen.Action, graph string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.reqs {
		if r.Action == act && r.Target.Graph == graph {
			return true
		}
	}
	return false
}

// countingReader 记录 Get 调用次数，验证拒绝时不读取内容。
type countingReader struct {
	eblob.Store
	gets int
}

func (c *countingReader) Get(ctx context.Context, r eblob.Ref) (io.ReadCloser, eblob.Meta, error) {
	c.gets++
	return c.Store.Get(ctx, r)
}

type fixture struct {
	dir  string
	st   store.Store
	bs   *countingReader
	docs map[string]*gen.Graph
	az   *fakeChecker
	svc  *service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	raw, err := fsblob.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	st := memstore.New()
	t.Cleanup(func() { _ = st.Close() })
	f := &fixture{dir: dir, st: st, bs: &countingReader{Store: raw}, docs: map[string]*gen.Graph{}, az: &fakeChecker{deny: map[gen.Action]bool{}}}
	f.svc = newService(st, f.bs, func(_ context.Context, id string) (*gen.Graph, error) {
		if d, ok := f.docs[id]; ok {
			return d, nil
		}
		return nil, store.ErrNotFound
	}, f.az)
	return f
}

func (f *fixture) put(t *testing.T, mt, body string) gen.WsRef {
	t.Helper()
	r, err := f.bs.Put(t.Context(), strings.NewReader(body), mt)
	if err != nil {
		t.Fatal(err)
	}
	return gen.WsRef(r)
}

// graph 建一张图；title 非空时把它写进主分支文档（字符串值）。
func (f *fixture) graph(t *testing.T, id, title string) {
	t.Helper()
	ts := gen.Timestamp{Time: t0}
	doc := &gen.Graph{ID: gen.Ulid(id), Branch: "main", Version: 1, SchemaVersion: "1"}
	if title != "" {
		doc.Title = &title
	}
	meta := gen.GraphMeta{ID: gen.Ulid(id), Title: "g", CreatedAt: ts, UpdatedAt: ts, Version: 1}
	if err := f.st.Graphs().Create(t.Context(), meta, doc, userLocal); err != nil {
		t.Fatal(err)
	}
	f.docs[id] = doc
}

func (f *fixture) run(t *testing.T, id, graphID string, snap *gen.WsRef, evData string) {
	t.Helper()
	m := gen.RunMeta{ID: gen.Ulid(id), GraphID: gen.Ulid(graphID), Branch: "main", Kind: "run", Status: gen.RunStatus("done"),
		StartedBy: userLocal, CreatedAt: gen.Timestamp{Time: t0}, SnapshotRef: snap}
	if _, err := f.st.Runs().Create(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if evData != "" {
		ev := gen.RunEvent{RunID: gen.Ulid(id), Kind: gen.EvNodeOutput, Actor: userLocal, Ts: gen.Timestamp{Time: t0}, Data: json.RawMessage(evData)}
		if _, err := f.st.Events().AppendRun(t.Context(), id, []gen.RunEvent{ev}); err != nil {
			t.Fatal(err)
		}
	}
}

func read(t *testing.T, rc io.ReadCloser) string {
	t.Helper()
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const (
	g1 = "01JG0000000000000000000001"
	g2 = "01JG0000000000000000000002"
	r1 = "01JR0000000000000000000001"
	s1 = "01JS0000000000000000000001"
)

func TestB0606(t *testing.T) {
	t.Run("B0606-T1 图引用可见性", func(t *testing.T) {
		f := newFixture(t)
		in := f.put(t, "text/plain", "图里的内容")
		out := f.put(t, "text/plain", "图外的内容")
		f.graph(t, g1, string(in))
		rc, m, err := f.svc.Open(t.Context(), userLocal, in)
		if err != nil {
			t.Fatalf("可读图引用打不开：%v", err)
		}
		if got := read(t, rc); got != "图里的内容" || m.MediaType != "text/plain" {
			t.Fatalf("内容 %q 媒体类型 %q", got, m.MediaType)
		}
		if !f.az.saw(gen.ActGraphRead, g1) {
			t.Fatal("没有按 graph.read 检查所属图")
		}
		if _, _, err := f.svc.Open(t.Context(), userLocal, out); !errors.Is(err, ErrNotFound) {
			t.Fatalf("图外引用要 ErrNotFound，得到 %v", err)
		}
		f.az.deny[gen.ActGraphRead] = true
		if _, _, err := f.svc.Open(t.Context(), userLocal, in); !errors.Is(err, ErrNotFound) {
			t.Fatalf("不可读图引用要 ErrNotFound，得到 %v", err)
		}
	})

	t.Run("B0606-T2 运行引用授权", func(t *testing.T) {
		f := newFixture(t)
		f.graph(t, g1, "")
		snap := f.put(t, "application/json", `{"a":1}`)
		evRef := f.put(t, "text/plain", "事件输出")
		f.run(t, r1, g1, &snap, `{"output":{"ref":"`+string(evRef)+`"}}`)

		if _, _, err := f.svc.Open(t.Context(), userLocal, snap); err != nil {
			t.Fatalf("快照引用：%v", err)
		}
		if !f.az.saw(gen.ActRunRead, g1) {
			t.Fatal("快照引用没有按 run.read 检查所属图")
		}
		if _, _, err := f.svc.Open(t.Context(), userLocal, evRef); err != nil {
			t.Fatalf("事件引用：%v", err)
		}
		if !f.az.saw(gen.ActTraceRead, g1) {
			t.Fatal("事件引用没有按 trace.read 检查所属图")
		}

		f.az.deny[gen.ActRunRead] = true
		f.az.deny[gen.ActTraceRead] = true
		before := f.bs.gets
		for _, r := range []gen.WsRef{snap, evRef} {
			if _, _, err := f.svc.Open(t.Context(), userLocal, r); !errors.Is(err, ErrNotFound) {
				t.Fatalf("拒绝后要 ErrNotFound，得到 %v", err)
			}
		}
		if f.bs.gets != before {
			t.Fatal("拒绝时读取了 blob")
		}
	})

	t.Run("B0606-T3 会话引用范围", func(t *testing.T) {
		f := newFixture(t)
		mountRef := f.put(t, "text/plain", "挂图内容")
		f.graph(t, g1, string(mountRef))
		ids := []gen.Ulid{gen.Ulid(g1)}
		if _, err := f.st.Sessions().Create(t.Context(), gen.Session{ID: s1, Title: "s", GraphIDs: &ids}, t0); err != nil {
			t.Fatal(err)
		}
		evRef := f.put(t, "text/plain", "会话事件内容")
		sid := gen.Ulid(s1)
		title, err := json.Marshal(string(evRef))
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(gen.DataSessionUpdated{Title: title, UpdatedAt: gen.Timestamp{Time: t0}})
		if err != nil {
			t.Fatal(err)
		}
		ev := gen.SessionEvent{SessionID: sid, Kind: gen.EvSessionUpdated, Actor: userLocal, Ts: gen.Timestamp{Time: t0}, Data: data}
		if _, err := f.st.Events().AppendSession(t.Context(), s1, []gen.SessionEvent{ev}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.svc.Open(t.Context(), userLocal, mountRef); err != nil {
			t.Fatalf("挂图引用：%v", err)
		}
		rc, _, err := f.svc.Open(t.Context(), userLocal, evRef)
		if err != nil {
			t.Fatalf("会话事件引用：%v", err)
		}
		if read(t, rc) != "会话事件内容" || !f.az.saw(gen.ActTraceRead, g1) {
			t.Fatal("会话事件引用没有按挂图 trace.read 读取")
		}
		f.az.deny[gen.ActTraceRead] = true
		if _, _, err := f.svc.Open(t.Context(), userLocal, evRef); !errors.Is(err, ErrNotFound) {
			t.Fatalf("挂图 trace.read 拒绝后要 ErrNotFound，得到 %v", err)
		}
	})

	t.Run("B0606-T5 脱敏后元信息", func(t *testing.T) {
		f := newFixture(t)
		body := "api_key: sentinel-value-not-real\nok: 1\n"
		r := f.put(t, "text/yaml", body)
		f.graph(t, g1, string(r))
		rc, m, err := f.svc.Open(t.Context(), userLocal, r)
		if err != nil {
			t.Fatal(err)
		}
		got := read(t, rc)
		if int64(len(got)) != m.Size || m.MediaType != "text/yaml" {
			t.Fatalf("Size %d 实际 %d，媒体类型 %q", m.Size, len(got), m.MediaType)
		}
		if len(got) == len(body) || strings.Contains(got, "sentinel-value-not-real") {
			t.Fatalf("没有脱敏：%q", got)
		}
		raw, _, err := f.bs.Store.Get(t.Context(), eblob.Ref(r))
		if err != nil {
			t.Fatal(err)
		}
		if read(t, raw) != body {
			t.Fatal("底层 blob 被改动")
		}
	})

	t.Run("B0606-T6 错误归一", func(t *testing.T) {
		f := newFixture(t)
		if _, _, err := f.svc.Open(t.Context(), userLocal, "ws://sha256:XYZ"); !errors.Is(err, ErrBadRef) {
			t.Fatalf("坏引用要 ErrBadRef，得到 %v", err)
		}
		missing := gen.WsRef("ws://sha256:" + strings.Repeat("0", 64))
		_, _, errMissing := f.svc.Open(t.Context(), userLocal, missing)
		r := f.put(t, "text/plain", "x")
		f.graph(t, g1, string(r))
		f.az.deny[gen.ActGraphRead] = true
		_, _, errDenied := f.svc.Open(t.Context(), userLocal, r)
		if !errors.Is(errMissing, ErrNotFound) || !errors.Is(errDenied, ErrNotFound) || errMissing.Error() != errDenied.Error() {
			t.Fatalf("缺失与不可读要相同的 ErrNotFound：%v / %v", errMissing, errDenied)
		}
		delete(f.az.deny, gen.ActGraphRead)
		for _, a := range []gen.Actor{{Kind: gen.ActorKindModel, ID: "local"}, {Kind: gen.ActorKindUser, ID: "other"}, {}} {
			if _, _, err := f.svc.Open(t.Context(), a, r); !errors.Is(err, ErrNotFound) {
				t.Fatalf("无效 actor %+v 要 ErrNotFound，得到 %v", a, err)
			}
		}
		// 底层内容损坏（真实 fsblob）：返回 ErrCorrupt，不返回 reader 和原文。
		const orig = "SENTINEL_CORRUPT_ORIGINAL"
		bad := f.put(t, "text/plain", orig)
		f.graph(t, g2, string(bad))
		h := eblob.Ref(bad).Hash()
		p := filepath.Join(f.dir, h[:2], h[2:4], h)
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		b[0] ^= 1
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		rc, _, err := f.svc.Open(t.Context(), userLocal, bad)
		if !errors.Is(err, eblob.ErrCorrupt) || rc != nil {
			t.Fatalf("损坏内容要 ErrCorrupt 且不返回 reader，得到 %v / %v", rc, err)
		}
		if strings.Contains(err.Error(), orig) || strings.Contains(err.Error(), string(b)) {
			t.Fatalf("错误里带出了原文：%v", err)
		}
		// 存储扫描异常：读图出错时保留错误链、不读取内容。
		boom := errors.New("读图失败")
		f.svc.read = func(context.Context, string) (*gen.Graph, error) { return nil, boom }
		before := f.bs.gets
		if _, _, err := f.svc.Open(t.Context(), userLocal, r); !errors.Is(err, boom) || errors.Is(err, ErrNotFound) {
			t.Fatalf("存储异常要保留错误链，得到 %v", err)
		}
		if f.bs.gets != before {
			t.Fatal("存储异常时读取了内容")
		}
	})
}
