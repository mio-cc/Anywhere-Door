package resource_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/exectest"
	"github.com/mio-cc/anywhere-door/engine/exec/resource"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/gen"
)

type snapshot struct {
	schema.View
	latest int64
}

func (s snapshot) RoleCard(k string) (*gen.Rolecard, bool) {
	n := s.latest
	switch k {
	case "智囊":
	case "智囊@1":
		n = 1
	default:
		return nil, false
	}
	return &gen.Rolecard{Name: "智囊", Version: n}, true
}

type blobs struct {
	content    map[blob.Ref]string
	gets, puts int
	fail       error
}

func (b *blobs) Put(_ context.Context, r io.Reader, _ string) (blob.Ref, error) {
	b.puts++
	if b.fail != nil {
		return "", b.fail
	}
	data, e := io.ReadAll(r)
	if e != nil {
		return "", e
	}
	ref := blob.RefOf(fmt.Sprintf("%x", sha256.Sum256(data)))
	if b.content == nil {
		b.content = map[blob.Ref]string{}
	}
	b.content[ref] = string(data)
	return ref, nil
}
func (b *blobs) Get(_ context.Context, r blob.Ref) (io.ReadCloser, blob.Meta, error) {
	b.gets++
	if b.fail != nil {
		return nil, blob.Meta{}, b.fail
	}
	s, ok := b.content[r]
	if !ok {
		return nil, blob.Meta{}, blob.ErrNotFound
	}
	return io.NopCloser(strings.NewReader(s)), blob.Meta{Size: int64(len(s))}, nil
}
func (*blobs) Stat(context.Context, blob.Ref) (blob.Meta, error) {
	panic("cache keys must not inspect blobs")
}
func run(t *testing.T, f exectest.Fixture, in exec.Inputs) (exec.Outputs, error) {
	t.Helper()
	e := &resource.Executor{}
	return e.Run(exectest.New(t.Context(), e, f), in)
}
func key(t *testing.T, f exectest.Fixture, in exec.Inputs) (string, bool) {
	t.Helper()
	e := &resource.Executor{}
	return e.CacheKey(exectest.New(t.Context(), e, f), in)
}
func assertJSON(t *testing.T, got, want any) {
	t.Helper()
	g, e := json.Marshal(got)
	if e != nil {
		t.Fatal(e)
	}
	w, e := json.Marshal(want)
	if e != nil || string(g) != string(w) {
		t.Fatalf("got %s; want %s (%v)", g, w, e)
	}
}
func userError(t *testing.T, f exectest.Fixture, in exec.Inputs) error {
	t.Helper()
	out, err := run(t, f, in)
	if out != nil || exec.ClassOf(err) != gen.FailureClassUserInput {
		t.Fatalf("expected user_input without outputs; got %v, %v", out, err)
	}
	return err
}
func mustRun(t *testing.T, f exectest.Fixture, in exec.Inputs) exec.Outputs {
	t.Helper()
	o, e := run(t, f, in)
	if e != nil {
		t.Fatal(e)
	}
	return o
}
func ref(t *testing.T, o exec.Outputs) map[string]any {
	t.Helper()
	v := o["ref"]
	m, ok := v.Data.(map[string]any)
	if !ok || v.Type != "资源引用@1" || v.Ref != "" {
		t.Fatalf("bad reference envelope: %#v", v)
	}
	return m
}
func modelValue() map[string]any {
	return map[string]any{"provider": "p", "model": "m", "sampling": map[string]any{"temperature": 0.5}, "fallback": []any{"local"}}
}
func checkE1401T1References(t *testing.T) {
	e := &resource.Executor{}
	reg := exec.NewRegistry()
	if err := reg.Register(e); err != nil {
		t.Fatal(err)
	}
	if registered, ok := reg.Lookup("资源"); !ok || registered != e || e.Caps() != (exec.Caps{}) {
		t.Fatal("resource registration or capabilities")
	}
	calls := 0
	for _, tc := range []struct {
		k    string
		p    exec.Params
		want any
		ver  string
	}{
		{"模型", exec.Params{"value": modelValue()}, modelValue(), ""}, {"提示词", exec.Params{"kind": "提示词", "template": "指令", "value": false}, "指令", ""},
		{"角色卡", exec.Params{"kind": "角色卡", "rolecard": "智囊@1", "value": "错误@5"}, "智囊@1", "1"},
		{"列表", exec.Params{"kind": "列表", "value": []any{false, 0, nil}}, []any{false, 0, nil}, ""},
		{"常量", exec.Params{"kind": "常量", "value": nil}, nil, ""},
	} {
		t.Run(tc.k, func(t *testing.T) {
			f := exectest.Fixture{Params: tc.p, View: snapshot{latest: 3}, Providers: map[string]bool{"p": true}, LLM: func(string, string) (llm.Client, error) { calls++; return nil, errors.New("unexpected client") }}
			o := mustRun(t, f, nil)
			m := map[string]any{"kind": tc.k, "ref": tc.want}
			if tc.ver != "" {
				m["version"] = tc.ver
			}
			assertJSON(t, ref(t, o), m)
			if _, ok := o["items"]; ok != (tc.k == "列表") {
				t.Fatal("wrong output activation")
			}
		})
	}
	if calls != 0 {
		t.Fatal("acquired client")
	}
	_ = userError(t, exectest.Fixture{Params: exec.Params{"value": modelValue()}}, nil)
}
func checkE1401T3Prompt(t *testing.T) {
	ws := &blobs{}
	var logs []string
	f := exectest.Fixture{Params: exec.Params{"kind": "提示词", "template": "{{ first }}:{{obj}}:{{no}}:{{first}}"}, Blobs: ws, Log: func(l slog.Level, s string, kv ...any) {
		if l != slog.LevelWarn {
			t.Fatal(l)
		}
		logs = append(logs, fmt.Sprint(s, kv))
	}}
	in := exec.Inputs{{Port: "first", Value: exec.Value{Data: "文本", Taint: true, TaintSrc: []string{"external"}, Inherit: map[string]any{"rule": []any{"a"}}}}, {Port: "obj", Value: exec.Value{Data: map[string]any{"n": 2}, TaintSrc: []string{"external", "web"}, Inherit: map[string]any{"rule": []any{"b"}}}}}
	o := mustRun(t, f, in)
	v := o["ref"]
	if ref(t, o)["ref"] != `文本:{"n":2}::文本` || len(logs) != 1 || !v.Taint || !reflect.DeepEqual(v.TaintSrc, []string{"external", "web"}) {
		t.Fatalf("render/taint: %#v, logs=%v", v, logs)
	}
	assertJSON(t, v.Inherit, map[string]any{"rule": []any{"a", "b"}})
	v.Inherit["rule"].([]any)[0] = "changed"
	assertJSON(t, in[0].Value.Inherit, map[string]any{"rule": []any{"a"}})
	f.Params["template"] = "{{x}}!"
	long := strings.Repeat("界", 1365)
	for i, text := range []string{long, long + "a", strings.Repeat(long, 20)} {
		x := exec.Inputs{{Port: "x", Value: exec.Value{Data: text, Taint: true}}}
		o = mustRun(t, f, x)
		got := ref(t, o)["ref"].(string)
		if i == 0 {
			if got != text+"!" || ws.puts != 0 {
				t.Fatal("4096 bytes must stay inline")
			}
		} else {
			b, err := blob.ParseRef(got)
			if err != nil || ws.content[b] != text+"!" || !o["ref"].Taint {
				t.Fatal("large rendered input not stored intact")
			}
			if _, ok := key(t, f, x); ok {
				t.Fatal("cross-run blob output cached")
			}
		}
	}
	if len(logs) != 1 || strings.Contains(logs[0], long) {
		t.Fatal("logged prompt content")
	}
}
func checkE1401T4Lists(t *testing.T) {
	a := []any{modelValue(), map[string]any{"x": []any{false}}, nil, "末项", 17}
	ws := &blobs{}
	f := exectest.Fixture{Params: exec.Params{"kind": "列表", "value": a}, Providers: map[string]bool{"p": true}, Wired: map[string]bool{"items": true}, Blobs: ws}
	o := mustRun(t, f, nil)
	if o["items"].Type != "列表[资源引用@1]" {
		t.Fatal(o["items"].Type)
	}
	assertJSON(t, ref(t, o)["ref"], a)
	var want []any
	for i, x := range a {
		k := "常量"
		if i == 0 {
			k = "模型"
		}
		want = append(want, map[string]any{"kind": k, "ref": x})
	}
	assertJSON(t, o["items"].Data, want)
	b, _ := json.Marshal(a)
	br, err := ws.Put(t.Context(), strings.NewReader(string(b)), "application/json")
	if err != nil {
		t.Fatal(err)
	}
	f.Params["value"] = string(br)
	if k, ok := key(t, f, nil); ok || k != "" || ws.gets != 0 {
		t.Fatal("workspace dependency cached/read while keying")
	}
	assertJSON(t, mustRun(t, f, nil), o)
	items := o["items"].Data.([]any)
	items[0].(map[string]any)["ref"].(map[string]any)["provider"] = "changed"
	if ref(t, o)["ref"].([]any)[0].(map[string]any)["provider"] != "p" || a[0].(map[string]any)["provider"] != "p" {
		t.Fatal("mutable aliases across outputs or params")
	}
	f.Params["value"] = []any{}
	assertJSON(t, mustRun(t, f, nil)["items"].Data, []any{})
	f.Params = exec.Params{"kind": "常量", "value": false}
	_ = userError(t, f, nil)
	f.Wired = nil
	assertJSON(t, ref(t, mustRun(t, f, nil))["ref"], false)
	for _, s := range []string{"null", "{}", "[1] [2]", "[1,]", "", "[1]x"} {
		ws.content[br] = s
		f.Params = exec.Params{"kind": "列表", "value": string(br)}
		_ = userError(t, f, nil)
	}
	delete(ws.content, br)
	_ = userError(t, f, nil)
}
func checkE1401T5Cache(t *testing.T) {
	mustKey := func(f exectest.Fixture, in exec.Inputs) string {
		k, ok := key(t, f, in)
		if !ok || k == "" {
			t.Fatal("missing deterministic key")
		}
		return k
	}
	f := exectest.Fixture{Params: exec.Params{"kind": "角色卡", "rolecard": "智囊@latest", "pin": "link"}, View: snapshot{latest: 1}}
	k := mustKey(f, nil)
	f.View = snapshot{latest: 2}
	if mustKey(f, nil) == k || ref(t, mustRun(t, f, nil))["ref"] != "智囊@2" {
		t.Fatal("key or output ignored frozen version")
	}
	f.Params["rolecard"] = "智囊@1"
	if ref(t, mustRun(t, f, nil))["ref"] != "智囊@1" {
		t.Fatal("overrode concrete effective version")
	}
	f.Params["rolecard"] = "missing@1"
	if _, ok := key(t, f, nil); ok {
		t.Fatal("missing card cached")
	}
	_ = userError(t, f, nil)
	f.Params = exec.Params{"kind": "列表", "value": []any{modelValue()}}
	f.Providers = map[string]bool{"p": true}
	k = mustKey(f, nil)
	f.Wired = map[string]bool{"items": true}
	if mustKey(f, nil) == k {
		t.Fatal("wire mode absent from key")
	}
	f.Providers = nil
	if _, ok := key(t, f, nil); ok {
		t.Fatal("unknown provider cached")
	}
	f.Wired = nil
	f.Params = exec.Params{"kind": "提示词", "template": "{{a}}{{b}}"}
	in := exec.Inputs{{Port: "a", Value: exec.Value{Data: "a"}}, {Port: "b", Value: exec.Value{Data: "b"}}}
	k = mustKey(f, in)
	in[0], in[1] = in[1], in[0]
	if mustKey(f, in) == k {
		t.Fatal("ignored input order")
	}
	in[0], in[1] = in[1], in[0]
	in[0].Value.Taint = true
	if mustKey(f, in) == k {
		t.Fatal("ignored taint")
	}
	f.Wired = map[string]bool{"items": true}
	if _, ok := key(t, f, in); ok {
		t.Fatal("key masks miswiring")
	}
}
func TestSecretsNeverPublished(t *testing.T) {
	const sentinel = "hidden_marker"
	for _, tc := range []struct {
		p  exec.Params
		in exec.Inputs
	}{
		{exec.Params{"kind": "提示词", "template": "{{missing}}{{ secret : " + sentinel + " }}"}, nil},
		{exec.Params{"kind": "提示词", "template": "{{x}}"}, exec.Inputs{{Port: "x", Value: exec.Value{Data: map[string]any{"api_key": sentinel}}}}},
		{exec.Params{"kind": "提示词", "template": "Bearer {{x}}"}, exec.Inputs{{Port: "x", Value: exec.Value{Data: sentinel}}}},
		{exec.Params{"kind": "常量", "value": map[string]any{"nested": []any{map[string]any{"accessToken": sentinel}}}}, nil},
		{exec.Params{"kind": "列表", "value": []any{map[string]any{"provider": "p", "model": "m", "sampling": map[string]any{"Authorization": sentinel}}}}, nil},
	} {
		ws := &blobs{}
		var log string
		f := exectest.Fixture{Params: tc.p, Blobs: ws, Log: func(_ slog.Level, msg string, kv ...any) { log += fmt.Sprint(msg, kv) }}
		err := userError(t, f, tc.in)
		if strings.Contains(err.Error()+log, sentinel) || ws.puts != 0 {
			t.Fatal("secret escaped to error, log or blob")
		}
		if _, ok := key(t, f, tc.in); ok {
			t.Fatal("secret cached")
		}
	}
}
func TestValidation(t *testing.T) {
	e := &resource.Executor{}
	for _, tc := range []struct {
		p     exec.Params
		field string
	}{{exec.Params{"kind": "角色卡", "rolecard": "智囊@latest"}, ""}, {exec.Params{"kind": "角色卡", "rolecard": "智囊@99"}, "rolecard"}, {exec.Params{"kind": "常量", "value": nil}, ""}, {exec.Params{"value": map[string]any{"model": "m"}}, "value"}, {exec.Params{"kind": "列表", "value": false}, "value"}, {exec.Params{"kind": "提示词", "template": "{{secret:marker}}"}, "template"}} {
		raw := map[string]json.RawMessage{}
		for k, v := range tc.p {
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			raw[k] = b
		}
		n := &graph.Node{Node: gen.Node{ID: "n", Params: &raw}}
		ds := e.Validate(n, nil, snapshot{latest: 2})
		if tc.field == "" {
			if len(ds) != 0 {
				t.Fatal(ds)
			}
			continue
		}
		if len(ds) != 1 || ds[0].Code != gen.DiagV03 || ds[0].Level != gen.DiagLevelError || *ds[0].Param != tc.field || *ds[0].Node != n.ID || strings.Contains(ds[0].Msg, "marker") {
			t.Fatal(ds)
		}
	}
}

func TestLeaf(t *testing.T) {
	t.Run("E1401-T1 E1401T1References", checkE1401T1References)
	t.Run("E1401-T3 E1401T3Prompt", checkE1401T3Prompt)
	t.Run("E1401-T4 E1401T4Lists", checkE1401T4Lists)
	t.Run("E1401-T5 E1401T5Cache", checkE1401T5Cache)
}
