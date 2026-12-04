package branch_test

import (
	"encoding/json"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/branch"
	"github.com/mio-cc/anywhere-door/engine/exec/exectest"
	"github.com/mio-cc/anywhere-door/gen"
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestBranch(t *testing.T) {
	e := branch.Executor{}
	t.Run("E1408-T1 两个方向", func(t *testing.T) {
		for _, b := range []bool{false, true} {
			v := exec.Value{Type: "T", Data: map[string]any{"achieved": b}, Ref: "ref", Taint: true, TaintSrc: []string{"外部"}, Partial: true, Inherit: map[string]any{"x": 1}}
			in := exec.Inputs{{Port: "value", Value: v}}
			run := func(f exectest.Fixture, port string) string {
				t.Helper()
				rc := exectest.New(t.Context(), e, f)
				out, err := e.Run(rc, in)
				if err != nil || len(out) != 1 || !reflect.DeepEqual(out[port], v) {
					t.Fatal(port, out, err)
				}
				k, ok := e.CacheKey(rc, in)
				if !ok {
					t.Fatal("无键")
				}
				return k
			}
			port := "no"
			if b {
				port = "yes"
			}
			run(exectest.Fixture{}, port)
			var n int64 = 3
			f := exectest.Fixture{Params: exec.Params{"when": "round == 3 && meta.flag"}, Meta: map[string]any{"flag": true}, Loc: gen.Loc{Scopes: &[]gen.LocScopesItem{{Iter: &gen.Iter{Round: &n}}}}}
			key := run(f, "yes")
			n = 1
			if key == run(f, "no") {
				t.Fatal("轮次未计入键")
			}
			n = 3
			f.Meta["flag"] = false
			if key == run(f, "no") {
				t.Fatal("元数据未计入键")
			}
		}
	})
	t.Run("E1408-T3 非布尔与禁用调用", func(t *testing.T) {
		for _, s := range []string{`"text"`, `missing == true`, `(`, `len([1]) > 0`, `foo()`, `value.run()`} {
			rc := exectest.New(t.Context(), e, exectest.Fixture{Params: exec.Params{"when": s}})
			out, err := e.Run(rc, exec.Inputs{{Port: "value", Value: exec.Value{Data: map[string]any{}}}})
			if len(out) != 0 || exec.ClassOf(err) != gen.FailureClassUserInput {
				t.Fatal(s, out, err)
			}
			if s == `"text"` && !strings.Contains(err.Error(), "不是真或假") {
				t.Fatal(err)
			}
		}
	})
}

// TestBranchCacheLossless 固定冻结 JSON 输入，不启动缓存仓库或调度器。
func TestBranchCacheLossless(t *testing.T) {
	t.Run("E1408-T4 缓存键无损性", func(t *testing.T) {
		e := branch.Executor{}
		key := func(t *testing.T, f exectest.Fixture, in exec.Inputs) string {
			t.Helper()
			rc := exectest.New(t.Context(), e, f)
			k, ok := e.CacheKey(rc, in)
			if !ok || k == "" {
				t.Fatalf("正常冻结 JSON 必须可缓存：key=%q ok=%v", k, ok)
			}
			return k
		}
		fresh := func(t *testing.T, f exectest.Fixture, in exec.Inputs, port string) exec.Outputs {
			t.Helper()
			before, err := json.Marshal([]any{f.Params, in, f.Meta, f.Loc})
			if err != nil {
				t.Fatal(err)
			}
			out, err := e.Run(exectest.New(t.Context(), e, f), in)
			if err != nil || len(out) != 1 {
				t.Fatalf("Run = %v, %v", out, err)
			}
			if v, ok := out[port]; !ok || !reflect.DeepEqual(v, in[0].Value) {
				t.Fatalf("出口 %s 未完整透传：%v", port, out)
			}
			after, err := json.Marshal([]any{f.Params, in, f.Meta, f.Loc})
			if err != nil || string(before) != string(after) {
				t.Fatal("运行改动了冻结输入", err)
			}
			return out
		}
		plain := func(data any) exec.Inputs {
			return exec.Inputs{{Port: "value", Value: exec.Value{Type: "任意", Data: data}}}
		}
		always := exectest.Fixture{Params: exec.Params{"when": "true"}}
		const a, b int64 = 9007199254740992, 9007199254740993
		for _, numbers := range []struct {
			name string
			x, y any
		}{
			{"json-number", json.Number("9007199254740992"), json.Number("9007199254740993")},
			{"int64", a, b},
		} {
			for _, place := range []string{"data", "nested-list", "inherit"} {
				t.Run(numbers.name+"/"+place, func(t *testing.T) {
					makeInput := func(n any) exec.Inputs {
						in := plain(map[string]any{"fixed": true})
						switch place {
						case "data":
							in[0].Value.Data = map[string]any{"n": n}
						case "nested-list":
							in[0].Value.Data = []any{map[string]any{"items": []any{n}}}
						case "inherit":
							in[0].Value.Inherit = map[string]any{"policy": map[string]any{"limit": n}}
						}
						return in
					}
					x, y := makeInput(numbers.x), makeInput(numbers.y)
					if key(t, always, x) == key(t, always, y) {
						t.Fatal("不同大整数碰撞")
					}
					if reflect.DeepEqual(fresh(t, always, x, "yes"), fresh(t, always, y, "yes")) {
						t.Fatal("对照输出应保持不同的完整值")
					}
				})
			}
		}
		t.Run("求值环境", func(t *testing.T) {
			in := plain(map[string]any{"fixed": true})
			loc := func(n int64) gen.Loc {
				return gen.Loc{Scopes: &[]gen.LocScopesItem{{Iter: &gen.Iter{Round: &n}}}}
			}
			for _, mode := range []string{"round", "meta"} {
				x, y := exectest.Fixture{}, exectest.Fixture{}
				if mode == "round" {
					x.Params = exec.Params{"when": "round == 9007199254740992"}
					y.Params = x.Params
					x.Loc, y.Loc = loc(a), loc(b)
				} else {
					x.Params = exec.Params{"when": "meta.n == 9007199254740992"}
					y.Params = x.Params
					x.Meta, y.Meta = map[string]any{"n": a}, map[string]any{"n": b}
				}
				if key(t, x, in) == key(t, y, in) {
					t.Fatal(mode, "精度边界未进入键")
				}
				fresh(t, x, in, "yes")
				fresh(t, y, in, "no")
			}
			// 参数数字仅验证 CacheKey 的完整覆盖，不扩展节点可运行参数。
			x := exectest.Fixture{Params: exec.Params{"when": "true", "key_only": a}}
			y := exectest.Fixture{Params: exec.Params{"when": "true", "key_only": b}}
			if key(t, x, in) == key(t, y, in) {
				t.Fatal("Params 大整数碰撞")
			}
			no := exectest.Fixture{Params: exec.Params{"when": "false"}}
			if key(t, always, in) == key(t, no, in) {
				t.Fatal("表达式未进入键")
			}
			fresh(t, no, in, "no")
		})
		t.Run("完整输入与元数据", func(t *testing.T) {
			base := func() exec.Inputs {
				return exec.Inputs{{Port: "value", Slot: "in[2]", EdgeID: "01J00000000000000000000001", From: gen.PortRef{Node: "01J00000000000000000000002", Port: "out"}, Value: exec.Value{Type: "任意", Data: map[string]any{"n": 1}, Ref: "ws://sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", TaintSrc: []string{"source"}, Inherit: map[string]any{"limit": 1}}}}
			}
			changes := []struct {
				name   string
				change func(exec.Inputs)
				run    bool
			}{
				{"type", func(in exec.Inputs) { in[0].Value.Type = "不同类型@1" }, true},
				{"ref", func(in exec.Inputs) {
					in[0].Value.Ref = "ws://sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
				}, true},
				{"taint", func(in exec.Inputs) { in[0].Value.Taint = true }, true},
				{"sources", func(in exec.Inputs) { in[0].Value.TaintSrc = []string{"other"} }, true},
				{"partial", func(in exec.Inputs) { in[0].Value.Partial = true }, true},
				{"inherit", func(in exec.Inputs) { in[0].Value.Inherit["limit"] = 2 }, true},
				{"port", func(in exec.Inputs) { in[0].Port = "other" }, false},
				{"slot", func(in exec.Inputs) { in[0].Slot = "in[10]" }, false},
				{"edge", func(in exec.Inputs) { in[0].EdgeID = "01J00000000000000000000003" }, false},
				{"source-node", func(in exec.Inputs) { in[0].From.Node = "01J00000000000000000000004" }, false},
				{"source-port", func(in exec.Inputs) { in[0].From.Port = "other" }, false},
			}
			original := key(t, always, base())
			for _, tc := range changes {
				t.Run(tc.name, func(t *testing.T) {
					in := base()
					tc.change(in)
					if key(t, always, in) == original {
						t.Fatal("改变完整输入后复用了旧键")
					}
					if tc.run {
						fresh(t, always, in, "yes")
					}
				})
			}
			in := append(base(), plain(2)...)
			reversed := exec.Inputs{in[1], in[0]}
			if key(t, always, in) == key(t, always, reversed) {
				t.Fatal("输入次序丢失")
			}
		})
		t.Run("稳定性与null", func(t *testing.T) {
			makeMap := func(reverse bool) map[string]any {
				m := map[string]any{}
				if reverse {
					m["b"] = []any{1, nil}
					m["a"] = json.Number("9007199254740993")
				} else {
					m["a"] = json.Number("9007199254740993")
					m["b"] = []any{1, nil}
				}
				return m
			}
			x, y := plain(makeMap(false)), plain(makeMap(true))
			x[0].Value.Inherit, y[0].Value.Inherit = makeMap(false), makeMap(true)
			fx := exectest.Fixture{Params: exec.Params(makeMap(false)), Meta: makeMap(false)}
			fy := exectest.Fixture{Params: exec.Params(makeMap(true)), Meta: makeMap(true)}
			first := key(t, fx, x)
			if first != key(t, fy, y) || first != key(t, fx, x) {
				t.Fatal("对象键顺序或重分配改变键")
			}
			null := plain(nil)
			k := key(t, always, null)
			if k == key(t, always, plain(map[string]any{})) || k == key(t, always, plain([]any{})) {
				t.Fatal("null 与空容器碰撞")
			}
			fresh(t, always, null, "yes")
			defaultKey := key(t, exectest.Fixture{}, null)
			if defaultKey != key(t, exectest.Fixture{}, null) {
				t.Fatal("nil 参数/元数据不稳定")
			}
			if key(t, always, plain([]any{1, 2})) == key(t, always, plain([]any{2, 1})) {
				t.Fatal("数组次序被折叠")
			}
		})
		t.Run("失败闭锁", func(t *testing.T) {
			cycle := map[string]any{}
			cycle["self"] = cycle
			for _, v := range []any{math.NaN(), math.Inf(1), math.Inf(-1), json.Number("not-a-number"), json.Number("1e1000"), func() {}, make(chan int), cycle} {
				for _, place := range []string{"data", "inherit", "params", "meta"} {
					in, f := plain(nil), exectest.Fixture{Params: exec.Params{"when": "true"}}
					switch place {
					case "data":
						in[0].Value.Data = v
					case "inherit":
						in[0].Value.Inherit = map[string]any{"nested": v}
					case "params":
						f.Params["key_only"] = v
					case "meta":
						f.Meta = map[string]any{"nested": v}
					}
					k, ok := e.CacheKey(exectest.New(t.Context(), e, f), in)
					if ok || k != "" {
						t.Fatalf("%s 非JSON/超范围值生成了可用键：%q %v", place, k, ok)
					}
				}
			}
		})
		t.Run("只读一次无外部能力", func(t *testing.T) {
			probe := &branchKeyProbe{p: exec.Params{"when": "true"}, meta: map[string]any{"x": 1}}
			in := plain(json.Number("9007199254740993"))
			before, _ := json.Marshal([]any{probe.p, in, probe.meta})
			k, ok := e.CacheKey(probe, in)
			if !ok || k == "" || probe.reads != [3]int{1, 1, 1} {
				t.Fatalf("key=%q ok=%v reads=%v", k, ok, probe.reads)
			}
			after, _ := json.Marshal([]any{probe.p, in, probe.meta})
			if string(before) != string(after) {
				t.Fatal("查键修改了输入")
			}
		})
	})
}

// 其余嵌入方法均为nil，若查键取模型/工具/blob/时钟等能力会立即失败。
type branchKeyProbe struct {
	exec.RunCtx
	p     exec.Params
	meta  map[string]any
	loc   gen.Loc
	reads [3]int
}

func (p *branchKeyProbe) Params() exec.Params  { p.reads[0]++; return p.p }
func (p *branchKeyProbe) Meta() map[string]any { p.reads[1]++; return p.meta }
func (p *branchKeyProbe) Loc() gen.Loc         { p.reads[2]++; return p.loc }
