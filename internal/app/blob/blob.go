// Package blob 是产品层的工作区内容读取服务：引用可见性检查与二次脱敏（B.06.06）。
package blob

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"

	"github.com/mio-cc/anywhere-door/engine"
	"github.com/mio-cc/anywhere-door/engine/authz"
	eblob "github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/gen"
)

// 产品层错误（B.06.06 §8）。
var (
	ErrNotFound = errors.New("app/blob: 没有这个内容")
	ErrBadRef   = errors.New("app/blob: 引用格式不对")
)

// Meta 是脱敏后内容的元信息；Size 是脱敏后字节数。
type Meta struct {
	Size      int64
	MediaType string
}

// Service 读取当前操作者可见的工作区内容。
type Service interface {
	Open(ctx context.Context, actor gen.Actor, ref gen.WsRef) (io.ReadCloser, Meta, error)
}

// graphReader 读主分支最新图文档。
type graphReader func(ctx context.Context, graphID string) (*gen.Graph, error)

type service struct {
	st   store.Store
	bs   eblob.Reader
	read graphReader
	az   authz.Checker
}

// New 用内核的公开方法构造服务；授权用 Engine.Authz()。
func New(e *engine.Engine) Service {
	return newService(e.Store(), e.Blobs(), func(ctx context.Context, id string) (*gen.Graph, error) {
		g, _, err := e.Ops().Read(ctx, id, "main", 0)
		if err != nil {
			return nil, err
		}
		return g.Doc(), nil
	}, e.Authz())
}

// newService 是包内构造接缝：同包测试注入假的 Checker（§4）。
func newService(st store.Store, bs eblob.Reader, read graphReader, az authz.Checker) *service {
	return &service{st: st, bs: bs, read: read, az: az}
}

var refRe = regexp.MustCompile(`^ws://sha256:[0-9a-f]{64}$`)

func (s *service) Open(ctx context.Context, actor gen.Actor, ref gen.WsRef) (io.ReadCloser, Meta, error) {
	if !refRe.MatchString(string(ref)) {
		return nil, Meta{}, ErrBadRef
	}
	if !localActor(actor) {
		return nil, Meta{}, ErrNotFound
	}
	ok, err := s.visible(ctx, actor, ref)
	if err != nil {
		return nil, Meta{}, err
	}
	if !ok {
		return nil, Meta{}, ErrNotFound
	}
	rc, m, err := s.bs.Get(ctx, eblob.Ref(ref))
	if err != nil {
		return nil, Meta{}, normNotFound(err)
	}
	defer func() { _ = rc.Close() }()
	raw, err := io.ReadAll(rc)
	if err != nil {
		return nil, Meta{}, normNotFound(fmt.Errorf("app/blob: 读取内容：%w", err))
	}
	out := redact(m.MediaType, raw)
	return io.NopCloser(bytes.NewReader(out)), Meta{Size: int64(len(out)), MediaType: m.MediaType}, nil
}

// localActor：只接受 user:local、external:anydoorctl（§5 第 7 条，B.03.05）。
func localActor(a gen.Actor) bool {
	return (a.Kind == gen.ActorKindUser && a.ID == "local") ||
		(a.Kind == gen.ActorKindExternal && a.ID == "anydoorctl")
}

func normNotFound(err error) error {
	if errors.Is(err, eblob.ErrNotFound) || errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func (s *service) allow(ctx context.Context, a gen.Actor, act gen.Action, graphID string) bool {
	return s.az.Check(ctx, authz.Request{Actor: a, Action: act, Target: authz.Target{Graph: graphID}}).Effect == authz.EffectAllow
}

// visible 依次查图、运行、会话；找到一处可读引用即返回 true（§5）。
func (s *service) visible(ctx context.Context, a gen.Actor, ref gen.WsRef) (bool, error) {
	live, ok, err := s.scanGraphs(ctx, a, ref)
	if err != nil || ok {
		return ok, err
	}
	if ok, err := s.scanRuns(ctx, a, ref); err != nil || ok {
		return ok, err
	}
	return s.scanSessions(ctx, a, ref, live)
}

func (s *service) scanGraphs(ctx context.Context, a gen.Actor, ref gen.WsRef) (map[string]bool, bool, error) {
	live := map[string]bool{}
	found := false
	cur := ""
	for {
		p, err := s.st.Graphs().List(ctx, store.GraphQuery{Limit: store.MaxLimit, Cursor: cur})
		if err != nil {
			return nil, false, fmt.Errorf("app/blob: 列出图：%w", err)
		}
		for _, g := range p.Items {
			if g.DeletedAt != nil {
				continue
			}
			id := string(g.ID)
			live[id] = true
			if found || !s.allow(ctx, a, gen.ActGraphRead, id) {
				continue
			}
			doc, err := s.read(ctx, id)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					continue
				}
				return nil, false, fmt.Errorf("app/blob: 读图 %s：%w", id, err)
			}
			b, err := json.Marshal(doc)
			if err != nil {
				return nil, false, fmt.Errorf("app/blob: 图文档序列化：%w", err)
			}
			if hit, err := containsRef(b, ref); err != nil {
				return nil, false, err
			} else if hit {
				found = true
			}
		}
		if p.NextCursor == "" {
			return live, found, nil
		}
		cur = p.NextCursor
	}
}

func (s *service) scanRuns(ctx context.Context, a gen.Actor, ref gen.WsRef) (bool, error) {
	cur := ""
	for {
		p, err := s.st.Runs().List(ctx, store.RunQuery{Limit: store.MaxLimit, Cursor: cur})
		if err != nil {
			return false, fmt.Errorf("app/blob: 列出运行：%w", err)
		}
		for _, r := range p.Items {
			gid := string(r.GraphID)
			if r.SnapshotRef != nil && *r.SnapshotRef == ref && s.allow(ctx, a, gen.ActRunRead, gid) {
				return true, nil
			}
			hit, err := s.runEventsHave(ctx, string(r.ID), ref)
			if err != nil {
				return false, err
			}
			if hit && s.allow(ctx, a, gen.ActTraceRead, gid) {
				return true, nil
			}
		}
		if p.NextCursor == "" {
			return false, nil
		}
		cur = p.NextCursor
	}
}

func (s *service) runEventsHave(ctx context.Context, runID string, ref gen.WsRef) (bool, error) {
	var after int64
	for {
		evs, err := s.st.Events().RunRange(ctx, runID, after, store.MaxLimit)
		if err != nil {
			return false, fmt.Errorf("app/blob: 读运行事件：%w", err)
		}
		for _, ev := range evs {
			if hit, err := containsRef(ev.Data, ref); err != nil || hit {
				return hit, err
			}
			after = ev.Seq
		}
		if len(evs) < store.MaxLimit {
			return false, nil
		}
	}
}

func (s *service) scanSessions(ctx context.Context, a gen.Actor, ref gen.WsRef, live map[string]bool) (bool, error) {
	cur := ""
	for {
		p, err := s.st.Sessions().List(ctx, store.SessionQuery{Limit: store.MaxLimit, Cursor: cur})
		if err != nil {
			return false, fmt.Errorf("app/blob: 列出会话：%w", err)
		}
		for _, ss := range p.Items {
			if ss.DeletedAt != nil {
				continue
			}
			hit, err := s.sessionEventsHave(ctx, string(ss.ID), ref)
			if err != nil {
				return false, err
			}
			if !hit {
				continue
			}
			for _, gid := range mounted(ss) {
				if live[gid] && s.allow(ctx, a, gen.ActTraceRead, gid) {
					return true, nil
				}
			}
		}
		if p.NextCursor == "" {
			return false, nil
		}
		cur = p.NextCursor
	}
}

// mounted 是会话挂的图（去重，保持顺序）。
func mounted(ss gen.Session) []string {
	var out []string
	seen := map[string]bool{}
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if ss.GraphIDs != nil {
		for _, id := range *ss.GraphIDs {
			add(string(id))
		}
	}
	if ss.EntryGraphID != nil {
		add(string(*ss.EntryGraphID))
	}
	if ss.ActiveGraphID != nil {
		add(string(*ss.ActiveGraphID))
	}
	return out
}

func (s *service) sessionEventsHave(ctx context.Context, sid string, ref gen.WsRef) (bool, error) {
	var after int64
	for {
		evs, err := s.st.Events().SessionRange(ctx, sid, after, store.MaxLimit)
		if err != nil {
			return false, fmt.Errorf("app/blob: 读会话事件：%w", err)
		}
		for _, ev := range evs {
			if hit, err := containsRef(ev.Data, ref); err != nil || hit {
				return hit, err
			}
			after = ev.Seq
		}
		if len(evs) < store.MaxLimit {
			return false, nil
		}
	}
}

// containsRef：JSON 里有字符串值完整等于 ref（不看键名、不看子串）。
func containsRef(b []byte, ref gen.WsRef) (bool, error) {
	if len(b) == 0 {
		return false, nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return false, fmt.Errorf("app/blob: 解析 JSON：%w", err)
	}
	return walk(v, string(ref)), nil
}

func walk(v any, ref string) bool {
	switch x := v.(type) {
	case string:
		return x == ref
	case []any:
		for _, e := range x {
			if walk(e, ref) {
				return true
			}
		}
	case map[string]any:
		for _, e := range x {
			if walk(e, ref) {
				return true
			}
		}
	}
	return false
}
