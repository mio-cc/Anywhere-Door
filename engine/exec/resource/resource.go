// Package resource implements the built-in resource node. It never acquires a model client.
package resource

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"regexp"
	"strconv"
	"strings"

	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/ctxasm"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/gen"
)

// Executor is stateless; register &resource.Executor{}.
type Executor struct{}

var _ exec.Executor = (*Executor)(nil)
var _ exec.Cacheable = (*Executor)(nil)

func (*Executor) Kind() string    { return string(gen.NodeTypeResource) }
func (*Executor) Caps() exec.Caps { return exec.Caps{} }

const (
	model       = "模型"
	prompt      = "提示词"
	card        = "角色卡"
	list        = "列表"
	constant    = "常量"
	refType     = "资源引用@1"
	itemsType   = "列表[资源引用@1]"
	inlineLimit = 4096
)

var (
	placeholder  = regexp.MustCompile(`\{\{\s*([^{}]*?)\s*\}\}`)
	credential   = regexp.MustCompile(`(?i)\{\{\s*secret\s*:|\bsk-[a-z0-9_-]{8,}|\bAIza[a-z0-9_-]{16,}|\bbearer\s+[a-z0-9._~+/=-]{8,}`)
	errSensitive = errors.New("资源不能包含密钥或密钥占位符")
	errModel     = errors.New("请提供有效的 provider 和 model，且只填写模型配置")
	errCard      = errors.New("请选择冻结视图中存在的角色卡版本")
	errList      = errors.New("请提供 JSON 数组或可读的工作区数组引用")
	errJSON      = errors.New("资源值不是有效的 JSON")
)

func safe(v any) bool {
	switch x := v.(type) {
	case string:
		return !credential.MatchString(x)
	case []any:
		for _, v := range x {
			if !safe(v) {
				return false
			}
		}
	case map[string]any:
		for k, v := range x {
			switch strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(k)) {
			case "apikey", "xapikey", "secret", "clientsecret", "secretkey", "accesskey", "accesskeyid", "secretaccesskey", "token", "accesstoken", "refreshtoken", "password", "authorization", "proxyauthorization", "credentials", "privatekey":
				return false
			}
			if !safe(k) || !safe(v) {
				return false
			}
		}
	}
	return true
}

// Values from RunCtx are decoded JSON. Keep their scalar types and detach containers.
func copyValue(v any) any { return (exec.Value{Data: v}).AssemblyValue().Data }
func objectModel(v any) (string, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return "", false
	}
	p, _ := m["provider"].(string)
	name, _ := m["model"].(string)
	return p, strings.TrimSpace(p) != "" && strings.TrimSpace(name) != ""
}
func checkModel(v any, has func(string) bool) error {
	p, ok := objectModel(v)
	if !ok {
		return errModel
	}
	for k := range v.(map[string]any) {
		switch k {
		case "provider", "model", "sampling", "fallback":
		default:
			return errModel
		}
	}
	if has != nil && !has(p) {
		return errors.New("模型提供方不在冻结配置中")
	}
	return nil
}
func listRef(v any) (blob.Ref, bool) {
	var s string
	switch x := v.(type) {
	case string:
		s = x
	case blob.Ref:
		s = string(x)
	default:
		return "", false
	}
	r, err := blob.ParseRef(s)
	return r, err == nil
}

type spec struct {
	kind, pin, template, role, version string
	value                              any
	blob                               blob.Ref
}

func option(p exec.Params, k, def string) string {
	v, ok := p[k]
	if !ok {
		return def
	}
	s, _ := v.(string)
	return s
}
func parse(p exec.Params, view schema.View, has func(string) bool) (s spec, field string, err error) {
	s.kind = option(p, "kind", model)
	s.pin = option(p, "pin", "snapshot")
	if s.pin != "snapshot" && s.pin != "link" {
		return s, "pin", errors.New("版本方式必须是 snapshot 或 link")
	}
	switch s.kind {
	case card:
		ref, _ := p["rolecard"].(string)
		name, ver, ok := strings.Cut(ref, "@")
		if !ok || strings.TrimSpace(name) == "" || !safe(ref) || view == nil {
			return s, "rolecard", errCard
		}
		key := ref
		// The View is the startup snapshot. A concrete effective ref always wins, even for link.
		if ver == "latest" {
			key = name
		} else if n, e := strconv.ParseInt(ver, 10, 64); e != nil || n < 1 || strconv.FormatInt(n, 10) != ver {
			return s, "rolecard", errCard
		}
		c, ok := view.RoleCard(key)
		if !ok || c == nil || c.Name != name || c.Version < 1 {
			return s, "rolecard", errCard
		}
		s.version = strconv.FormatInt(c.Version, 10)
		if ver != "latest" && ver != s.version {
			return s, "rolecard", errCard
		}
		s.role = name + "@" + s.version
	case prompt:
		var ok bool
		s.template, ok = p["template"].(string)
		if !ok && p["template"] != nil {
			return s, "template", errors.New("模板必须为文本")
		}
		if !safe(s.template) {
			return s, "template", errSensitive
		}
	case model, list, constant:
		v, exists := p["value"]
		if !exists {
			return s, "value", errors.New("请填写资源内容")
		}
		s.value = v
		if s.kind == list {
			if r, ok := listRef(v); ok {
				s.blob = r
				return s, "", nil
			}
		}
		if _, e := json.Marshal(v); e != nil {
			return s, "value", errJSON
		}
		if !safe(v) {
			return s, "value", errSensitive
		}
		switch s.kind {
		case model:
			err = checkModel(v, has)
		case list:
			a, ok := v.([]any)
			if !ok || a == nil {
				err = errList
			} else {
				err = checkItems(a, has)
			}
		}
		if err != nil {
			return s, "value", err
		}
	default:
		return s, "kind", errors.New("请选择有效的资源种类")
	}
	return s, "", nil
}
func checkItems(a []any, has func(string) bool) error {
	for _, v := range a {
		if _, ok := objectModel(v); ok {
			if err := checkModel(v, has); err != nil {
				return err
			}
		}
	}
	return nil
}
func (*Executor) Validate(n *graph.Node, _ *graph.Graph, v schema.View) []gen.Diag {
	p := exec.Params{}
	var field string
	var err error
	if n != nil && n.Params != nil {
		for k, raw := range *n.Params {
			var x any
			if json.Unmarshal(raw, &x) != nil {
				field = k
				err = errJSON
				break
			}
			p[k] = x
		}
	}
	if err == nil {
		_, field, err = parse(p, v, nil)
	}
	if err == nil {
		return nil
	}
	d := gen.Diag{Code: gen.DiagV03, Level: gen.DiagLevelError, Param: &field, Msg: err.Error()}
	if n != nil {
		d.Node = &n.ID
	}
	return []gen.Diag{d}
}

// Keep repeated substitutions as slices, rather than allocating the expanded prompt before spilling it.
type rendered struct {
	parts   []string
	large   bool
	missing []string
}

func (r rendered) reader() io.Reader {
	rs := make([]io.Reader, 0, len(r.parts))
	for _, s := range r.parts {
		rs = append(rs, strings.NewReader(s))
	}
	return io.MultiReader(rs...)
}
func render(t string, in exec.Inputs) (r rendered, err error) {
	ports := map[string]exec.Value{}
	for _, x := range in {
		ports[x.Port] = x.Value
	}
	substitutions := map[string]string{}
	at := 0
	remaining := inlineLimit
	add := func(text string) {
		if len(text) > remaining {
			r.large = true
			remaining = 0
		} else {
			remaining -= len(text)
		}
		if text != "" {
			r.parts = append(r.parts, text)
		}
	}
	for _, m := range placeholder.FindAllStringSubmatchIndex(t, -1) {
		add(t[at:m[0]])
		at = m[1]
		name := t[m[2]:m[3]]
		if !schema.ValidPortName(name) {
			return r, errors.New("模板变量不是有效的输入端口名")
		}
		text, done := substitutions[name]
		if !done {
			v, ok := ports[name]
			switch {
			case !ok:
				r.missing = append(r.missing, name)
			case v.Data == nil && v.Ref != "":
				if _, e := blob.ParseRef(string(v.Ref)); e != nil {
					return r, errJSON
				}
				text = string(v.Ref)
			default:
				if !safe(v.Data) {
					return r, errSensitive
				}
				if str, ok := v.Data.(string); ok {
					text = str
				} else {
					b, e := json.Marshal(v.Data)
					if e != nil {
						return r, errJSON
					}
					text = string(b)
				}
			}
			substitutions[name] = text
		}
		add(text)
	}
	add(t[at:])
	return r, nil
}
func resourceRef(k string, v any) map[string]any { return map[string]any{"kind": k, "ref": v} }
func user(err error) error                       { return exec.Fail(gen.FailureClassUserInput, err) }
func storageErr(err error) error {
	if errors.Is(err, blob.ErrNotFound) || errors.Is(err, blob.ErrBadRef) {
		return user(errList)
	}
	return exec.Fail(exec.ClassOf(err), errors.New("工作区资源读写失败"))
}
func loadList(rc exec.RunCtx, r blob.Ref) ([]any, error) {
	if rc.Blobs() == nil {
		return nil, errors.New("缺少工作区存储")
	}
	rd, _, err := rc.Blobs().Get(rc, r)
	if err != nil {
		return nil, storageErr(err)
	}
	defer func() { _ = rd.Close() }()
	dec := json.NewDecoder(rd)
	dec.UseNumber()
	var a []any
	if err = dec.Decode(&a); err != nil || a == nil {
		return nil, decodeErr(err)
	}
	if err = dec.Decode(new(any)); err != io.EOF {
		return nil, decodeErr(err)
	}
	if !safe(a) {
		return nil, user(errSensitive)
	}
	if err = checkItems(a, rc.HasProvider); err != nil {
		return nil, user(err)
	}
	return a, nil
}
func decodeErr(err error) error {
	var syntax *json.SyntaxError
	var typ *json.UnmarshalTypeError
	if err == nil || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &syntax) || errors.As(err, &typ) {
		return user(errList)
	}
	return storageErr(err)
}

func metadata(in exec.Inputs, view schema.View) (exec.Value, error) {
	var m exec.Value
	var vals []ctxasm.Value
	seen := map[string]bool{}
	for _, x := range in {
		v := x.Value
		m.Taint = m.Taint || v.Taint
		m.Partial = m.Partial || v.Partial
		for _, src := range v.TaintSrc {
			if !safe(src) {
				return m, errSensitive
			}
			if !seen[src] {
				seen[src] = true
				m.TaintSrc = append(m.TaintSrc, src)
			}
		}
		av := v.AssemblyValue()
		if view == nil {
			av.Type = ""
		}
		vals = append(vals, av)
	}
	m.Inherit = ctxasm.Carry(vals, view)
	if !safe(m.Inherit) {
		return m, errSensitive
	}
	return m, nil
}
func (e *Executor) Run(rc exec.RunCtx, in exec.Inputs) (exec.Outputs, error) {
	if err := rc.Err(); err != nil {
		return nil, err
	}
	s, _, err := parse(rc.Params(), rc.View(), rc.HasProvider)
	if err != nil {
		return nil, user(err)
	}
	if s.kind != list && rc.HasOutput("items") {
		return nil, user(errors.New("只有列表资源可以连接 items 出口"))
	}
	meta, err := metadata(in, rc.View())
	if err != nil {
		return nil, user(err)
	}
	out := exec.Outputs{}
	ref := resourceRef(s.kind, nil)
	switch s.kind {
	case model, constant:
		ref["ref"] = copyValue(s.value)
	case card:
		ref["ref"], ref["version"] = s.role, s.version
	case list:
		a, _ := s.value.([]any)
		if s.blob != "" {
			a, err = loadList(rc, s.blob)
			if err != nil {
				return nil, err
			}
		}
		ref["ref"] = copyValue(a)
		items := make([]any, 0, len(a))
		for _, x := range a {
			k := constant
			if _, ok := objectModel(x); ok {
				k = model
			}
			items = append(items, resourceRef(k, copyValue(x)))
		}
		v := meta
		v.Inherit = copyValue(meta.Inherit).(map[string]any)
		v.TaintSrc = append([]string(nil), meta.TaintSrc...)
		v.Type, v.Data = itemsType, items
		out["items"] = v
	case prompt:
		r, err := render(s.template, in)
		if err != nil {
			return nil, user(err)
		}
		if credential.MatchReader(bufio.NewReader(r.reader())) {
			return nil, user(errSensitive)
		}
		for range r.missing {
			rc.Log(slog.LevelWarn, "提示词变量未接线，已用空文本替代")
		}
		if r.large {
			if rc.Blobs() == nil {
				return nil, errors.New("长提示词需要工作区存储")
			}
			br, err := rc.Blobs().Put(rc, r.reader(), "text/plain; charset=utf-8")
			if err != nil {
				return nil, storageErr(err)
			}
			ref["ref"] = string(br)
		} else {
			ref["ref"] = strings.Join(r.parts, "")
		}
	}
	meta.Type, meta.Data = refType, ref
	out["ref"] = meta
	return out, nil
}
func (e *Executor) CacheKey(rc exec.RunCtx, in exec.Inputs) (string, bool) {
	s, _, err := parse(rc.Params(), rc.View(), rc.HasProvider)
	items := rc.HasOutput("items")
	if err != nil || rc.Err() != nil || s.blob != "" || (items && s.kind != list) {
		return "", false
	}
	p := exec.Params{"kind": s.kind, "pin": s.pin}
	switch s.kind {
	case card:
		p["rolecard"] = s.role
	case prompt:
		r, err := render(s.template, in)
		if err != nil || r.large || len(r.missing) > 0 || credential.MatchString(strings.Join(r.parts, "")) {
			return "", false
		}
		p["template"] = s.template
	default:
		p["value"] = s.value
	}
	m, err := metadata(in, rc.View())
	if err != nil {
		return "", false
	} // Include lossless JSON too: graph.Canonical uses JS numbers; a large JSON integer must not alias its neighbour.
	b, err := json.Marshal([]any{p, in, m.Inherit})
	if err != nil {
		return "", false
	}
	return exec.Key(e.Kind(), p, in, []any{items, s.version, graph.HashBytes(b)})
}
