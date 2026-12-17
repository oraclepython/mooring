package api

import (
	"net/http"
	"strings"
	"time"
)

// How a request authenticated.
const (
	viaBearer  = "bearer"
	viaSession = "session"
)

// authenticate checks the request's credentials and says which kind held.
// A Bearer header, if present, decides alone: a wrong bearer is refused even
// beside a valid session cookie. Otherwise the session cookie is checked;
// touch says whether that counts as activity (it does not for GET
// /v1/session, so polling cannot keep a session alive). The store compares
// hashes in constant time. expires is set for a session only.
func (s *Server) authenticate(r *http.Request, touch bool) (tokenID, via string, expires time.Time, ok bool, err error) {
	scheme, tok, found := strings.Cut(r.Header.Get("Authorization"), " ")
	tok = strings.TrimSpace(tok)
	if found && strings.EqualFold(scheme, "Bearer") && tok != "" {
		tokenID, ok, err = s.store.TokenCheck(r.Context(), tok)
		return tokenID, viaBearer, time.Time{}, ok, err
	}
	c, cerr := r.Cookie(sessionCookie)
	if cerr != nil || c.Value == "" {
		return "", "", time.Time{}, false, nil
	}
	ms := s.Mooring()
	tokenID, expires, ok, err = s.store.SessionCheck(r.Context(), c.Value, time.Now(), touch, time.Duration(ms.SessionIdleMinutes)*time.Minute, time.Duration(ms.SessionMaxHours)*time.Hour)
	return tokenID, viaSession, expires, ok, err
}
