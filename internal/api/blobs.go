package api

// blobs.go 是 GET /api/v1/blobs/{ref}（B.04.03 §4、§5）。
// 引用可见性和二次脱敏都在产品层 App.Blobs()（B.06.06，K451）；这里只做 HTTP 适配与 Range。

import (
	"bytes"
	"io"
	"net/http"
	"time"

	"github.com/mio-cc/anywhere-door/gen"
)

// handleBlobGet：GET /api/v1/blobs/{ref} → 脱敏后的原文，支持 Range。
func (s *Server) handleBlobGet(w http.ResponseWriter, r *http.Request) {
	if s.app == nil {
		writeError(w, r, errNoApp)
		return
	}
	c, ok := CallerFrom(r.Context())
	if !ok {
		writeError(w, r, errUnauthorized)
		return
	}
	rc, m, err := s.app.Blobs().Open(r.Context(), c.Actor, gen.WsRef(r.PathValue("ref")))
	if err != nil {
		writeError(w, r, err)
		return
	}
	defer func() { _ = rc.Close() }()
	body, err := io.ReadAll(rc)
	if err != nil {
		writeError(w, r, err)
		return
	}
	if m.MediaType != "" {
		w.Header().Set("Content-Type", m.MediaType)
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}
