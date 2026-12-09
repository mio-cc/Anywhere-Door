// Package session 是会话管理（B.06.01、B.06.09）：增删改查、挂图、当前图和会话事件。消息和自动标题在 M4。
package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mio-cc/anywhere-door/engine"
	"github.com/mio-cc/anywhere-door/engine/obs"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/gen"
)

// ErrNotFound：会话不存在（B.06.01 §7）；保留为兼容链。
var ErrNotFound = store.ErrNotFound

// ErrSessionNotFound：会话不存在的具名错误（B.06.09 §8）；与 ErrNotFound 同时包装。
var ErrSessionNotFound = errors.New("session: 会话不存在")

// ErrInvalid：patch 不合法（空 patch、当前图未挂载、模型引用或 effort 无效，B.06.09 §8）。
var ErrInvalid = errors.New("session: 参数无效")

// errM4 是消息接口的占位错误：消息存储随 M4 交付（P.09 K403）。
var errM4 = errors.New("session: 消息接口在 M4 实现")

// SessionQuery 是列表条件。
type SessionQuery = store.SessionQuery

// SessionPatch 是可改的会话字段，与 gen.SessionUpdate 一一对应；nil 表示不改（B.06.09 §4）。
type SessionPatch struct {
	Title              *string
	Pinned             *bool
	ActiveGraphID      *gen.Ulid
	OrchestratorModel  *string
	OrchestratorEffort *map[string]gen.Effort
	LastLocation       *gen.SessionUpdateLastLocation
}

// MessageQuery 是消息列表条件（M4）。
type MessageQuery struct {
	Limit  int
	Cursor string
}

// Sessions 是会话管理的接口（B.06.01 §4）。
type Sessions interface {
	Create(ctx context.Context, title string) (*gen.Session, error)
	Get(ctx context.Context, id string) (*gen.Session, error)
	List(ctx context.Context, q SessionQuery) (store.Page[gen.Session], error)
	Update(ctx context.Context, id string, patch SessionPatch) (*gen.Session, error)
	Delete(ctx context.Context, id string) error
	AttachGraph(ctx context.Context, id, graphID string, makeActive bool) error
	DetachGraph(ctx context.Context, id, graphID string) error
	Messages(ctx context.Context, id string, q MessageQuery) (store.Page[gen.Message], error)
	AppendUserMessage(ctx context.Context, id string, content string, sel *gen.Selection) (*gen.Message, error)
	AppendSystemMessage(ctx context.Context, id string, blocks []gen.MessageBlock) (*gen.Message, error)
}

// Options 注入时间和 ID（存储不读时钟、不生成 ID，E.07-R5）。
type Options struct {
	Now   func() time.Time
	NewID func() string
}

type manager struct {
	e *engine.Engine
	o Options
}

// New 返回基于内核公开方法的会话管理（B.06-R1）。
func New(e *engine.Engine, o Options) Sessions {
	return &manager{e: e, o: o}
}

var user = gen.Actor{Kind: gen.ActorKindUser, ID: "local"}

func (m *manager) now() gen.Timestamp { return gen.Timestamp{Time: m.o.Now().UTC()} }

// load 读目标会话；缺失时同时包装 ErrSessionNotFound 与 store.ErrNotFound（B.06.09 §8）。
func load(ctx context.Context, st store.Store, id string) (gen.Session, error) {
	s, err := st.Sessions().Get(ctx, id)
	if err != nil && errors.Is(err, store.ErrNotFound) {
		return s, fmt.Errorf("%w: %w", ErrSessionNotFound, err)
	}
	return s, err
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// validRef：按第一个 / 拆成非空 provider 和非空 model，model 可含 /（B.04.15 Model.ref）。
func validRef(ref string) bool {
	i := strings.IndexByte(ref, '/')
	return i > 0 && i < len(ref)-1
}

var efforts = []gen.Effort{gen.EffortOff, gen.EffortMinimal, gen.EffortLow, gen.EffortMedium,
	gen.EffortHigh, gen.EffortXhigh, gen.EffortMax}

// tx 在同一个事务里读—改—写并追加事件；提交成功后才广播（C.06.01-R1，seq 在事务里分配）。
func (m *manager) tx(ctx context.Context, id string, fn func(s store.Store, emit func(kind gen.SessionEventKind, data any) error) error) error {
	var out []gen.SessionEvent
	err := m.e.Store().Tx(ctx, func(s store.Store) error {
		out = out[:0]
		var pending []gen.SessionEvent
		emit := func(kind gen.SessionEventKind, data any) error {
			raw, err := json.Marshal(data)
			if err != nil {
				return err
			}
			pending = append(pending, gen.SessionEvent{Kind: kind, Actor: user, Data: raw,
				SessionID: gen.Ulid(id), Ts: m.now()})
			return nil
		}
		if err := fn(s, emit); err != nil {
			return err
		}
		if len(pending) == 0 {
			return nil
		}
		last, err := s.Events().AppendSession(ctx, id, pending)
		if err != nil {
			return fmt.Errorf("session: 写会话事件：%w", err)
		}
		for i := range pending {
			pending[i].Seq = last - int64(len(pending)) + 1 + int64(i)
		}
		out = pending
		return nil
	})
	if err != nil {
		return err
	}
	k := obs.StreamKey{Kind: obs.StreamSession, ID: id}
	for _, ev := range out {
		m.e.Hub().Publish(k, ev)
	}
	return nil
}

// Create 新建会话；会话列表的增删不走会话流（C.06.04-R1）。
func (m *manager) Create(ctx context.Context, title string) (*gen.Session, error) {
	now := m.now()
	s := gen.Session{ID: gen.Ulid(m.o.NewID()), Title: title, CreatedAt: now, UpdatedAt: now}
	s.ApplyDefaults()
	got, err := m.e.Store().Sessions().Create(ctx, s, now.Time)
	if err != nil {
		return nil, err
	}
	return &got, nil
}

func (m *manager) Get(ctx context.Context, id string) (*gen.Session, error) {
	s, err := load(ctx, m.e.Store(), id)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (m *manager) List(ctx context.Context, q SessionQuery) (store.Page[gen.Session], error) {
	return m.e.Store().Sessions().List(ctx, q)
}

// checkPatch 在修改任何字段前校验整个 patch（B.06.09 §6 第 3、4 条）。
func checkPatch(s gen.Session, p SessionPatch) error {
	if p.Title == nil && p.Pinned == nil && p.ActiveGraphID == nil && p.OrchestratorModel == nil &&
		p.OrchestratorEffort == nil && p.LastLocation == nil {
		return invalid("空 patch")
	}
	if p.ActiveGraphID != nil && (s.GraphIDs == nil || !slices.Contains(*s.GraphIDs, *p.ActiveGraphID)) {
		return invalid("当前图 %s 未挂在会话上", *p.ActiveGraphID)
	}
	if p.OrchestratorModel != nil && *p.OrchestratorModel != "" && !validRef(*p.OrchestratorModel) {
		return invalid("模型引用 %q 无效", *p.OrchestratorModel)
	}
	if p.OrchestratorEffort != nil {
		for k, v := range *p.OrchestratorEffort {
			if !validRef(k) {
				return invalid("思考强度的模型引用 %q 无效", k)
			}
			if !slices.Contains(efforts, v) {
				return invalid("思考强度 %q 无效", v)
			}
		}
	}
	return nil
}

func copyPtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// Update 在一个事务里读取、校验、应用全部非 nil 字段、写回并追加一条 session.updated（B.06.09 §6）。
func (m *manager) Update(ctx context.Context, id string, p SessionPatch) (*gen.Session, error) {
	var res gen.Session
	err := m.tx(ctx, id, func(st store.Store, emit func(gen.SessionEventKind, any) error) error {
		s, err := load(ctx, st, id)
		if err != nil {
			return err
		}
		if err := checkPatch(s, p); err != nil {
			return err
		}
		now := m.now()
		d := gen.DataSessionUpdated{UpdatedAt: now}
		if p.Title != nil {
			s.Title = *p.Title
			if d.Title, err = json.Marshal(*p.Title); err != nil {
				return err
			}
		}
		if p.Pinned != nil {
			s.Pinned, d.Pinned = copyPtr(p.Pinned), copyPtr(p.Pinned)
		}
		if p.ActiveGraphID != nil {
			s.ActiveGraphID, d.ActiveGraphID = copyPtr(p.ActiveGraphID), copyPtr(p.ActiveGraphID)
		}
		if p.OrchestratorModel != nil {
			if *p.OrchestratorModel == "" {
				s.OrchestratorModel = nil // 清除临时覆盖
			} else {
				s.OrchestratorModel = copyPtr(p.OrchestratorModel)
			}
		}
		if p.OrchestratorEffort != nil { // 整体替换
			m := make(map[string]string, len(*p.OrchestratorEffort))
			for k, v := range *p.OrchestratorEffort {
				m[k] = string(v)
			}
			s.OrchestratorEffort = &m
		}
		if p.LastLocation != nil { // 整体替换，不从旧值合并
			s.LastLocation = &gen.SessionLastLocation{GraphID: copyPtr(p.LastLocation.GraphID),
				Scope: copyPtr(p.LastLocation.Scope)}
		}
		s.UpdatedAt = now
		if err := st.Sessions().Put(ctx, s, now.Time); err != nil {
			return fmt.Errorf("session: 写会话：%w", err)
		}
		res = s
		return emit(gen.EvSessionUpdated, d)
	})
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// Delete 软删除；不删除挂着的图（B.06.01 §6）。
func (m *manager) Delete(ctx context.Context, id string) error {
	return m.e.Store().Tx(ctx, func(st store.Store) error {
		if _, err := load(ctx, st, id); err != nil {
			return err
		}
		return st.Sessions().SoftDelete(ctx, id, m.now().Time)
	})
}

func (m *manager) AttachGraph(ctx context.Context, id, graphID string, makeActive bool) error {
	return m.tx(ctx, id, func(st store.Store, emit func(gen.SessionEventKind, any) error) error {
		s, err := load(ctx, st, id)
		if err != nil {
			return err
		}
		meta, err := st.Graphs().Meta(ctx, graphID) // 图缺失不包装成会话缺失
		if err != nil {
			return err
		}
		ids := []gen.Ulid{}
		if s.GraphIDs != nil {
			ids = *s.GraphIDs
		}
		g := gen.Ulid(graphID)
		changed := false
		if !slices.Contains(ids, g) {
			ids = append(ids, g)
			s.GraphIDs = &ids
			title, err := json.Marshal(meta.Title)
			if err != nil {
				return err
			}
			if err := emit(gen.EvSessionGraphAttached, gen.DataSessionGraphAttached{GraphID: g, Title: title}); err != nil {
				return err
			}
			changed = true
		}
		now := m.now()
		if makeActive && (s.ActiveGraphID == nil || *s.ActiveGraphID != g) {
			s.ActiveGraphID = &g
			if err := emit(gen.EvSessionUpdated, gen.DataSessionUpdated{ActiveGraphID: &g, UpdatedAt: now}); err != nil {
				return err
			}
			changed = true
		}
		if !changed {
			return nil
		}
		s.UpdatedAt = now
		return st.Sessions().Put(ctx, s, now.Time)
	})
}

func (m *manager) DetachGraph(ctx context.Context, id, graphID string) error {
	return m.tx(ctx, id, func(st store.Store, emit func(gen.SessionEventKind, any) error) error {
		s, err := load(ctx, st, id)
		if err != nil {
			return err
		}
		g := gen.Ulid(graphID)
		if s.GraphIDs == nil || !slices.Contains(*s.GraphIDs, g) {
			return nil
		}
		ids := slices.DeleteFunc(slices.Clone(*s.GraphIDs), func(x gen.Ulid) bool { return x == g })
		s.GraphIDs = &ids
		now := m.now()
		if err := emit(gen.EvSessionGraphDetached, gen.DataSessionGraphDetached{GraphID: g}); err != nil {
			return err
		}
		if s.ActiveGraphID != nil && *s.ActiveGraphID == g {
			s.ActiveGraphID = nil // 取下当前图后当前图为空
			if err := emit(gen.EvSessionUpdated, gen.DataSessionUpdated{UpdatedAt: now}); err != nil {
				return err
			}
		}
		s.UpdatedAt = now
		return st.Sessions().Put(ctx, s, now.Time)
	})
}

func (m *manager) Messages(context.Context, string, MessageQuery) (store.Page[gen.Message], error) {
	return store.Page[gen.Message]{}, errM4
}

func (m *manager) AppendUserMessage(context.Context, string, string, *gen.Selection) (*gen.Message, error) {
	return nil, errM4
}

func (m *manager) AppendSystemMessage(context.Context, string, []gen.MessageBlock) (*gen.Message, error) {
	return nil, errM4
}
