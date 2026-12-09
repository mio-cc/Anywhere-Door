package schema

import (
	"sort"
	"testing"

	"github.com/mio-cc/anywhere-door/gen"
)

// 旧 View 的两个实现者无需新增方法即可编译（E0305-T4 兼容证明）。
var (
	_ View = live{}
	_ View = (*state)(nil)
)

func extRecipe(name string, version int64) *gen.Recipe {
	return &gen.Recipe{Name: name, Version: version, OnOverflow: "truncate", Budget: gen.RecipeBudget{Ratio: 0.5}, Sections: []gen.Section{}}
}

func extRole(name string, version int64) *gen.Rolecard {
	return &gen.Rolecard{Name: name, Version: version, Identity: "测试", Mission: "测试"}
}

func extNodeV(name, version string) *gen.NodeDef {
	d := extNode(name)
	d.Version = version
	return d
}

func extTypeV(name string, major, minor int64) *gen.TypeDef {
	t := extType(name, minor)
	t.Major = major
	return t
}

func catalogPkg(name string) *Package {
	return &Package{
		Name: name, Version: "1.0.0",
		NodeDefs:  []*gen.NodeDef{extNodeV(name+"节点", "1.0"), extNodeV(name+"节点", "1.1"), extNodeV(name+"节点", "2.0")},
		Types:     []*gen.TypeDef{extTypeV(name+"类型", 1, 0), extTypeV(name+"类型", 1, 1), extTypeV(name+"类型", 2, 0)},
		Recipes:   []*gen.Recipe{extRecipe(name+"配方", 1), extRecipe(name+"配方", 2)},
		RoleCards: []*gen.Rolecard{extRole(name+"卡", 1), extRole(name+"卡", 2)},
	}
}

type catalogRefs struct{ nodes, types, recipes, roles []string }

func refsOf(c CatalogView) catalogRefs {
	var out catalogRefs
	for _, e := range c.NodeDefEntries() {
		out.nodes = append(out.nodes, string(e.Ref)+"|"+e.Package+"|"+e.Def.Version)
	}
	for _, e := range c.TypeEntries() {
		out.types = append(out.types, string(e.Ref)+"|"+e.Package)
	}
	for _, e := range c.RecipeEntries() {
		out.recipes = append(out.recipes, e.Ref+"|"+e.Package)
	}
	for _, e := range c.RoleCardEntries() {
		out.roles = append(out.roles, e.Ref+"|"+e.Package)
	}
	return out
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameRefs(a, b catalogRefs) bool {
	return sameStrings(a.nodes, b.nodes) && sameStrings(a.types, b.types) && sameStrings(a.recipes, b.recipes) && sameStrings(a.roles, b.roles)
}

func hasRef(l []string, want string) bool {
	for _, s := range l {
		if s == want {
			return true
		}
	}
	return false
}

func TestCatalog(t *testing.T) {
	t.Run("E0305-T1 内置目录与归属", func(t *testing.T) {
		c := builtinRegistry(t).Catalog()
		nodes, types, recipes, roles := c.NodeDefEntries(), c.TypeEntries(), c.RecipeEntries(), c.RoleCardEntries()
		if len(nodes) != 13 || len(types) != 17 || len(recipes) != 6 || len(roles) != 7 {
			t.Fatalf("数量：节点%d 类型%d 配方%d 角色卡%d", len(nodes), len(types), len(recipes), len(roles))
		}
		if !sort.SliceIsSorted(nodes, func(i, j int) bool { return nodes[i].Ref < nodes[j].Ref }) ||
			!sort.SliceIsSorted(types, func(i, j int) bool { return types[i].Ref < types[j].Ref }) ||
			!sort.SliceIsSorted(recipes, func(i, j int) bool { return recipes[i].Ref < recipes[j].Ref }) ||
			!sort.SliceIsSorted(roles, func(i, j int) bool { return roles[i].Ref < roles[j].Ref }) {
			t.Error("目录要按 Ref 字符串序排序")
		}
		for _, e := range nodes {
			d, ok := c.NodeDef(string(e.Ref))
			if e.Package != "core" || string(e.Ref) != e.Def.Name || !ok || d != e.Def {
				t.Errorf("节点目录项不对：%+v", e)
			}
		}
		for _, e := range types {
			d, ok := c.Type(string(e.Ref))
			if e.Package != "core" || !ok || d != e.Def {
				t.Errorf("类型目录项不对：%s %s", e.Ref, e.Package)
			}
		}
		for _, e := range recipes {
			d, ok := c.Recipe(e.Ref)
			if e.Package != "core" || !ok || d != e.Def {
				t.Errorf("配方目录项不对：%s", e.Ref)
			}
		}
		for _, e := range roles {
			d, ok := c.RoleCard(e.Ref)
			if e.Package != "core" || !ok || d != e.Def {
				t.Errorf("角色卡目录项不对：%s", e.Ref)
			}
		}
		empty := NewRegistry(Options{}).Catalog()
		if n, ty, re, ro := empty.NodeDefEntries(), empty.TypeEntries(), empty.RecipeEntries(), empty.RoleCardEntries(); n == nil || ty == nil || re == nil || ro == nil ||
			len(n)+len(ty)+len(re)+len(ro) != 0 {
			t.Error("空注册表四类目录都应当是非 nil 的空切片")
		}
	})

	t.Run("E0305-T2 版本选择与扩展", func(t *testing.T) {
		r := builtinRegistry(t)
		if msg := installErr(t, r, catalogPkg("pa")); msg != "" {
			t.Fatalf("安装失败：%s", msg)
		}
		c := r.Catalog()
		got := refsOf(c)
		for _, want := range []string{"pa/pa节点@1|pa|1.1", "pa/pa节点@2|pa|2.0"} {
			if !hasRef(got.nodes, want) {
				t.Errorf("节点目录缺 %s：%v", want, got.nodes)
			}
		}
		if hasRef(got.nodes, "pa/pa节点@1|pa|1.0") {
			t.Error("节点同主版本只取最高次版本")
		}
		for _, want := range []string{"pa类型@1.1|pa", "pa类型@2.0|pa"} {
			if !hasRef(got.types, want) {
				t.Errorf("类型目录缺 %s：%v", want, got.types)
			}
		}
		if hasRef(got.types, "pa类型@1.0|pa") {
			t.Error("类型同主版本只取最高次版本")
		}
		for _, e := range c.TypeEntries() {
			if e.Ref == "pa类型@1.1" && (e.Def.Major != 1 || e.Def.Minor != 1) {
				t.Errorf("类型 Def 版本与 Ref 不一致：%d.%d", e.Def.Major, e.Def.Minor)
			}
		}
		for _, want := range []string{"pa配方@1|pa", "pa配方@2|pa"} {
			if !hasRef(got.recipes, want) {
				t.Errorf("配方目录缺 %s：%v", want, got.recipes)
			}
		}
		for _, want := range []string{"pa卡@1|pa", "pa卡@2|pa"} {
			if !hasRef(got.roles, want) {
				t.Errorf("角色卡目录缺 %s：%v", want, got.roles)
			}
		}
		if len(got.nodes) != 15 || len(got.types) != 19 || len(got.recipes) != 8 || len(got.roles) != 9 {
			t.Errorf("安装后数量：%d %d %d %d", len(got.nodes), len(got.types), len(got.recipes), len(got.roles))
		}
		for _, e := range c.NodeDefEntries() {
			if d, ok := c.NodeDef(string(e.Ref)); !ok || d != e.Def {
				t.Errorf("目录引用 %s 在同一快照查不到对应定义", e.Ref)
			}
		}
	})

	t.Run("E0305-T3 快照与哈希一致", func(t *testing.T) {
		r := builtinRegistry(t)
		old := r.Catalog()
		oldRefs, oldHash := refsOf(old), old.Hash()
		if oldHash != r.Snapshot().Hash() {
			t.Fatal("目录 Hash 应与同一时刻 View.Hash 相同")
		}
		if msg := installErr(t, r, catalogPkg("pa")); msg != "" {
			t.Fatalf("安装失败：%s", msg)
		}
		if !sameRefs(refsOf(old), oldRefs) || old.Hash() != oldHash {
			t.Error("安装后旧目录或 Hash 变了")
		}
		if _, ok := old.NodeDef("pa/pa节点@1"); ok {
			t.Error("旧目录的查询看到了后装的节点")
		}
		installed := r.Catalog()
		if !hasRef(refsOf(installed).nodes, "pa/pa节点@1|pa|1.1") || installed.Hash() == oldHash {
			t.Error("新目录没有反映安装")
		}
		if installed.Hash() != r.Snapshot().Hash() {
			t.Error("新目录 Hash 与 View.Hash 不同")
		}

		before, beforeHash := refsOf(r.Catalog()), r.Catalog().Hash()
		bad := &Package{Name: "bad", Types: []*gen.TypeDef{extTypeV("方案", 1, 0)}}
		if msg := installErr(t, r, bad); msg == "" {
			t.Fatal("覆盖内置类型应当安装失败")
		}
		if !sameRefs(refsOf(r.Catalog()), before) || r.Catalog().Hash() != beforeHash {
			t.Error("失败的安装改变了目录或 Hash")
		}

		if err := r.Uninstall("pa"); err != nil {
			t.Fatalf("卸载失败：%v", err)
		}
		if !hasRef(refsOf(installed).nodes, "pa/pa节点@1|pa|1.1") {
			t.Error("卸载影响了已捕获的目录")
		}
		after := r.Catalog()
		if !sameRefs(refsOf(after), oldRefs) || after.Hash() != oldHash {
			t.Error("卸载后的新目录应回到安装前")
		}

		ab, ba := builtinRegistry(t), builtinRegistry(t)
		for _, p := range []string{"pa", "pb"} {
			if msg := installErr(t, ab, catalogPkg(p)); msg != "" {
				t.Fatal(msg)
			}
		}
		for _, p := range []string{"pb", "pa"} {
			if msg := installErr(t, ba, catalogPkg(p)); msg != "" {
				t.Fatal(msg)
			}
		}
		if !sameRefs(refsOf(ab.Catalog()), refsOf(ba.Catalog())) || ab.Catalog().Hash() != ba.Catalog().Hash() {
			t.Error("安装顺序不同时目录或 Hash 不一致")
		}
	})

	t.Run("E0305-T4 只读接口兼容", func(t *testing.T) {
		r := builtinRegistry(t)
		c := r.Catalog()
		want := refsOf(c)

		n := c.NodeDefEntries()
		n[0], n[len(n)-1] = n[len(n)-1], n[0]
		n[1] = NodeDefEntry{Ref: "假", Package: "假"}
		ty := c.TypeEntries()
		ty[0], ty[len(ty)-1] = ty[len(ty)-1], ty[0]
		ty[1] = TypeEntry{Ref: "假@1.0"}
		re := c.RecipeEntries()
		re[0] = RecipeEntry{Ref: "假@1"}
		ro := c.RoleCardEntries()
		ro[0] = RoleCardEntry{Ref: "假@1"}

		if !sameRefs(refsOf(c), want) || !sameRefs(refsOf(r.Catalog()), want) {
			t.Error("改动返回的切片污染了后续目录")
		}

		type onlyView struct{ View }
		var v View = onlyView{r.Snapshot()}
		if _, ok := v.(CatalogView); ok {
			t.Error("只实现旧 View 的类型不应被当成 CatalogView")
		}
		for name, old := range map[string]View{"Live": r.Live(), "Snapshot": r.Snapshot()} {
			if d, ok := old.NodeDef("Agent"); !ok || d.Name != "Agent" || old.Hash() != c.Hash() {
				t.Errorf("旧 View 的 %s 查询语义变了", name)
			}
		}

		defs := r.Snapshot().NodeDefs()
		entries := c.NodeDefEntries()
		if len(defs) != len(entries) {
			t.Fatalf("NodeDefs %d 个，目录 %d 个", len(defs), len(entries))
		}
		for i := range defs {
			if defs[i] != entries[i].Def {
				t.Errorf("第 %d 项：目录与 NodeDefs 不一致", i)
			}
		}
		if r.Live().Hash() != c.Hash() {
			t.Error("Live 与 Catalog 在无变更时 Hash 应相同")
		}
	})
}
