package api

import (
	"net/http"
	"strings"

	"github.com/oraclepython/mooring/internal/draft"
)

// etag is the entity tag of revision id: the ID in double quotes.
func etag(id string) string { return draft.ETag(id) }

// ifMatch returns the request's If-Match value for an exact comparison with
// the draft head's ETag. A missing or empty header is draft.ErrNoPrecondition
// (428). Only one strong entity tag is accepted: "*", a weak tag (W/"…"), a
// list, a repeated header or an unquoted value is draft.ErrPrecondition
// (412), as none can name exactly one revision.
func ifMatch(r *http.Request) (string, error) {
	vals := r.Header.Values("If-Match")
	if len(vals) > 1 {
		return "", draft.ErrPrecondition
	}
	v := ""
	if len(vals) == 1 {
		v = strings.TrimSpace(vals[0])
	}
	if v == "" {
		return "", draft.ErrNoPrecondition
	}
	if len(v) < 3 || v[0] != '"' || v[len(v)-1] != '"' || strings.ContainsAny(v[1:len(v)-1], "\", ") {
		return "", draft.ErrPrecondition
	}
	return v, nil
}
