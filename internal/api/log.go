package api

import (
	"context"
	"net/http"
	"strconv"

	"github.com/oraclepython/mooring/internal/logsub"
)

// SetLogSource sets the subscriber behind GET /v1/log; nil: no events socket.
func (s *Server) SetLogSource(sub *logsub.Subscriber) { s.logSrc = sub }

// KnownSecrets is every secret the API knows, for masking log lines.
func (s *Server) KnownSecrets() []string { return s.knownSecrets(context.Background()) }

// handleLog is GET /v1/log: the last dhcpd log lines, newest first.
func (s *Server) handleLog(w http.ResponseWriter, r *http.Request) {
	if s.logSrc == nil {
		s.fail(w, r, dnsProblem(http.StatusServiceUnavailable, "helper_unavailable",
			"the helper events socket is not configured (MOORING_HELPER_EVENTS_SOCKET)"))
		return
	}
	qv := r.URL.Query()
	limit := 100
	if v := qv.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			s.fail(w, r, badRequest("limit", "invalid_range", "limit must be 1..500"))
			return
		}
		limit = n
	}
	var before uint64
	if v := qv.Get("before"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			s.fail(w, r, badRequest("before", "invalid_value", "before must be a line number returned as next"))
			return
		}
		before = n
	}
	lines, total, next := s.logSrc.Page(before, limit)
	page := map[string]any{"total": total, "limit": limit}
	if next != 0 {
		page["next"] = next
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines, "page": page})
}
