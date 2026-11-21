package api

import (
	"net/http"
	"strings"
)

// authenticate checks the request's bearer token; the store compares hashes
// in constant time.
func (s *Server) authenticate(r *http.Request) (string, bool, error) {
	scheme, tok, found := strings.Cut(r.Header.Get("Authorization"), " ")
	tok = strings.TrimSpace(tok)
	if !found || !strings.EqualFold(scheme, "Bearer") || tok == "" {
		return "", false, nil
	}
	return s.store.TokenCheck(r.Context(), tok)
}
