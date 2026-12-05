package storetest

import (
	"errors"
	"testing"

	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/gen"
)

func sess(n int, title string) gen.Session {
	return gen.Session{ID: gen.Ulid(id(n)), Title: title}
}

func newSession(t *testing.T, s store.Store, n int, title string, sec int) gen.Session {
	t.Helper()
	v, err := s.Sessions().Create(ctx, sess(n, title), at(sec))
	must(t, err)
	return v
}

func sessIDs(vs []gen.Session) []string {
	out := []string{}
	for _, v := range vs {
		out = append(out, string(v.ID))
	}
	return out
}

func listSessions(t *testing.T, s store.Store, q store.SessionQuery) []string {
	t.Helper()
	got := []string{}
	for {
		p, err := s.Sessions().List(ctx, q)
		must(t, err)
		got = append(got, sessIDs(p.Items)...)
		if p.NextCursor == "" {
			return got
		}
		q.Cursor = p.NextCursor
	}
}

func pinSession(t *testing.T, s store.Store, n, sec int) {
	t.Helper()
	v, err := s.Sessions().Get(ctx, id(n))
	must(t, err)
	pin := true
	v.Pinned = &pin
	must(t, s.Sessions().Put(ctx, v, at(sec)))
}

func sessionCases() []tcase {
	return []tcase{
		{"E0706-T1 增改查", func(t *testing.T, s store.Store) {
			bare := newSession(t, s, 12, "bare", 1)
			g, err := s.Sessions().Get(ctx, id(12))
			must(t, err)
			same(t, "没填的可选字段仍是空", []any{g.GraphIDs, g.ActiveGraphID, g.EntryGraphID, g.OrchestratorModel, g.OrchestratorEffort, g.LastLocation},
				[]any{(*[]gen.Ulid)(nil), (*gen.Ulid)(nil), (*gen.Ulid)(nil), (*string)(nil), (*map[string]string)(nil), (*gen.SessionLastLocation)(nil)})
			same(t, "bare 的 Create 返回值和 Get 一致", g, bare)

			g1, g2 := gen.Ulid(id(1)), gen.Ulid(id(2))
			gids := []gen.Ulid{g1, g2}
			model, scope := "anthropic/x", "root"
			effort := map[string]string{"anthropic/x": "high"}
			in := sess(11, "alpha")
			in.GraphIDs, in.ActiveGraphID, in.EntryGraphID = &gids, &g1, &g2
			in.OrchestratorModel, in.OrchestratorEffort = &model, &effort
			in.LastLocation = &gen.SessionLastLocation{GraphID: &g1, Scope: &scope}
			c, err := s.Sessions().Create(ctx, in, at(2))
			must(t, err)
			got, err := s.Sessions().Get(ctx, id(11))
			must(t, err)
			same(t, "Create 返回值和 Get 一致", got, c)
			same(t, "可选字段保真", []any{got.GraphIDs, got.ActiveGraphID, got.EntryGraphID, got.OrchestratorModel, got.OrchestratorEffort, got.LastLocation},
				[]any{in.GraphIDs, in.ActiveGraphID, in.EntryGraphID, in.OrchestratorModel, in.OrchestratorEffort, in.LastLocation})

			pin := true
			gids2 := []gen.Ulid{g2}
			v := got
			v.Title, v.Pinned, v.GraphIDs = "beta", &pin, &gids2
			must(t, s.Sessions().Put(ctx, v, at(5)))
			got, err = s.Sessions().Get(ctx, id(11))
			must(t, err)
			v.UpdatedAt = ts(5)
			same(t, "Put 之后 Get", got, v)
			same(t, "ID、CreatedAt 不变", []any{got.ID, got.CreatedAt}, []any{c.ID, c.CreatedAt})
		}},
		{"E0706-T2 列表", func(t *testing.T, s store.Store) {
			newSession(t, s, 11, "Alpha", 1)
			newSession(t, s, 12, "Beta 50%", 3)
			newSession(t, s, 13, "gamma", 2)
			pinSession(t, s, 11, 1)
			newSession(t, s, 14, "gone 50%", 4)
			must(t, s.Sessions().SoftDelete(ctx, id(14), at(5)))
			want := []string{id(11), id(12), id(13)}
			same(t, "置顶在前，其余按更新时间倒序，已删除的不出现", listSessions(t, s, store.SessionQuery{}), want)
			same(t, "Limit=2 翻页不重不漏", listSessions(t, s, store.SessionQuery{Limit: 2}), want)
			p, err := s.Sessions().List(ctx, store.SessionQuery{Limit: 2})
			must(t, err)
			same(t, "第一页", sessIDs(p.Items), want[:2])
			if p.NextCursor == "" {
				t.Error("第一页应当有下一页游标")
			}
			same(t, "% 按字面匹配", listSessions(t, s, store.SessionQuery{Q: "%"}), []string{id(12)})
			same(t, "Q 匹配标题", listSessions(t, s, store.SessionQuery{Q: "gam"}), []string{id(13)})
		}},
		{"E0706-T3 软删除", func(t *testing.T, s store.Store) {
			newSession(t, s, 11, "a", 1)
			newSession(t, s, 12, "b", 2)
			must(t, s.Sessions().SoftDelete(ctx, id(11), at(3)))
			_, err := s.Sessions().Get(ctx, id(11))
			isErr(t, "删除后 Get", err, store.ErrNotFound)
			same(t, "删除后 List", listSessions(t, s, store.SessionQuery{}), []string{id(12)})
			must(t, s.Sessions().SoftDelete(ctx, id(11), at(4)))
			isErr(t, "删除后 Put", s.Sessions().Put(ctx, sess(11, "x"), at(5)), store.ErrNotFound)
		}},
		{"E0706-T4 不存在与重复", func(t *testing.T, s store.Store) {
			_, err := s.Sessions().Get(ctx, id(99))
			isErr(t, "Get 不存在", err, store.ErrNotFound)
			isErr(t, "Put 不存在", s.Sessions().Put(ctx, sess(99, "x"), at(1)), store.ErrNotFound)
			isErr(t, "SoftDelete 不存在", s.Sessions().SoftDelete(ctx, id(99), at(1)), store.ErrNotFound)
			newSession(t, s, 11, "a", 1)
			_, err = s.Sessions().Create(ctx, sess(11, "again"), at(2))
			isErr(t, "重复 Create", err, store.ErrConflict)
			newSession(t, s, 12, "b", 3)
			must(t, s.Sessions().SoftDelete(ctx, id(12), at(4)))
			_, err = s.Sessions().Create(ctx, sess(12, "again"), at(5))
			isErr(t, "已删除的 ID 再 Create", err, store.ErrConflict)
			if _, err := s.Sessions().Create(ctx, gen.Session{Title: "no id"}, at(6)); err == nil {
				t.Error("ID 为空的 Create 应当返回错误")
			}
		}},
		{"E0706-T5 事务与游标", func(t *testing.T, s store.Store) {
			boom := errors.New("boom")
			err := s.Tx(ctx, func(tx store.Store) error {
				if _, err := tx.Sessions().Create(ctx, sess(11, "a"), at(1)); err != nil {
					return err
				}
				if _, err := tx.Events().AppendSession(ctx, id(11), []gen.SessionEvent{sessionEvent(id(11), 1), sessionEvent(id(11), 2)}); err != nil {
					return err
				}
				return boom
			})
			isErr(t, "Tx 返回回调的错误", err, boom)
			_, err = s.Sessions().Get(ctx, id(11))
			isErr(t, "回滚后会话不在", err, store.ErrNotFound)
			evs, err := s.Events().SessionRange(ctx, id(11), 0, 0)
			must(t, err)
			same(t, "回滚后事件不在", len(evs), 0)
			_, err = s.Sessions().List(ctx, store.SessionQuery{Cursor: "!!bad"})
			isErr(t, "坏游标", err, store.ErrBadCursor)
		}},
		{"标题筛选", func(t *testing.T, s store.Store) {
			newSession(t, s, 11, "Weekly Report", 1)
			newSession(t, s, 12, "report draft", 2)
			newSession(t, s, 15, "a_b", 5)
			same(t, "不分大小写", listSessions(t, s, store.SessionQuery{Q: "REPORT"}), []string{id(12), id(11)})
			same(t, "_ 按字面匹配", listSessions(t, s, store.SessionQuery{Q: "_"}), []string{id(15)})
			same(t, "没有匹配", listSessions(t, s, store.SessionQuery{Q: "zzz"}), []string{})
		}},
		{"时间由调用方给", func(t *testing.T, s store.Store) {
			in := sess(11, "a")
			in.CreatedAt, in.UpdatedAt, in.DeletedAt = ts(100), ts(100), tsp(100)
			c, err := s.Sessions().Create(ctx, in, at(1))
			must(t, err)
			same(t, "Create 的时间", []any{c.CreatedAt, c.UpdatedAt, c.DeletedAt}, []any{ts(1), ts(1), nil})
			c.CreatedAt, c.DeletedAt = ts(50), tsp(50)
			must(t, s.Sessions().Put(ctx, c, at(9)))
			g, err := s.Sessions().Get(ctx, id(11))
			must(t, err)
			same(t, "Put 只改 updated_at", []any{g.CreatedAt, g.UpdatedAt, g.DeletedAt}, []any{ts(1), ts(9), nil})
		}},
	}
}
