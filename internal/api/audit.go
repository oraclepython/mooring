package api

import (
	"context"
	"net/http"
	"time"

	"github.com/oraclepython/mooring/internal/store"
)

// audit appends the request's audit row: time, token ID, method, path
// (capped, see capPath) and status, never a body, query or header. The
// write outlives a cancelled request. A failure does not fail the request:
// it is logged at error level with the error's type only and counted (see
// Server.AuditFailures; known gap: the count is exposed nowhere yet).
func (s *Server) audit(r *http.Request, start time.Time, tokenID, path string, status int) {
	e := store.AuditEntry{Time: start.UTC(), TokenID: tokenID, Method: r.Method, Path: path, Status: status}
	if err := s.store.Audit(context.WithoutCancel(r.Context()), e); err != nil {
		s.auditFailures.Add(1)
		s.log.Error("audit failed", "method", r.Method, "path", path, "err_type", errType(err))
	}
}
