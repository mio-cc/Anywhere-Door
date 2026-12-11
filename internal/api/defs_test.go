package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
	"github.com/mio-cc/anywhere-door/gen"
	"github.com/mio-cc/anywhere-door/internal/app"
	"github.com/mio-cc/anywhere-door/internal/platform/auth"
	"github.com/mio-cc/anywhere-door/internal/platform/datadir"
)

var errDefsStub = errors.New("目录内部错误")

// defsStub 包着真实目录服务：记录收到的 ref 和返回的 Hash，fail 时一律返回内部错误。
type defsStub struct {
	app.DefsService
	fail   bool
	gotRef string
	hash   string
	app    *app.App
}

func (d *defsStub) Compat(c context.Context, req gen.TypeCompatRequest) (gen.Assign, error) {
	if d.fail {
		return gen.Assign{}, errDefsStub
	}
	return d.DefsService.Compat(c, req)
}

func (d *defsStub) NodeDefs(c context.Context, q app.DefQuery) ([]gen.NodeDefItem, string, error) {
	if d.fail {
		return nil, "", errDefsStub
	}
	v, h, err := d.DefsService.NodeDefs(c, q)
	d.hash = h
	return v, h, err
}

func (d *defsStub) NodeDef(c context.Context, ref string) (gen.NodeDefItem, string, error) {
	d.gotRef = ref
	if d.fail {
		return gen.NodeDefItem{}, "", errDefsStub
	}
	v, h, err := d.DefsService.NodeDef(c, ref)
	d.hash = h
	return v, h, err
}

func (d *defsStub) Types(c context.Context, layer string) ([]gen.TypeItem, string, error) {
	if d.fail {
		return nil, "", errDefsStub
	}
	v, h, err := d.DefsService.Types(c, layer)
	d.hash = h
	return v, h, err
}

func (d *defsStub) Type(c context.Context, ref string) (gen.TypeItem, string, error) {
	d.gotRef = ref
	if d.fail {
		return gen.TypeItem{}, "", errDefsStub
	}
	v, h, err := d.DefsService.Type(c, ref)
	d.hash = h
	return v, h, err
}

func (d *defsStub) Recipes(c context.Context) ([]gen.RecipeItem, string, error) {
	if d.fail {
		return nil, "", errDefsStub
	}
	v, h, err := d.DefsService.Recipes(c)
	d.hash = h
	return v, h, err
}

func (d *defsStub) Recipe(c context.Context, ref string) (gen.RecipeItem, string, error) {
	d.gotRef = ref
	if d.fail {
		return gen.RecipeItem{}, "", errDefsStub
	}
	v, h, err := d.DefsService.Recipe(c, ref)
	d.hash = h
	return v, h, err
}

func (d *defsStub) RoleCards(c context.Context) ([]gen.RolecardItem, string, error) {
	if d.fail {
		return nil, "", errDefsStub
	}
	v, h, err := d.DefsService.RoleCards(c)
	d.hash = h
	return v, h, err
}

func (d *defsStub) RoleCard(c context.Context, ref string) (gen.RolecardItem, string, error) {
	d.gotRef = ref
	if d.fail {
		return gen.RolecardItem{}, "", errDefsStub
	}
	v, h, err := d.DefsService.RoleCard(c, ref)
	d.hash = h
	return v, h, err
}

// newDefsFixture 同 newGraphFixture，但把目录服务换成包着真实服务的 stub。
func newDefsFixture(t *testing.T, stub *defsStub) *graphFixture {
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
	stub.DefsService = ap.Defs()
	stub.app = ap
	f := &fixture{t: t, a: a}
	s, err := NewServer(Deps{Auth: a, Port: testPort, Version: testVersion, App: ap, Defs: stub,
		Now: func() time.Time { return graphT0 }})
	must(t, err)
	f.s, f.h = s, s.Handler()
	return &graphFixture{fixture: f, cookie: f.login()}
}

// apiSchema 编译 schema/api.schema.json#/$defs/<def>（跨文件引用只从本地 schema/ 解析）。
func apiSchema(t *testing.T, def string) *jsonschema.Schema {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", "schema", "*.schema.json"))
	must(t, err)
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	for _, p := range paths {
		b, err := os.ReadFile(p)
		must(t, err)
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
		must(t, err)
		must(t, c.AddResource(schemaBase+filepath.Base(p), doc))
	}
	sch, err := c.Compile(schemaBase + "api.schema.json#/$defs/" + def)
	must(t, err)
	return sch
}

func validDoc(t *testing.T, sch *jsonschema.Schema, b []byte, what string) {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	must(t, err)
	if err := sch.Validate(doc); err != nil {
		t.Errorf("%s：不符合 schema：%v\n%s", what, err, b)
	}
}

func withINM(v string) reqOpt { return func(r *http.Request) { r.Header.Set("If-None-Match", v) } }

func TestB0406(t *testing.T) {
	t.Run("B0406-T1 节点库与 ETag", func(t *testing.T) {
		stub := &defsStub{}
		f := newDefsFixture(t, stub)
		get := func(p string, opts ...reqOpt) *httptest.ResponseRecorder {
			return f.do(http.MethodGet, p, nil, append([]reqOpt{withCookie(f.cookie)}, opts...)...)
		}
		decode := func(rec *httptest.ResponseRecorder) []map[string]any {
			var out []map[string]any
			must(t, json.Unmarshal(rec.Body.Bytes(), &out))
			return out
		}
		lists := []struct{ path, def string }{
			{"/api/v1/nodedefs", "NodeDefItem"},
			{"/api/v1/types", "TypeItem"},
			{"/api/v1/recipes", "RecipeItem"},
			{"/api/v1/rolecards", "RolecardItem"},
		}
		details := map[string]string{}
		for _, l := range lists {
			sch := apiSchema(t, l.def)
			rec := get(l.path)
			wantStatus(t, rec, http.StatusOK, l.path)
			var raw []json.RawMessage
			must(t, json.Unmarshal(rec.Body.Bytes(), &raw))
			if len(raw) == 0 {
				t.Fatalf("%s：内置目录不应为空", l.path)
			}
			for _, it := range raw {
				validDoc(t, sch, it, l.path)
			}
			// ETag 取同一次服务调用的 Hash
			etag := rec.Header().Get("ETag")
			if etag != `"`+stub.hash+`"` || stub.hash == "" {
				t.Errorf("%s：ETag %q，服务 Hash %q", l.path, etag, stub.hash)
			}
			for _, inm := range []string{etag, `"x", ` + etag, "*"} {
				r := get(l.path, withINM(inm))
				wantStatus(t, r, http.StatusNotModified, l.path+" If-None-Match "+inm)
				if r.Body.Len() != 0 {
					t.Errorf("%s：304 不应有正文：%s", l.path, r.Body.String())
				}
			}
			wantStatus(t, get(l.path, withINM(`"x"`)), http.StatusOK, l.path+" 不匹配")

			items := decode(rec)
			ref, _ := items[0]["ref"].(string)
			if pkg, _ := items[0]["package"].(string); pkg != "core" {
				t.Errorf("%s：内置项包归属 %q，要 core", l.path, pkg)
			}
			d := get(l.path + "/" + url.PathEscape(ref))
			wantStatus(t, d, http.StatusOK, l.path+" 详情")
			validDoc(t, sch, d.Body.Bytes(), l.path+" 详情")
			var one map[string]any
			must(t, json.Unmarshal(d.Body.Bytes(), &one))
			if one["ref"] != ref {
				t.Errorf("%s：详情 ref %v，要 %s", l.path, one["ref"], ref)
			}
			if d.Header().Get("ETag") != `"`+stub.hash+`"` {
				t.Errorf("%s：详情 ETag 与服务 Hash 不一致", l.path)
			}
			details[l.path] = ref

			miss := get(l.path + "/" + url.PathEscape("没有这个@9"))
			wantStatus(t, miss, http.StatusNotFound, l.path+" 缺失")
			if e := errOf(t, miss); e.Code != gen.ErrCodeNotFound {
				t.Errorf("%s：缺失错误码 %s", l.path, e.Code)
			}
		}

		// 节点筛选：category 精确匹配
		nodes := decode(get("/api/v1/nodedefs"))
		if cat, _ := nodes[0]["def"].(map[string]any)["category"].(string); cat != "" {
			for _, it := range decode(get("/api/v1/nodedefs?category=" + url.QueryEscape(cat))) {
				if it["def"].(map[string]any)["category"] != cat {
					t.Errorf("category=%s 返回了 %v", cat, it["ref"])
				}
			}
		}
		if n := decode(get("/api/v1/nodedefs?q=" + url.QueryEscape("不可能匹配的词zzz"))); len(n) != 0 {
			t.Errorf("q 无匹配时应为空数组：%v", n)
		}

		// 公开安装一对继承角色卡，确认 HTTP 返回的是合并结果。
		goodOutput := "B0406 父卡的好结果"
		extends := "B0406Parent@1"
		pkg := &schema.Package{Name: "b0406t1", Version: "1.0.0", RoleCards: []*gen.Rolecard{
			{Name: "B0406Parent", Version: 1, Identity: "父卡", Mission: "父使命", GoodOutput: &goodOutput},
			{Name: "B0406Child", Version: 1, Identity: "子卡", Mission: "子使命", Extends: &extends},
		}}
		if err := stub.app.Engine().Registry().Install(pkg); err != nil {
			t.Fatalf("公开 Install 角色卡失败：%v", err)
		}
		var merged bool
		for _, item := range decode(get("/api/v1/rolecards")) {
			def, _ := item["def"].(map[string]any)
			if def["name"] == "B0406Child" {
				if def["good_output"] != goodOutput {
					t.Errorf("角色卡继承结果 good_output=%v，要 %q", def["good_output"], goodOutput)
				}
				merged = true
			}
		}
		if !merged {
			t.Fatal("角色卡目录未返回公开安装的继承子卡")
		}

		// 类型 layer 与继承链
		for _, it := range decode(get("/api/v1/types?layer=system")) {
			if it["def"].(map[string]any)["system"] != true {
				t.Errorf("layer=system 返回了业务类型 %v", it["ref"])
			}
		}
		for _, it := range decode(get("/api/v1/types?layer=business")) {
			if it["def"].(map[string]any)["system"] == true {
				t.Errorf("layer=business 返回了系统类型 %v", it["ref"])
			}
		}
		for _, it := range decode(get("/api/v1/types")) {
			_, ext := it["def"].(map[string]any)["extends"]
			ch, hasChain := it["chain"].([]any)
			if ext != (hasChain && len(ch) > 0) {
				t.Errorf("%v：有 extends=%v，chain=%v", it["ref"], ext, it["chain"])
			}
		}
		bad := get("/api/v1/types?layer=bad")
		wantStatus(t, bad, http.StatusBadRequest, "layer 非法")
		if e := errOf(t, bad); e.Code != gen.ErrCodeBadRequest {
			t.Errorf("layer 非法错误码 %s", e.Code)
		}

		// 详情 ref 含 / 时完整传到服务
		for _, l := range lists {
			stub.gotRef = ""
			get(l.path + "/pkg/sub@1")
			if stub.gotRef != "pkg/sub@1" {
				t.Errorf("%s：含斜线 ref 收到 %q", l.path, stub.gotRef)
			}
		}

		// 服务失败：八个 GET 都是 500
		stub.fail = true
		for _, l := range lists {
			for _, p := range []string{l.path, l.path + "/" + url.PathEscape(details[l.path])} {
				rec := get(p)
				wantStatus(t, rec, http.StatusInternalServerError, p+" 服务失败")
				if e := errOf(t, rec); e.Code != gen.ErrCodeInternal || bytes.Contains(rec.Body.Bytes(), []byte(errDefsStub.Error())) {
					t.Errorf("%s：服务失败应为不泄露原文的 internal：%s", p, rec.Body.String())
				}
			}
		}
	})

	t.Run("B0406-T2 compat 与测试向量一致", func(t *testing.T) {
		stub := &defsStub{}
		f := newDefsFixture(t, stub)
		post := func(body []byte) *httptest.ResponseRecorder {
			return f.do(http.MethodPost, "/api/v1/types/compat", body, withCookie(f.cookie), withOrigin(localOrigin))
		}
		b, err := os.ReadFile(filepath.Join("..", "..", "schema", "examples", "assign_vectors.json"))
		must(t, err)
		var vf struct {
			Types []struct {
				Name        string   `json:"name"`
				Major       int64    `json:"major"`
				Minor       int64    `json:"minor"`
				Extends     string   `json:"extends"`
				MigrateFrom []string `json:"migrate_from"`
				Producer    string   `json:"producer"`
			} `json:"types"`
			Vectors []struct {
				Name         string          `json:"name"`
				Src          string          `json:"src"`
				Dst          string          `json:"dst"`
				SrcNode      json.RawMessage `json:"src_node"`
				DstContainer json.RawMessage `json:"dst_container"`
				Want         gen.Assign      `json:"want"`
			} `json:"vectors"`
		}
		must(t, json.Unmarshal(b, &vf))
		// 非 producer 类型加 B0406 前缀后公开安装（与内置同名不能覆盖；系统类型保留内置）
		ren := map[string]bool{}
		for _, ty := range vf.Types {
			if ty.Producer == "" {
				ren[ty.Name] = true
			}
		}
		re := regexp.MustCompile(`[^\[\]\s@→「」]+@`)
		mp := func(s string) string {
			return re.ReplaceAllStringFunc(s, func(m string) string {
				if ren[strings.TrimSuffix(m, "@")] {
					return "B0406" + m
				}
				return m
			})
		}
		pkg := &schema.Package{Name: "b0406t2", Version: "1.0.0"}
		for _, ty := range vf.Types {
			if ty.Producer != "" {
				continue
			}
			d := &gen.TypeDef{Name: "B0406" + ty.Name, Major: ty.Major, Minor: ty.Minor}
			if ty.Extends != "" {
				r := gen.TypeRef(mp(ty.Extends))
				d.Extends = &r
			}
			if len(ty.MigrateFrom) > 0 {
				m := map[string]string{}
				for _, k := range ty.MigrateFrom {
					m[k] = "v"
				}
				d.MigrateFrom = &m
			}
			pkg.Types = append(pkg.Types, d)
		}
		if err := stub.app.Engine().Registry().Install(pkg); err != nil {
			t.Fatalf("公开 Install 失败：%v", err)
		}
		n, sawFalse := 0, false
		for _, v := range vf.Vectors {
			if v.SrcNode != nil || v.DstContainer != nil {
				continue // 真实节点上下文由 E0302-T2 覆盖
			}
			n++
			want := v.Want
			if want.Migrate != nil {
				m := mp(*want.Migrate)
				want.Migrate = &m
			}
			if want.Reason != nil {
				r := mp(*want.Reason)
				want.Reason = &r
			}
			body, _ := json.Marshal(gen.TypeCompatRequest{Src: gen.TypeRef(mp(v.Src)), Dst: gen.TypeRef(mp(v.Dst))})
			rec := post(body)
			wantStatus(t, rec, http.StatusOK, v.Name)
			var got gen.Assign
			must(t, json.Unmarshal(rec.Body.Bytes(), &got))
			gj, _ := json.Marshal(got)
			wj, _ := json.Marshal(want)
			if string(gj) != string(wj) {
				t.Errorf("%s：得到 %s，要 %s", v.Name, gj, wj)
			}
			if !want.Ok {
				sawFalse = true
			}
		}
		if len(vf.Vectors) != 46 || n != 38 || !sawFalse {
			t.Fatalf("向量 %d 条、无上下文 %d 条、含不兼容=%v，要 46/38/true", len(vf.Vectors), n, sawFalse)
		}
		// 无来源上下文时系统类型按 C2 拒绝，仍是 200
		c2 := post([]byte(`{"src":"B0406方案@1","dst":"上下文包@1"}`))
		wantStatus(t, c2, http.StatusOK, "C2")
		var a2 gen.Assign
		must(t, json.Unmarshal(c2.Body.Bytes(), &a2))
		if a2.Ok || a2.Rule != "C2" {
			t.Errorf("空上下文应按 C2 拒绝：%+v", a2)
		}
		// 400：解码失败、扩出字段、非法写法、未知类型、未绑定变量
		for _, body := range []string{
			`{`,
			`{"src":"任意","dst":"任意","src_node":"上下文装配"}`,
			`{"src":"列表[","dst":"任意"}`,
			`{"src":"B0406方案@1","dst":"没注册@1"}`,
			`{"src":"T","dst":"任意"}`,
		} {
			rec := post([]byte(body))
			wantStatus(t, rec, http.StatusBadRequest, body)
			if e := errOf(t, rec); e.Code != gen.ErrCodeBadRequest {
				t.Errorf("%s：错误码 %s", body, e.Code)
			}
		}
		// 服务失败 500，不泄露原文
		stub.fail = true
		rec := post([]byte(`{"src":"任意","dst":"任意"}`))
		wantStatus(t, rec, http.StatusInternalServerError, "compat 服务失败")
		if e := errOf(t, rec); e.Code != gen.ErrCodeInternal || bytes.Contains(rec.Body.Bytes(), []byte(errDefsStub.Error())) {
			t.Errorf("compat 服务失败应为不泄露原文的 internal：%s", rec.Body.String())
		}
	})
}
