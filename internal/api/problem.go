package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// problem is an RFC 9457 problem details body.
type problem struct {
	Type     string           `json:"type"`
	Title    string           `json:"title"`
	Status   int              `json:"status"`
	Detail   string           `json:"detail,omitempty"`
	Errors   validate.Errors  `json:"errors,omitempty"`
	Findings []problemFinding `json:"findings,omitempty"`
	// Operation is the deployment that waits for an answer.
	Operation string `json:"operation,omitempty"`
}

// problemFinding is a semantic finding as the API shows it: the finding's
// key path is its subject. The finding's source text is never shown, as it
// may hold a secret.
type problemFinding struct {
	ID       string `json:"id,omitempty"` // the id of the entity at the subject
	Check    string `json:"check"`
	Subject  string `json:"subject"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Step     *int   `json:"step,omitempty"` // batch step (0-based) that brings the finding
}

// writeProblem writes an application/problem+json response. An empty title
// is the status text. errs and findings may be nil.
func writeProblem(w http.ResponseWriter, status int, title string, errs validate.Errors, findings []model.SemanticFinding) {
	if title == "" {
		title = http.StatusText(status)
	}
	p := problem{Type: "about:blank", Title: title, Status: status, Errors: errs}
	for _, f := range findings {
		p.Findings = append(p.Findings, problemFinding{
			ID: f.EntityID, Check: string(f.Check), Subject: f.Path, Severity: f.Severity.String(), Message: f.Msg, Step: f.Step,
		})
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(p)
}

// fail writes the problem response for err: 413 for a body over the limit,
// 428 and 412 for If-Match failures, the refusal's status for a
// *draft.Refusal (500 if that status is outside 400-599), 400 for
// validate.Errors and 500 otherwise. A refusal of status 500 or more is
// logged at error level with its codes and the path only. A 500 is logged at error level with the
// error's type only, never its text, and its response carries no detail.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var tooLarge *http.MaxBytesError
	var refusal *draft.Refusal
	var errs validate.Errors
	var unresolved *draft.UnresolvedError
	switch {
	case errors.As(err, &tooLarge):
		writeProblem(w, http.StatusRequestEntityTooLarge, "", nil, nil)
	case errors.Is(err, draft.ErrNoPrecondition):
		writeProblem(w, http.StatusPreconditionRequired, "", nil, nil)
	case errors.Is(err, draft.ErrPrecondition):
		writeProblem(w, http.StatusPreconditionFailed, "", nil, nil)
	case errors.As(err, &unresolved):
		s.writeDeployProblem(w, r, unresolvedProblem(unresolved.ID))
	case errors.Is(err, draft.ErrDeploymentRunning):
		writeProblem(w, http.StatusConflict, "", validate.Errors{{Code: "deployment_running",
			Message: "a deployment is running; writes resume when it ends"}}, nil)
	case errors.As(err, &refusal) && refusal.Status >= 400 && refusal.Status <= 599:
		if refusal.Status >= 500 {
			codes := make([]string, len(refusal.Errors))
			for i, e := range refusal.Errors {
				codes[i] = e.Code
			}
			s.log.Error("request refused", "method", r.Method, "path", capPath(r.URL.Path), "status", refusal.Status, "codes", codes)
		}
		writeProblem(w, refusal.Status, "", refusal.Errors, refusal.Findings)
	case errors.As(err, &errs):
		writeProblem(w, http.StatusBadRequest, "", errs, nil)
	default:
		s.log.Error("request failed", "method", r.Method, "path", capPath(r.URL.Path), "err_type", errType(err))
		writeProblem(w, http.StatusInternalServerError, "", nil, nil)
	}
}
