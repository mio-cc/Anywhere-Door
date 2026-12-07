package api

// ops.go 是 /api/v1/graphs/{id}/ops、undo、redo、revert 的接口（B.04.02）。
// 业务都走产品层 OpsService（B.06.00 §4，K428/K429），不 import engine 子包（B.01 §2）。

import (
	"net/http"
	"strconv"

	"github.com/mio-cc/anywhere-door/gen"
	"github.com/mio-cc/anywhere-door/internal/app"
	"github.com/mio-cc/anywhere-door/internal/app/ops"
)

const opsPageMax = 500

// opsCaller 取鉴权得到的 actor；请求体里的 actor 一律不用（C.05.01 §3）。
func (s *Server) opsCaller(w http.ResponseWriter, r *http.Request) (app.OpsService, gen.Actor, bool) {
	if s.app == nil {
		writeError(w, r, errNoApp)
		return nil, gen.Actor{}, false
	}
	c, ok := CallerFrom(r.Context())
	if !ok {
		writeError(w, r, errUnauthorized)
		return nil, gen.Actor{}, false
	}
	return s.app.Ops(), c.Actor, true
}

func parseNonNeg(w http.ResponseWriter, r *http.Request, name, v string) (int64, bool) {
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		writeError(w, r, &badRequestError{errs: []FieldError{{Path: name, Message: name + " 必须是不小于 0 的整数"}}})
		return 0, false
	}
	return n, true
}

// handleOpsSubmit：POST /api/v1/graphs/{id}/ops {branch, base_version, group_id?, ops} → 200 OpsApplied / 409 / 422 / 423。
// M1 没有提议接口，不返回 202（B.04.15 §4.1）。
func (s *Server) handleOpsSubmit(w http.ResponseWriter, r *http.Request) {
	svc, actor, ok := s.opsCaller(w, r)
	if !ok {
		return
	}
	var req gen.OpsRequest
	if !decodeStrict(w, r, r.Body, &req, "OpsRequest") {
		return
	}
	res, err := svc.Submit(r.Context(), r.PathValue("id"), actor, req)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleOpsHistory：GET /api/v1/graphs/{id}/ops?branch=&since_version=&actor=&limit=&cursor= → OpRecordPage。
func (s *Server) handleOpsHistory(w http.ResponseWriter, r *http.Request) {
	svc, actor, ok := s.opsCaller(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	hq := ops.HistoryQuery{Branch: q.Get("branch"), Actor: q.Get("actor"), Cursor: q.Get("cursor")}
	if v := q.Get("since_version"); v != "" {
		n, ok := parseNonNeg(w, r, "since_version", v)
		if !ok {
			return
		}
		hq.SinceVersion = n
	}
	if v := hq.Cursor; v != "" {
		if _, ok := parseNonNeg(w, r, "cursor", v); !ok {
			return
		}
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 || n > opsPageMax {
			writeError(w, r, &badRequestError{errs: []FieldError{{Path: "limit", Message: "limit 必须是 1–500 的整数"}}})
			return
		}
		hq.Limit = n
	}
	page, err := svc.History(r.Context(), r.PathValue("id"), actor, hq)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// handleUndo / handleRedo：POST /api/v1/graphs/{id}/undo|redo {branch} → OpsApplied。
// 只撤销当前调用方自己的组（E.05.03）；没有可撤销时 200 空 applied（E.05.02 §7）。
func (s *Server) handleUndo(w http.ResponseWriter, r *http.Request) { s.undoRedo(w, r, false) }
func (s *Server) handleRedo(w http.ResponseWriter, r *http.Request) { s.undoRedo(w, r, true) }

func (s *Server) undoRedo(w http.ResponseWriter, r *http.Request, redo bool) {
	svc, actor, ok := s.opsCaller(w, r)
	if !ok {
		return
	}
	var req gen.UndoRequest
	if !decodeStrict(w, r, r.Body, &req, "UndoRequest") {
		return
	}
	f := svc.Undo
	if redo {
		f = svc.Redo
	}
	res, err := f(r.Context(), r.PathValue("id"), actor, req)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleRevertOp：POST /api/v1/graphs/{id}/ops/{op_id}/revert → OpsApplied（授权按调用方判定，C.05.03-R2）。
func (s *Server) handleRevertOp(w http.ResponseWriter, r *http.Request) {
	svc, actor, ok := s.opsCaller(w, r)
	if !ok {
		return
	}
	res, err := svc.RevertOp(r.Context(), r.PathValue("id"), r.PathValue("op_id"), actor, "")
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
