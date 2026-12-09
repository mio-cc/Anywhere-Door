package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine"
	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
	"github.com/mio-cc/anywhere-door/gen"
	"github.com/mio-cc/anywhere-door/internal/app/assets"
)

type denySecrets struct{ calls *int }

func (d denySecrets) Resolve(context.Context, string) (string, error) {
	if d.calls != nil {
		*d.calls++
	}
	return "", errors.New("测试不取密钥")
}

func newEngine(t *testing.T, mc engine.ModelConfig, calls *int) *engine.Engine {
	t.Helper()
	return newEngineWith(t, mc, calls, nil)
}

// newEngineWith 同 newEngine，另把 lg 注入 Engine.Deps.Logger（nil 时用内核缺省）。
func newEngineWith(t *testing.T, mc engine.ModelConfig, calls *int, lg *slog.Logger) *engine.Engine {
	t.Helper()
	bs, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := memstore.New()
	t.Cleanup(func() { _ = st.Close() })
	e, err := engine.New(engine.Deps{Store: st, Blobs: bs, Clock: sched.NewVirtualClock(time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)),
		Secrets: denySecrets{calls}, Assets: assets.FS, Models: mc, Instance: "test", Logger: lg})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	return e
}

func extPkg(name string) *schema.Package {
	desc := "扩展测试节点"
	return &schema.Package{Name: name, Version: "1.0.0", NodeDefs: []*gen.NodeDef{{
		Name: name + "节点", Version: "1.0", Kind: "composite", Category: "扩展", Description: &desc,
		Impl:   gen.Impl{Type: "builtin", Raw: json.RawMessage(`{"type":"builtin"}`)},
		Params: map[string]gen.ParamDef{"n": {Type: "integer", Label: "数量"}},
		Ports: gen.NodeDefPorts{Inputs: map[string]gen.PortDef{"in": {Type: "任意"}},
			Outputs: map[string]gen.PortDef{"out": {Type: "方案@1"}}},
	}}}
}

func TestB0608(t *testing.T) {
	t.Run("B0608-T1 四类目录与快照", func(t *testing.T) {
		ctx := t.Context()
		e := newEngine(t, engine.ModelConfig{}, nil)
		s := New(e, nil)
		nodes, h1, err := s.NodeDefs(ctx, DefQuery{})
		if err != nil || len(nodes) != 13 || h1 != e.Registry().Snapshot().Hash() {
			t.Fatalf("节点：%d %v hash一致=%v", len(nodes), err, h1 == e.Registry().Snapshot().Hash())
		}
		for _, n := range nodes {
			if n.Package != "core" || string(n.Ref) != n.Def.Name {
				t.Errorf("内置节点归属不对：%s %s", n.Ref, n.Package)
			}
		}
		if ty, _, err := s.Types(ctx, ""); err != nil || len(ty) != 17 {
			t.Errorf("类型 %d %v", len(ty), err)
		}
		if rc, _, err := s.Recipes(ctx); err != nil || len(rc) != 6 {
			t.Errorf("配方 %d %v", len(rc), err)
		}
		if ro, _, err := s.RoleCards(ctx); err != nil || len(ro) != 7 {
			t.Errorf("角色卡 %d %v", len(ro), err)
		}
		d, hd, err := s.NodeDef(ctx, "Agent")
		if err != nil || d.Ref != "Agent" || hd != h1 {
			t.Fatalf("Agent 详情：%+v %v", d.Ref, err)
		}
		d.Def.Params["污染"] = gen.ParamDef{Type: "string"}
		d.Def.Name = "改了"
		if again, _, _ := s.NodeDef(ctx, "Agent"); again.Def.Name != "Agent" {
			t.Error("修改响应污染了注册表")
		} else if _, bad := again.Def.Params["污染"]; bad {
			t.Error("修改响应 map 污染了注册表")
		}
		if _, _, err := s.NodeDef(ctx, "没有"); !errors.Is(err, ErrNotFound) {
			t.Errorf("不存在要 ErrNotFound：%v", err)
		}

		if err := e.Registry().Install(extPkg("pa")); err != nil {
			t.Fatal(err)
		}
		nodes2, h2, err := s.NodeDefs(ctx, DefQuery{})
		if err != nil || len(nodes2) != 14 || h2 == h1 || h2 != e.Registry().Snapshot().Hash() {
			t.Fatalf("安装后：%d %v", len(nodes2), err)
		}
		x, _, err := s.NodeDef(ctx, "pa/pa节点@1")
		if err != nil || x.Package != "pa" || x.Ref != "pa/pa节点@1" || x.Def.Version != "1.0" {
			t.Errorf("扩展详情：%+v %v", x.Ref, err)
		}
		if f, _, _ := s.NodeDefs(ctx, DefQuery{Category: "扩展"}); len(f) != 1 || f[0].Ref != "pa/pa节点@1" {
			t.Errorf("category 筛选：%d", len(f))
		}
		if f, _, _ := s.NodeDefs(ctx, DefQuery{Q: "  扩展测试 "}); len(f) != 1 {
			t.Errorf("q 描述筛选：%d", len(f))
		}
		f, _, _ := s.NodeDefs(ctx, DefQuery{Q: "AGENT"})
		hasAgent := false
		for i, it := range f {
			desc := ""
			if it.Def.Description != nil {
				desc = *it.Def.Description
			}
			if !strings.Contains(strings.ToLower(string(it.Ref)+"\x00"+it.Def.Name+"\x00"+desc), "agent") {
				t.Errorf("q 命中了不含 agent 的项：%s", it.Ref)
			}
			if i > 0 && f[i-1].Ref >= it.Ref {
				t.Error("筛选结果要保持 Ref 字符串序")
			}
			hasAgent = hasAgent || it.Ref == "Agent"
		}
		if !hasAgent {
			t.Errorf("q 不区分大小写应命中 Agent：%d 项", len(f))
		}
		if f, _, _ := s.NodeDefs(ctx, DefQuery{Category: "扩展", Q: "Agent"}); f == nil || len(f) != 0 {
			t.Error("多条件应取交集且空结果非 nil")
		}
	})
}

var _ = llm.Target{}

func tref(s string) *gen.TypeRef { r := gen.TypeRef(s); return &r }
func sref(s string) *string      { return &s }

func role(name string, ext string, mission string, method ...string) *gen.Rolecard {
	c := &gen.Rolecard{Name: name, Version: 1, Identity: name + "身份", Mission: mission}
	if ext != "" {
		c.Extends = sref(ext)
	}
	if method != nil {
		c.Method = &method
	}
	return c
}

func TestB0608T2(t *testing.T) {
	t.Run("B0608-T2 类型链和角色卡继承", func(t *testing.T) {
		ctx := t.Context()
		e := newEngine(t, engine.ModelConfig{}, nil)
		s := New(e, nil)
		root := &gen.TypeDef{Name: "pt根", Major: 1, Minor: 0}
		mid := &gen.TypeDef{Name: "pt中", Major: 1, Minor: 0, Extends: tref("pt根@1")}
		leaf := &gen.TypeDef{Name: "pt叶", Major: 1, Minor: 0, Extends: tref("pt中@1")}
		cards := []*gen.Rolecard{
			role("pt父卡", "", "父使命", "父方法"),
			role("pt子卡", "pt父卡@1", "", "子方法"),
			role("pt换卡", "pt父卡@1", "换使命", "!replace", "只这条"),
		}
		cards[1].Mission = "子使命"
		prev := ""
		for i := 0; i < 6; i++ {
			n := "pt深" + string(rune('a'+i))
			cards = append(cards, role(n, prev, "深"))
			prev = n + "@1"
		}
		if err := e.Registry().Install(&schema.Package{Name: "pt", Version: "1.0.0",
			Types: []*gen.TypeDef{root, mid, leaf}, RoleCards: cards}); err != nil {
			t.Fatal(err)
		}

		it, _, err := s.Type(ctx, "pt叶@1")
		if err != nil || it.Chain == nil || len(*it.Chain) != 2 || (*it.Chain)[0] != "pt中@1.0" || (*it.Chain)[1] != "pt根@1.0" || it.Package != "pt" {
			t.Fatalf("类型链：%+v %v", it.Chain, err)
		}
		if r, _, _ := s.Type(ctx, "pt根@1.0"); r.Chain != nil {
			t.Error("无父类型时 Chain 应省略")
		}
		sys, _, err := s.Types(ctx, "system")
		biz, _, _ := s.Types(ctx, "business")
		all, _, _ := s.Types(ctx, "")
		if err != nil || len(sys) == 0 || len(sys)+len(biz) != len(all) {
			t.Errorf("layer 筛选：%d+%d≠%d %v", len(sys), len(biz), len(all), err)
		}
		for _, x := range sys {
			if x.Def.System == nil || !*x.Def.System {
				t.Errorf("system 层混入 %s", x.Ref)
			}
		}
		if _, _, err := s.Types(ctx, "bad"); !errors.Is(err, ErrInvalid) {
			t.Errorf("非法 layer 要 ErrInvalid：%v", err)
		}
		if _, _, err := s.Type(ctx, "没有@1"); !errors.Is(err, ErrNotFound) {
			t.Errorf("缺失类型要 ErrNotFound：%v", err)
		}

		c, _, err := s.RoleCard(ctx, "pt子卡@1")
		if err != nil || c.Def.Mission != "子使命" || c.Def.Name != "pt子卡" || c.Def.Extends == nil || *c.Def.Extends != "pt父卡@1" ||
			c.Def.Method == nil || len(*c.Def.Method) != 2 || (*c.Def.Method)[0] != "父方法" || (*c.Def.Method)[1] != "子方法" {
			t.Fatalf("覆盖与追加：%+v %v", c.Def, err)
		}
		r, _, err := s.RoleCard(ctx, "pt换卡")
		if err != nil || r.Def.Method == nil || len(*r.Def.Method) != 1 || (*r.Def.Method)[0] != "只这条" {
			t.Errorf("!replace：%+v %v", r.Def.Method, err)
		}
		if _, _, err := s.RoleCard(ctx, "没有卡@1"); !errors.Is(err, ErrNotFound) {
			t.Errorf("缺失角色卡要 ErrNotFound：%v", err)
		}
		if _, _, err := s.RoleCard(ctx, "pt深f@1"); err == nil || errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) {
			t.Errorf("继承过深要保留内部错误：%v", err)
		}
		if l, _, err := s.RoleCards(ctx); err == nil || l != nil {
			t.Errorf("列表遇到坏卡不能静默跳过：%d %v", len(l), err)
		}
	})
}

func iptr(v int) *int   { return &v }
func bptr(v bool) *bool { return &v }

func modelProviders() []llm.ProviderConfig {
	return []llm.ProviderConfig{
		{Name: "pa", Protocol: "chat_completions", BaseURL: "https://example.invalid/v1", Auth: llm.Auth{Type: llm.AuthNone},
			Caps: &llm.CapsOverride{Vision: bptr(true)},
			Models: []llm.ModelEntry{
				{ID: "m/x/y", Upstream: "mistral-large", Caps: &llm.CapsOverride{Window: iptr(64000)}},
				{ID: "glm", Upstream: "zai-glm-4"},
			}},
		{Name: "pb", Protocol: "chat_completions", BaseURL: "https://example.invalid/v1", Auth: llm.Auth{Type: llm.AuthNone}},
	}
}

func TestB0608T4(t *testing.T) {
	t.Run("B0608-T4 静态模型与能力", func(t *testing.T) {
		ctx := t.Context()
		ps := modelProviders()
		e := newEngine(t, engine.ModelConfig{Providers: ps, Demo: true}, nil)
		// 重复条目与重复的演示默认只保留一项
		dup := append(append([]llm.ProviderConfig(nil), ps...),
			llm.ProviderConfig{Name: "pa", Models: []llm.ModelEntry{{ID: "glm"}}},
			llm.ProviderConfig{Name: "fake", Models: []llm.ModelEntry{{ID: "large-model"}}})
		ms, err := New(e, dup).List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		refs := []string{}
		for _, m := range ms {
			refs = append(refs, m.Ref)
		}
		if strings.Join(refs, ",") != "fake/large-model,pa/glm,pa/m/x/y" {
			t.Fatalf("目录：%v", refs)
		}
		by := map[string]gen.Model{}
		for _, m := range ms {
			by[m.Ref] = m
		}
		f := by["fake/large-model"]
		if f.Provider != "fake" || f.Model != "large-model" || f.Window != 128000 || f.MaxOutput != 8192 || !f.Caps.Tools || !f.Caps.NativeSchema || f.Effort != nil {
			t.Errorf("演示默认：%+v", f)
		}
		x := by["pa/m/x/y"]
		if x.Provider != "pa" || x.Model != "m/x/y" || x.Window != 64000 || x.MaxOutput != 4096 ||
			!x.Caps.Tools || !x.Caps.ParallelTools || !x.Caps.NativeSchema || !x.Caps.Vision || x.Caps.PromptCache || x.Effort != nil {
			t.Errorf("quirks→provider→model 覆盖：%+v", x)
		}
		g := by["pa/glm"]
		if g.Window != 32000 || !g.Caps.Vision || g.Caps.NativeSchema || g.Effort == nil || len(*g.Effort) != 3 ||
			(*g.Effort)[0] != gen.EffortLow || (*g.Effort)[1] != gen.EffortHigh || (*g.Effort)[2] != gen.EffortMax {
			t.Errorf("effort 转换：%+v %v", g, g.Effort)
		}
		for _, m := range ms {
			if m.Priced {
				t.Errorf("%s Priced 应为 false", m.Ref)
			}
		}
		// 非演示：没有默认模型，空 Models 的提供方不猜测
		e2 := newEngine(t, engine.ModelConfig{Providers: ps}, nil)
		ms2, err := New(e2, ps).List(ctx)
		if err != nil || len(ms2) != 2 || ms2[0].Ref != "pa/glm" || ms2[1].Ref != "pa/m/x/y" {
			t.Errorf("非演示目录：%v %v", ms2, err)
		}
		if ms3, err := New(newEngine(t, engine.ModelConfig{}, nil), nil).List(ctx); err != nil || ms3 == nil || len(ms3) != 0 {
			t.Errorf("空目录要非 nil 空切片：%v %v", ms3, err)
		}
	})
}

func TestB0608T5(t *testing.T) {
	t.Run("B0608-T5 离线与配置隔离", func(t *testing.T) {
		ctx := t.Context()
		hits := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits++
			w.WriteHeader(http.StatusTeapot)
		}))
		t.Cleanup(srv.Close)
		ps := []llm.ProviderConfig{{Name: "px", Protocol: "chat_completions", BaseURL: srv.URL + "/v1-私密路径",
			Auth:    llm.Auth{Type: llm.AuthBearer, Secret: "密钥名-甲"},
			Headers: map[string]string{"X-Secret-Hdr": "头值-乙"}, Keys: []string{"密钥名-丙"},
			Models: []llm.ModelEntry{{ID: "mx", Upstream: "上游名-丁"}}}}
		// 真实 logger 注入内核；内核组装与目录调用期间产生的日志都进 logs。
		// 按 B.06.08 设计，catalog 本身没有日志路径；为免空缓冲静默通过，
		// 先经同一 logger 写一条无敏感值的探针，证明 sink 确实在捕获。
		var logs strings.Builder
		lg := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		secrets := 0
		e := newEngineWith(t, engine.ModelConfig{Providers: ps}, &secrets, lg)
		lg.Info("B0608-T5 日志探针")
		if !strings.Contains(logs.String(), "B0608-T5 日志探针") {
			t.Fatalf("注入的 logger 没有捕获探针日志：%q", logs.String())
		}
		ms, err := New(e, ps).List(ctx)
		if err != nil || len(ms) != 1 || ms[0].Ref != "px/mx" {
			t.Fatalf("目录：%v %v", ms, err)
		}
		if hits != 0 || secrets != 0 {
			t.Errorf("不应联网或取密钥：HTTP %d 次，密钥 %d 次", hits, secrets)
		}
		b, _ := json.Marshal(ms)
		var errTexts []string
		badPs := append(append([]llm.ProviderConfig(nil), ps...), llm.ProviderConfig{Name: "py", Models: []llm.ModelEntry{{ID: "没注册"}}})
		if l, err := New(e, badPs).List(ctx); err == nil || l != nil {
			t.Errorf("能力失败要整体报错：%v %v", l, err)
		} else {
			errTexts = append(errTexts, err.Error())
		}
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := New(e, ps).List(cctx); !errors.Is(err, context.Canceled) || errors.Is(err, ErrInvalid) {
			t.Errorf("取消要原样返回：%v", err)
		} else {
			errTexts = append(errTexts, err.Error())
		}
		if _, _, err := New(e, ps).NodeDefs(cctx, DefQuery{}); !errors.Is(err, context.Canceled) {
			t.Errorf("目录取消要原样返回：%v", err)
		} else {
			errTexts = append(errTexts, err.Error())
		}
		// 全部场景结束后，对实际日志、JSON 响应与 error 文本统一核对敏感哨兵。
		sinks := map[string]string{"日志": logs.String(), "JSON": string(b), "error": strings.Join(errTexts, "\n")}
		for _, bad := range []string{srv.URL, "/v1-私密路径", "私密路径", "密钥名-甲", "X-Secret-Hdr", "头值-乙", "密钥名-丙", "上游名-丁", "bearer"} {
			for where, s := range sinks {
				if strings.Contains(s, bad) {
					t.Errorf("%s回显了配置值 %q", where, bad)
				}
			}
		}
		if hits != 0 || secrets != 0 {
			t.Errorf("全程不应联网或取密钥：HTTP %d 次，密钥 %d 次", hits, secrets)
		}
	})
}
