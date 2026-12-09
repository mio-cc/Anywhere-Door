package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/obs"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/gen"
)

func runRef(n int) gen.WsRef { return gen.WsRef(fmt.Sprintf("ws://sha256:%064x", n)) }

func rawJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	must(t, err)
	return b
}

// seedRun 在存储里写一条已结束的运行、一行节点投影和该执行的事件，返回运行 ID 与执行键。
func (g *graphFixture) seedRun(t *testing.T) (string, string) {
	t.Helper()
	gr := g.create(t, "运行图")
	st := g.s.app.Engine().Store()
	runID := gen.Ulid("01JZ0000000000000000000301")
	nodeID := gen.Ulid("01JZ0000000000000000000302")
	if _, err := st.Runs().Create(ctx, gen.RunMeta{ID: runID, GraphID: gr.Graph.ID, Branch: "main", GraphVersion: gr.Graph.Version,
		CreatedAt: gen.Timestamp{Time: graphT0}, StartedBy: opsUser, Status: gen.RunStatusFailed, Kind: "run"}); err != nil {
		t.Fatal(err)
	}
	loc := gen.Loc{NodeID: nodeID, Path: "root/a"}
	key := detailExecKey(t, g, string(runID), loc)
	st1 := gen.Timestamp{Time: graphT0.Add(time.Second)}
	nerr := &gen.NodeError{Class: gen.FailureClassCancelled, Code: "x", Message: "m"}
	must(t, st.Runs().PutNodeStates(ctx, string(runID), []gen.NodeStateRow{
		{ExecKey: key, NodeID: nodeID, Loc: loc, State: gen.NodeStateFailed, Attempt: 1, StartedAt: &st1, Error: nerr}}))
	ev := func(k gen.RunEventKind, d any) gen.RunEvent {
		l := loc
		return gen.RunEvent{RunID: runID, Kind: k, Loc: &l, Actor: opsUser, Ts: gen.Timestamp{Time: graphT0}, Data: rawJSON(t, d)}
	}
	_, err := st.Events().AppendRun(ctx, string(runID), []gen.RunEvent{
		ev(gen.EvNodeInput, gen.DataNodeInput{Port: rawJSON(t, "in"), ValueRef: runRef(1)}),
		ev(gen.EvPromptRendered, gen.DataPromptRendered{Ref: runRef(2), Segments: rawJSON(t, []any{})}),
		ev(gen.EvNodeOutput, gen.DataNodeOutput{Port: rawJSON(t, "out"), ValueRef: runRef(3)}),
	})
	must(t, err)
	return string(runID), key
}

// detailExecKey 取产品层投影使用的执行键（C.06.05-R5）；只在测试里引用内核导出函数造数据。
func detailExecKey(t *testing.T, _ *graphFixture, _ string, loc gen.Loc) string {
	t.Helper()
	return obs.ExecKey(loc)
}

const (
	blockPkg  = "b0403-t1-fixture"
	blockName = "测试阻塞"
	// 扩展节点按 包名/名称@主版本 登记与查找（schema nodeKey/lookupKey）；执行器按节点类型原样查找。
	blockKind = blockPkg + "/" + blockName + "@1"
)

// blockExec 是仅测试的执行器：第一次进入时关闭 entered，之后一直阻塞到运行上下文取消。
type blockExec struct {
	entered chan struct{}
	once    *sync.Once
}

func (blockExec) Kind() string                                               { return blockKind }
func (blockExec) Caps() exec.Caps                                            { return exec.Caps{} }
func (blockExec) Validate(*graph.Node, *graph.Graph, schema.View) []gen.Diag { return nil }
func (b blockExec) Run(rc exec.RunCtx, _ exec.Inputs) (exec.Outputs, error) {
	b.once.Do(func() { close(b.entered) })
	<-rc.Done()
	return nil, rc.Err()
}

// installBlockNode 用公开接口装一个扩展节点定义并注册阻塞执行器；引擎关闭（fixture Cleanup）会取消它。
func installBlockNode(t *testing.T, g *graphFixture) blockExec {
	t.Helper()
	e := g.s.app.Engine()
	entry := blockName
	impl, err := json.Marshal(gen.ImplBuiltin{Type: "builtin", Entry: &entry})
	must(t, err)
	must(t, e.Registry().Install(&schema.Package{Name: blockPkg, Version: "1.0.0", NodeDefs: []*gen.NodeDef{{
		Name: blockName, Version: "1.0", Kind: "extension", Category: "控制",
		Impl:   gen.Impl{Type: "builtin", Raw: impl},
		Params: map[string]gen.ParamDef{},
		Ports:  gen.NodeDefPorts{Inputs: map[string]gen.PortDef{}, Outputs: map[string]gen.PortDef{}},
	}}}))
	reg, err := e.Executors()
	must(t, err)
	b := blockExec{entered: make(chan struct{}), once: &sync.Once{}}
	must(t, reg.Register(b))
	return b
}

func TestB0403T1(t *testing.T) {
	t.Run("B0403-T1 启动与控制", func(t *testing.T) {
		g := newGraphFixture(t)
		gr := g.create(t, "预检图")
		nodeID := "01JZ0000000000000000000401"
		// M1 的 Join 只支持 shape=list；shape=dict 由执行器预检拒绝（engine/run start_test 同款）。
		dictP := map[string]json.RawMessage{"shape": json.RawMessage(`"dict"`)}
		res, err := g.submitAs(t, string(gr.Graph.ID), opsUser, mkTestOp(gen.OpAddNode, gen.PayloadAddNode{Scope: "root",
			Node: gen.Node{ID: gen.Ulid(nodeID), Type: gen.NodeTypeJoin, Params: &dictP}}))
		must(t, err)
		if len(res.Applied) != 1 {
			t.Fatalf("造数据失败：%+v", res)
		}

		// 冻结预检拒绝：422 run_unsupported，details 原样透传 {node, reason, param?}。
		b := rawJSON(t, gen.RunStart{GraphID: gr.Graph.ID})
		rec := g.do(http.MethodPost, "/api/v1/runs", b, withCookie(g.cookie), withOrigin(localOrigin))
		code, d := errCode(t, rec)
		if rec.Code != http.StatusUnprocessableEntity || code != gen.ErrCodeRunUnsupported {
			t.Fatalf("应 422 run_unsupported：%d %s", rec.Code, rec.Body.String())
		}
		if d["node"] != nodeID || d["reason"] == nil || d["reason"] == "" || d["param"] != "shape" {
			t.Errorf("details 应原样透传：%v", d)
		}
		// hx_runs 无记录（因此也没有 run.created：事件只属于已建的运行）。
		page, err := g.s.app.Engine().Store().Runs().List(ctx, store.RunQuery{GraphID: string(gr.Graph.ID)})
		must(t, err)
		if len(page.Items) != 0 {
			t.Errorf("预检拒绝后不应有运行记录：%+v", page.Items)
		}
		rec = g.do(http.MethodGet, "/api/v1/runs?graph_id="+string(gr.Graph.ID), nil, withCookie(g.cookie))
		wantStatus(t, rec, http.StatusOK, "运行列表")
		var lp gen.RunMetaPage
		must(t, json.Unmarshal(rec.Body.Bytes(), &lp))
		if len(lp.Items) != 0 {
			t.Errorf("列表应为空：%s", rec.Body.String())
		}

		// 请求不合法 400。
		rec = g.do(http.MethodPost, "/api/v1/runs", []byte(`{"graph_id":"x","bogus":1}`), withCookie(g.cookie), withOrigin(localOrigin))
		if c, _ := errCode(t, rec); rec.Code != http.StatusBadRequest || c != gen.ErrCodeBadRequest {
			t.Errorf("未知字段应 400：%d %s", rec.Code, rec.Body.String())
		}

		// 已存在的运行：概览、列表。
		runID, _ := g.seedRun(t)
		rec = g.do(http.MethodGet, "/api/v1/runs/"+runID, nil, withCookie(g.cookie))
		wantStatus(t, rec, http.StatusOK, "运行概览")
		var v gen.RunView
		must(t, json.Unmarshal(rec.Body.Bytes(), &v))
		if string(v.Meta.ID) != runID || v.Meta.Status != gen.RunStatusFailed {
			t.Errorf("概览不对：%s", rec.Body.String())
		}
		// 概览：运行不存在 404 not_found。
		rec = g.do(http.MethodGet, "/api/v1/runs/01JZ0000000000000000000499", nil, withCookie(g.cookie))
		if c, _ := errCode(t, rec); rec.Code != http.StatusNotFound || c != gen.ErrCodeNotFound {
			t.Errorf("不存在的运行概览应 404：%d %s", rec.Code, rec.Body.String())
		}

		// 成功路径：仅测试的阻塞节点，执行器进入后只在取消时返回，控制不与运行自行结束竞争。
		blk := installBlockNode(t, g)
		go2 := g.create(t, "可运行图")
		emptyP := map[string]json.RawMessage{}
		res2, err := g.submitAs(t, string(go2.Graph.ID), opsUser, mkTestOp(gen.OpAddNode, gen.PayloadAddNode{Scope: "root",
			Node: gen.Node{ID: gen.Ulid("01JZ0000000000000000000402"), Type: gen.NodeTypeRef(blockKind), Params: &emptyP}}))
		must(t, err)
		rec = g.do(http.MethodPost, "/api/v1/runs", rawJSON(t, gen.RunStart{GraphID: go2.Graph.ID}), withCookie(g.cookie), withOrigin(localOrigin))
		wantStatus(t, rec, http.StatusCreated, "启动运行")
		select {
		case <-blk.entered:
		case <-time.After(10 * time.Second):
			t.Fatal("阻塞节点应开始执行")
		}
		var started gen.RunStarted
		must(t, json.Unmarshal(rec.Body.Bytes(), &started))
		if started.RunID == "" || started.GraphVersion != res2.Version {
			t.Fatalf("RunStarted 不对：%s", rec.Body.String())
		}
		h, ok := g.s.app.Engine().Runs().Get(string(started.RunID))
		if !ok {
			t.Fatal("运行应有活动句柄")
		}
		for _, act := range []string{"pause", "resume", "cancel"} {
			rec = g.do(http.MethodPost, "/api/v1/runs/"+string(started.RunID)+"/"+act, nil, withCookie(g.cookie), withOrigin(localOrigin))
			wantStatus(t, rec, http.StatusOK, act)
			var m gen.RunMeta
			must(t, json.Unmarshal(rec.Body.Bytes(), &m))
			if m.ID != started.RunID {
				t.Errorf("%s 应返回该运行的 RunMeta：%s", act, rec.Body.String())
			}
		}
		select {
		case <-h.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("取消后运行应退出")
		}
		if fin, err := g.s.app.Engine().Store().Runs().Get(ctx, string(started.RunID)); err != nil || fin.Status != gen.RunStatusCancelled {
			t.Errorf("取消后应持久化 cancelled：%v %v", fin.Status, err)
		}

		// 列表 limit 无效：400 bad_request。
		for _, lim := range []string{"0", "201", "x"} {
			rec = g.do(http.MethodGet, "/api/v1/runs?limit="+lim, nil, withCookie(g.cookie))
			if c, _ := errCode(t, rec); rec.Code != http.StatusBadRequest || c != gen.ErrCodeBadRequest {
				t.Errorf("limit=%s 应 400：%d %s", lim, rec.Code, rec.Body.String())
			}
		}

		// 控制不存在的运行：404 not_found。
		for _, act := range []string{"pause", "resume", "cancel"} {
			rec = g.do(http.MethodPost, "/api/v1/runs/01JZ0000000000000000000499/"+act, nil, withCookie(g.cookie), withOrigin(localOrigin))
			if c, _ := errCode(t, rec); rec.Code != http.StatusNotFound || c != gen.ErrCodeNotFound {
				t.Errorf("%s 不存在的运行应 404：%d %s", act, rec.Code, rec.Body.String())
			}
		}
	})
}

func TestB0403(t *testing.T) {
	t.Run("B0403-T3 节点详情", func(t *testing.T) {
		g := newGraphFixture(t)
		runID, key := g.seedRun(t)

		rec := g.do(http.MethodGet, "/api/v1/runs/"+runID+"/nodes/"+key, nil, withCookie(g.cookie))
		wantStatus(t, rec, http.StatusOK, "节点详情")
		var d gen.NodeDetail
		must(t, json.Unmarshal(rec.Body.Bytes(), &d))
		if d.ExecKey != key || d.State != gen.NodeStateFailed || d.Error == nil || d.Error.Code != "x" {
			t.Errorf("详情状态不对：%+v", d)
		}
		if len(d.Inputs) != 1 || d.Inputs[0].ValueRef != runRef(1) || d.PromptRef == nil || *d.PromptRef != runRef(2) ||
			len(d.Outputs) != 1 || d.Outputs[0].ValueRef != runRef(3) {
			t.Errorf("大内容应只给引用：%s", rec.Body.String())
		}

		// 节点快照：成功与运行不存在。
		rec = g.do(http.MethodGet, "/api/v1/runs/"+runID+"/nodes", nil, withCookie(g.cookie))
		wantStatus(t, rec, http.StatusOK, "节点快照")
		var snap gen.NodeSnapshot
		must(t, json.Unmarshal(rec.Body.Bytes(), &snap))
		if len(snap.Items) != 1 || snap.Items[0].ExecKey != key {
			t.Errorf("节点快照不对：%s", rec.Body.String())
		}
		rec = g.do(http.MethodGet, "/api/v1/runs/01JZ0000000000000000000499/nodes", nil, withCookie(g.cookie))
		if code, _ := errCode(t, rec); rec.Code != http.StatusNotFound || code != gen.ErrCodeNotFound {
			t.Errorf("不存在的运行的节点快照应 404：%d %s", rec.Code, rec.Body.String())
		}

		rec = g.do(http.MethodGet, "/api/v1/runs/"+runID+"/nodes/nope", nil, withCookie(g.cookie))
		if code, _ := errCode(t, rec); rec.Code != http.StatusNotFound || code != gen.ErrCodeNotFound {
			t.Errorf("不存在的执行应 404 not_found：%d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("B0403-T7 blobs 权限", func(t *testing.T) {
		g := newGraphFixture(t)
		bs := g.s.app.Engine().Blobs()
		put := func(mt, body string) string {
			r, err := bs.Put(ctx, strings.NewReader(body), mt)
			must(t, err)
			return string(r)
		}
		text := put("text/plain", "ABCDEFGHIJ")
		secret := put("application/json", `{"api_key":"SENTINEL-T7","ok":1}`)
		hidden := put("text/plain", "没有被引用")
		g.create(t, text)
		g.create(t, secret)

		rec := g.do(http.MethodGet, "/api/v1/blobs/"+url.PathEscape(text), nil, withCookie(g.cookie))
		wantStatus(t, rec, http.StatusOK, "可见内容")
		if rec.Body.String() != "ABCDEFGHIJ" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") ||
			rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Accept-Ranges") != "bytes" {
			t.Errorf("内容或响应头不对：%q %v", rec.Body.String(), rec.Header())
		}

		rec = g.do(http.MethodGet, "/api/v1/blobs/"+url.PathEscape(text), nil, withCookie(g.cookie),
			func(r *http.Request) { r.Header.Set("Range", "bytes=2-4") })
		if rec.Code != http.StatusPartialContent || rec.Body.String() != "CDE" || rec.Header().Get("Content-Range") != "bytes 2-4/10" {
			t.Errorf("Range 不对：%d %q %v", rec.Code, rec.Body.String(), rec.Header())
		}

		rec = g.do(http.MethodGet, "/api/v1/blobs/"+url.PathEscape(secret), nil, withCookie(g.cookie))
		wantStatus(t, rec, http.StatusOK, "带密钥的内容")
		if strings.Contains(rec.Body.String(), "SENTINEL-T7") {
			t.Errorf("返回前没有脱敏：%s", rec.Body.String())
		}

		rec = g.do(http.MethodGet, "/api/v1/blobs/"+url.PathEscape(hidden), nil, withCookie(g.cookie))
		if c, _ := errCode(t, rec); rec.Code != http.StatusNotFound || c != gen.ErrCodeNotFound || strings.Contains(rec.Body.String(), "没有被引用") {
			t.Errorf("不可见内容应 404 not_found：%d %s", rec.Code, rec.Body.String())
		}

		// 不可满足的 Range：416。
		rec = g.do(http.MethodGet, "/api/v1/blobs/"+url.PathEscape(text), nil, withCookie(g.cookie),
			func(r *http.Request) { r.Header.Set("Range", "bytes=100-200") })
		if rec.Code != http.StatusRequestedRangeNotSatisfiable {
			t.Errorf("不可满足的 Range 应 416：%d %v", rec.Code, rec.Header())
		}

		// 真实缺失与不可见：同为 404 not_found，details 相同，不能区分。
		// runRef(99) 先挂到可读图上：引用归属可读，底层 blob 确实缺失。
		g.create(t, string(runRef(99)))
		recHidden := g.do(http.MethodGet, "/api/v1/blobs/"+url.PathEscape(hidden), nil, withCookie(g.cookie))
		recMissing := g.do(http.MethodGet, "/api/v1/blobs/"+url.PathEscape(string(runRef(99))), nil, withCookie(g.cookie))
		ch, dh := errCode(t, recHidden)
		cm, dm := errCode(t, recMissing)
		if recMissing.Code != http.StatusNotFound || cm != gen.ErrCodeNotFound || recHidden.Code != recMissing.Code || ch != cm ||
			fmt.Sprint(dh) != fmt.Sprint(dm) {
			t.Errorf("缺失与不可见应一致为 404：hidden=%d %v missing=%d %v", recHidden.Code, dh, recMissing.Code, dm)
		}

		rec = g.do(http.MethodGet, "/api/v1/blobs/not-a-ref", nil, withCookie(g.cookie))
		if c, _ := errCode(t, rec); rec.Code != http.StatusBadRequest || c != gen.ErrCodeBadRequest {
			t.Errorf("坏引用应 400 bad_request：%d %s", rec.Code, rec.Body.String())
		}

		rec = g.do(http.MethodGet, "/api/v1/blobs/"+url.PathEscape(text), nil)
		if rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), "ABCDEFGHIJ") {
			t.Errorf("未鉴权应 401：%d %s", rec.Code, rec.Body.String())
		}
	})
}
