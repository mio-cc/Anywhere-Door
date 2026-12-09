package session

import (
	"context"

	"github.com/mio-cc/anywhere-door/gen"
)

// ListQuery 是面向 API 的列表条件，不暴露存储类型（B.06.09 §4）。
type ListQuery struct {
	Q      string
	Limit  int
	Cursor string
}

// AppFacade 把 Sessions 收窄成七个 M1 方法；除 List 转换分页形状外全部转交（B.06.09 §4）。
type AppFacade struct {
	s Sessions
}

// NewAppFacade 包装底层会话服务。
func NewAppFacade(s Sessions) *AppFacade { return &AppFacade{s: s} }

func (f *AppFacade) Create(ctx context.Context, title string) (*gen.Session, error) {
	return f.s.Create(ctx, title)
}

func (f *AppFacade) Get(ctx context.Context, id string) (*gen.Session, error) {
	return f.s.Get(ctx, id)
}

// List 把 ListQuery 转成 SessionQuery，再把 store.Page 转成 gen.SessionPage（B.06.09 §6 第 8 条）。
func (f *AppFacade) List(ctx context.Context, q ListQuery) (gen.SessionPage, error) {
	p, err := f.s.List(ctx, SessionQuery{Q: q.Q, Limit: q.Limit, Cursor: q.Cursor})
	if err != nil {
		return gen.SessionPage{}, err
	}
	out := gen.SessionPage{Items: p.Items}
	if out.Items == nil {
		out.Items = []gen.Session{}
	}
	if p.NextCursor != "" {
		c := p.NextCursor
		out.NextCursor = &c
	}
	return out, nil
}

func (f *AppFacade) Update(ctx context.Context, id string, patch SessionPatch) (*gen.Session, error) {
	return f.s.Update(ctx, id, patch)
}

func (f *AppFacade) Delete(ctx context.Context, id string) error { return f.s.Delete(ctx, id) }

func (f *AppFacade) AttachGraph(ctx context.Context, id, graphID string, makeActive bool) error {
	return f.s.AttachGraph(ctx, id, graphID, makeActive)
}

func (f *AppFacade) DetachGraph(ctx context.Context, id, graphID string) error {
	return f.s.DetachGraph(ctx, id, graphID)
}
