package api

// runs.go 是 /api/v1/runs 的接口（B.04.03，M1 清单见 B.04.15 §4.1）。
// 业务都走产品层 RunService（B.06.00 §4，K431），不 import engine 子包（B.01 §2）。

import (
	"net/http"
	"strconv"

	"github.com/mio-cc/anywhere-door/gen"
	"github.com/mio-cc/anywhere-door/internal/app"
)

const runsPageMax = 200

// runsCaller 取鉴权得到的 actor；请求体里的 actor 一律不用。
func (s *Server) runsCaller(w http.ResponseWriter, r *http.Request) (app.RunService, gen.Actor, bool) {
	if s.app == nil {
		writeError(w, r, errNoApp)
		return nil, gen.Actor{}, false
	}
	c, ok := CallerFrom(r.Context())
	if !ok {
		writeError(w, r, errUnauthorized)
		return nil, gen.Actor{}, false
	}
	return s.app.Runs(), c.Actor, true
}

// handleRunStart：POST /api/v1/runs RunStart → 201 RunStarted；冻结预检拒绝 422 run_unsupported。
func (s *Server) handleRunStart(w http.ResponseWriter, r *http.Request) {
	svc, actor, ok := s.runsCaller(w, r)
	if !ok {
		return
	}
	var req gen.RunStart
	if !decodeStrict(w, r, r.Body, &req, "RunStart") {
		return
	}
	if req.GraphID == "" {
		writeError(w, r, &badRequestError{errs: []FieldError{{Path: "/graph_id", Message: "缺少 graph_id"}}})
		return
	}
	res, err := svc.Start(r.Context(), actor, req)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

// handleRunList：GET /api/v1/runs?graph_id=&session_id=&status=&limit=&cursor= → RunMetaPage。
func (s *Server) handleRunList(w http.ResponseWriter, r *http.Request) {
	svc, actor, ok := s.runsCaller(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	rq := app.RunQuery{GraphID: q.Get("graph_id"), SessionID: q.Get("session_id"), Status: q.Get("status"), Cursor: q.Get("cursor")}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > runsPageMax {
			writeError(w, r, &badRequestError{errs: []FieldError{{Path: "limit", Message: "limit 必须是 1–200 的整数"}}})
			return
		}
		rq.Limit = n
	}
	page, err := svc.List(r.Context(), actor, rq)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// handleRunGet：GET /api/v1/runs/{id} → RunView。
func (s *Server) handleRunGet(w http.ResponseWriter, r *http.Request) {
	svc, actor, ok := s.runsCaller(w, r)
	if !ok {
		return
	}
	v, err := svc.Get(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// handleRunPause / Resume / Cancel：POST /api/v1/runs/{id}/pause|resume|cancel → RunMeta。
func (s *Server) handleRunPause(w http.ResponseWriter, r *http.Request)  { s.runControl(w, r, 0) }
func (s *Server) handleRunResume(w http.ResponseWriter, r *http.Request) { s.runControl(w, r, 1) }
func (s *Server) handleRunCancel(w http.ResponseWriter, r *http.Request) { s.runControl(w, r, 2) }

func (s *Server) runControl(w http.ResponseWriter, r *http.Request, which int) {
	svc, actor, ok := s.runsCaller(w, r)
	if !ok {
		return
	}
	f := svc.Pause
	switch which {
	case 1:
		f = svc.Resume
	case 2:
		f = svc.Cancel
	}
	m, err := f(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// handleRunNodes：GET /api/v1/runs/{id}/nodes?scope=&node_id= → NodeSnapshot。
func (s *Server) handleRunNodes(w http.ResponseWriter, r *http.Request) {
	svc, actor, ok := s.runsCaller(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	snap, err := svc.Nodes(r.Context(), actor, r.PathValue("id"), app.NodeQuery{Scope: q.Get("scope"), NodeID: q.Get("node_id")})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

// handleRunNodeDetail：GET /api/v1/runs/{id}/nodes/{exec_key} → NodeDetail（大内容只给引用，B.04.03 §5）。
func (s *Server) handleRunNodeDetail(w http.ResponseWriter, r *http.Request) {
	svc, actor, ok := s.runsCaller(w, r)
	if !ok {
		return
	}
	d, err := svc.NodeDetail(r.Context(), actor, r.PathValue("id"), r.PathValue("exec_key"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}
