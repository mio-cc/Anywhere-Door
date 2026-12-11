package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/mio-cc/anywhere-door/gen"
	"github.com/mio-cc/anywhere-door/internal/app"
)

// 节点库接口（B.04.06）：只调用 App.Defs，ETag 取服务同一次返回的 Hash（B.04.06 §5）。

var errNoDefs = errors.New("api: 没有资源目录服务")

// defsErr 把目录错误转成现有的 404 / 400；其余原样交给 writeError 按 500 处理（B.04.06 §7）。
func defsErr(err error, resource, id, path string) error {
	switch {
	case app.IsCatalogNotFound(err):
		return &notFoundError{resource: resource, id: id}
	case app.IsCatalogInvalid(err):
		return &badRequestError{errs: []FieldError{{Path: path, Message: "取值不合法"}}}
	}
	return err
}

// etagMatch：If-None-Match 里有 * 或与 tag 相同的实体标签（弱比较）。
func etagMatch(header, tag string) bool {
	for _, p := range strings.Split(header, ",") {
		p = strings.TrimSpace(p)
		if p == "*" || strings.TrimPrefix(p, "W/") == tag {
			return true
		}
	}
	return false
}

// catalogGet 调一次目录服务，按它返回的 Hash 写 ETag；匹配时 304 无正文。
func catalogGet[T any](s *Server, w http.ResponseWriter, r *http.Request, resource, id, path string,
	f func(app.DefsService) (T, string, error)) {
	if s.defs == nil {
		writeError(w, r, errNoDefs)
		return
	}
	v, hash, err := f(s.defs)
	if err != nil {
		writeError(w, r, defsErr(err, resource, id, path))
		return
	}
	tag := `"` + hash + `"`
	w.Header().Set("ETag", tag)
	if inm := r.Header.Get("If-None-Match"); inm != "" && etagMatch(inm, tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleNodeDefList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	catalogGet(s, w, r, "节点类型", "", "query", func(d app.DefsService) ([]gen.NodeDefItem, string, error) {
		return d.NodeDefs(r.Context(), app.DefQuery{Category: q.Get("category"), Q: q.Get("q")})
	})
}

func (s *Server) handleNodeDefGet(w http.ResponseWriter, r *http.Request) {
	ref := r.PathValue("ref")
	catalogGet(s, w, r, "节点类型", ref, "/ref", func(d app.DefsService) (gen.NodeDefItem, string, error) {
		return d.NodeDef(r.Context(), ref)
	})
}

func (s *Server) handleTypeList(w http.ResponseWriter, r *http.Request) {
	layer := r.URL.Query().Get("layer")
	catalogGet(s, w, r, "类型", "", "layer", func(d app.DefsService) ([]gen.TypeItem, string, error) {
		return d.Types(r.Context(), layer)
	})
}

func (s *Server) handleTypeGet(w http.ResponseWriter, r *http.Request) {
	ref := r.PathValue("ref")
	catalogGet(s, w, r, "类型", ref, "/ref", func(d app.DefsService) (gen.TypeItem, string, error) {
		return d.Type(r.Context(), ref)
	})
}

func (s *Server) handleRecipeList(w http.ResponseWriter, r *http.Request) {
	catalogGet(s, w, r, "配方", "", "", func(d app.DefsService) ([]gen.RecipeItem, string, error) {
		return d.Recipes(r.Context())
	})
}

func (s *Server) handleRecipeGet(w http.ResponseWriter, r *http.Request) {
	ref := r.PathValue("ref")
	catalogGet(s, w, r, "配方", ref, "/ref", func(d app.DefsService) (gen.RecipeItem, string, error) {
		return d.Recipe(r.Context(), ref)
	})
}

// handleTypeCompat：POST /api/v1/types/compat，TypeCompatRequest → Assign；不兼容本身是 200（B.04.06 §7）。
func (s *Server) handleTypeCompat(w http.ResponseWriter, r *http.Request) {
	if s.defs == nil {
		writeError(w, r, errNoDefs)
		return
	}
	var req gen.TypeCompatRequest
	if !decodeStrict(w, r, r.Body, &req, "TypeCompatRequest") {
		return
	}
	out, err := s.defs.Compat(r.Context(), req)
	if err != nil {
		writeError(w, r, defsErr(err, "类型", string(req.Src), "/src"))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRoleCardList(w http.ResponseWriter, r *http.Request) {
	catalogGet(s, w, r, "角色卡", "", "", func(d app.DefsService) ([]gen.RolecardItem, string, error) {
		return d.RoleCards(r.Context())
	})
}

func (s *Server) handleRoleCardGet(w http.ResponseWriter, r *http.Request) {
	ref := r.PathValue("ref")
	catalogGet(s, w, r, "角色卡", ref, "/ref", func(d app.DefsService) (gen.RolecardItem, string, error) {
		return d.RoleCard(r.Context(), ref)
	})
}
