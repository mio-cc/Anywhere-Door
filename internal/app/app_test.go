package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine"
	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
	"github.com/mio-cc/anywhere-door/gen"
	"github.com/mio-cc/anywhere-door/internal/app/session"
)

func TestB0609T5(t *testing.T) {
	t.Run("B0609-T5 App facade", func(t *testing.T) {
		a, err := Open(t.Context(), testOptions(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Close(context.Background()) })
		ctx := t.Context()
		ss := a.Sessions()
		if ss == nil || ss != a.Sessions() {
			t.Fatal("Sessions() 应返回同一实例")
		}
		p, err := ss.List(ctx, SessionListQuery{})
		if err != nil || p.Items == nil || len(p.Items) != 0 || p.NextCursor != nil {
			t.Fatalf("空列表：%+v %v", p, err)
		}
		s1, err := ss.Create(ctx, "调研甲")
		if err != nil {
			t.Fatal(err)
		}
		s2, err := ss.Create(ctx, "其他乙")
		if err != nil {
			t.Fatal(err)
		}
		p, err = ss.List(ctx, SessionListQuery{Limit: 1})
		if err != nil || len(p.Items) != 1 || p.NextCursor == nil {
			t.Fatalf("Limit=1 应有下一页：%+v %v", p, err)
		}
		p2, err := ss.List(ctx, SessionListQuery{Limit: 1, Cursor: *p.NextCursor})
		if err != nil || len(p2.Items) != 1 || p2.Items[0].ID == p.Items[0].ID || p2.NextCursor != nil {
			t.Fatalf("第二页：%+v %v", p2, err)
		}
		if p, err = ss.List(ctx, SessionListQuery{Q: "调研"}); err != nil || len(p.Items) != 1 || p.Items[0].ID != s1.ID {
			t.Fatalf("Q 过滤：%+v %v", p, err)
		}
		id := string(s1.ID)
		title := "改名"
		if got, err := ss.Update(ctx, id, SessionPatch{Title: &title}); err != nil || got.Title != title {
			t.Fatalf("Update：%+v %v", got, err)
		}
		if _, err := ss.Update(ctx, id, SessionPatch{}); !IsSessionInvalid(err) {
			t.Fatalf("空 patch 要 ErrSessionInvalid：%v", err)
		}
		gid := "01JG0000000000000000000009"
		ts := gen.Timestamp{Time: time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)}
		doc := &gen.Graph{ID: gen.Ulid(gid), Branch: "main", SchemaVersion: "1"}
		user := gen.Actor{Kind: gen.ActorKindUser, ID: "local"}
		if err := a.Engine().Store().Graphs().Create(ctx, gen.GraphMeta{ID: gen.Ulid(gid), Title: "g", CreatedAt: ts, UpdatedAt: ts}, doc, user); err != nil {
			t.Fatal(err)
		}
		if err := ss.AttachGraph(ctx, id, gid, true); err != nil {
			t.Fatal(err)
		}
		if got, _ := ss.Get(ctx, id); got.GraphIDs == nil || len(*got.GraphIDs) != 1 || got.ActiveGraphID == nil {
			t.Fatalf("挂图后：%+v", got)
		}
		if err := ss.DetachGraph(ctx, id, gid); err != nil {
			t.Fatal(err)
		}
		if got, _ := ss.Get(ctx, id); len(*got.GraphIDs) != 0 || got.ActiveGraphID != nil {
			t.Fatalf("取图后：%+v", got)
		}
		if err := ss.AttachGraph(ctx, id, "01JG00000000000000000000ZZ", false); err == nil || IsSessionNotFound(err) {
			t.Fatalf("图缺失不应判为会话缺失：%v", err)
		}
		if err := ss.Delete(ctx, string(s2.ID)); err != nil {
			t.Fatal(err)
		}
		_, err = ss.Get(ctx, string(s2.ID))
		if !IsSessionNotFound(err) || !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("会话缺失应同时满足新具名错误和旧链：%v", err)
		}
		if err := ss.Delete(ctx, string(s2.ID)); !IsSessionNotFound(err) {
			t.Fatalf("重复删除应是会话缺失：%v", err)
		}
	})
}

func TestB0608T6(t *testing.T) {
	t.Run("B0608-T6 App出口", func(t *testing.T) {
		o := testOptions(t)
		o.Models = engine.ModelConfig{Demo: true}
		a, err := Open(t.Context(), o)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Close(context.Background()) })
		ctx := t.Context()
		if a.Defs() == nil || a.Models() == nil {
			t.Fatal("Defs/Models 不能为 nil")
		}
		nodes, h, err := a.Defs().NodeDefs(ctx, DefQuery{})
		if err != nil || len(nodes) != 13 || h != a.Engine().Registry().Snapshot().Hash() {
			t.Fatalf("NodeDefs：%d %v", len(nodes), err)
		}
		_ = []gen.NodeDefItem(nodes)
		if _, _, err := a.Defs().Type(ctx, "没有@1"); !IsCatalogNotFound(err) {
			t.Errorf("缺失类型要 ErrCatalogNotFound：%v", err)
		}
		if _, err := a.Defs().Compat(ctx, gen.TypeCompatRequest{Src: "方案@1", Dst: "没注册@1"}); !IsCatalogInvalid(err) {
			t.Errorf("未知类型要 ErrCatalogInvalid：%v", err)
		}
		ms, err := a.Models().List(ctx)
		if err != nil || len(ms) != 1 || ms[0].Ref != "fake/large-model" || ms[0].Priced {
			t.Fatalf("Models：%+v %v", ms, err)
		}
		_ = []gen.Model(ms)
		if a.Sessions() == nil || a.Graphs() == nil || a.Ops() == nil || a.Runs() == nil || a.Blobs() == nil {
			t.Error("既有产品出口不能被替换或丢失")
		}
	})
}

func TestB0606T7(t *testing.T) {
	t.Run("B0606-T7 App 入口", func(t *testing.T) {
		a, err := Open(t.Context(), testOptions(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Close(context.Background()) })
		if a.Blobs() == nil {
			t.Fatal("Blobs() 返回 nil")
		}
		ctx := t.Context()
		r, err := a.Engine().Blobs().Put(ctx, strings.NewReader("入口内容"), "text/plain")
		if err != nil {
			t.Fatal(err)
		}
		ref := string(r)
		id := "01JG0000000000000000000007"
		ts := gen.Timestamp{Time: time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)}
		doc := &gen.Graph{ID: gen.Ulid(id), Branch: "main", Version: 0, SchemaVersion: "1", Title: &ref}
		user := gen.Actor{Kind: gen.ActorKindUser, ID: "local"}
		if err := a.Engine().Store().Graphs().Create(ctx, gen.GraphMeta{ID: gen.Ulid(id), Title: "g", CreatedAt: ts, UpdatedAt: ts, Version: 0}, doc, user); err != nil {
			t.Fatal(err)
		}
		for _, ac := range []gen.Actor{user, {Kind: gen.ActorKindExternal, ID: "anydoorctl"}} {
			rc, m, err := a.Blobs().Open(ctx, ac, gen.WsRef(ref))
			if err != nil {
				t.Fatalf("%+v 读不到已授权引用：%v", ac, err)
			}
			b := new(strings.Builder)
			if _, err := io.Copy(b, rc); err != nil {
				t.Fatal(err)
			}
			_ = rc.Close()
			if b.String() != "入口内容" || m.Size != int64(b.Len()) {
				t.Fatalf("内容 %q Size %d", b.String(), m.Size)
			}
		}
		for _, ac := range []gen.Actor{{Kind: gen.ActorKindModel, ID: "m"}, {Kind: gen.ActorKindExternal, ID: "other"}} {
			if _, _, err := a.Blobs().Open(ctx, ac, gen.WsRef(ref)); !IsBlobNotFound(err) {
				t.Fatalf("%+v 要被拒绝，得到 %v", ac, err)
			}
		}
		if _, _, err := a.Blobs().Open(ctx, user, "bad"); !IsBlobBadRef(err) {
			t.Fatalf("坏引用要 ErrBlobBadRef，得到 %v", err)
		}
	})
}

type fakeSecrets struct{}

func (fakeSecrets) Resolve(context.Context, string) (string, error) {
	return "", errors.New("测试不发请求")
}

func testOptions(t *testing.T) Options {
	t.Helper()
	bs, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := memstore.New()
	t.Cleanup(func() { _ = st.Close() })
	return Options{Store: st, Blobs: bs, Clock: sched.NewVirtualClock(time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)),
		Secrets: fakeSecrets{}, Instance: "test"}
}

func TestB0600(t *testing.T) {
	t.Run("B0600-T1 打开与资产", func(t *testing.T) {
		a, err := Open(t.Context(), testOptions(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Close(context.Background()) })
		if n := len(a.Engine().Registry().Snapshot().NodeDefs()); n != 13 {
			t.Fatalf("内置节点定义 %d 个，要 13 个", n)
		}
		src := os.DirFS("../../schema")
		names, err := fs.Glob(src, "*.schema.json")
		if err != nil || len(names) == 0 {
			t.Fatalf("仓库 schema/ 下没有 *.schema.json：%v", err)
		}
		for _, n := range names {
			if _, err := fs.ReadFile(a.Assets(), n); err != nil {
				t.Errorf("Assets() 读不到 %s：%v", n, err)
			}
		}
		ex, err := fs.Glob(src, "examples/*")
		if err != nil || len(ex) == 0 {
			t.Fatalf("仓库 schema/examples/ 是空的：%v", err)
		}
		for _, n := range ex {
			if _, err := fs.Stat(a.Assets(), n); err == nil {
				t.Errorf("Assets() 不应读到 %s", n)
			}
		}
		// 副本与仓库源逐项一致由 assets 包的 TestAssetsCopyMatchesSource 核对；这里抽查根文件字节一致。
		for _, n := range names {
			want, _ := fs.ReadFile(src, n)
			got, _ := fs.ReadFile(a.Assets(), n)
			if string(want) != string(got) {
				t.Errorf("%s 的嵌入副本与仓库源不一致", n)
			}
		}
	})

	t.Run("B0600-T2 内核组装失败", func(t *testing.T) {
		o := testOptions(t)
		o.Instance = ""
		a, err := Open(t.Context(), o)
		if err == nil || a != nil {
			t.Fatal("缺 Instance 时 Open 应返回错误且不返回 App")
		}
		if !strings.Contains(err.Error(), "Instance") {
			t.Fatalf("错误里没写明缺的是 Instance：%v", err)
		}
	})
}

func TestB0608T3(t *testing.T) {
	t.Run("B0608-T3 兼容判定", func(t *testing.T) {
		a, err := Open(t.Context(), testOptions(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Close(context.Background()) })
		ctx := t.Context()
		b, err := os.ReadFile(filepath.Join("..", "..", "schema", "examples", "assign_vectors.json"))
		if err != nil {
			t.Fatal(err)
		}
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
		if err := json.Unmarshal(b, &vf); err != nil {
			t.Fatal(err)
		}
		// 非 producer 类型名统一加 B0608 前缀；只替换紧跟 @ 的完整名字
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
					return "B0608" + m
				}
				return m
			})
		}
		pkg := &schema.Package{Name: "b0608t3", Version: "1.0.0"}
		for _, ty := range vf.Types {
			if ty.Producer != "" {
				continue // 系统 producer 类型保留内置定义，不复制
			}
			d := &gen.TypeDef{Name: "B0608" + ty.Name, Major: ty.Major, Minor: ty.Minor}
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
		if err := a.Engine().Registry().Install(pkg); err != nil {
			t.Fatalf("公开 Install 失败：%v", err)
		}
		n := 0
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
			got, err := a.Defs().Compat(ctx, gen.TypeCompatRequest{Src: gen.TypeRef(mp(v.Src)), Dst: gen.TypeRef(mp(v.Dst))})
			if err != nil {
				t.Errorf("%s：%v", v.Name, err)
				continue
			}
			gj, _ := json.Marshal(got)
			wj, _ := json.Marshal(want)
			if string(gj) != string(wj) {
				t.Errorf("%s：得到 %s，要 %s", v.Name, gj, wj)
			}
		}
		if len(vf.Vectors) != 46 || n != 38 {
			t.Fatalf("向量 %d 条、无上下文 %d 条，要 46/38", len(vf.Vectors), n)
		}
		c2, err := a.Defs().Compat(ctx, gen.TypeCompatRequest{Src: "B0608方案@1", Dst: "上下文包@1"})
		if err != nil || c2.Ok || c2.Rule != "C2" || c2.Reason == nil || !strings.Contains(*c2.Reason, "上下文装配") {
			t.Errorf("空 AssignAt 应按 C2 拒绝：%+v %v", c2, err)
		}
		for _, r := range []gen.TypeCompatRequest{
			{Src: "列表[", Dst: "任意"},
			{Src: "B0608方案@1", Dst: "没注册@1"},
			{Src: "T", Dst: "任意"},
		} {
			if _, err := a.Defs().Compat(ctx, r); !IsCatalogInvalid(err) {
				t.Errorf("%s→%s 要 ErrCatalogInvalid：%v", r.Src, r.Dst, err)
			}
		}
	})
}
