package api

// graphs.go 是 /api/v1/graphs 的接口（B.04.01），经 App.Graphs 调用产品层图服务（K426/K427）。
// 恢复接口 POST /graphs/{id}/restore 由 B.04.16 接到 GraphService.Restore（K438）。

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/mio-cc/anywhere-door/gen"
	"github.com/mio-cc/anywhere-door/internal/app"
)

const maxTitleRunes = 120 // B.04.15 GraphCreate.title、GraphMetaUpdate.title ≤ 120

var errNoApp = errors.New("api: 没有注入 App")

func (s *Server) graphs(w http.ResponseWriter, r *http.Request) (app.GraphService, bool) {
	if s.app == nil {
		writeError(w, r, errNoApp)
		return nil, false
	}
	return s.app.Graphs(), true
}

// decodeStrict 严格解码（拒绝未知字段）；请求体过大原样交给 writeError。
func decodeStrict(w http.ResponseWriter, r *http.Request, body io.Reader, v any, what string) bool {
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var mb *http.MaxBytesError
		if errors.As(err, &mb) {
			writeError(w, r, err)
			return false
		}
		writeError(w, r, &badRequestError{errs: []FieldError{{Message: "请求体不是合法的 " + what + "：" + err.Error()}}})
		return false
	}
	return true
}

func titleTooLong(w http.ResponseWriter, r *http.Request, t string) bool {
	if utf8.RuneCountInString(t) > maxTitleRunes {
		writeError(w, r, &badRequestError{errs: []FieldError{{Path: "/title", Message: "标题不能超过 120 个字"}}})
		return true
	}
	return false
}

// handleGraphList：GET /api/v1/graphs?limit=&cursor= → GraphMetaPage。
func (s *Server) handleGraphList(w http.ResponseWriter, r *http.Request) {
	gs, ok := s.graphs(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	lq := app.GraphListQuery{Cursor: q.Get("cursor")}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			writeError(w, r, &badRequestError{errs: []FieldError{{Path: "limit", Message: "limit 必须是 1–200 的整数"}}})
			return
		}
		lq.Limit = n
	}
	p, err := gs.List(r.Context(), lq)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// handleGraphCreate：POST /api/v1/graphs → 201 GraphRead。
func (s *Server) handleGraphCreate(w http.ResponseWriter, r *http.Request) {
	gs, ok := s.graphs(w, r)
	if !ok {
		return
	}
	var req gen.GraphCreate
	if !decodeStrict(w, r, r.Body, &req, "GraphCreate") {
		return
	}
	if req.Title != nil && titleTooLong(w, r, *req.Title) {
		return
	}
	out, err := gs.Create(r.Context(), req)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

// handleGraphGet：GET /api/v1/graphs/{id}?branch=&version= → GraphRead。
func (s *Server) handleGraphGet(w http.ResponseWriter, r *http.Request) {
	gs, ok := s.graphs(w, r)
	if !ok {
		return
	}
	version := app.GraphHead
	if v := r.URL.Query().Get("version"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			writeError(w, r, &badRequestError{errs: []FieldError{{Path: "version", Message: "version 必须是不小于 0 的整数"}}})
			return
		}
		version = n
	}
	out, err := gs.Get(r.Context(), r.PathValue("id"), r.URL.Query().Get("branch"), version)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleGraphPatch：PATCH /api/v1/graphs/{id} → OpsApplied（转成 set_graph_title Op）。
func (s *Server) handleGraphPatch(w http.ResponseWriter, r *http.Request) {
	gs, ok := s.graphs(w, r)
	if !ok {
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(body, &raw) != nil || raw["base_version"] == nil || raw["title"] == nil {
		writeError(w, r, &badRequestError{errs: []FieldError{{Message: "GraphMetaUpdate 要有 base_version 和 title"}}})
		return
	}
	var req gen.GraphMetaUpdate
	if !decodeStrict(w, r, bytes.NewReader(body), &req, "GraphMetaUpdate") {
		return
	}
	if req.BaseVersion < 0 {
		writeError(w, r, &badRequestError{errs: []FieldError{{Path: "/base_version", Message: "base_version 不能小于 0"}}})
		return
	}
	if titleTooLong(w, r, req.Title) {
		return
	}
	out, err := gs.PatchTitle(r.Context(), r.PathValue("id"), "", req)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleGraphDelete：DELETE /api/v1/graphs/{id} → 204（软删除，B.09 清理）。
func (s *Server) handleGraphDelete(w http.ResponseWriter, r *http.Request) {
	gs, ok := s.graphs(w, r)
	if !ok {
		return
	}
	if err := gs.Delete(r.Context(), r.PathValue("id"), s.now()); err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleGraphRestore：POST /api/v1/graphs/{id}/restore → 204（B.04.16；恢复软删除，幂等）。
func (s *Server) handleGraphRestore(w http.ResponseWriter, r *http.Request) {
	gs, ok := s.graphs(w, r)
	if !ok {
		return
	}
	if err := gs.Restore(r.Context(), r.PathValue("id")); err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleGraphValidate：GET /api/v1/graphs/{id}/validate?branch= → GraphValidation。
func (s *Server) handleGraphValidate(w http.ResponseWriter, r *http.Request) {
	gs, ok := s.graphs(w, r)
	if !ok {
		return
	}
	out, err := gs.Validate(r.Context(), r.PathValue("id"), r.URL.Query().Get("branch"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
