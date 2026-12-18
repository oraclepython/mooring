package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/validate"
)

// sessionCookie is the name of the session cookie.
const sessionCookie = "mooring_session"

// sessionPath is the session resource; POST on it is the one public write.
const sessionPath = "/v1/session"

// clearCookie expires the session cookie in the browser.
const clearCookie = sessionCookie + "=; Path=/; Max-Age=0; Secure; HttpOnly; SameSite=Strict"

// authInfoKey is the context key of a request's *authInfo.
type authInfoKey struct{}

// authInfo is how a request authenticated: "bearer" or "session", and for a
// session when it expires (idle or absolute, whichever is first).
type authInfo struct {
	via     string
	expires time.Time
}

func requestAuth(ctx context.Context) *authInfo {
	a, _ := ctx.Value(authInfoKey{}).(*authInfo)
	return a
}

// lastItem is the last comma-separated item of a header value, trimmed: the
// entry the adjacent trusted proxy appended itself.
func lastItem(v string) string {
	if i := strings.LastIndex(v, ","); i >= 0 {
		v = v[i+1:]
	}
	return strings.TrimSpace(v)
}

// expectedOrigin is the Origin a same-origin browser request carries. Behind
// a trusted proxy the forwarded protocol and host count.
func (s *Server) expectedOrigin(r *http.Request) string {
	scheme, host := "http", r.Host
	if r.TLS != nil {
		scheme = "https"
	}
	if s.trustedPeer(r) {
		if p := strings.ToLower(lastItem(r.Header.Get("X-Forwarded-Proto"))); p == "http" || p == "https" {
			scheme = p
		}
		if h := lastItem(r.Header.Get("X-Forwarded-Host")); h != "" {
			host = h
		}
	}
	return scheme + "://" + host
}

// originOK reports whether r carries the expected Origin or an allowed one.
// A missing Origin is not OK.
func (s *Server) originOK(r *http.Request) bool {
	o := r.Header.Get("Origin")
	return o != "" && (o == s.expectedOrigin(r) || slices.Contains(s.cfg.AllowedOrigins, o))
}

func (s *Server) trusted(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range s.cfg.TrustedProxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func peerHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// trustedPeer reports whether the TCP peer is a trusted proxy.
func (s *Server) trustedPeer(r *http.Request) bool {
	a, err := netip.ParseAddr(peerHost(r))
	return err == nil && s.trusted(a)
}

// clientAddr is the client's address: the peer, or behind a trusted proxy
// the first X-Forwarded-For address from the right that is not a proxy.
func (s *Server) clientAddr(r *http.Request) string {
	peer := peerHost(r)
	xff := r.Header.Get("X-Forwarded-For")
	if xff == "" || !s.trustedPeer(r) {
		return peer
	}
	items := strings.Split(xff, ",")
	leftmost := ""
	for i := len(items) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(items[i]))
		if err != nil {
			continue
		}
		leftmost = a.String()
		if !s.trusted(a) {
			return a.String()
		}
	}
	if leftmost != "" {
		return leftmost
	}
	return peer
}

// writeCSRF is the 403 for a cookie-authenticated write (or a login) from
// another origin or with no Origin header.
func writeCSRF(w http.ResponseWriter) {
	writeProblem(w, http.StatusForbidden, "", validate.Errors{{Code: "csrf",
		Message: "cross-origin or missing Origin on a cookie-authenticated write"}}, nil)
}

// scopeAllows reports whether a token of scope may call method and path:
// full tokens everything, "leases" only PUT /v1/leases, any other scope
// nothing.
func scopeAllows(scope, method, path string) bool {
	switch scope {
	case "":
		return true
	case "leases":
		return method == http.MethodPut && path == "/v1/leases"
	}
	return false
}

// writeScopeDenied writes the 403 for a call outside a token's scope.
func writeScopeDenied(w http.ResponseWriter) {
	const detail = "this token may only call PUT /v1/leases"
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(problem{Type: "about:blank", Title: http.StatusText(http.StatusForbidden),
		Status: http.StatusForbidden, Detail: detail,
		Errors: validate.Errors{{Code: "scope_denied", Message: detail}}})
}

// RegisterSession registers POST, GET and DELETE /v1/session. POST is public
// (ServeHTTP lets it through without authentication); it never logs, audits
// or returns the token it is given.
func (s *Server) RegisterSession() {
	s.HandleFunc("POST "+sessionPath, s.sessionLogin)
	s.HandleFunc("GET "+sessionPath, s.sessionGet)
	s.HandleFunc("DELETE "+sessionPath, s.sessionLogout)
}

func (s *Server) sessionLogin(w http.ResponseWriter, r *http.Request) {
	note, _ := r.Context().Value(auditNoteKey{}).(*auditNote)
	// Any refusal is counted with the unauthenticated requests, not audited
	// per request: the route is open to anyone who can reach it.
	refuse := func() {
		if note != nil {
			note.unauth = true
		}
	}
	if !s.originOK(r) {
		refuse()
		writeCSRF(w)
		return
	}
	b, err := readBody(r)
	if err != nil {
		refuse()
		s.fail(w, r, err)
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := decodeStrict(b, &body); err != nil {
		refuse()
		s.fail(w, r, err)
		return
	}
	if body.Token == "" {
		refuse()
		writeProblem(w, http.StatusBadRequest, "", validate.Errors{{Path: "token", Code: "required", Message: "token is required"}}, nil)
		return
	}
	id, ok, err := s.store.TokenCheck(r.Context(), body.Token)
	if err != nil {
		refuse()
		s.fail(w, r, err)
		return
	}
	if !ok {
		refuse()
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeProblem(w, http.StatusUnauthorized, "", nil, nil)
		return
	}
	scope, err := s.store.TokenScope(r.Context(), id)
	if err != nil {
		refuse()
		s.fail(w, r, err)
		return
	}
	if scope != "" {
		// A scoped token never gets a browser session.
		refuse()
		writeScopeDenied(w)
		return
	}
	plain, err := s.store.SessionCreate(r.Context(), id, time.Now())
	if err != nil {
		refuse()
		s.fail(w, r, err)
		return
	}
	if note != nil {
		note.tokenID, note.via = id, viaSession
	}
	// No MaxAge: a browser-session cookie; the server enforces the lifetime.
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: plain, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) sessionGet(w http.ResponseWriter, r *http.Request) {
	a := requestAuth(r.Context())
	if a == nil { // not reachable: ServeHTTP authenticates first
		writeProblem(w, http.StatusUnauthorized, "", nil, nil)
		return
	}
	out := map[string]any{"authenticated": true, "via": a.via, "expires_at": nil}
	if a.via == viaSession {
		out["expires_at"] = a.expires.UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) sessionLogout(w http.ResponseWriter, r *http.Request) {
	// Only the session that authenticated this request is ended; a bearer
	// caller does not touch whatever cookie came along.
	if a := requestAuth(r.Context()); a != nil && a.via == viaSession {
		c, err := r.Cookie(sessionCookie)
		if err == nil && c.Value != "" {
			if err := s.store.SessionDelete(r.Context(), c.Value); err != nil {
				s.fail(w, r, err)
				return
			}
			s.streams.end(sessionKey(c.Value))
		}
	}
	w.Header().Add("Set-Cookie", clearCookie)
	w.WriteHeader(http.StatusNoContent)
}
