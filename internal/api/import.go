package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/pos"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// posView is a source position; the statement's text is never shown.
type posView struct {
	Line int `json:"line"`
	Col  int `json:"col"`
}

type importFinding struct {
	Check string `json:"check"`
	posView
}

// ddnsTxtKeyword is the statement import keeps verbatim and warns about:
// dhcpd reads it as an ignored expression.
const ddnsTxtKeyword = "ddns-txt"

// handleImport imports a dhcpd.conf into an empty store as its first
// revision. It answers 201 with the ETag and the import report, 400 for a
// masked secret or a malformed JSON body, 409 for a non-empty store and 422
// when import refuses. The body is the file as text/plain (or
// application/octet-stream), or {"config": "<text>"} as application/json.
func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	asJSON := false
	if ct := r.Header.Get("Content-Type"); ct != "" {
		mt, _, err := mime.ParseMediaType(ct)
		switch {
		case err == nil && (mt == "text/plain" || mt == "application/octet-stream"):
		case err == nil && mt == "application/json":
			asJSON = true
		case err == nil && mt == "application/x-www-form-urlencoded":
			writeProblemDetail(w, http.StatusUnsupportedMediaType,
				"send the file as text/plain with curl --data-binary @file; curl -d strips newlines")
			return
		default:
			writeProblem(w, http.StatusUnsupportedMediaType, "", nil, nil)
			return
		}
	}
	body, err := readBody(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	src := string(body)
	if asJSON {
		var in struct {
			Config *string `json:"config"`
		}
		dec := json.NewDecoder(strings.NewReader(src))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil || in.Config == nil || dec.More() {
			writeProblem(w, http.StatusBadRequest, "", validate.Errors{{Path: "config", Code: "invalid",
				Message: `the JSON body must be {"config": "<dhcpd.conf text>"}`}}, nil)
			return
		}
		src = *in.Config
	}
	s.importText(w, r, src)
}

// importText imports the dhcpd.conf text src into an empty store and writes
// the answer of POST /v1/import; both import routes share it.
func (s *Server) importText(w http.ResponseWriter, r *http.Request, src string) {
	if s.pipeline.Deploying() {
		s.fail(w, r, draft.ErrDeploymentRunning)
		return
	}
	if id := s.pipeline.Unresolved(); id != "" {
		s.fail(w, r, &draft.UnresolvedError{ID: id})
		return
	}
	if hasMaskedSecret(src) {
		writeProblem(w, http.StatusBadRequest, "", validate.Errors{{Code: "masked_secret",
			Message: "a key secret is " + model.Redacted + "; send the real secret"}}, nil)
		return
	}
	m, rep, err := model.FromFile(src)
	if err != nil {
		s.importRefused(w, r, err)
		return
	}
	if errs := validate.RefuseMasked("", m); len(errs) > 0 {
		writeProblem(w, http.StatusBadRequest, "", errs, nil)
		return
	}
	out, err := render.SelfCheck(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	js, err := m.MarshalJSON()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sum := sha256.Sum256(out)
	rev, err := s.store.Import(r.Context(), store.Revision{
		Model: js, ModelVersion: model.ModelVersion, RenderedSHA256: hex.EncodeToString(sum[:]), Summary: "import",
	})
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	if err := s.autoSeed(r.Context()); err != nil {
		s.log.Error("lifecycle seeding failed", "err_type", errType(err))
	}
	s.recomputeLeaseSubnets(r.Context()) // leases may be stored before the first import
	verb := []posView{}
	warns := []map[string]any{}
	for _, p := range rep.Verbatim {
		verb = append(verb, posView{p.Line, p.Col})
		if keywordAt(src, p) == ddnsTxtKeyword {
			warns = append(warns, map[string]any{
				"check": "ddns-txt", "line": p.Line, "col": p.Col,
				"message": "ddns-txt is not a dhcpd statement; dhcpd ignores it",
			})
		}
	}
	fs := []importFinding{}
	for _, f := range rep.Findings {
		fs = append(fs, importFinding{string(f.Check), posView{f.Pos.Line, f.Pos.Col}})
	}
	w.Header().Set("ETag", etag(rev.ID))
	writeJSON(w, http.StatusCreated, map[string]any{
		"revision": metaOf(rev), "verbatim_count": len(verb), "verbatim": verb,
		"findings": fs, "id_findings": idFindingViews(rep.IDs), "semantic": findingViews(rep.Semantic), "warnings": warns,
	})
}

// keywordAt returns the first word of the statement at p in src.
func keywordAt(src string, p pos.Pos) string {
	if p.Offset < 0 || p.Offset > len(src) {
		return ""
	}
	f := strings.FieldsFunc(src[p.Offset:min(len(src), p.Offset+64)], func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '=' || r == ';'
	})
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

// importRefused answers 422 for a refusal by model.FromFile: the check IDs
// and key paths for semantic findings, the fixed position message otherwise.
func (s *Server) importRefused(w http.ResponseWriter, r *http.Request, err error) {
	var se *model.SemanticError
	var pe *pos.Error
	switch {
	case errors.As(err, &se):
		writeProblem(w, http.StatusUnprocessableEntity, "import refused", nil, se.Findings)
	case errors.As(err, &pe):
		writeProblem(w, http.StatusUnprocessableEntity, "import refused",
			validate.Errors{{Code: "import_refused", Message: pe.Error()}}, nil)
	default:
		s.fail(w, r, err)
	}
}

// hasMaskedSecret reports whether src has a `secret` keyword followed by the
// mask, bare or quoted. Comments are not tokens of that shape. Text that
// does not lex is left to FromFile to refuse.
func hasMaskedSecret(src string) bool {
	toks, err := lexer.Lex(src)
	if err != nil {
		return false
	}
	var prev string
	for _, t := range toks {
		if t.Kind.IsTrivia() {
			continue
		}
		if prev == "secret" && strings.Trim(t.Text, `"`) == model.Redacted {
			return true
		}
		prev = t.Text
	}
	return false
}

// writeProblemDetail writes a problem response with a detail text.
func writeProblemDetail(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(problem{Type: "about:blank", Title: http.StatusText(status), Status: status, Detail: detail})
}
