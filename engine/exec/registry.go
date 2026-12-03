package exec

import (
	"fmt"
	"github.com/mio-cc/anywhere-door/gen"
	"maps"
	"reflect"
	"slices"
	"strings"
)

// Registry 在组装阶段写入，发布给调度器后只读。
type Registry struct{ byKind map[string]Executor }

func NewRegistry() *Registry { return &Registry{byKind: make(map[string]Executor)} }
func nilExecutor(e Executor) bool {
	if e == nil {
		return true
	}
	v := reflect.ValueOf(e)
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Chan, reflect.Func:
		return v.IsNil()
	}
	return false
}
func (r *Registry) Register(e Executor) error {
	if nilExecutor(e) {
		return fmt.Errorf("exec: 执行器为空")
	}
	k := e.Kind()
	if strings.TrimSpace(k) == "" {
		return fmt.Errorf("exec: 类型名为空")
	}
	if e.Caps().Model && k != string(gen.NodeTypeAgent) {
		return fmt.Errorf("exec: %s 不能声明模型能力", k)
	}
	if _, ok := r.Lookup(k); ok {
		return fmt.Errorf("exec: 重复注册 %s", k)
	}
	r.byKind[k] = e
	return nil
}
func (r *Registry) Lookup(kind string) (Executor, bool) { e, ok := r.byKind[kind]; return e, ok }
func (r *Registry) Kinds() []string                     { return slices.Sorted(maps.Keys(r.byKind)) }
