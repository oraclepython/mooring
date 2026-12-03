package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"time"

	"github.com/oraclepython/mooring/internal/store"
)

// auditNoteKey is the context key of a request's *auditNote.
type auditNoteKey struct{}

// auditNote is what a handler adds to its request's audit row: the hex
// SHA-256 of the live file it read, never the file's content. The login
// handler, which runs before authentication, also sets tokenID and via, or
// unauth when the login failed (the request is then only counted).
type auditNote struct {
	liveSHA256 string
	tokenID    string
	via        string
	unauth     bool
}

// noteLiveSHA256 records the SHA-256 of the live bytes b in r's audit row.
func noteLiveSHA256(r *http.Request, b []byte) {
	if n, ok := r.Context().Value(auditNoteKey{}).(*auditNote); ok {
		sum := sha256.Sum256(b)
		n.liveSHA256 = hex.EncodeToString(sum[:])
	}
}

// audit appends the request's audit row: time, token ID, how it authenticated, method, path
// (capped, see capPath), status and the live file's SHA-256 if the handler
// read it (see noteLiveSHA256), never a body, query or header. The
// write outlives a cancelled request. A failure does not fail the request:
// it is logged at error level with the error's type only and counted (see
// Server.AuditFailures; known gap: the count is exposed nowhere yet).
func (s *Server) audit(r *http.Request, start time.Time, tokenID, via, path string, status int, liveSHA string) {
	e := store.AuditEntry{Time: start.UTC(), TokenID: tokenID, Via: via, Method: r.Method, Path: path, Status: status, LiveSHA256: liveSHA}
	if err := s.store.Audit(context.WithoutCancel(r.Context()), e); err != nil {
		s.auditFailures.Add(1)
		s.log.Error("audit failed", "method", r.Method, "path", path, "err_type", errType(err))
	}
}
