// Package catalog 是资源目录的产品层服务（B.06.08）：节点定义、类型、配方、角色卡与离线模型目录。
package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/mio-cc/anywhere-door/engine"
	"github.com/mio-cc/anywhere-door/engine/ctxasm/prompt"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/gen"
)

// 具名错误（B.06.08 §8）。
var (
	ErrNotFound = errors.New("catalog: 不存在")
	ErrInvalid  = errors.New("catalog: 请求不合法")
)

// maxChain 是类型继承链的最大层数（§6 第 4 条）。
const maxChain = 16

// DefQuery 是节点定义列表的筛选条件。
type DefQuery struct{ Category, Q string }

// Service 同时实现 app.DefsService 与 app.ModelService。
type Service struct {
	e       *engine.Engine
	targets []llm.Target // 仅 provider/model 标识副本，不持有 URL、Auth、Headers 或密钥名
}

// New 从配置复制 provider/model 标识，加演示默认模型；按 Ref 去重排序。
func New(e *engine.Engine, providers []llm.ProviderConfig) *Service {
	seen := map[string]bool{}
	var ts []llm.Target
	add := func(t llm.Target) {
		k := t.Provider + "/" + t.Model
		if !seen[k] {
			seen[k] = true
			ts = append(ts, t)
		}
	}
	for _, p := range providers {
		for _, m := range p.Models {
			add(llm.Target{Provider: p.Name, Model: m.ID})
		}
	}
	if t, ok := e.DefaultModel(); ok {
		add(t)
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i].Provider+"/"+ts[i].Model < ts[j].Provider+"/"+ts[j].Model })
	return &Service{e: e, targets: ts}
}

// clone 经 JSON 往返深拷贝，响应与注册表定义隔离（§6 第 2 条）。
func clone[T any](src *T) (T, error) {
	var out T
	b, err := json.Marshal(src)
	if err != nil {
		return out, fmt.Errorf("catalog: 复制定义：%w", err)
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return out, fmt.Errorf("catalog: 复制定义：%w", err)
	}
	return out, nil
}

func (s *Service) snap(ctx context.Context) (schema.CatalogView, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.e.Registry().Catalog(), nil
}

func nodeItem(e schema.NodeDefEntry) (gen.NodeDefItem, error) {
	d, err := clone(e.Def)
	return gen.NodeDefItem{Ref: e.Ref, Package: e.Package, Def: d}, err
}

func matchNode(e schema.NodeDefEntry, cat, q string) bool {
	if cat != "" && e.Def.Category != cat {
		return false
	}
	if q == "" {
		return true
	}
	q = strings.ToLower(q)
	desc := ""
	if e.Def.Description != nil {
		desc = *e.Def.Description
	}
	for _, s := range []string{string(e.Ref), e.Def.Name, desc} {
		if strings.Contains(strings.ToLower(s), q) {
			return true
		}
	}
	return false
}

// NodeDefs 列出节点定义；第二返回值是同一快照的 Hash。
func (s *Service) NodeDefs(ctx context.Context, q DefQuery) ([]gen.NodeDefItem, string, error) {
	cv, err := s.snap(ctx)
	if err != nil {
		return nil, "", err
	}
	qs := strings.TrimSpace(q.Q)
	out := []gen.NodeDefItem{}
	for _, e := range cv.NodeDefEntries() {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		if !matchNode(e, q.Category, qs) {
			continue
		}
		it, err := nodeItem(e)
		if err != nil {
			return nil, "", err
		}
		out = append(out, it)
	}
	return out, cv.Hash(), nil
}

// NodeDef 按 View.NodeDef 的引用解析返回目录项。
func (s *Service) NodeDef(ctx context.Context, ref string) (gen.NodeDefItem, string, error) {
	cv, err := s.snap(ctx)
	if err != nil {
		return gen.NodeDefItem{}, "", err
	}
	d, ok := cv.NodeDef(ref)
	if ok {
		for _, e := range cv.NodeDefEntries() {
			if e.Def == d {
				it, err := nodeItem(e)
				return it, cv.Hash(), err
			}
		}
	}
	return gen.NodeDefItem{}, "", fmt.Errorf("%w：节点定义「%s」", ErrNotFound, ref)
}

func typeRefOf(t *gen.TypeDef) gen.TypeRef {
	return gen.TypeRef(t.Name + "@" + strconv.FormatInt(t.Major, 10) + "." + strconv.FormatInt(t.Minor, 10))
}

// chainOf 从直接父类型到根；缺失、成环或超过 16 层带上下文返回错误。
func chainOf(cv schema.CatalogView, t *gen.TypeDef) (*[]gen.TypeRef, error) {
	if t.Extends == nil || *t.Extends == "" {
		return nil, nil
	}
	chain := []gen.TypeRef{}
	seen := map[gen.TypeRef]bool{typeRefOf(t): true}
	for cur := t; cur.Extends != nil && *cur.Extends != ""; {
		p, ok := cv.Type(string(*cur.Extends))
		if !ok {
			return nil, fmt.Errorf("catalog: 类型「%s」的父类型「%s」没有注册", typeRefOf(t), *cur.Extends)
		}
		r := typeRefOf(p)
		if seen[r] {
			return nil, fmt.Errorf("catalog: 类型「%s」的继承链成环：%s", typeRefOf(t), r)
		}
		if len(chain) >= maxChain {
			return nil, fmt.Errorf("catalog: 类型「%s」的继承链超过 %d 层", typeRefOf(t), maxChain)
		}
		seen[r] = true
		chain = append(chain, r)
		cur = p
	}
	return &chain, nil
}

func typeItem(cv schema.CatalogView, e schema.TypeEntry) (gen.TypeItem, error) {
	ch, err := chainOf(cv, e.Def)
	if err != nil {
		return gen.TypeItem{}, err
	}
	d, err := clone(e.Def)
	return gen.TypeItem{Ref: e.Ref, Package: e.Package, Def: d, Chain: ch}, err
}

// Types 按 layer（空、system、business）列出类型。
func (s *Service) Types(ctx context.Context, layer string) ([]gen.TypeItem, string, error) {
	if layer != "" && layer != "system" && layer != "business" {
		return nil, "", fmt.Errorf("%w：layer「%s」", ErrInvalid, layer)
	}
	cv, err := s.snap(ctx)
	if err != nil {
		return nil, "", err
	}
	out := []gen.TypeItem{}
	for _, e := range cv.TypeEntries() {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		sys := e.Def.System != nil && *e.Def.System
		if (layer == "system" && !sys) || (layer == "business" && sys) {
			continue
		}
		it, err := typeItem(cv, e)
		if err != nil {
			return nil, "", err
		}
		out = append(out, it)
	}
	return out, cv.Hash(), nil
}

// Type 与 View.Type 一致：解析到该主版本最高已安装次版本。
func (s *Service) Type(ctx context.Context, ref string) (gen.TypeItem, string, error) {
	cv, err := s.snap(ctx)
	if err != nil {
		return gen.TypeItem{}, "", err
	}
	if d, ok := cv.Type(ref); ok {
		for _, e := range cv.TypeEntries() {
			if e.Def == d {
				it, err := typeItem(cv, e)
				return it, cv.Hash(), err
			}
		}
	}
	return gen.TypeItem{}, "", fmt.Errorf("%w：类型「%s」", ErrNotFound, ref)
}

// Recipes 列出全部精确版本。
func (s *Service) Recipes(ctx context.Context) ([]gen.RecipeItem, string, error) {
	cv, err := s.snap(ctx)
	if err != nil {
		return nil, "", err
	}
	out := []gen.RecipeItem{}
	for _, e := range cv.RecipeEntries() {
		d, err := clone(e.Def)
		if err != nil {
			return nil, "", err
		}
		out = append(out, gen.RecipeItem{Ref: e.Ref, Package: e.Package, Def: d})
	}
	return out, cv.Hash(), nil
}

// Recipe 允许既有 View 的省略版本查询。
func (s *Service) Recipe(ctx context.Context, ref string) (gen.RecipeItem, string, error) {
	cv, err := s.snap(ctx)
	if err != nil {
		return gen.RecipeItem{}, "", err
	}
	if d, ok := cv.Recipe(ref); ok {
		for _, e := range cv.RecipeEntries() {
			if e.Def == d {
				c, err := clone(e.Def)
				return gen.RecipeItem{Ref: e.Ref, Package: e.Package, Def: c}, cv.Hash(), err
			}
		}
	}
	return gen.RecipeItem{}, "", fmt.Errorf("%w：配方「%s」", ErrNotFound, ref)
}

func roleItem(cv schema.CatalogView, e schema.RoleCardEntry) (gen.RolecardItem, error) {
	r, err := prompt.ResolveRoleCard(e.Ref, cv)
	if err != nil {
		return gen.RolecardItem{}, fmt.Errorf("catalog: 角色卡「%s」：%w", e.Ref, err)
	}
	d, err := clone(r)
	return gen.RolecardItem{Ref: e.Ref, Package: e.Package, Def: d}, err
}

// RoleCards 逐项按精确 ref 解析继承。
func (s *Service) RoleCards(ctx context.Context) ([]gen.RolecardItem, string, error) {
	cv, err := s.snap(ctx)
	if err != nil {
		return nil, "", err
	}
	out := []gen.RolecardItem{}
	for _, e := range cv.RoleCardEntries() {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		it, err := roleItem(cv, e)
		if err != nil {
			return nil, "", err
		}
		out = append(out, it)
	}
	return out, cv.Hash(), nil
}

// RoleCard 初始引用不存在返回 ErrNotFound；存在时复用 prompt.ResolveRoleCard。
func (s *Service) RoleCard(ctx context.Context, ref string) (gen.RolecardItem, string, error) {
	cv, err := s.snap(ctx)
	if err != nil {
		return gen.RolecardItem{}, "", err
	}
	if d, ok := cv.RoleCard(strings.TrimSuffix(ref, "@latest")); ok {
		for _, e := range cv.RoleCardEntries() {
			if e.Def == d {
				it, err := roleItem(cv, e)
				return it, cv.Hash(), err
			}
		}
	}
	return gen.RolecardItem{}, "", fmt.Errorf("%w：角色卡「%s」", ErrNotFound, ref)
}

// checkType 拒绝类型变量与未注册的命名类型。
func checkType(t *schema.Type, cv schema.CatalogView) error {
	switch t.Kind {
	case schema.Var:
		return fmt.Errorf("%w：含未绑定的类型变量 %s", ErrInvalid, t.String())
	case schema.List:
		return checkType(t.Elem, cv)
	case schema.Named:
		if _, ok := cv.Type(t.String()); !ok {
			return fmt.Errorf("%w：类型「%s」没有注册", ErrInvalid, t.String())
		}
	}
	return nil
}

// Compat 按冻结规则判断无节点上下文的兼容性（空 AssignAt）。
func (s *Service) Compat(ctx context.Context, req gen.TypeCompatRequest) (gen.Assign, error) {
	cv, err := s.snap(ctx)
	if err != nil {
		return gen.Assign{}, err
	}
	var ts [2]*schema.Type
	for i, r := range []gen.TypeRef{req.Src, req.Dst} {
		t, err := schema.Parse(string(r))
		if err != nil {
			return gen.Assign{}, fmt.Errorf("%w：%v", ErrInvalid, err)
		}
		if err := checkType(t, cv); err != nil {
			return gen.Assign{}, err
		}
		ts[i] = t
	}
	return schema.Assignable(ts[0], ts[1], schema.AssignAt{}, cv), nil
}

var efforts = map[string]gen.Effort{
	string(gen.EffortOff): gen.EffortOff, string(gen.EffortMinimal): gen.EffortMinimal,
	string(gen.EffortLow): gen.EffortLow, string(gen.EffortMedium): gen.EffortMedium,
	string(gen.EffortHigh): gen.EffortHigh, string(gen.EffortXhigh): gen.EffortXhigh,
	string(gen.EffortMax): gen.EffortMax,
}

// List 离线枚举已配置模型；能力失败不返回半份目录。
func (s *Service) List(ctx context.Context) ([]gen.Model, error) {
	out := []gen.Model{}
	for _, t := range s.targets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ref := t.Provider + "/" + t.Model
		if t.Provider == "" || t.Model == "" || strings.Contains(t.Provider, "/") {
			return nil, fmt.Errorf("catalog: 模型引用「%s」不合法", ref)
		}
		c, err := s.e.Models().Client(t.Provider, t.Model)
		if err != nil {
			return nil, fmt.Errorf("catalog: 模型「%s」能力：%w", ref, err)
		}
		cp := c.Caps()
		if cp.Window < 0 || cp.MaxOutput < 0 {
			return nil, fmt.Errorf("catalog: 模型「%s」容量为负", ref)
		}
		m := gen.Model{Ref: ref, Provider: t.Provider, Model: t.Model,
			Window: int64(cp.Window), MaxOutput: int64(cp.MaxOutput),
			Caps: gen.ModelCaps{Tools: cp.Tools, ParallelTools: cp.ParallelTools, Vision: cp.Vision,
				NativeSchema: cp.NativeSchema, PromptCache: cp.PromptCache}}
		if len(cp.Efforts) > 0 {
			es := make([]gen.Effort, 0, len(cp.Efforts))
			for _, e := range cp.Efforts {
				g, ok := efforts[e]
				if !ok {
					return nil, fmt.Errorf("catalog: 模型「%s」思考强度「%s」不合法", ref, e)
				}
				es = append(es, g)
			}
			m.Effort = &es
		}
		out = append(out, m)
	}
	return out, nil
}
