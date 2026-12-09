package schema

import (
	"sort"
	"strconv"

	"github.com/mio-cc/anywhere-door/gen"
)

// corePackage 是内置项在目录里的包名（B.04.15 NodeDefItem.package：内置是 core）。
const corePackage = "core"

// NodeDefEntry 是节点定义目录项（E.03.05 §4）。
type NodeDefEntry struct {
	Ref     gen.NodeTypeRef
	Package string
	Def     *gen.NodeDef
}

// TypeEntry 是类型目录项。
type TypeEntry struct {
	Ref     gen.TypeRef
	Package string
	Def     *gen.TypeDef
}

// RecipeEntry 是配方目录项。
type RecipeEntry struct {
	Ref     string
	Package string
	Def     *gen.Recipe
}

// RoleCardEntry 是角色卡目录项；Def 保持原始继承声明，不合并。
type RoleCardEntry struct {
	Ref     string
	Package string
	Def     *gen.Rolecard
}

// CatalogView 是注册表某一时刻的只读目录快照：四类枚举、既有查询与 Hash 都来自同一个 state。
type CatalogView interface {
	View
	NodeDefEntries() []NodeDefEntry
	TypeEntries() []TypeEntry
	RecipeEntries() []RecipeEntry
	RoleCardEntries() []RoleCardEntry
}

var _ CatalogView = (*state)(nil)

// Catalog 返回调用当时注册表内容的不可变目录视图；之后的安装、卸载不影响它。
func (r *Registry) Catalog() CatalogView { return r.state() }

// packageOf 按注册表 owner 给出包归属；内置（空串）转为 core。
func (st *state) packageOf(kind, name string) string {
	o := st.owner[kind+":"+name]
	if o == builtinOwner {
		return corePackage
	}
	return o
}

// NodeDefEntries 每个查找键取最高次版本，按 Ref 字符串序排序。
func (st *state) NodeDefEntries() []NodeDefEntry {
	keys := sortedKeys(st.nodedefs)
	out := make([]NodeDefEntry, 0, len(keys))
	for _, k := range keys {
		l := st.nodedefs[k]
		if len(l) == 0 {
			continue
		}
		d := l[len(l)-1]
		out = append(out, NodeDefEntry{Ref: gen.NodeTypeRef(k), Package: st.packageOf("node", d.Name), Def: d})
	}
	return out
}

// TypeEntries 每个 名称@主版本 取最高次版本，Ref 为实际 名称@主.次，按 Ref 字符串序排序。
func (st *state) TypeEntries() []TypeEntry {
	out := make([]TypeEntry, 0, len(st.types))
	for _, l := range st.types {
		if len(l) == 0 {
			continue
		}
		t := l[len(l)-1]
		ref := t.Name + "@" + strconv.FormatInt(t.Major, 10) + "." + strconv.FormatInt(t.Minor, 10)
		out = append(out, TypeEntry{Ref: gen.TypeRef(ref), Package: st.packageOf("type", t.Name), Def: t})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ref < out[j].Ref })
	return out
}

// RecipeEntries 列出全部 名称@版本 精确键，按 Ref 字符串序排序。
func (st *state) RecipeEntries() []RecipeEntry {
	keys := sortedKeys(st.recipes)
	out := make([]RecipeEntry, 0, len(keys))
	for _, k := range keys {
		c := st.recipes[k]
		out = append(out, RecipeEntry{Ref: k, Package: st.packageOf("recipe", c.Name), Def: c})
	}
	return out
}

// RoleCardEntries 列出全部 名称@版本 精确键，按 Ref 字符串序排序；不合并继承。
func (st *state) RoleCardEntries() []RoleCardEntry {
	keys := sortedKeys(st.rolecards)
	out := make([]RoleCardEntry, 0, len(keys))
	for _, k := range keys {
		c := st.rolecards[k]
		out = append(out, RoleCardEntry{Ref: k, Package: st.packageOf("role", c.Name), Def: c})
	}
	return out
}
