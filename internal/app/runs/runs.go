// Package runs 是运行接口的产品层服务（B.06.00 §4、§5 第 4 条 RunService，K429/K431）：API 不直接依赖 engine/run。
package runs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/mio-cc/anywhere-door/engine"
	"github.com/mio-cc/anywhere-door/engine/authz"
	"github.com/mio-cc/anywhere-door/engine/obs"
	"github.com/mio-cc/anywhere-door/engine/run"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/gen"
	"github.com/mio-cc/anywhere-door/internal/app/ops"
)

// 运行的具名错误。授权拒绝、请求不合法沿用 ops 的 ErrForbidden、ErrBadRequest（app 包统一转出）。
var (
	ErrRunNotFound    = errors.New("app: 运行不存在")       // 404 not_found
	ErrRunState       = errors.New("app: 运行状态不允许")     // 409 run_state
	ErrRunUnsupported = errors.New("app: 运行含暂不支持的节点")  // 422 run_unsupported
	ErrRunInvalid     = errors.New("app: 图校验不通过，不能运行") // 422 invalid_graph
)

const (
	mainBranch   = "main"
	cancelReason = "user"
	portContext  = "context"
)

// RunQuery 是运行列表的条件。
type RunQuery struct {
	GraphID, SessionID, Status, Cursor string
	Limit                              int
}

// NodeQuery 是节点快照的条件。
type NodeQuery struct {
	Scope, NodeID string
}

// Service 是运行服务（B.06.00 §4 RunService）。
type Service interface {
	Start(ctx context.Context, actor gen.Actor, req gen.RunStart) (gen.RunStarted, error)
	List(ctx context.Context, actor gen.Actor, query RunQuery) (gen.RunMetaPage, error)
	Get(ctx context.Context, actor gen.Actor, id string) (gen.RunView, error)
	Pause(ctx context.Context, actor gen.Actor, id string) (gen.RunMeta, error)
	Resume(ctx context.Context, actor gen.Actor, id string) (gen.RunMeta, error)
	Cancel(ctx context.Context, actor gen.Actor, id string) (gen.RunMeta, error)
	Nodes(ctx context.Context, actor gen.Actor, id string, query NodeQuery) (gen.NodeSnapshot, error)
	NodeDetail(ctx context.Context, actor gen.Actor, id, execKey string) (gen.NodeDetail, error)
}

// Options 是可选依赖；Authz 为 nil 时用内核的 Authz()。
type Options struct {
	Authz authz.Checker
}

type service struct {
	e   *engine.Engine
	az  authz.Checker
	ctl controller
}

// handle 是活动运行句柄里本包要用的部分。
type handle interface {
	Done() <-chan struct{}
}

// controller 是活动运行控制的包内接缝；缺省转调 Engine.Runs()，测试可替换。
type controller interface {
	Get(id string) (handle, bool)
	Pause(ctx context.Context, id string, by gen.Actor) error
	Resume(ctx context.Context, id string, by gen.Actor) error
	Cancel(ctx context.Context, id string, by gen.Actor, reason string) error
}

type engineCtl struct{ m *run.Manager }

func (c engineCtl) Get(id string) (handle, bool) {
	r, ok := c.m.Get(id)
	if !ok {
		return nil, false
	}
	return r, true
}

func (c engineCtl) Pause(ctx context.Context, id string, by gen.Actor) error {
	return c.m.Pause(ctx, id, by)
}

func (c engineCtl) Resume(ctx context.Context, id string, by gen.Actor) error {
	return c.m.Resume(ctx, id, by)
}

func (c engineCtl) Cancel(ctx context.Context, id string, by gen.Actor, reason string) error {
	return c.m.Cancel(ctx, id, by, reason)
}

// New 返回基于内核公开方法的运行服务。
func New(e *engine.Engine, o Options) Service {
	az := o.Authz
	if az == nil {
		az = e.Authz()
	}
	return &service{e: e, az: az, ctl: engineCtl{m: e.Runs()}}
}

// controlErr 归一控制调用的错误：调用方 ctx 的错误原样返回；取消原因不合法是 ErrBadRequest；
// 其余（运行已不在、控制器已关闭、运行已被取消）都是运行状态冲突 ErrRunState，保留原错误链。
func controlErr(ctx context.Context, err error) error {
	if cerr := ctx.Err(); cerr != nil && errors.Is(err, cerr) {
		return err
	}
	if errors.Is(err, run.ErrCancelReason) {
		return Normalize(err)
	}
	return fmt.Errorf("%w：%w", ErrRunState, err)
}

// Normalize 把 engine/run 的错误归一为具名错误，保留原错误链；其余原样。
func Normalize(err error) error {
	var ue *run.UnsupportedError
	var ve *run.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, run.ErrForbidden):
		return fmt.Errorf("%w：%w", ops.ErrForbidden, err)
	case errors.Is(err, run.ErrRunNotFound), errors.Is(err, store.ErrNotFound):
		return fmt.Errorf("%w：%w", ErrRunNotFound, err)
	case errors.As(err, &ue):
		return fmt.Errorf("%w：%w", ErrRunUnsupported, err)
	case errors.As(err, &ve):
		return fmt.Errorf("%w：%w", ErrRunInvalid, err)
	case errors.Is(err, run.ErrCancelReason), errors.Is(err, store.ErrBadCursor):
		return fmt.Errorf("%w：%w", ops.ErrBadRequest, err)
	}
	return err
}

func checkActor(a gen.Actor) error {
	if a.ID == "" || a.Kind == "" {
		return fmt.Errorf("%w：缺少 actor", ops.ErrBadRequest)
	}
	return nil
}

func checkID(id, what string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("%w：缺少%s", ops.ErrBadRequest, what)
	}
	return nil
}

func (s *service) allowed(ctx context.Context, a gen.Actor, act gen.Action, graphID string) bool {
	return s.az.Check(ctx, authz.Request{Actor: a, Action: act, Target: authz.Target{Graph: graphID}}).Effect == authz.EffectAllow
}

func (s *service) authorize(ctx context.Context, a gen.Actor, act gen.Action, graphID string) error {
	if !s.allowed(ctx, a, act, graphID) {
		return fmt.Errorf("%w：%s 未放行", ops.ErrForbidden, act)
	}
	return nil
}

// meta 读持久化 RunMeta 并按 act 判定。
func (s *service) meta(ctx context.Context, a gen.Actor, id string, act gen.Action) (gen.RunMeta, error) {
	if err := checkActor(a); err != nil {
		return gen.RunMeta{}, err
	}
	if err := checkID(id, "运行 ID"); err != nil {
		return gen.RunMeta{}, err
	}
	m, err := s.e.Store().Runs().Get(ctx, id)
	if err != nil {
		return gen.RunMeta{}, Normalize(fmt.Errorf("读运行 %s：%w", id, err))
	}
	if err := s.authorize(ctx, a, act, string(m.GraphID)); err != nil {
		return gen.RunMeta{}, err
	}
	return m, nil
}

func (s *service) Start(ctx context.Context, a gen.Actor, req gen.RunStart) (gen.RunStarted, error) {
	if err := checkActor(a); err != nil {
		return gen.RunStarted{}, err
	}
	if err := checkID(string(req.GraphID), "graph_id"); err != nil {
		return gen.RunStarted{}, err
	}
	// run.start 由产品层 checker 判定；拒绝时不调内核，不写 hx_runs / run.created。
	if err := s.authorize(ctx, a, gen.ActRunStart, string(req.GraphID)); err != nil {
		return gen.RunStarted{}, err
	}
	sr := run.StartRequest{GraphID: string(req.GraphID), Branch: mainBranch, By: a,
		Inputs: map[string]json.RawMessage{}, SessionID: req.SessionID}
	if req.Branch != nil && *req.Branch != "" {
		sr.Branch = string(*req.Branch)
	}
	if req.Version != nil {
		if *req.Version < 0 {
			return gen.RunStarted{}, fmt.Errorf("%w：version 不能为负", ops.ErrBadRequest)
		}
		sr.Version = *req.Version
	}
	if req.Inputs != nil {
		for k, v := range *req.Inputs {
			sr.Inputs[k] = v
		}
	}
	m, err := s.e.Runs().Start(ctx, sr)
	if err != nil {
		return gen.RunStarted{}, Normalize(err)
	}
	return gen.RunStarted{RunID: m.ID, GraphVersion: m.GraphVersion, Status: m.Status}, nil
}

func validStatus(st string) bool {
	switch gen.RunStatus(st) {
	case gen.RunStatusPending, gen.RunStatusRunning, gen.RunStatusPaused,
		gen.RunStatusDone, gen.RunStatusFailed, gen.RunStatusCancelled:
		return true
	}
	return false
}

func (s *service) List(ctx context.Context, a gen.Actor, q RunQuery) (gen.RunMetaPage, error) {
	if err := checkActor(a); err != nil {
		return gen.RunMetaPage{}, err
	}
	if q.Status != "" && !validStatus(q.Status) {
		return gen.RunMetaPage{}, fmt.Errorf("%w：status 不合法", ops.ErrBadRequest)
	}
	if q.Limit < 0 || q.Limit > store.MaxLimit {
		return gen.RunMetaPage{}, fmt.Errorf("%w：limit 超出范围", ops.ErrBadRequest)
	}
	p, err := s.e.Store().Runs().List(ctx, store.RunQuery{GraphID: q.GraphID, SessionID: q.SessionID,
		Status: gen.RunStatus(q.Status), Limit: q.Limit, Cursor: q.Cursor})
	if err != nil {
		return gen.RunMetaPage{}, Normalize(fmt.Errorf("列运行：%w", err))
	}
	out := gen.RunMetaPage{Items: []gen.RunMeta{}}
	for _, m := range p.Items {
		if s.allowed(ctx, a, gen.ActRunRead, string(m.GraphID)) {
			out.Items = append(out.Items, m)
		}
	}
	if p.NextCursor != "" {
		c := p.NextCursor
		out.NextCursor = &c
	}
	return out, nil
}

func (s *service) Get(ctx context.Context, a gen.Actor, id string) (gen.RunView, error) {
	m, err := s.meta(ctx, a, id, gen.ActRunRead)
	if err != nil {
		return gen.RunView{}, err
	}
	rows, err := s.rows(ctx, id)
	if err != nil {
		return gen.RunView{}, err
	}
	v := gen.RunView{Meta: m, CurrentPath: []gen.Loc{}}
	for _, r := range rows {
		if r.State == gen.NodeStateRunning || r.State == gen.NodeStateWaiting {
			v.CurrentPath = append(v.CurrentPath, r.Loc)
		}
	}
	return v, nil
}

// rows 取持久化的节点状态投影，按 exec_key 排序。
func (s *service) rows(ctx context.Context, id string) ([]gen.NodeStateRow, error) {
	rows, err := s.e.Store().Runs().NodeStates(ctx, id)
	if err != nil {
		return nil, Normalize(fmt.Errorf("读运行 %s 的节点投影：%w", id, err))
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].ExecKey < rows[j].ExecKey })
	return rows, nil
}

func terminal(st gen.RunStatus) bool {
	return st == gen.RunStatusDone || st == gen.RunStatusFailed || st == gen.RunStatusCancelled
}

// control 只控制本进程里仍有活动句柄的运行（§5 第 4 条）。
func (s *service) control(ctx context.Context, a gen.Actor, id string, act gen.Action, do func() error) (gen.RunMeta, error) {
	m, err := s.meta(ctx, a, id, act)
	if err != nil {
		return gen.RunMeta{}, err
	}
	if terminal(m.Status) {
		return gen.RunMeta{}, fmt.Errorf("%w：运行已是 %s", ErrRunState, m.Status)
	}
	h, ok := s.ctl.Get(id)
	if !ok {
		return gen.RunMeta{}, fmt.Errorf("%w：运行在本进程没有活动句柄", ErrRunState)
	}
	select {
	case <-h.Done():
		return gen.RunMeta{}, fmt.Errorf("%w：运行已退出", ErrRunState)
	default:
	}
	// Done 检查通过后运行仍可能结束（内核先关控制器再关 done），控制错误统一归一。
	if err := do(); err != nil {
		return gen.RunMeta{}, controlErr(ctx, err)
	}
	out, err := s.e.Store().Runs().Get(ctx, id)
	if err != nil {
		return gen.RunMeta{}, Normalize(fmt.Errorf("读运行 %s：%w", id, err))
	}
	return out, nil
}

func (s *service) Pause(ctx context.Context, a gen.Actor, id string) (gen.RunMeta, error) {
	return s.control(ctx, a, id, gen.ActRunPause, func() error { return s.ctl.Pause(ctx, id, a) })
}

func (s *service) Resume(ctx context.Context, a gen.Actor, id string) (gen.RunMeta, error) {
	return s.control(ctx, a, id, gen.ActRunPause, func() error { return s.ctl.Resume(ctx, id, a) })
}

func (s *service) Cancel(ctx context.Context, a gen.Actor, id string) (gen.RunMeta, error) {
	return s.control(ctx, a, id, gen.ActRunCancel, func() error { return s.ctl.Cancel(ctx, id, a, cancelReason) })
}

// inScope：scope 是 Loc.Path 的路径前缀，只匹配完整路径段。
func inScope(path, scope string) bool {
	scope = strings.TrimSuffix(scope, "/")
	if scope == "" {
		return true
	}
	return path == scope || strings.HasPrefix(path, scope+"/")
}

func (s *service) Nodes(ctx context.Context, a gen.Actor, id string, q NodeQuery) (gen.NodeSnapshot, error) {
	m, err := s.meta(ctx, a, id, gen.ActTraceRead)
	if err != nil {
		return gen.NodeSnapshot{}, err
	}
	rows, err := s.rows(ctx, id)
	if err != nil {
		return gen.NodeSnapshot{}, err
	}
	out := gen.NodeSnapshot{Seq: m.LastSeq, Items: []gen.NodeStateRow{}}
	for _, r := range rows {
		if q.NodeID != "" && string(r.NodeID) != q.NodeID {
			continue
		}
		if !inScope(r.Loc.Path, q.Scope) {
			continue
		}
		out.Items = append(out.Items, r)
	}
	return out, nil
}

// portName 取端口名：事件里的 port 是 JSON 字符串。
func portName(raw json.RawMessage) (string, error) {
	var p string
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", err
	}
	return p, nil
}

func decode[T any](ev gen.RunEvent) (T, error) {
	var v T
	if err := json.Unmarshal(ev.Data, &v); err != nil {
		return v, fmt.Errorf("解码运行 %s 的事件 seq=%d（%s）：%w", ev.RunID, ev.Seq, ev.Kind, err)
	}
	return v, nil
}

func (s *service) NodeDetail(ctx context.Context, a gen.Actor, id, execKey string) (gen.NodeDetail, error) {
	if err := checkID(execKey, "exec_key"); err != nil {
		return gen.NodeDetail{}, err
	}
	if _, err := s.meta(ctx, a, id, gen.ActTraceRead); err != nil {
		return gen.NodeDetail{}, err
	}
	rows, err := s.rows(ctx, id)
	if err != nil {
		return gen.NodeDetail{}, err
	}
	var row *gen.NodeStateRow
	for i := range rows {
		if rows[i].ExecKey == execKey {
			row = &rows[i]
			break
		}
	}
	if row == nil {
		return gen.NodeDetail{}, fmt.Errorf("%w：运行 %s 没有执行 %s", ErrRunNotFound, id, execKey)
	}
	d := gen.NodeDetail{ExecKey: row.ExecKey, NodeID: row.NodeID, Loc: row.Loc, State: row.State, Attempt: row.Attempt,
		Error: row.Error, StartedAt: row.StartedAt, EndedAt: row.EndedAt,
		Inputs: []gen.NodeDetailInputsItem{}, Outputs: []gen.NodeDetailOutputsItem{},
		LLMCalls: []gen.DataLlmCall{}, ToolCalls: []gen.DataToolCall{}}
	// cost_micros 只累加筛选后的 llm.call，不叠加投影费用（K432）。
	evs, err := s.e.Store().Events().RunByNode(ctx, id, string(row.NodeID), 0)
	if err != nil {
		return gen.NodeDetail{}, Normalize(fmt.Errorf("读运行 %s 节点 %s 的事件：%w", id, row.NodeID, err))
	}
	for _, ev := range evs {
		if string(ev.RunID) != id {
			continue
		}
		// 执行身份按 C.06.05-R5 规范执行键判定，显示 Path 不参与。
		if ev.Loc == nil || obs.ExecKey(*ev.Loc) != row.ExecKey {
			continue
		}
		switch ev.Kind {
		case gen.EvNodeInput:
			v, err := decode[gen.DataNodeInput](ev)
			if err != nil {
				return gen.NodeDetail{}, err
			}
			p, err := portName(v.Port)
			if err != nil {
				return gen.NodeDetail{}, fmt.Errorf("解码事件 seq=%d 的端口：%w", ev.Seq, err)
			}
			d.Inputs = append(d.Inputs, gen.NodeDetailInputsItem{Port: p, ValueRef: v.ValueRef})
			if p == portContext {
				r := v.ValueRef
				d.CtxRef = &r
			}
		case gen.EvNodeOutput:
			v, err := decode[gen.DataNodeOutput](ev)
			if err != nil {
				return gen.NodeDetail{}, err
			}
			p, err := portName(v.Port)
			if err != nil {
				return gen.NodeDetail{}, fmt.Errorf("解码事件 seq=%d 的端口：%w", ev.Seq, err)
			}
			d.Outputs = append(d.Outputs, gen.NodeDetailOutputsItem{Port: p, ValueRef: v.ValueRef, Partial: v.Partial})
		case gen.EvPromptRendered:
			v, err := decode[gen.DataPromptRendered](ev)
			if err != nil {
				return gen.NodeDetail{}, err
			}
			r := v.Ref
			d.PromptRef = &r
		case gen.EvLLMCall:
			v, err := decode[gen.DataLlmCall](ev)
			if err != nil {
				return gen.NodeDetail{}, err
			}
			d.LLMCalls = append(d.LLMCalls, v)
			d.CostMicros += v.CostMicros
		case gen.EvToolCall:
			v, err := decode[gen.DataToolCall](ev)
			if err != nil {
				return gen.NodeDetail{}, err
			}
			d.ToolCalls = append(d.ToolCalls, v)
		}
	}
	return d, nil
}
