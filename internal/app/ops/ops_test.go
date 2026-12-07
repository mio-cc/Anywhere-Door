package ops_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/op"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
	"github.com/mio-cc/anywhere-door/gen"
	"github.com/mio-cc/anywhere-door/internal/app"
	"github.com/mio-cc/anywhere-door/internal/app/ops"
)

type noSecrets struct{}

func (noSecrets) Resolve(context.Context, string) (string, error) {
	return "", errors.New("测试不发请求")
}

func openApp(t *testing.T) *app.App {
	t.Helper()
	bs, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := memstore.New()
	t.Cleanup(func() { _ = st.Close() })
	a, err := app.Open(t.Context(), app.Options{Store: st, Blobs: bs,
		Clock: sched.NewVirtualClock(time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)), Secrets: noSecrets{}, Instance: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close(context.Background()) })
	return a
}

func TestB0600T4(t *testing.T) {
	t.Run("B0600-T4 Op 服务错误出口", func(t *testing.T) {
		cases := []struct {
			name string
			in   error
			want error
			is   func(error) bool
		}{
			{"node_locked", &op.DeniedError{Err: op.ErrNodeLocked, Node: "n1"}, app.ErrNodeLocked, app.IsNodeLocked},
			{"estopped", &op.DeniedError{Err: op.ErrEstopped}, app.ErrEstopped, app.IsEstopped},
			{"forbidden", &op.DeniedError{Err: op.ErrForbidden}, app.ErrForbidden, app.IsForbidden},
			{"bad_request", fmt.Errorf("x：%w", op.ErrBadRequest), app.ErrBadRequest, app.IsBadRequest},
			{"invalid", fmt.Errorf("x：%w", op.ErrInvalid), app.ErrBadRequest, app.IsBadRequest},
			{"conflict", &op.ConflictError{Head: 3}, app.ErrConflict, app.IsConflict},
		}
		for _, c := range cases {
			got := ops.Normalize(c.in)
			if !errors.Is(got, c.want) || !c.is(got) {
				t.Errorf("%s 没有归一为 %v：%v", c.name, c.want, got)
			}
			if !errors.Is(got, c.in) {
				t.Errorf("%s 归一后原错误不在链上：%v", c.name, got)
			}
		}
		other := errors.New("别的错误")
		if got := ops.Normalize(other); got != other || app.IsNodeLocked(got) || app.IsBadRequest(got) {
			t.Errorf("其他错误应原样返回：%v", got)
		}
		if ops.Normalize(nil) != nil {
			t.Error("nil 应返回 nil")
		}

		// 冲突详情由产品层构造。
		ce := &op.ConflictError{Head: 5, Conflicts: []op.Conflict{{OpID: "01JOP", Object: "node:a"}}}
		d, ok := app.ConflictDetails(ops.Normalize(ce))
		if !ok || d.Head != 5 || len(d.Conflicts) != 1 || d.Conflicts[0].Object != "node:a" || d.MissedOps == nil {
			t.Errorf("冲突详情不对：%+v %v", d, ok)
		}
		if _, ok := app.ConflictDetails(other); ok {
			t.Error("非冲突错误不应有详情")
		}

		// 无可撤销 / 可重做：成功空 applied，版本是 head。
		a := openApp(t)
		ctx := t.Context()
		g, err := a.Graphs().Create(ctx, gen.GraphCreate{})
		if err != nil {
			t.Fatal(err)
		}
		user := gen.Actor{Kind: gen.ActorKindUser, ID: "local"}
		for name, f := range map[string]func(context.Context, string, gen.Actor, gen.UndoRequest) (gen.OpsApplied, error){
			"undo": a.Ops().Undo, "redo": a.Ops().Redo} {
			res, err := f(ctx, string(g.Graph.ID), user, gen.UndoRequest{})
			if err != nil || res.Applied == nil || len(res.Applied) != 0 || res.Version != g.Graph.Version {
				t.Errorf("%s 无可撤销应成功空 applied：%+v %v", name, res, err)
			}
		}
		if _, err := a.Ops().Undo(ctx, "01JZZZZZZZZZZZZZZZZZZZZZZZ", user, gen.UndoRequest{}); !app.IsNotFound(err) {
			t.Errorf("不存在的图撤销应是 ErrNotFound：%v", err)
		}
		if _, err := a.Ops().History(ctx, string(g.Graph.ID), user, ops.HistoryQuery{Cursor: "x"}); !app.IsBadRequest(err) {
			t.Errorf("坏 cursor 应是 ErrBadRequest：%v", err)
		}
		// Q62：actor 只接受 kind:id，精确匹配。
		if _, err := a.Ops().History(ctx, string(g.Graph.ID), user, ops.HistoryQuery{Actor: "local"}); !app.IsBadRequest(err) {
			t.Errorf("只传 id 的 actor 应是 ErrBadRequest：%v", err)
		}
		sub, err := a.Ops().Submit(ctx, string(g.Graph.ID), user, gen.OpsRequest{BaseVersion: g.Graph.Version, Branch: "main",
			Ops: []gen.Op{{Kind: gen.OpSetGraphTitle, Payload: json.RawMessage(`{"to":"t"}`)}}})
		if err != nil {
			t.Fatalf("测试前提不成立：提交失败：%v", err)
		}
		if p, err := a.Ops().History(ctx, string(g.Graph.ID), user, ops.HistoryQuery{Actor: "user:local"}); err != nil || len(p.Items) != len(sub.Applied) {
			t.Errorf("user:local 应查到自己的 %d 条：%+v %v", len(sub.Applied), p.Items, err)
		}
		if p, err := a.Ops().History(ctx, string(g.Graph.ID), user, ops.HistoryQuery{Actor: "agent:local"}); err != nil || len(p.Items) != 0 {
			t.Errorf("agent:local 与 user:local 只有 id 相同，不应混入：%+v %v", p.Items, err)
		}
	})
}
