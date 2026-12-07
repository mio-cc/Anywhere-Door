package graph_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/op"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
	"github.com/mio-cc/anywhere-door/gen"
	"github.com/mio-cc/anywhere-door/internal/app"
	"github.com/mio-cc/anywhere-door/internal/app/graph"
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

func TestB0600T3(t *testing.T) {
	t.Run("B0600-T3 图服务错误出口", func(t *testing.T) {
		cases := []struct {
			name string
			in   error
			want error
			is   func(error) bool
		}{
			{"store.ErrNotFound", fmt.Errorf("x：%w", store.ErrNotFound), app.ErrNotFound, app.IsNotFound},
			{"op.ErrNotFound", fmt.Errorf("x：%w", op.ErrNotFound), app.ErrNotFound, app.IsNotFound},
			{"op.ErrConflict", &op.ConflictError{Head: 3}, app.ErrConflict, app.IsConflict},
			{"op.ErrInvalidGraph", &op.InvalidGraphError{}, app.ErrInvalidGraph, app.IsInvalidGraph},
		}
		for _, c := range cases {
			got := graph.Normalize(c.in)
			if !errors.Is(got, c.want) || !c.is(got) {
				t.Errorf("%s 没有归一为 %v：%v", c.name, c.want, got)
			}
			if !errors.Is(got, c.in) && !errors.Is(got, errors.Unwrap(c.in)) {
				t.Errorf("%s 归一后原错误不在链上：%v", c.name, got)
			}
		}
		other := errors.New("别的错误")
		if got := graph.Normalize(other); got != other || app.IsNotFound(got) || app.IsConflict(got) || app.IsInvalidGraph(got) {
			t.Errorf("其他错误应原样返回：%v", got)
		}
		if graph.Normalize(nil) != nil {
			t.Error("nil 应返回 nil")
		}

		// 经服务调用：不存在的图 → ErrNotFound；过期 base_version 改标题 → ErrConflict。
		a := openApp(t)
		ctx := t.Context()
		if _, err := a.Graphs().Get(ctx, "01JZZZZZZZZZZZZZZZZZZZZZZZ", "main", app.GraphHead); !app.IsNotFound(err) {
			t.Errorf("读不存在的图应是 ErrNotFound：%v", err)
		}
		if _, err := a.Graphs().Validate(ctx, "01JZZZZZZZZZZZZZZZZZZZZZZZ", ""); !app.IsNotFound(err) {
			t.Errorf("校验不存在的图应是 ErrNotFound：%v", err)
		}
		title := "甲"
		g, err := a.Graphs().Create(ctx, gen.GraphCreate{Title: &title})
		if err != nil {
			t.Fatal(err)
		}
		id := string(g.Graph.ID)
		if _, err := a.Graphs().PatchTitle(ctx, id, "", gen.GraphMetaUpdate{BaseVersion: 0, Title: "乙"}); err != nil {
			t.Fatalf("第一次改标题：%v", err)
		}
		if _, err := a.Graphs().PatchTitle(ctx, id, "", gen.GraphMetaUpdate{BaseVersion: 0, Title: "丙"}); !app.IsConflict(err) {
			t.Errorf("过期 base_version 改标题应是 ErrConflict：%v", err)
		}

		// 恢复路径：GraphService.Restore 调 GraphRepo.Restore；删后恢复可再列出，不存在归一为 ErrNotFound。
		if err := a.Graphs().Restore(ctx, "01JZZZZZZZZZZZZZZZZZZZZZZZ"); !app.IsNotFound(err) || !errors.Is(err, store.ErrNotFound) {
			t.Errorf("恢复不存在的图应是 ErrNotFound 且保留原错误：%v", err)
		}
		if err := a.Graphs().Delete(ctx, id, time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)); err != nil {
			t.Fatalf("软删除：%v", err)
		}
		listed := func() bool {
			p, err := a.Graphs().List(ctx, app.GraphListQuery{Limit: 50})
			if err != nil {
				t.Fatalf("列表：%v", err)
			}
			for _, m := range p.Items {
				if string(m.ID) == id {
					return true
				}
			}
			return false
		}
		if listed() {
			t.Fatal("软删除后列表里不应再有该图")
		}
		if err := a.Graphs().Restore(ctx, id); err != nil {
			t.Fatalf("恢复：%v", err)
		}
		if !listed() {
			t.Error("恢复后列表里应重新出现该图")
		}
		if got, err := a.Graphs().Get(ctx, id, "", app.GraphHead); err != nil || got.Graph.Title == nil || *got.Graph.Title != "乙" {
			t.Errorf("恢复后读取应保留原标题“乙”：%v", err)
		}
		if err := a.Graphs().Restore(ctx, id); err != nil {
			t.Errorf("未删除的图再恢复应返回 nil：%v", err)
		}
	})
}
