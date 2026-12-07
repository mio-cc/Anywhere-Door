// Package ops 是产品层 Op 服务（B.06.00 §4 OpsService，K428/K429）：给 internal/api 用，接口层不依赖 engine/op。
package ops

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/mio-cc/anywhere-door/engine"
	"github.com/mio-cc/anywhere-door/engine/op"
	"github.com/mio-cc/anywhere-door/gen"
	"github.com/mio-cc/anywhere-door/internal/app/graph"
)

// 具名错误出口（B0600-T4）：Op 的授权 / 请求错误包一层，errors.Is 可判断，原错误仍在链上。
var (
	ErrNodeLocked = errors.New("app: 节点已锁定")
	ErrEstopped   = errors.New("app: 急停中")
	ErrForbidden  = errors.New("app: 没有权限")
	ErrBadRequest = errors.New("app: 请求不合法")
)

const (
	mainBranch  = "main"
	pageDefault = 100
	pageMax     = 500
)

// HistoryQuery 是操作历史的条件（K429：产品层结构，不用 gen.OpQuery）。
// Cursor 是上一页最后一条的版本号；Limit 为 0 时取默认 100。
type HistoryQuery struct {
	Branch, Actor, Cursor string
	SinceVersion, Limit   int64
}

// Service 是 Op 服务（B.06.00 §4 OpsService）；actor 由接口层按鉴权结果显式传入（K429）。
type Service interface {
	Submit(ctx context.Context, graphID string, actor gen.Actor, req gen.OpsRequest) (gen.OpsApplied, error)
	History(ctx context.Context, graphID string, actor gen.Actor, query HistoryQuery) (gen.OpRecordPage, error)
	Undo(ctx context.Context, graphID string, actor gen.Actor, req gen.UndoRequest) (gen.OpsApplied, error)
	Redo(ctx context.Context, graphID string, actor gen.Actor, req gen.UndoRequest) (gen.OpsApplied, error)
	RevertOp(ctx context.Context, graphID, opID string, actor gen.Actor, reason string) (gen.OpsApplied, error)
}

type service struct{ e *engine.Engine }

// New 返回基于内核公开方法的 Op 服务。
func New(e *engine.Engine) Service { return &service{e: e} }

// Normalize 把 Op 错误归一为具名错误：授权三类、请求不合法，以及图服务的不存在 / 冲突 / 校验不通过；其余原样。
func Normalize(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, op.ErrNodeLocked):
		return fmt.Errorf("%w：%w", ErrNodeLocked, err)
	case errors.Is(err, op.ErrEstopped):
		return fmt.Errorf("%w：%w", ErrEstopped, err)
	case errors.Is(err, op.ErrForbidden):
		return fmt.Errorf("%w：%w", ErrForbidden, err)
	case errors.Is(err, op.ErrBadRequest), errors.Is(err, op.ErrInvalid):
		return fmt.Errorf("%w：%w", ErrBadRequest, err)
	}
	return graph.Normalize(err)
}

// ConflictDetails 从 409 错误里取 GraphConflictDetails（head、missed_ops、conflicts），由产品层统一构造（K428）。
func ConflictDetails(err error) (gen.GraphConflictDetails, bool) {
	var ce *op.ConflictError
	if !errors.As(err, &ce) {
		return gen.GraphConflictDetails{}, false
	}
	d := gen.GraphConflictDetails{Head: ce.Head, MissedOps: ce.Missed,
		Conflicts: make([]gen.GraphConflictDetailsConflictsItem, 0, len(ce.Conflicts))}
	if d.MissedOps == nil {
		d.MissedOps = []gen.OpRecord{}
	}
	for _, c := range ce.Conflicts {
		d.Conflicts = append(d.Conflicts, gen.GraphConflictDetailsConflictsItem{OpID: gen.Ulid(c.OpID), Object: string(c.Object)})
	}
	return d, true
}

func branchOr(b string) string {
	if b == "" {
		return mainBranch
	}
	return b
}

func toApplied(r *op.Result) gen.OpsApplied {
	out := gen.OpsApplied{Version: r.Version, Rebased: r.Rebased, Diags: r.Diags,
		Applied: make([]gen.Ulid, len(r.Applied)), IDMap: map[string]gen.Ulid{}}
	for i, a := range r.Applied {
		out.Applied[i] = gen.Ulid(a)
	}
	for k, v := range r.IDMap {
		out.IDMap[k] = gen.Ulid(v)
	}
	if out.Diags == nil {
		out.Diags = []gen.Diag{}
	}
	return out
}

func (s *service) Submit(ctx context.Context, graphID string, actor gen.Actor, req gen.OpsRequest) (gen.OpsApplied, error) {
	b := op.Batch{GraphID: graphID, Branch: branchOr(string(req.Branch)), BaseVersion: req.BaseVersion, Actor: actor, Ops: req.Ops}
	if req.GroupID != nil {
		b.GroupID = string(*req.GroupID)
	}
	res, err := s.e.Ops().Submit(ctx, b)
	if err != nil {
		return gen.OpsApplied{}, Normalize(err)
	}
	return toApplied(res), nil
}

func (s *service) History(ctx context.Context, graphID string, _ gen.Actor, q HistoryQuery) (gen.OpRecordPage, error) {
	br := branchOr(q.Branch)
	if _, _, err := s.e.Ops().Read(ctx, graphID, br, op.Head); err != nil {
		return gen.OpRecordPage{}, Normalize(err)
	}
	if q.SinceVersion < 0 || q.Limit < 0 || q.Limit > pageMax {
		return gen.OpRecordPage{}, fmt.Errorf("%w：since_version、limit 超出范围", ErrBadRequest)
	}
	// Q62：actor 只接受 kind:id，按 kind 和 id 精确匹配，不比较 instance_id；只传 id 视为请求不合法。
	if q.Actor != "" {
		if k, id, ok := strings.Cut(q.Actor, ":"); !ok || k == "" || id == "" {
			return gen.OpRecordPage{}, fmt.Errorf("%w：actor 应写成 kind:id", ErrBadRequest)
		}
	}
	after := q.SinceVersion
	if q.Cursor != "" {
		n, err := strconv.ParseInt(q.Cursor, 10, 64)
		if err != nil || n < 0 {
			return gen.OpRecordPage{}, fmt.Errorf("%w：cursor 不合法", ErrBadRequest)
		}
		after = max(after, n)
	}
	limit := int(q.Limit)
	if limit == 0 {
		limit = pageDefault
	}
	recs, err := s.e.Store().Ops().Range(ctx, graphID, br, after, math.MaxInt64)
	if err != nil {
		return gen.OpRecordPage{}, Normalize(err)
	}
	page := gen.OpRecordPage{Items: []gen.OpRecord{}}
	for _, rec := range recs {
		if q.Actor != "" && string(rec.Op.Actor.Kind)+":"+rec.Op.Actor.ID != q.Actor {
			continue
		}
		if len(page.Items) == limit {
			c := strconv.FormatInt(page.Items[limit-1].Version, 10)
			page.NextCursor = &c
			break
		}
		page.Items = append(page.Items, rec)
	}
	return page, nil
}

// empty 是“没有可撤销 / 可重做”的成功结果：200 加空 applied，版本是当前 head（E.05.02 §7）。
func (s *service) empty(ctx context.Context, graphID, branch string) (gen.OpsApplied, error) {
	g, diags, err := s.e.Ops().Read(ctx, graphID, branch, op.Head)
	if err != nil {
		return gen.OpsApplied{}, Normalize(err)
	}
	if diags == nil {
		diags = []gen.Diag{}
	}
	return gen.OpsApplied{Version: g.Version(), Applied: []gen.Ulid{}, IDMap: map[string]gen.Ulid{}, Diags: diags}, nil
}

func (s *service) Undo(ctx context.Context, graphID string, actor gen.Actor, req gen.UndoRequest) (gen.OpsApplied, error) {
	br := branchOr(string(req.Branch))
	res, err := s.e.Ops().Undo(ctx, graphID, br, actor)
	if errors.Is(err, op.ErrNothingToUndo) {
		return s.empty(ctx, graphID, br)
	}
	if err != nil {
		return gen.OpsApplied{}, Normalize(err)
	}
	return toApplied(res), nil
}

func (s *service) Redo(ctx context.Context, graphID string, actor gen.Actor, req gen.UndoRequest) (gen.OpsApplied, error) {
	br := branchOr(string(req.Branch))
	res, err := s.e.Ops().Redo(ctx, graphID, br, actor)
	if errors.Is(err, op.ErrNothingToUndo) {
		return s.empty(ctx, graphID, br)
	}
	if err != nil {
		return gen.OpsApplied{}, Normalize(err)
	}
	return toApplied(res), nil
}

// RevertOp 撤回主分支上的一条 Op（M1 只有 main）。
func (s *service) RevertOp(ctx context.Context, graphID, opID string, actor gen.Actor, reason string) (gen.OpsApplied, error) {
	res, err := s.e.Ops().RevertOp(ctx, graphID, mainBranch, opID, actor, reason)
	if err != nil {
		return gen.OpsApplied{}, Normalize(err)
	}
	return toApplied(res), nil
}
