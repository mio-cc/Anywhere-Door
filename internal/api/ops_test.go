package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mio-cc/anywhere-door/gen"
	"github.com/mio-cc/anywhere-door/internal/app"
)

var (
	opsUser  = gen.Actor{Kind: gen.ActorKindUser, ID: "local"}
	opsOther = gen.Actor{Kind: gen.ActorKindUser, ID: "other"}
	opsModel = gen.Actor{Kind: gen.ActorKindModel, ID: "chat:01JCQS00000000000000000001"}
)

func mkTestOp(kind gen.OpKind, payload any) gen.Op {
	pl, _ := json.Marshal(payload)
	reason := "测试"
	return gen.Op{Kind: kind, Payload: pl, Reason: &reason}
}

func joinOp(nodeID string) gen.Op {
	p := map[string]json.RawMessage{"shape": json.RawMessage(`"list"`)}
	return mkTestOp(gen.OpAddNode, gen.PayloadAddNode{Scope: "root", Node: gen.Node{ID: gen.Ulid(nodeID), Type: gen.NodeTypeJoin, Params: &p}})
}

func (g *graphFixture) head(t *testing.T, gid string) int64 {
	t.Helper()
	rec := g.do(http.MethodGet, "/api/v1/graphs/"+gid, nil, withCookie(g.cookie))
	wantStatus(t, rec, http.StatusOK, "读取图")
	var rd gen.GraphRead
	must(t, json.Unmarshal(rec.Body.Bytes(), &rd))
	return rd.Graph.Version
}

// submitAs 以指定 actor 走产品层 OpsService 提交（测试别的 actor 用，HTTP 只能是登录用户）。
func (g *graphFixture) submitAs(t *testing.T, gid string, actor gen.Actor, o gen.Op) (gen.OpsApplied, error) {
	t.Helper()
	return g.s.app.Ops().Submit(ctx, gid, actor, gen.OpsRequest{Branch: "main", BaseVersion: g.head(t, gid), Ops: []gen.Op{o}})
}

// addJoin 提交一个 Join 节点，返回 op id。
func (g *graphFixture) addJoin(t *testing.T, gid string, actor gen.Actor, nodeID string) string {
	t.Helper()
	res, err := g.submitAs(t, gid, actor, joinOp(nodeID))
	must(t, err)
	if len(res.Applied) != 1 {
		t.Fatalf("提交结果不对：%+v", res)
	}
	return string(res.Applied[0])
}

func (g *graphFixture) postOps(gid string, req gen.OpsRequest) *httptest.ResponseRecorder {
	b, _ := json.Marshal(req)
	return g.do(http.MethodPost, "/api/v1/graphs/"+gid+"/ops", b, withCookie(g.cookie), withOrigin(localOrigin))
}

func errCode(t *testing.T, rec *httptest.ResponseRecorder) (gen.ApiErrorCode, map[string]any) {
	t.Helper()
	var body struct {
		Error struct {
			Code    gen.ApiErrorCode `json:"code"`
			Details map[string]any   `json:"details"`
		} `json:"error"`
	}
	must(t, json.Unmarshal(rec.Body.Bytes(), &body))
	return body.Error.Code, body.Error.Details
}

func (g *graphFixture) history(t *testing.T, gid string) []gen.OpRecord {
	t.Helper()
	rec := g.do(http.MethodGet, "/api/v1/graphs/"+gid+"/ops?branch=main", nil, withCookie(g.cookie))
	wantStatus(t, rec, http.StatusOK, "操作历史")
	var page gen.OpRecordPage
	must(t, json.Unmarshal(rec.Body.Bytes(), &page))
	return page.Items
}

func undoneOf(recs []gen.OpRecord, opID string) (bool, bool) {
	for _, r := range recs {
		if r.Op.ID != nil && string(*r.Op.ID) == opID {
			return r.Undone, true
		}
	}
	return false, false
}

func TestB0402(t *testing.T) {
	t.Run("B0402-T1 提交 200/409/422/423", func(t *testing.T) {
		g := newGraphFixture(t)
		gid := string(g.create(t, "提交图").Graph.ID)
		node := "01JCN00000000000000000000E"

		// 200：提交成功，actor 取自鉴权。
		rec := g.postOps(gid, gen.OpsRequest{Branch: "main", BaseVersion: 0, Ops: []gen.Op{joinOp(node)}})
		wantStatus(t, rec, http.StatusOK, "提交")
		var out gen.OpsApplied
		must(t, json.Unmarshal(rec.Body.Bytes(), &out))
		if len(out.Applied) != 1 || out.Version != 1 || out.IDMap == nil || out.Diags == nil {
			t.Fatalf("提交结果不对：%s", rec.Body.String())
		}
		hist := g.history(t, gid)
		if len(hist) != 1 || hist[0].Op.Actor == nil || *hist[0].Op.Actor != opsUser {
			t.Errorf("提交的 actor 应当是当前用户：%+v", hist)
		}

		// 409：两次都基于版本 1 改同一节点的标签，第二次冲突，带 missed_ops。
		label := func(to string) gen.OpsRequest {
			return gen.OpsRequest{Branch: "main", BaseVersion: 1, Ops: []gen.Op{mkTestOp(gen.OpSetLabel, gen.PayloadSetLabel{Node: gen.Ulid(node), To: to})}}
		}
		wantStatus(t, g.postOps(gid, label("甲")), http.StatusOK, "改标签")
		rec = g.postOps(gid, label("乙"))
		wantStatus(t, rec, http.StatusConflict, "冲突提交")
		if code, d := errCode(t, rec); code != gen.ErrCodeGraphConflict || d["missed_ops"] == nil {
			t.Errorf("409 应带 missed_ops：%s", rec.Body.String())
		}

		// 422：资源引用接到 Agent 的 context，类型不兼容，新出现阻止提交的诊断（同 engine/op 的 V14 / V06 用例）。
		res, agent := "01JCN00000000000000000000F", "01JCN00000000000000000000G"
		wantStatus(t, g.postOps(gid, gen.OpsRequest{Branch: "main", BaseVersion: g.head(t, gid), Ops: []gen.Op{
			mkTestOp(gen.OpAddNode, gen.PayloadAddNode{Scope: "root", Node: gen.Node{ID: gen.Ulid(res), Type: gen.NodeTypeResource}}),
			mkTestOp(gen.OpAddNode, gen.PayloadAddNode{Scope: "root", Node: gen.Node{ID: gen.Ulid(agent), Type: gen.NodeTypeAgent}}),
		}}), http.StatusOK, "加资源和 Agent")
		bad := mkTestOp(gen.OpConnect, gen.PayloadConnect{Edge: gen.Edge{ID: "01JCE00000000000000000000A",
			From: gen.PortRef{Node: gen.Ulid(res), Port: "ref"}, To: gen.PortRef{Node: gen.Ulid(agent), Port: "context"}}})
		rec = g.postOps(gid, gen.OpsRequest{Branch: "main", BaseVersion: g.head(t, gid), Ops: []gen.Op{bad}})
		wantStatus(t, rec, http.StatusUnprocessableEntity, "类型不兼容的连线")
		if code, _ := errCode(t, rec); code != gen.ErrCodeInvalidGraph {
			t.Errorf("错误码应是 invalid_graph：%s", rec.Body.String())
		}

		// 400：请求体带未知字段。
		rec = g.do(http.MethodPost, "/api/v1/graphs/"+gid+"/ops", []byte(`{"branch":"main","base_version":0,"ops":[],"actor":{}}`),
			withCookie(g.cookie), withOrigin(localOrigin))
		wantStatus(t, rec, http.StatusBadRequest, "请求体带 actor")

		// 403 node_locked：用户锁住节点，模型再改它。
		wantStatus(t, g.postOps(gid, gen.OpsRequest{Branch: "main", BaseVersion: g.head(t, gid),
			Ops: []gen.Op{mkTestOp(gen.OpSetLock, gen.PayloadSetLock{Node: gen.Ulid(node), To: "user"})}}), http.StatusOK, "锁节点")
		_, err := g.submitAs(t, gid, opsModel, mkTestOp(gen.OpSetLabel, gen.PayloadSetLabel{Node: gen.Ulid(node), To: "丙"}))
		if !app.IsNodeLocked(err) {
			t.Fatalf("模型改锁住的节点应是 node_locked：%v", err)
		}
		w := httptest.NewRecorder()
		writeError(w, httptest.NewRequest(http.MethodPost, "/api/v1/graphs/"+gid+"/ops", nil), err)
		wantStatus(t, w, http.StatusForbidden, "node_locked")
		if code, _ := errCode(t, w); code != gen.ErrCodeNodeLocked {
			t.Errorf("错误码应是 node_locked：%s", w.Body.String())
		}

		// 423 estopped、403 forbidden：M3 前急停没有注入入口，只验证产品层错误的映射。
		for _, c := range []struct {
			err    error
			status int
			code   gen.ApiErrorCode
		}{
			{fmt.Errorf("x：%w", app.ErrEstopped), http.StatusLocked, gen.ErrCodeEstopped},
			{fmt.Errorf("x：%w", app.ErrForbidden), http.StatusForbidden, gen.ErrCodeForbidden},
			{fmt.Errorf("x：%w", app.ErrBadRequest), http.StatusBadRequest, gen.ErrCodeBadRequest},
		} {
			w := httptest.NewRecorder()
			writeError(w, httptest.NewRequest(http.MethodPost, "/", nil), c.err)
			wantStatus(t, w, c.status, string(c.code))
			if code, _ := errCode(t, w); code != c.code {
				t.Errorf("错误码应是 %s：%s", c.code, w.Body.String())
			}
		}

		// 空撤销：200 空 applied。
		g2 := newGraphFixture(t)
		gid2 := string(g2.create(t, "空撤销").Graph.ID)
		rec = g2.do(http.MethodPost, "/api/v1/graphs/"+gid2+"/undo", []byte(`{"branch":"main"}`), withCookie(g2.cookie), withOrigin(localOrigin))
		wantStatus(t, rec, http.StatusOK, "空撤销")
		must(t, json.Unmarshal(rec.Body.Bytes(), &out))
		if out.Applied == nil || len(out.Applied) != 0 {
			t.Errorf("空撤销应是空 applied：%s", rec.Body.String())
		}
	})

	t.Run("B0402-T2 历史按游标翻页不重复不漏项", func(t *testing.T) {
		// Q62④：limit=1 顺着 next_cursor 翻页，结果与不分页的完整历史一致。
		g := newGraphFixture(t)
		gid := string(g.create(t, "翻页图").Graph.ID)
		for _, n := range []string{"01JCN0000000000000000000P1", "01JCN0000000000000000000P2", "01JCN0000000000000000000P3"} {
			g.addJoin(t, gid, opsUser, n)
		}
		all := g.history(t, gid)
		if len(all) != 3 {
			t.Fatalf("完整历史应有 3 条：%+v", all)
		}
		var got []string
		seen := map[string]bool{}
		cursor := ""
		for i := 0; i < 10; i++ {
			q := "/api/v1/graphs/" + gid + "/ops?branch=main&limit=1"
			if cursor != "" {
				q += "&cursor=" + cursor
			}
			rec := g.do(http.MethodGet, q, nil, withCookie(g.cookie))
			wantStatus(t, rec, http.StatusOK, "翻页")
			var page gen.OpRecordPage
			must(t, json.Unmarshal(rec.Body.Bytes(), &page))
			if len(page.Items) > 1 {
				t.Fatalf("limit=1 返回了 %d 条", len(page.Items))
			}
			for _, r := range page.Items {
				id := string(*r.Op.ID)
				if seen[id] {
					t.Fatalf("翻页出现重复：%s", id)
				}
				seen[id] = true
				got = append(got, id)
			}
			if page.NextCursor == nil || *page.NextCursor == "" {
				break
			}
			if *page.NextCursor == cursor {
				t.Fatalf("游标停滞：%s", cursor)
			}
			cursor = *page.NextCursor
		}
		if len(got) != len(all) {
			t.Fatalf("翻页漏项：得到 %v，完整 %d 条", got, len(all))
		}
		for i, r := range all {
			if string(*r.Op.ID) != got[i] {
				t.Errorf("第 %d 条顺序不一致：%s ≠ %s", i, got[i], *r.Op.ID)
			}
		}
	})

	t.Run("B0402-T2 撤销只撤自己的", func(t *testing.T) {
		g := newGraphFixture(t)
		gid := string(g.create(t, "撤销图").Graph.ID)
		mine := g.addJoin(t, gid, opsUser, "01JCN00000000000000000000A")
		theirs := g.addJoin(t, gid, opsOther, "01JCN00000000000000000000B")

		rec := g.do(http.MethodPost, "/api/v1/graphs/"+gid+"/undo", []byte(`{"branch":"main"}`), withCookie(g.cookie), withOrigin(localOrigin))
		wantStatus(t, rec, http.StatusOK, "撤销")
		var out gen.OpsApplied
		must(t, json.Unmarshal(rec.Body.Bytes(), &out))
		if len(out.Applied) == 0 || out.IDMap == nil || out.Diags == nil {
			t.Fatalf("撤销结果不对：%s", rec.Body.String())
		}
		hist := g.history(t, gid)
		if u, ok := undoneOf(hist, mine); !ok || !u {
			t.Errorf("自己的 Op 应当已撤销：%+v", hist)
		}
		if u, ok := undoneOf(hist, theirs); !ok || u {
			t.Errorf("别人的 Op 不应被撤销：%+v", hist)
		}

		rec = g.do(http.MethodPost, "/api/v1/graphs/"+gid+"/redo", []byte(`{"branch":"main"}`), withCookie(g.cookie), withOrigin(localOrigin))
		wantStatus(t, rec, http.StatusOK, "重做")
		// 重做是重新提交原组的 Op（新组，reason "重做 <组>"），原记录保持已撤销（E.05.02 §5.4）。
		var redone gen.OpsApplied
		must(t, json.Unmarshal(rec.Body.Bytes(), &redone))
		if len(redone.Applied) == 0 {
			t.Fatalf("重做结果不对：%s", rec.Body.String())
		}
		hist = g.history(t, gid)
		for _, id := range redone.Applied {
			u, ok := undoneOf(hist, string(id))
			if !ok || u {
				t.Errorf("重做的 Op %s 应当在历史里且不是已撤销", id)
			}
		}
		last := hist[len(hist)-1]
		if last.Op.Reason == nil || !strings.HasPrefix(*last.Op.Reason, "重做 ") {
			t.Errorf("重做 Op 的 reason 应当是\"重做 <组>\"：%v", last.Op.Reason)
		}
	})

	t.Run("B0402-T3 revert 模型的修改", func(t *testing.T) {
		g := newGraphFixture(t)
		gid := string(g.create(t, "撤回图").Graph.ID)
		modelOp := g.addJoin(t, gid, opsModel, "01JCN00000000000000000000C")

		rec := g.do(http.MethodPost, "/api/v1/graphs/"+gid+"/ops/"+modelOp+"/revert", nil, withCookie(g.cookie), withOrigin(localOrigin))
		wantStatus(t, rec, http.StatusOK, "撤回模型的 Op")
		var out gen.OpsApplied
		must(t, json.Unmarshal(rec.Body.Bytes(), &out))
		if len(out.Applied) != 1 {
			t.Fatalf("撤回结果不对：%s", rec.Body.String())
		}
		hist := g.history(t, gid)
		last := hist[len(hist)-1]
		if last.Op.Actor == nil || *last.Op.Actor != opsUser {
			t.Errorf("撤回 Op 的 actor 应当是当前用户：%+v", last.Op.Actor)
		}
	})

	t.Run("B0402-T6 伪造 actor 无效", func(t *testing.T) {
		g := newGraphFixture(t)
		gid := string(g.create(t, "伪造图").Graph.ID)
		g.addJoin(t, gid, opsOther, "01JCN00000000000000000000D")

		// 请求体带 actor：严格解码拒绝。
		rec := g.do(http.MethodPost, "/api/v1/graphs/"+gid+"/undo",
			[]byte(`{"branch":"main","actor":{"kind":"user","id":"other"}}`), withCookie(g.cookie), withOrigin(localOrigin))
		wantStatus(t, rec, http.StatusBadRequest, "请求体带 actor")

		// 用 local 的会话撤销：动不了 other 的 Op；无可撤销归一为 200 加空 applied（B.06.00 T4）。
		rec = g.do(http.MethodPost, "/api/v1/graphs/"+gid+"/undo", []byte(`{"branch":"main"}`), withCookie(g.cookie), withOrigin(localOrigin))
		wantStatus(t, rec, http.StatusOK, "local 撤销没有可撤销的 Op")
		var undoOut gen.OpsApplied
		must(t, json.Unmarshal(rec.Body.Bytes(), &undoOut))
		if undoOut.Applied == nil || len(undoOut.Applied) != 0 {
			t.Errorf("不应撤销别人的 Op，applied 必须为空数组：%s", rec.Body.String())
		}
		for _, r := range g.history(t, gid) {
			if r.Undone {
				t.Errorf("别人的 Op 被撤销了：%+v", r)
			}
		}

		// 未鉴权：401。
		rec = g.do(http.MethodGet, "/api/v1/graphs/"+gid+"/ops", nil)
		wantStatus(t, rec, http.StatusUnauthorized, "未鉴权读历史")
	})
}
