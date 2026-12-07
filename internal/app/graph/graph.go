// Package graph 是产品层图服务（B.06.00 §4，K426/K427）：给 internal/api 用，接口层不依赖 engine 子包。
package graph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mio-cc/anywhere-door/engine"
	"github.com/mio-cc/anywhere-door/engine/op"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/gen"
)

// 具名错误出口（B0600-T3）：存储 / Op 的错误包一层，errors.Is 可判断，原错误仍在链上。
var (
	ErrNotFound     = errors.New("app: 图不存在")
	ErrConflict     = errors.New("app: 图版本冲突")
	ErrInvalidGraph = errors.New("app: 图校验不通过")
)

const (
	schemaVersion = "1.0" // graph.schema.json 的 schema_version const
	mainBranch    = "main"
)

// Head 表示读最新版本。
const Head = op.Head

// ListQuery 是列表条件（GraphQuery：updated_at 倒序，不含已删除）。
type ListQuery struct {
	Limit  int
	Cursor string
}

// Service 是图服务（B.06.00 §4 GraphService）。
type Service interface {
	List(ctx context.Context, q ListQuery) (gen.GraphMetaPage, error)
	Create(ctx context.Context, req gen.GraphCreate) (gen.GraphRead, error)
	Get(ctx context.Context, id, branch string, version int64) (gen.GraphRead, error)
	PatchTitle(ctx context.Context, id, branch string, req gen.GraphMetaUpdate) (gen.OpsApplied, error)
	Delete(ctx context.Context, id string, at time.Time) error
	Restore(ctx context.Context, id string) error
	Validate(ctx context.Context, id, branch string) (gen.GraphValidation, error)
}

// Options 注入时间和 ID。
type Options struct {
	Now   func() time.Time
	NewID func() string
}

type service struct {
	e *engine.Engine
	o Options
}

// New 返回基于内核公开方法的图服务。
func New(e *engine.Engine, o Options) Service { return &service{e: e, o: o} }

var user = gen.Actor{Kind: gen.ActorKindUser, ID: "local"}

// Normalize 把存储 / Op 的哨兵错误归一为本包的具名错误；其余原样。
func Normalize(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrNotFound), errors.Is(err, op.ErrNotFound), errors.Is(err, op.ErrRepoNotFound):
		return fmt.Errorf("%w：%w", ErrNotFound, err)
	case errors.Is(err, op.ErrConflict), errors.Is(err, store.ErrConflict), errors.Is(err, op.ErrRepoConflict):
		return fmt.Errorf("%w：%w", ErrConflict, err)
	case errors.Is(err, op.ErrInvalidGraph):
		return fmt.Errorf("%w：%w", ErrInvalidGraph, err)
	}
	return err
}

func branchOr(b string) string {
	if b == "" {
		return mainBranch
	}
	return b
}

func (s *service) List(ctx context.Context, q ListQuery) (gen.GraphMetaPage, error) {
	p, err := s.e.Store().Graphs().List(ctx, store.GraphQuery{Limit: q.Limit, Cursor: q.Cursor})
	if err != nil {
		return gen.GraphMetaPage{}, Normalize(err)
	}
	out := gen.GraphMetaPage{Items: p.Items}
	if out.Items == nil {
		out.Items = []gen.GraphMeta{}
	}
	if p.NextCursor != "" {
		c := p.NextCursor
		out.NextCursor = &c
	}
	return out, nil
}

func (s *service) Create(ctx context.Context, req gen.GraphCreate) (gen.GraphRead, error) {
	title := ""
	if req.Title != nil {
		title = *req.Title
	}
	now := gen.Timestamp{Time: s.o.Now().UTC()}
	id := gen.Ulid(s.o.NewID())
	meta := gen.GraphMeta{ID: id, Title: title, Stats: gen.GraphMetaStats{Layers: 1}, CreatedAt: now, UpdatedAt: now}
	doc := &gen.Graph{ID: id, SchemaVersion: schemaVersion, Version: 0, Branch: mainBranch, Title: &title,
		Root: gen.Subgraph{Nodes: []gen.Node{}, Edges: []gen.Edge{}}}
	if err := s.e.Store().Graphs().Create(ctx, meta, doc, user); err != nil {
		return gen.GraphRead{}, Normalize(err)
	}
	return s.Get(ctx, string(id), mainBranch, Head)
}

func (s *service) Get(ctx context.Context, id, branch string, version int64) (gen.GraphRead, error) {
	g, diags, err := s.e.Ops().Read(ctx, id, branchOr(branch), version)
	if err != nil {
		return gen.GraphRead{}, Normalize(err)
	}
	if diags == nil {
		diags = []gen.Diag{}
	}
	return gen.GraphRead{Graph: *g.Doc(), RegistryHash: s.e.Registry().Snapshot().Hash(), Diags: diags}, nil
}

func (s *service) PatchTitle(ctx context.Context, id, branch string, req gen.GraphMetaUpdate) (gen.OpsApplied, error) {
	raw, err := json.Marshal(gen.PayloadSetGraphTitle{To: req.Title})
	if err != nil {
		return gen.OpsApplied{}, err
	}
	res, err := s.e.Ops().Submit(ctx, op.Batch{GraphID: id, Branch: branchOr(branch), BaseVersion: req.BaseVersion,
		Actor: user, Ops: []gen.Op{{Kind: gen.OpSetGraphTitle, Payload: raw}}})
	if err != nil {
		return gen.OpsApplied{}, Normalize(err)
	}
	out := gen.OpsApplied{Version: res.Version, Rebased: res.Rebased, Diags: res.Diags,
		Applied: make([]gen.Ulid, len(res.Applied)), IDMap: map[string]gen.Ulid{}}
	for i, a := range res.Applied {
		out.Applied[i] = gen.Ulid(a)
	}
	for k, v := range res.IDMap {
		out.IDMap[k] = gen.Ulid(v)
	}
	if out.Diags == nil {
		out.Diags = []gen.Diag{}
	}
	return out, nil
}

func (s *service) Delete(ctx context.Context, id string, at time.Time) error {
	return Normalize(s.e.Store().Graphs().SoftDelete(ctx, id, at.UTC()))
}

// Restore 恢复软删除的图（K434）：调用 GraphRepo.Restore，不存在归一为 ErrNotFound。
func (s *service) Restore(ctx context.Context, id string) error {
	return Normalize(s.e.Store().Graphs().Restore(ctx, id))
}

func (s *service) Validate(ctx context.Context, id, branch string) (gen.GraphValidation, error) {
	g, diags, err := s.e.Ops().Read(ctx, id, branchOr(branch), Head)
	if err != nil {
		return gen.GraphValidation{}, Normalize(err)
	}
	if diags == nil {
		diags = []gen.Diag{}
	}
	return gen.GraphValidation{Version: g.Version(), Diags: diags}, nil
}
