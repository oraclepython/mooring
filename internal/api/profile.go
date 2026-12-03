package api

import (
	"net/http"
	"strings"

	"github.com/oraclepython/mooring/internal/validate"
)

// codeNoProfile is the 404 code of GET /v1/profile when no site profile is
// enabled.
const codeNoProfile = "no_profile"

// RegisterProfile registers GET /v1/profile (the enabled profile's name, or
// 404 no_profile) and, with a site profile, its read and write routes.
func (s *Server) RegisterProfile() {
	s.HandleFunc("GET /v1/profile", func(w http.ResponseWriter, _ *http.Request) {
		if s.cfg.Profile == nil {
			writeProblem(w, http.StatusNotFound, "", validate.Errors{{Code: codeNoProfile, Message: "no site profile is enabled"}}, nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"name": s.cfg.Profile.Name()})
	})
	if s.cfg.Profile == nil {
		return
	}
	for _, rd := range s.cfg.Profile.Reads() {
		s.HandleFunc("GET "+rd.Pattern, func(w http.ResponseWriter, r *http.Request) {
			var pv []string
			for seg := range strings.SplitSeq(rd.Pattern, "/") {
				if v, ok := strings.CutPrefix(seg, "{"); ok {
					pv = append(pv, r.PathValue(strings.TrimSuffix(v, "}")))
				}
			}
			id, _, err := s.readID(r)
			if err != nil {
				s.failStore(w, r, err)
				return
			}
			m, _, err := s.pipeline.Revision(r.Context(), id)
			if err != nil {
				s.failStore(w, r, err)
				return
			}
			body, status, err := rd.View(pv, m)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			if status != http.StatusOK {
				code := "not_found"
				if status == http.StatusBadRequest {
					code = "invalid_key"
				}
				msg, ok := body["message"].(string)
				if !ok {
					msg = "not found"
				}
				writeProblem(w, status, "", validate.Errors{{Code: code, Message: msg}}, nil)
				return
			}
			writeJSON(w, status, body)
		})
	}
	for _, rt := range s.writes {
		if strings.HasPrefix(rt.pattern, "/v1/profile/") {
			s.HandleFunc(rt.method+" "+rt.pattern, s.writeHandler(rt))
		}
	}
}
