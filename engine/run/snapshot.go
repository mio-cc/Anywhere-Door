package run

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/gen"
)

// 冻结预检拒绝的原因（E.16.01 §7，K280）。
const (
	ReasonExecutorMissing  = "executor_missing"
	ReasonParamUnsupported = "param_unsupported"
)

// SnapshotOptions 是调用方已选定的运行输入；冻结不取时钟、不生成种子、不查授权。
type SnapshotOptions struct {
	Inputs   map[string]json.RawMessage `json:"inputs,omitempty"`
	Mandates []gen.Mandate              `json:"mandates,omitempty"`
	Budget   *gen.Budget                `json:"budget,omitempty"`
	Seed     int64                      `json:"seed"`
}

// SnapshotRecord 是存进工作区的快照记录；图 ID、分支、版本在 Graph 内。
type SnapshotRecord struct {
	Graph        *gen.Graph `json:"graph"`
	RegistryHash string     `json:"registry_hash"`
	SnapshotOptions
}

// Snapshot 是启动冻结的结果（E.16.01 §4）。Graph、View 只读。
type Snapshot struct {
	GraphID      string
	GraphVersion int64
	Graph        *graph.Frozen
	View         schema.View
	RegistryHash string
	Record       SnapshotRecord
	Diags        []gen.Diag // 成功时保留 ForRun 的 warn
}

// Restore 用同一代注册表重建只读图和视图；哈希不同时拒绝。
func (r SnapshotRecord) Restore(reg *schema.Registry) (*graph.Frozen, schema.View, error) {
	if reg == nil || r.Graph == nil || r.RegistryHash == "" {
		return nil, nil, errors.New("run snapshot: missing graph or registry")
	}
	v := reg.Snapshot()
	if v.Hash() != r.RegistryHash {
		return nil, nil, fmt.Errorf("run snapshot: registry %s required, have %s", r.RegistryHash, v.Hash())
	}
	g, err := graph.FromDoc(r.Graph)
	if err != nil {
		return nil, nil, fmt.Errorf("run snapshot: load graph: %w", err)
	}
	return g.Freeze(), v, nil
}

// ValidationError：全图校验有 error（422 invalid_graph，details 为 diags）。
type ValidationError struct{ Diags []gen.Diag }

func (*ValidationError) Code() gen.ApiErrorCode    { return gen.ErrCodeInvalidGraph }
func (e *ValidationError) Details() map[string]any { return map[string]any{"diags": e.Diags} }
func (e *ValidationError) Error() string {
	var ms []string
	for _, d := range e.Diags {
		if d.Level == gen.DiagLevelError {
			ms = append(ms, string(d.Code))
		}
	}
	return "run freeze: invalid graph: " + strings.Join(ms, ",")
}

// UnsupportedError：冻结预检拒绝（422 run_unsupported，details 为 {node, reason, param?}）。
// 只报第一个被拒绝的节点（按作用域、节点 ID 的稳定顺序）。
type UnsupportedError struct {
	Node   gen.Ulid
	Reason string
	Param  *string
	Diags  []gen.Diag // 执行器给出的诊断，供日志
}

func (*UnsupportedError) Code() gen.ApiErrorCode { return gen.ErrCodeRunUnsupported }
func (e *UnsupportedError) Details() map[string]any {
	d := map[string]any{"node": e.Node, "reason": e.Reason}
	if e.Param != nil {
		d["param"] = *e.Param
	}
	return d
}
func (e *UnsupportedError) Error() string {
	s := fmt.Sprintf("run freeze: unsupported node %s: %s", e.Node, e.Reason)
	if e.Param != nil {
		s += " (" + *e.Param + ")"
	}
	return s
}

// FreezeSnapshot 是启动的无副作用门：成功后才可存快照、建 run、写事件。
// 顺序：全量校验（零 error）→ 钉住引用 → 逐节点按执行器注册表预检。不按类型名分支。
func FreezeSnapshot(g *graph.Graph, reg *schema.Registry, executors *exec.Registry, opts SnapshotOptions) (*Snapshot, error) {
	if g == nil || reg == nil || executors == nil {
		return nil, errors.New("run freeze: graph, schema registry and executor registry required")
	}
	v := reg.Snapshot()
	f := g.Freeze()
	ds := schema.Validate(f.Graph(), v, schema.Opts{ForRun: true})
	if schema.HasError(ds) {
		return nil, &ValidationError{Diags: ds}
	}
	doc := f.Doc()
	if pinRefs(&doc.Root, v) {
		eff, err := graph.FromDoc(doc)
		if err != nil {
			return nil, fmt.Errorf("run freeze: reload pinned graph: %w", err)
		}
		f = eff.Freeze()
	}
	for _, scope := range f.Scopes() {
		for _, n := range scope.Nodes() {
			e, ok := executors.Lookup(string(n.Type))
			if !ok {
				return nil, &UnsupportedError{Node: n.ID, Reason: ReasonExecutorMissing}
			}
			var errs []gen.Diag
			for _, d := range e.Validate(n, f.Graph(), v) {
				if d.Level == gen.DiagLevelError {
					errs = append(errs, d)
				} else {
					ds = append(ds, d)
				}
			}
			if len(errs) > 0 {
				u := &UnsupportedError{Node: n.ID, Reason: ReasonParamUnsupported, Diags: errs}
				for _, d := range errs {
					if d.Param != nil {
						p := *d.Param
						u.Param = &p
						break
					}
				}
				return nil, u
			}
		}
	}
	schema.Sort(ds)
	rec := SnapshotRecord{Graph: doc, RegistryHash: v.Hash()}
	// 深拷贝调用方的输入、预算、授权书，并确认能写成 JSON。
	b, err := json.Marshal(opts)
	if err != nil {
		return nil, fmt.Errorf("run freeze: encode options: %w", err)
	}
	if err = json.Unmarshal(b, &rec.SnapshotOptions); err != nil {
		return nil, fmt.Errorf("run freeze: decode options: %w", err)
	}
	return &Snapshot{GraphID: f.ID(), GraphVersion: f.Version(), Graph: f, View: v, RegistryHash: rec.RegistryHash, Record: rec, Diags: ds}, nil
}

// pinRefs 把定义声明的引用参数钉成具体版本（E1401-T2）：rolecard_ref 的 @latest 或 pin=link，recipe_ref 的裸名。
func pinRefs(s *gen.Subgraph, v schema.View) bool {
	changed := false
	for i := range s.Nodes {
		n := &s.Nodes[i]
		if n.Children != nil && pinRefs(n.Children, v) {
			changed = true
		}
		def, ok := v.NodeDef(string(n.Type))
		if !ok {
			continue
		}
		var p map[string]json.RawMessage
		if n.Params != nil {
			p = *n.Params
		}
		for k, pd := range def.Params {
			if pd.Type != "rolecard_ref" && pd.Type != "recipe_ref" {
				continue
			}
			raw, ok := p[k]
			if !ok {
				raw = pd.Default
			}
			ref := jsonString(raw)
			if ref == "" {
				continue
			}
			name, version, qualified := strings.Cut(ref, "@")
			var pinned string
			switch pd.Type {
			case "rolecard_ref":
				link := jsonString(p["pin"]) == "link"
				if !qualified || (version != "latest" && !link) {
					continue
				}
				if c, ok := v.RoleCard(name); ok {
					pinned = fmt.Sprintf("%s@%d", c.Name, c.Version)
				}
			case "recipe_ref":
				if !qualified {
					if r, ok := v.Recipe(ref); ok {
						pinned = fmt.Sprintf("%s@%d", r.Name, r.Version)
					}
				}
			}
			if pinned == "" || pinned == ref {
				continue
			}
			if p == nil {
				p = make(map[string]json.RawMessage)
				n.Params = &p
			}
			enc, err := json.Marshal(pinned)
			if err != nil {
				continue // string 总能编码；不可能发生
			}
			p[k] = enc
			changed = true
		}
	}
	return changed
}

func jsonString(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}
