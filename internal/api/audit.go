package api

import (
	"context"
	"net/http"
	"time"

	"github.com/oraclepython/mooring/internal/store"
)

// audit appends the request's audit row: time, token ID, method, path and
// status, never a body, query or header. The write outlives a cancelled
// request; a failure is logged at error level.
func (s *Server) audit(r *http.Request, start time.Time, tokenID string, status int) {
	e := store.AuditEntry{Time: start.UTC(), TokenID: tokenID, Method: r.Method, Path: r.URL.Path, Status: status}
	if err := s.store.Audit(context.WithoutCancel(r.Context()), e); err != nil {
		s.log.Error("audit failed", "method", r.Method, "path", r.URL.Path, "err", err)
	}
}
