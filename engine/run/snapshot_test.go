package run_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/exectest"
	"github.com/mio-cc/anywhere-door/engine/exec/join"
	"github.com/mio-cc/anywhere-door/engine/exec/resource"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/run"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/gen"
)

func snapRegistry(t *testing.T) *schema.Registry {
	t.Helper()
	r := schema.NewRegistry(schema.Options{})
	if err := r.LoadBuiltin(os.DirFS("../../schema")); err != nil {
		t.Fatal(err)
	}
	return r
}

func snapNode(id int, typ gen.NodeTypeRef, p map[string]json.RawMessage) gen.Node {
	return gen.Node{ID: gen.Ulid(fmt.Sprintf("%026d", id)), Type: typ, Params: &p}
}

func snapLoad(t *testing.T, d *gen.Graph) *graph.Graph {
	t.Helper()
	g, err := graph.FromDoc(d)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func snapGraph(t *testing.T, nodes ...gen.Node) *graph.Graph {
	t.Helper()
	return snapLoad(t, &gen.Graph{ID: "00000000000000000000000099", Version: 7, Branch: "main", SchemaVersion: "1.0", Root: gen.Subgraph{Nodes: nodes, Edges: []gen.Edge{}}})
}

func snapRegister(t *testing.T, r *exec.Registry, e exec.Executor) {
	t.Helper()
	if err := r.Register(e); err != nil {
		t.Fatal(err)
	}
}

func publishCards(t *testing.T, r *schema.Registry, versions ...int64) {
	t.Helper()
	p := &schema.Package{Name: "test-cards", Version: fmt.Sprintf("%d.0.0", versions[len(versions)-1])}
	for _, n := range versions {
		p.RoleCards = append(p.RoleCards, &gen.Rolecard{Name: "检查员", Version: n, Identity: fmt.Sprintf("检查员第%d版", n), Mission: "检查结果"})
	}
	if err := r.Install(p); err != nil {
		t.Fatal(err)
	}
}

func runCard(t *testing.T, g *graph.Frozen, v schema.View, e exec.Executor, id gen.Ulid, want string) {
	t.Helper()
	n, ok := g.Node(string(id))
	if !ok {
		t.Fatal(id)
	}
	p := exec.Params{}
	for k, raw := range *n.Params {
		var x any
		if err := json.Unmarshal(raw, &x); err != nil {
			t.Fatal(err)
		}
		p[k] = x
	}
	if p["rolecard"] != "检查员@"+want {
		t.Fatalf("冻结图参数：%v", p)
	}
	rc := exectest.New(t.Context(), e, exectest.Fixture{View: v, Node: n, Params: p})
	out, err := e.Run(rc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ref, ok := out["ref"].Data.(map[string]any)
	if !ok || ref["ref"] != "检查员@"+want || ref["version"] != want {
		t.Fatalf("资源输出：%#v", out)
	}
}

func TestE1401_T2_快照钉住角色卡版本(t *testing.T) {
	t.Run("E1401-T2 快照钉住角色卡版本", testE1401T2快照钉住角色卡版本)
}

func testE1401T2快照钉住角色卡版本(t *testing.T) {
	r := snapRegistry(t)
	publishCards(t, r, 1)
	es := exec.NewRegistry()
	e := &resource.Executor{}
	snapRegister(t, es, e)
	n := snapNode(1, gen.NodeTypeResource, map[string]json.RawMessage{"kind": json.RawMessage(`"角色卡"`), "pin": json.RawMessage(`"link"`), "rolecard": json.RawMessage(`"检查员@latest"`)})
	g := snapGraph(t, n)
	limit := int64(3)
	opts := run.SnapshotOptions{Inputs: map[string]json.RawMessage{"question": json.RawMessage(`"old"`)}, Budget: &gen.Budget{Calls: &limit}, Seed: 123}
	a, err := run.FreezeSnapshot(g, r, es, opts)
	if err != nil {
		t.Fatal(err)
	}
	limit = 4
	opts.Inputs["question"][1] = 'n'
	b, err := json.Marshal(a.Record)
	if err != nil {
		t.Fatal(err)
	}
	var saved run.SnapshotRecord
	if err = json.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Graph == nil || saved.Graph.Version != 7 || a.GraphVersion != 7 || a.GraphID != g.ID() ||
		string((*saved.Graph.Root.Nodes[0].Params)["rolecard"]) != `"检查员@1"` || saved.RegistryHash != a.View.Hash() ||
		saved.Seed != 123 || *saved.Budget.Calls != 3 || string(saved.Inputs["question"]) != `"old"` {
		t.Fatalf("快照记录有误：%s", b)
	}
	if err = r.Uninstall("test-cards"); err != nil {
		t.Fatal(err)
	}
	publishCards(t, r, 1, 2)
	if latest, ok := r.Live().RoleCard("检查员"); !ok || latest.Version != 2 {
		t.Fatal("未发布第二版")
	}
	if old, ok := a.View.RoleCard("检查员"); !ok || old.Version != 1 {
		t.Fatal("运行持有 live 视图")
	}
	runCard(t, a.Graph, a.View, e, n.ID, "1")
	if _, _, err = saved.Restore(r); err == nil {
		t.Fatal("不能用当前视图冒充历史注册表")
	}
	historical := snapRegistry(t)
	publishCards(t, historical, 1)
	gf, v, err := saved.Restore(historical)
	if err != nil {
		t.Fatal(err)
	}
	runCard(t, gf, v, e, n.ID, "1")
	second, err := run.FreezeSnapshot(g, r, es, run.SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	runCard(t, second.Graph, second.View, e, n.ID, "2")
	if string((*g.Doc().Root.Nodes[0].Params)["rolecard"]) != `"检查员@latest"` {
		t.Fatal("冻结覆盖了编辑文档")
	}
	for _, tc := range []struct{ pin, want string }{{`"snapshot"`, "1"}, {`"link"`, "2"}} {
		doc := g.Doc()
		p := *doc.Root.Nodes[0].Params
		p["pin"] = json.RawMessage(tc.pin)
		p["rolecard"] = json.RawMessage(`"检查员@1"`)
		s, err := run.FreezeSnapshot(snapLoad(t, doc), r, es, run.SnapshotOptions{})
		if err != nil {
			t.Fatal(err)
		}
		runCard(t, s.Graph, s.View, e, n.ID, tc.want)
	}
}

func TestE1601_T3_校验拦截_参数支持(t *testing.T) {
	t.Run("E1601-T3 校验拦截_参数支持", testE1601T3参数支持)
}

func testE1601T3参数支持(t *testing.T) {
	r := snapRegistry(t)
	es := exec.NewRegistry()
	snapRegister(t, es, join.Executor{})
	n := snapNode(1, gen.NodeTypeJoin, map[string]json.RawMessage{"shape": json.RawMessage(`"dict"`)})
	edited := snapGraph(t, n)
	if ds := schema.Validate(edited, r.Live(), schema.Opts{}); schema.HasError(ds) {
		t.Fatalf("dict 应可编辑：%v", ds)
	}
	saved := snapLoad(t, edited.Doc())
	if string((*saved.Doc().Root.Nodes[0].Params)["shape"]) != `"dict"` {
		t.Fatal("保存后 shape 不是 dict")
	}
	s, err := run.FreezeSnapshot(saved, r, es, run.SnapshotOptions{})
	var bad *run.UnsupportedError
	if s != nil || !errors.As(err, &bad) {
		t.Fatalf("%v: %v", s, err)
	}
	if bad.Code() != gen.ErrCodeRunUnsupported || bad.Node != n.ID || bad.Reason != run.ReasonParamUnsupported || bad.Param == nil || *bad.Param != "shape" {
		t.Fatalf("预检拒绝：%+v", bad)
	}
	d := bad.Details()
	if d["node"] != n.ID || d["reason"] != run.ReasonParamUnsupported || d["param"] != "shape" || len(d) != 3 {
		t.Fatalf("details：%v", d)
	}
	var vErr *run.ValidationError
	if errors.As(err, &vErr) {
		t.Fatal("预检拒绝不能归为 invalid_graph")
	}
	if string((*saved.Doc().Root.Nodes[0].Params)["shape"]) != `"dict"` {
		t.Fatal("拒绝时改写了图")
	}
	doc := saved.Doc()
	(*doc.Root.Nodes[0].Params)["shape"] = json.RawMessage(`"list"`)
	if s, err = run.FreezeSnapshot(snapLoad(t, doc), r, es, run.SnapshotOptions{}); err != nil || s == nil {
		t.Fatalf("list 应通过预检：%v", err)
	}
}

func TestE1601_T3_校验拦截_执行器注册(t *testing.T) {
	t.Run("E1601-T3 校验拦截_执行器注册", testE1601T3执行器注册)
}

func testE1601T3执行器注册(t *testing.T) {
	r := snapRegistry(t)
	defs := r.Snapshot().NodeDefs()
	if len(defs) != 13 {
		t.Fatal(len(defs))
	}
	var palette []gen.Node
	for i, def := range defs {
		palette = append(palette, snapNode(i+1, gen.NodeTypeRef(def.Name), map[string]json.RawMessage{}))
	}
	edit := snapGraph(t, palette...).Doc()
	for i := range edit.Root.Nodes {
		label := fmt.Sprintf("改名%d", i)
		edit.Root.Nodes[i].Label = &label
	}
	loaded := snapLoad(t, edit)
	for _, n := range edit.Root.Nodes {
		got, ok := loaded.Node(string(n.ID))
		if !ok || got.Type != n.Type || got.Label == nil || *got.Label != *n.Label {
			t.Fatalf("13 种节点应可加载编辑：%s", n.ID)
		}
	}
	n1 := snapNode(1, gen.NodeTypeJoin, map[string]json.RawMessage{})
	n2 := snapNode(2, gen.NodeTypeJoin, map[string]json.RawMessage{})
	g := snapGraph(t, n1, n2)
	es := exec.NewRegistry()
	snapRegister(t, es, &observedJoin{kind: string(gen.NodeTypeJoin) + "@1"})
	s, err := run.FreezeSnapshot(g, r, es, run.SnapshotOptions{})
	var bad *run.UnsupportedError
	if s != nil || !errors.As(err, &bad) || bad.Code() != gen.ErrCodeRunUnsupported || bad.Reason != run.ReasonExecutorMissing || bad.Node != n1.ID || bad.Param != nil {
		t.Fatalf("%v: %v", s, err)
	}
	if _, has := bad.Details()["param"]; has {
		t.Fatal("executor_missing 不带 param")
	}
	e := &observedJoin{kind: string(gen.NodeTypeJoin)}
	snapRegister(t, es, e)
	s, err = run.FreezeSnapshot(g, r, es, run.SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(e.ids) != 2 || e.ids[0] != n1.ID || e.ids[1] != n2.ID || e.graph != s.Graph.Graph() || e.view != s.View {
		t.Fatalf("Validate 未逐节点使用启动图和视图：%v", e.ids)
	}
}

func TestE1601_T3_校验拦截_全图校验(t *testing.T) {
	t.Run("E1601-T3 校验拦截_全图校验", testE1601T3全图校验)
}

func testE1601T3全图校验(t *testing.T) {
	r := snapRegistry(t)
	es := exec.NewRegistry()
	snapRegister(t, es, join.Executor{})
	doc := snapGraph(t, snapNode(1, gen.NodeTypeJoin, map[string]json.RawMessage{})).Doc()
	doc.Root.Edges = []gen.Edge{{ID: "00000000000000000000000003", From: gen.PortRef{Node: "00000000000000000000000004", Port: "collected"}, To: gen.PortRef{Node: doc.Root.Nodes[0].ID, Port: "in[0]"}}}
	s, err := run.FreezeSnapshot(snapLoad(t, doc), r, es, run.SnapshotOptions{})
	var bad *run.ValidationError
	if s != nil || !errors.As(err, &bad) || bad.Code() != gen.ErrCodeInvalidGraph {
		t.Fatal(err)
	}
	if _, ok := bad.Details()["diags"]; !ok {
		t.Fatal("invalid_graph 应带 diags")
	}
	for _, d := range bad.Diags {
		if d.Code == gen.DiagV05 && d.Level == gen.DiagLevelError {
			return
		}
	}
	t.Fatal(bad.Diags)
}

type observedJoin struct {
	join.Executor
	kind  string
	ids   []gen.Ulid
	graph *graph.Graph
	view  schema.View
}

func (e *observedJoin) Kind() string { return e.kind }
func (e *observedJoin) Validate(n *graph.Node, g *graph.Graph, v schema.View) []gen.Diag {
	e.ids = append(e.ids, n.ID)
	e.graph, e.view = g, v
	return e.Executor.Validate(n, g, v)
}
