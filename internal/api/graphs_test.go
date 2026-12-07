package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
	"github.com/mio-cc/anywhere-door/gen"
	"github.com/mio-cc/anywhere-door/internal/app"
	"github.com/mio-cc/anywhere-door/internal/platform/auth"
	"github.com/mio-cc/anywhere-door/internal/platform/datadir"
)

var graphT0 = time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)

type noSecrets struct{}

func (noSecrets) Resolve(context.Context, string) (string, error) {
	return "", errors.New("测试不发请求")
}

// graphFixture 是带真实内核（memstore）的 Server。
type graphFixture struct {
	*fixture
	cookie string
}

func newGraphFixture(t *testing.T) *graphFixture {
	t.Helper()
	d, err := datadir.Open(t.TempDir())
	must(t, err)
	a, err := auth.Open(ctx, d, newKV(), auth.Options{})
	must(t, err)
	bs, err := fsblob.New(t.TempDir())
	must(t, err)
	st := memstore.New()
	t.Cleanup(func() { _ = st.Close() })
	ap, err := app.Open(ctx, app.Options{Store: st, Blobs: bs, Clock: sched.NewVirtualClock(graphT0),
		Secrets: noSecrets{}, Instance: "test"})
	must(t, err)
	t.Cleanup(func() { _ = ap.Close(context.Background()) })
	f := &fixture{t: t, a: a}
	s, err := NewServer(Deps{Auth: a, Port: testPort, Version: testVersion, App: ap, Now: func() time.Time { return graphT0 }})
	must(t, err)
	f.s, f.h = s, s.Handler()
	return &graphFixture{fixture: f, cookie: f.login()}
}

func (g *graphFixture) create(t *testing.T, title string) gen.GraphRead {
	t.Helper()
	b, _ := json.Marshal(gen.GraphCreate{Title: &title})
	rec := g.do(http.MethodPost, "/api/v1/graphs", b, withCookie(g.cookie), withOrigin(localOrigin))
	wantStatus(t, rec, http.StatusCreated, "新建图")
	var out gen.GraphRead
	must(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return out
}

func TestB0401(t *testing.T) {
	t.Run("B0401-T2 新建读取", func(t *testing.T) {
		g := newGraphFixture(t)
		cr := g.create(t, "我的图")
		if cr.Graph.ID == "" || cr.Graph.Version != 0 || cr.Graph.Branch != "main" || cr.Graph.SchemaVersion != "1.0" {
			t.Fatalf("新建结果不对：%+v", cr.Graph)
		}
		if cr.Graph.Title == nil || *cr.Graph.Title != "我的图" || cr.RegistryHash == "" || cr.Diags == nil {
			t.Fatalf("标题、注册表哈希或诊断不对：%+v", cr)
		}
		rec := g.do(http.MethodGet, "/api/v1/graphs/"+string(cr.Graph.ID), nil, withCookie(g.cookie))
		wantStatus(t, rec, http.StatusOK, "读取图")
		var rd gen.GraphRead
		must(t, json.Unmarshal(rec.Body.Bytes(), &rd))
		if rd.Graph.ID != cr.Graph.ID || rd.RegistryHash != cr.RegistryHash {
			t.Fatalf("读到的图和新建的不一致：%+v", rd)
		}

		// 失败：标题超长 400；未知字段 400；version 非法 400。
		long := make([]rune, 121)
		for i := range long {
			long[i] = '字'
		}
		b, _ := json.Marshal(map[string]string{"title": string(long)})
		rec = g.do(http.MethodPost, "/api/v1/graphs", b, withCookie(g.cookie), withOrigin(localOrigin))
		wantStatus(t, rec, http.StatusBadRequest, "标题超长")
		if e := errOf(t, rec); e.Code != gen.ErrCodeBadRequest {
			t.Errorf("标题超长的错误码 %s", e.Code)
		}
		rec = g.do(http.MethodPost, "/api/v1/graphs", []byte(`{"title":"a","x":1}`), withCookie(g.cookie), withOrigin(localOrigin))
		wantStatus(t, rec, http.StatusBadRequest, "未知字段")
		rec = g.do(http.MethodGet, "/api/v1/graphs/"+string(cr.Graph.ID)+"?version=-3", nil, withCookie(g.cookie))
		wantStatus(t, rec, http.StatusBadRequest, "非法 version")
	})

	t.Run("B0401-T6 删除与恢复", func(t *testing.T) {
		// 恢复部分等存储修复片的 Restore（Q49 ①），这里只测删除。
		g := newGraphFixture(t)
		cr := g.create(t, "要删的图")
		rec := g.do(http.MethodDelete, "/api/v1/graphs/"+string(cr.Graph.ID), nil, withCookie(g.cookie), withOrigin(localOrigin))
		wantStatus(t, rec, http.StatusNoContent, "删除图")
		if rec.Body.Len() != 0 {
			t.Errorf("204 不应有响应体：%s", rec.Body.String())
		}
	})

	t.Run("B0401-T7 校验", func(t *testing.T) {
		g := newGraphFixture(t)
		cr := g.create(t, "校验图")
		rec := g.do(http.MethodGet, "/api/v1/graphs/"+string(cr.Graph.ID)+"/validate", nil, withCookie(g.cookie))
		wantStatus(t, rec, http.StatusOK, "校验")
		var raw map[string]json.RawMessage
		must(t, json.Unmarshal(rec.Body.Bytes(), &raw))
		if len(raw) != 2 || raw["version"] == nil || raw["diags"] == nil {
			t.Fatalf("响应字段应只有 version、diags：%s", rec.Body.String())
		}
		var v gen.GraphValidation
		must(t, json.Unmarshal(rec.Body.Bytes(), &v))
		if v.Version != 0 || v.Diags == nil {
			t.Fatalf("校验结果不对：%+v", v)
		}
	})

	t.Run("B0401-T1 列表与分页", func(t *testing.T) {
		g := newGraphFixture(t)
		for _, n := range []string{"一", "二", "三"} {
			g.create(t, n)
		}
		rec := g.do(http.MethodGet, "/api/v1/graphs?limit=2", nil, withCookie(g.cookie))
		wantStatus(t, rec, http.StatusOK, "列表第一页")
		var p gen.GraphMetaPage
		must(t, json.Unmarshal(rec.Body.Bytes(), &p))
		if len(p.Items) != 2 || p.NextCursor == nil {
			t.Fatalf("第一页应有 2 条和游标：%s", rec.Body.String())
		}
		rec = g.do(http.MethodGet, "/api/v1/graphs?limit=2&cursor="+*p.NextCursor, nil, withCookie(g.cookie))
		wantStatus(t, rec, http.StatusOK, "列表第二页")
		var p2 gen.GraphMetaPage
		must(t, json.Unmarshal(rec.Body.Bytes(), &p2))
		if len(p2.Items) != 1 || p2.NextCursor != nil {
			t.Fatalf("第二页应有 1 条且没有游标：%s", rec.Body.String())
		}
		// 失败：limit 非法 400。
		rec = g.do(http.MethodGet, "/api/v1/graphs?limit=0", nil, withCookie(g.cookie))
		wantStatus(t, rec, http.StatusBadRequest, "limit=0")
	})

	t.Run("B0401-T3 PATCH 走 Op", func(t *testing.T) {
		g := newGraphFixture(t)
		id := string(g.create(t, "旧").Graph.ID)
		patch := func(body string) *httptest.ResponseRecorder {
			return g.do(http.MethodPatch, "/api/v1/graphs/"+id, []byte(body), withCookie(g.cookie), withOrigin(localOrigin))
		}
		rec := patch(`{"base_version":0,"title":"新"}`)
		wantStatus(t, rec, http.StatusOK, "改标题")
		var oa gen.OpsApplied
		must(t, json.Unmarshal(rec.Body.Bytes(), &oa))
		if oa.Version != 1 || len(oa.Applied) != 1 {
			t.Fatalf("应落一条 Op、版本 1：%s", rec.Body.String())
		}
		rec = g.do(http.MethodGet, "/api/v1/graphs/"+id, nil, withCookie(g.cookie))
		var rd gen.GraphRead
		must(t, json.Unmarshal(rec.Body.Bytes(), &rd))
		if rd.Graph.Title == nil || *rd.Graph.Title != "新" || rd.Graph.Version != 1 {
			t.Fatalf("读回的标题或版本不对：%+v", rd.Graph)
		}
		// 失败：过期 base_version 409；缺字段 400；不存在的图 404。
		rec = patch(`{"base_version":0,"title":"再"}`)
		wantStatus(t, rec, http.StatusConflict, "过期 base_version")
		if code, det := errCode(t, rec); code != gen.ErrCodeGraphConflict {
			t.Errorf("冲突错误码 %s", code)
		} else {
			// Q64②：PATCH 的 409 与 POST ops 一样带 GraphConflictDetails。
			for _, k := range []string{"head", "missed_ops", "conflicts"} {
				if _, ok := det[k]; !ok {
					t.Errorf("PATCH 409 details 缺 %s：%s", k, rec.Body.String())
				}
			}
			if m, _ := det["missed_ops"].([]any); len(m) == 0 {
				t.Errorf("PATCH 409 details 的 missed_ops 应非空：%s", rec.Body.String())
			}
		}
		rec = patch(`{"title":"缺版本"}`)
		wantStatus(t, rec, http.StatusBadRequest, "缺 base_version")
		rec = g.do(http.MethodPatch, "/api/v1/graphs/01JZZZZZZZZZZZZZZZZZZZZZZZ", []byte(`{"base_version":0,"title":"x"}`),
			withCookie(g.cookie), withOrigin(localOrigin))
		wantStatus(t, rec, http.StatusNotFound, "改不存在的图")
	})

	t.Run("B0401 不存在的图 404", func(t *testing.T) {
		g := newGraphFixture(t)
		missing := "/api/v1/graphs/01JZZZZZZZZZZZZZZZZZZZZZZZ"
		for _, c := range []struct{ m, p string }{{http.MethodGet, missing}, {http.MethodGet, missing + "/validate"}, {http.MethodDelete, missing}} {
			rec := g.do(c.m, c.p, nil, withCookie(g.cookie), withOrigin(localOrigin))
			wantStatus(t, rec, http.StatusNotFound, c.m+" "+c.p)
			if e := errOf(t, rec); e.Code != gen.ErrCodeNotFound {
				t.Errorf("%s %s 错误码 %s", c.m, c.p, e.Code)
			}
		}
	})

	t.Run("B0401 图校验不通过 422", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writeError(rec, httptest.NewRequest(http.MethodGet, "/api/v1/graphs/x", nil), fmt.Errorf("x：%w", app.ErrInvalidGraph))
		wantStatus(t, rec, http.StatusUnprocessableEntity, "invalid_graph")
		if e := errOf(t, rec); e.Code != gen.ErrCodeInvalidGraph {
			t.Errorf("错误码 %s", e.Code)
		}
	})

	t.Run("B0401 未注入 App 返回 500", func(t *testing.T) {
		f := newFixture(t, false)
		rec := f.do(http.MethodGet, "/api/v1/graphs/x/validate", nil, withCookie(f.login()))
		wantStatus(t, rec, http.StatusInternalServerError, "没有 App")
	})
}

func TestB0416(t *testing.T) {
	t.Run("B0416-T1 restore 路由成功", func(t *testing.T) {
		g := newGraphFixture(t)
		cr := g.create(t, "要恢复的图")
		id := string(cr.Graph.ID)
		path := "/api/v1/graphs/" + id
		listed := func() bool {
			rec := g.do(http.MethodGet, "/api/v1/graphs", nil, withCookie(g.cookie))
			wantStatus(t, rec, http.StatusOK, "列表")
			var p gen.GraphMetaPage
			must(t, json.Unmarshal(rec.Body.Bytes(), &p))
			for _, it := range p.Items {
				if string(it.ID) == id {
					return true
				}
			}
			return false
		}
		rec := g.do(http.MethodDelete, path, nil, withCookie(g.cookie), withOrigin(localOrigin))
		wantStatus(t, rec, http.StatusNoContent, "删除图")
		rec = g.do(http.MethodGet, path, nil, withCookie(g.cookie))
		wantStatus(t, rec, http.StatusOK, "删除后读取元数据")
		var deleted gen.GraphRead
		must(t, json.Unmarshal(rec.Body.Bytes(), &deleted))
		if deleted.Graph.ID != cr.Graph.ID || deleted.Graph.Version != cr.Graph.Version {
			t.Fatalf("删除后读取应保留图元数据：%+v", deleted.Graph)
		}
		if listed() {
			t.Fatalf("删除后列表不应出现 %s", id)
		}
		for i := 0; i < 2; i++ {
			rec = g.do(http.MethodPost, path+"/restore", nil, withCookie(g.cookie), withOrigin(localOrigin))
			wantStatus(t, rec, http.StatusNoContent, fmt.Sprintf("第 %d 次 restore", i+1))
			if rec.Body.Len() != 0 {
				t.Errorf("204 不应有响应体：%s", rec.Body.String())
			}
		}
		rec = g.do(http.MethodGet, path, nil, withCookie(g.cookie))
		wantStatus(t, rec, http.StatusOK, "恢复后读取")
		var rd gen.GraphRead
		must(t, json.Unmarshal(rec.Body.Bytes(), &rd))
		if rd.Graph.ID != cr.Graph.ID || rd.Graph.Version != cr.Graph.Version {
			t.Fatalf("恢复后的图不对：%+v", rd.Graph)
		}
		if !listed() {
			t.Fatalf("恢复后列表应重新出现 %s", id)
		}
	})

	t.Run("B0416-T2 restore 不存在图", func(t *testing.T) {
		g := newGraphFixture(t)
		rec := g.do(http.MethodPost, "/api/v1/graphs/01JZZZZZZZZZZZZZZZZZZZZZZZ/restore", nil, withCookie(g.cookie), withOrigin(localOrigin))
		wantStatus(t, rec, http.StatusNotFound, "恢复不存在的图")
		if e := errOf(t, rec); e.Code != gen.ErrCodeNotFound {
			t.Errorf("错误码 %s", e.Code)
		}
	})
}
