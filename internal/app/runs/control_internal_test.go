package runs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine"
	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/run"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
	"github.com/mio-cc/anywhere-door/gen"
	"github.com/mio-cc/anywhere-door/internal/app/assets"
	"github.com/mio-cc/anywhere-door/internal/app/ops"
)

type noSecretsInt struct{}

func (noSecretsInt) Resolve(context.Context, string) (string, error) {
	return "", errors.New("测试不发请求")
}

type openHandle struct{ ch chan struct{} }

func (h openHandle) Done() <-chan struct{} { return h.ch }

// raceCtl 模拟竞态：Get 返回尚未 Done 的句柄，随后的控制调用返回 err。
type raceCtl struct{ err error }

func (c raceCtl) Get(string) (handle, bool)                       { return openHandle{ch: make(chan struct{})}, true }
func (c raceCtl) Pause(context.Context, string, gen.Actor) error  { return c.err }
func (c raceCtl) Resume(context.Context, string, gen.Actor) error { return c.err }
func (c raceCtl) Cancel(context.Context, string, gen.Actor, string) error {
	return c.err
}

func TestB0600T5ControlRace(t *testing.T) {
	t.Run("B0600-T5 控制竞态：Done 检查后运行结束", func(t *testing.T) {
		bs, err := fsblob.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		st := memstore.New()
		t.Cleanup(func() { _ = st.Close() })
		t0 := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
		e, err := engine.New(engine.Deps{Store: st, Blobs: bs, Clock: sched.NewVirtualClock(t0), Secrets: noSecretsInt{},
			Assets: assets.FS, Instance: "test"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.Close(context.Background()) })
		user := gen.Actor{Kind: gen.ActorKindUser, ID: "local"}
		id := gen.Ulid("01JZ0000000000000000000901")
		if _, err := st.Runs().Create(t.Context(), gen.RunMeta{ID: id, GraphID: "01JZ0000000000000000000902", Branch: "main",
			GraphVersion: 1, CreatedAt: gen.Timestamp{Time: t0}, StartedBy: user, Status: gen.RunStatusRunning, Kind: "run"}); err != nil {
			t.Fatal(err)
		}

		closed := errors.New("运行控制已关闭")
		svc := New(e, Options{}).(*service)
		svc.ctl = raceCtl{err: closed}
		for name, f := range map[string]func(context.Context, gen.Actor, string) (gen.RunMeta, error){
			"pause": svc.Pause, "resume": svc.Resume, "cancel": svc.Cancel} {
			_, err := f(t.Context(), user, string(id))
			if !errors.Is(err, ErrRunState) || !errors.Is(err, closed) {
				t.Errorf("%s：控制器已关闭应归一为 ErrRunState 并保留原错误：%v", name, err)
			}
		}

		svc.ctl = raceCtl{err: run.ErrRunNotFound}
		if _, err := svc.Pause(t.Context(), user, string(id)); !errors.Is(err, ErrRunState) || !errors.Is(err, run.ErrRunNotFound) {
			t.Errorf("句柄已摘除应是 ErrRunState：%v", err)
		}

		svc.ctl = raceCtl{err: run.ErrCancelReason}
		if _, err := svc.Cancel(t.Context(), user, string(id)); !errors.Is(err, ops.ErrBadRequest) {
			t.Errorf("取消原因不合法应是 ErrBadRequest：%v", err)
		}

		ctx, cancel := context.WithCancel(t.Context())
		svc.ctl = raceCtl{err: context.Canceled}
		cancel()
		// meta 会先读 store；ctx 已取消时 memstore 读可能直接失败，两种出口都必须不是 ErrRunState。
		if _, err := svc.Pause(ctx, user, string(id)); errors.Is(err, ErrRunState) || !errors.Is(err, context.Canceled) {
			t.Errorf("调用方 ctx 取消应原样返回：%v", err)
		}
	})
}
