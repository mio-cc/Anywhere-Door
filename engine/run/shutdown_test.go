package run

import (
	"context"
	"errors"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine/authz"
	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
	"github.com/mio-cc/anywhere-door/gen"

	"encoding/json"
)

// gateStore 在第一次事务提交后通知 committed 并等 release，用来把 Start 卡在提交后、句柄登记前（E1608-T3）。
type gateStore struct {
	store.Store
	once      *sync.Once
	armed     bool
	committed chan struct{}
	release   chan struct{}
}

func (s gateStore) Tx(ctx context.Context, fn func(store.Store) error) error {
	err := s.Store.Tx(ctx, fn)
	if s.armed && err == nil {
		s.once.Do(func() {
			close(s.committed)
			<-s.release
		})
	}
	return err
}

// shutdownFix 和 newManagerFix 相同，但管理器生命周期 ctx 可取消（模拟 Engine.Close 先停派发），Store 可包装。
func shutdownFix(t *testing.T, ctx context.Context, run func(rc exec.RunCtx) (exec.Outputs, error), wrap func(store.Store) store.Store) (*Manager, store.Store) {
	t.Helper()
	reg := schema.NewRegistry(schema.Options{})
	if err := reg.LoadBuiltin(os.DirFS("../../schema")); err != nil {
		t.Fatal(err)
	}
	es := exec.NewRegistry()
	if err := es.Register(loopExec{run: run}); err != nil {
		t.Fatal(err)
	}
	p := map[string]json.RawMessage{"shape": json.RawMessage(`"list"`)}
	g, err := graph.FromDoc(&gen.Graph{ID: startGraphID, Version: 3, Branch: "main", SchemaVersion: "1.0",
		Root: gen.Subgraph{Nodes: []gen.Node{{ID: lineID(1), Type: gen.NodeTypeJoin, Params: &p}}, Edges: []gen.Edge{}}})
	if err != nil {
		t.Fatal(err)
	}
	bs, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := memstore.New()
	t.Cleanup(func() { _ = st.Close() })
	cfgStore := store.Store(st)
	if wrap != nil {
		cfgStore = wrap(st)
	}
	m, err := NewManager(ManagerConfig{Store: cfgStore, Blobs: bs, Registry: reg, Executors: es, Authz: authz.Fixed{}, Graphs: fakeReader{g: g},
		Clock: sched.NewVirtualClock(time.Unix(0, 0)), NewID: func() gen.Ulid { return startRunID }, Owner: "test", Lease: time.Minute, Context: ctx})
	if err != nil {
		t.Fatal(err)
	}
	return m, st
}

// assertRunning：Shutdown 先停派发，未完成的运行保持 running 供下次启动恢复（B.01 §4 第 2 条；Q76）。
func assertRunning(t *testing.T, st store.Store) {
	t.Helper()
	meta, err := st.Runs().Get(context.Background(), string(startRunID))
	if err != nil {
		t.Fatal(err)
	}
	if meta.Status != gen.RunStatusRunning {
		t.Fatalf("关闭后未完成的运行应保持 running 供恢复，得到 %s", meta.Status)
	}
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestShutdown(t *testing.T) {
	t.Run("E1608-T1 Shutdown 等待在飞运行", func(t *testing.T) {
		life, stopDispatch := context.WithCancel(t.Context())
		defer stopDispatch()
		started := make(chan struct{}, 1)
		m, st := shutdownFix(t, life, blockingRun(started), nil)
		r := startRun(t, m)
		<-started
		expired, cancel := context.WithCancel(t.Context())
		cancel()
		if err := m.Shutdown(expired); !errors.Is(err, context.Canceled) {
			t.Fatalf("运行未退出时 ctx 已到期应原样返回 ctx 错误，得到 %v", err)
		}
		if isClosed(r.Done()) {
			t.Fatal("阻塞执行器仍在运行，Done 不应已关闭")
		}
		stopDispatch() // 与 Engine.Close 相同：先取消派发，再 Shutdown
		if err := m.Shutdown(t.Context()); err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
		if !isClosed(r.Done()) {
			t.Fatal("Shutdown 返回时句柄应已 Done")
		}
		assertRunning(t, st)
	})

	t.Run("E1608-T2 Shutdown 拒绝新 Start", func(t *testing.T) {
		m, st := shutdownFix(t, t.Context(), okRun, nil)
		if err := m.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Start(t.Context(), startReq()); !errors.Is(err, ErrShuttingDown) {
			t.Fatalf("关闭后 Start 应返回运行状态错误 ErrShuttingDown，得到 %v", err)
		}
		if _, ok := m.Get(string(startRunID)); ok {
			t.Fatal("关闭后不应登记新句柄")
		}
		if _, err := st.Runs().Get(context.Background(), string(startRunID)); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("关闭后不应产生运行元数据：%v", err)
		}
		es, err := st.Events().RunRange(context.Background(), string(startRunID), 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range es {
			if ev.Kind == gen.EvRunCreated {
				t.Fatal("关闭后不应写 run.created")
			}
		}
		if len(es) != 0 {
			t.Fatalf("关闭后不应写任何运行事件，得到 %d 条", len(es))
		}
	})

	t.Run("E1608-T3 Start 与 Shutdown 并发", func(t *testing.T) {
		life, stopDispatch := context.WithCancel(t.Context())
		defer stopDispatch()
		gate := gateStore{once: &sync.Once{}, armed: true, committed: make(chan struct{}), release: make(chan struct{})}
		m, st := shutdownFix(t, life, blockingRun(make(chan struct{}, 1)), func(s store.Store) store.Store { gate.Store = s; return gate })
		startDone := make(chan error, 1)
		go func() { _, err := m.Start(t.Context(), startReq()); startDone <- err }()
		<-gate.committed // Start 已提交启动事务，尚未登记句柄
		if _, ok := m.Get(string(startRunID)); ok {
			t.Fatal("事务提交后、登记前不应已有句柄")
		}
		shutDone := make(chan error, 1)
		go func() { shutDone <- m.Shutdown(t.Context()) }()
		for { // 等 Shutdown 置 closing 并在在途计数上等待；只观察锁内状态，不计时
			m.mu.Lock()
			waiting := m.closing && m.idle != nil
			m.mu.Unlock()
			if waiting {
				break
			}
			runtime.Gosched()
		}
		if isClosed(func() chan struct{} {
			c := make(chan struct{})
			select {
			case err := <-shutDone:
				shutDone <- err
				close(c)
			default:
			}
			return c
		}()) {
			t.Fatal("在途 Start 未登记时 Shutdown 不应返回")
		}
		stopDispatch()
		close(gate.release)
		if err := <-startDone; err != nil {
			t.Fatalf("在途 Start 应正常完成：%v", err)
		}
		if err := <-shutDone; err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
		r, ok := m.Get(string(startRunID))
		if !ok {
			t.Fatal("在途 Start 的句柄应已登记")
		}
		if !isClosed(r.Done()) {
			t.Fatal("Shutdown 返回时在途 Start 的句柄应已 Done")
		}
		assertRunning(t, st)
	})
}
