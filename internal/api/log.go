package api

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/oraclepython/mooring/internal/logsub"
)

// SetLogSource sets the subscriber behind GET /v1/log; nil: no events socket.
func (s *Server) SetLogSource(sub *logsub.Subscriber) { s.logSrc = sub }

// secretsCache keeps KnownSecrets' answer for secretsTTL: log lines arrive
// in bursts (a reconnect replays up to 500), and each lookup reads the
// store and the live file.
type secretsCache struct {
	mu   sync.Mutex
	at   time.Time
	list []string
}

const secretsTTL = 10 * time.Second

// KnownSecrets is every secret the API knows, for masking log lines; the
// answer is reused for up to 10 s (a new key is masked by helperproto.Mask
// before it reaches this list).
func (s *Server) KnownSecrets() []string {
	c := &s.secrets
	c.mu.Lock()
	defer c.mu.Unlock()
	if now := s.clock(); c.at.IsZero() || now.Sub(c.at) >= secretsTTL || now.Before(c.at) {
		c.list, c.at = s.knownSecrets(context.Background()), now
	}
	return c.list
}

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
	offset, err := parseCursorOffset(r, "before")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	lines, total, next := s.logSrc.Page(before, offset, limit)
	page := map[string]any{"total": total, "offset": offset, "limit": limit}
	if next != 0 {
		page["next"] = next
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines, "page": page})
}
