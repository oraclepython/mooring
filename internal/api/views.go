package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
)

// RegisterRead registers the import, export, revisions, draft and live
// file routes.
func (s *Server) RegisterRead() {
	s.HandleFunc("POST /v1/import", s.handleImport)
	s.HandleFunc("GET /v1/export", s.handleExport)
	s.HandleFunc("GET /v1/revisions", s.handleRevisions)
	s.HandleFunc("GET /v1/revisions/{id}", s.handleRevision)
	s.HandleFunc("GET /v1/draft", s.handleDraft)
	s.HandleFunc("GET /v1/draft/diff", s.handleDraftDiff)
	s.HandleFunc("DELETE /v1/draft", s.handleReset)
	s.HandleFunc("POST /v1/import/live", s.handleImportLive)
	s.HandleFunc("POST /v1/ids", s.handleNewID)
	s.HandleFunc("GET /v1/live", s.handleLive)
	s.HandleFunc("POST /v1/live/adopt", s.handleAdopt)
}

// failStore is fail for store errors: an unknown revision or a store with no
// draft is 404, a stale head 412, a non-empty store 409.
func (s *Server) failStore(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeProblem(w, http.StatusNotFound, "", nil, nil)
	case errors.Is(err, store.ErrStale):
		writeProblem(w, http.StatusPreconditionFailed, "", nil, nil)
	case errors.Is(err, store.ErrNotEmpty):
		writeProblem(w, http.StatusConflict, "", nil, nil)
	default:
		s.fail(w, r, err)
	}
}

// findingView is a semantic finding as shown: check, key path, severity and
// the fixed message; never the source.
type findingView = problemFinding

func findingViews(fs []model.SemanticFinding) []findingView {
	out := []findingView{}
	for _, f := range fs {
		out = append(out, findingView{ID: f.EntityID, Check: string(f.Check), Subject: f.Path, Severity: f.Severity.String(), Message: f.Msg})
	}
	return out
}

// revisionMeta is a revision without its model.
type revisionMeta struct {
	ID             string    `json:"id"`
	ParentID       string    `json:"parent_id,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	Cause          string    `json:"cause"`
	Summary        string    `json:"summary"`
	ModelVersion   int       `json:"model_version"`
	RenderedSHA256 string    `json:"rendered_sha256"`
}

func metaOf(r store.Revision) revisionMeta {
	return revisionMeta{r.ID, r.ParentID, r.CreatedAt, string(r.Cause), r.Summary, r.ModelVersion, r.RenderedSHA256}
}

// maskedJSON returns the secret-masked JSON of the stored model b.
func maskedJSON(b []byte) ([]byte, error) {
	var m model.Model
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	mm, err := m.Masked()
	if err != nil {
		return nil, err
	}
	return mm.MarshalJSON()
}

// readID is the revision a read shows: the draft head, or the base with
// ?view=deployed.
func (s *Server) readID(r *http.Request) (string, store.Draft, error) {
	d, err := s.store.Draft(r.Context())
	if err != nil {
		return "", d, err
	}
	if r.URL.Query().Get("view") == "deployed" {
		return d.BaseID, d, nil
	}
	return d.HeadID, d, nil
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	id, _, err := s.readID(r)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	rev, err := s.store.Revision(r.Context(), id)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	b, err := maskedJSON(rev.Model)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("ETag", etag(id))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

func (s *Server) handleRevisions(w http.ResponseWriter, r *http.Request) {
	revs, err := s.store.Revisions(r.Context())
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	out := []revisionMeta{}
	for _, rv := range revs {
		out = append(out, metaOf(rv))
	}
	writeJSON(w, http.StatusOK, map[string]any{"revisions": out})
}

func (s *Server) handleRevision(w http.ResponseWriter, r *http.Request) {
	rev, err := s.store.Revision(r.Context(), r.PathValue("id"))
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	b, err := maskedJSON(rev.Model)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("ETag", etag(rev.ID))
	writeJSON(w, http.StatusOK, map[string]any{"revision": metaOf(rev), "model": json.RawMessage(b)})
}

type changeView struct {
	Seq        int    `json:"seq"`
	Method     string `json:"method"`
	Path       string `json:"path"`
	Summary    string `json:"summary"`
	Result     string `json:"result"`
	RevisionID string `json:"revision_id"`
}

type effectView struct {
	ID          string `json:"id,omitempty"` // the id of the entity the effect is about
	Subject     string `json:"subject"`
	Key         string `json:"key,omitempty"`
	Old         string `json:"old,omitempty"`
	New         string `json:"new,omitempty"`
	Conditional bool   `json:"conditional,omitempty"`
	Kind        string `json:"kind"`
}

// newEffectView is the effect e as shown.
func newEffectView(e draft.Effect) effectView {
	return effectView{ID: e.ID, Subject: e.Subject, Key: e.Key, Old: e.Old, New: e.New, Conditional: e.Conditional, Kind: string(e.Kind)}
}

// draftView is the body of GET and DELETE /v1/draft.
func (s *Server) draftView(r *http.Request, d store.Draft) (map[string]any, error) {
	base, _, err := s.pipeline.Revision(r.Context(), d.BaseID)
	if err != nil {
		return nil, err
	}
	head, findings, err := s.pipeline.Revision(r.Context(), d.HeadID)
	if err != nil {
		return nil, err
	}
	effs, err := draft.Effects(base, head, draft.HostRenames(base, head))
	if err != nil {
		return nil, err
	}
	ev := []effectView{}
	effs = append(effs, draft.SecretEffects(base, head)...)
	for _, e := range append(effs, s.pipeline.ProfileEffects(base, head)...) {
		ev = append(ev, newEffectView(e))
	}
	chs := []changeView{}
	for _, c := range d.Changes {
		chs = append(chs, changeView{c.Seq, c.Method, c.Path, c.Summary, c.Result, c.RevisionID})
	}
	var warn, pre []model.SemanticFinding
	for _, f := range findings {
		switch f.Severity {
		case model.SeverityError:
			pre = append(pre, f)
		case model.SeverityWarning:
			warn = append(warn, f)
		}
	}
	s.logFindings(pre, warn)
	return map[string]any{
		"base": d.BaseID, "head": d.HeadID, "changes": chs, "effects": ev,
		"warnings": findingViews(warn), "pre_existing": findingViews(pre),
	}, nil
}

// logFindings logs each pre-existing Error at error level and each Warning
// at warning level: check ID and key path only.
func (s *Server) logFindings(pre, warn []model.SemanticFinding) {
	for _, f := range pre {
		s.log.Error("pre-existing finding", "check", string(f.Check), "path", f.Path)
	}
	for _, f := range warn {
		s.log.Warn("finding", "check", string(f.Check), "path", f.Path)
	}
}

func (s *Server) handleDraft(w http.ResponseWriter, r *http.Request) {
	d, err := s.store.Draft(r.Context())
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	v, err := s.draftView(r, d)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	w.Header().Set("ETag", etag(d.HeadID))
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleDraftDiff(w http.ResponseWriter, r *http.Request) {
	d, err := s.store.Draft(r.Context())
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	base, _, err := s.pipeline.Revision(r.Context(), d.BaseID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	head, findings, err := s.pipeline.Revision(r.Context(), d.HeadID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	var pre, warn []model.SemanticFinding
	for _, f := range findings {
		switch f.Severity {
		case model.SeverityError:
			pre = append(pre, f)
		case model.SeverityWarning:
			warn = append(warn, f)
		}
	}
	s.logFindings(pre, warn)
	view, err := s.diffView(r.Context(), base, head)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("ETag", etag(d.HeadID))
	writeJSON(w, http.StatusOK, view)
}

// diffView is the masked base-to-head diff both diff answers share: the text
// diff and the semantic diff, secrets masked.
func (s *Server) diffView(_ context.Context, base, head *model.Model) (map[string]any, error) {
	mb, err := base.Masked()
	if err != nil {
		return nil, err
	}
	mh, err := head.Masked()
	if err != nil {
		return nil, err
	}
	text, err := draft.TextDiff(mb, mh)
	if err != nil {
		return nil, err
	}
	sem, err := maskedSemanticDiff(base, head)
	if err != nil {
		return nil, err
	}
	return map[string]any{"text": text, "semantic": sem}, nil
}

// maskedSemanticDiff is the semantic diff of two models with secrets masked,
// plus one secret-changed entry per key whose secret differs.
func maskedSemanticDiff(base, head *model.Model) ([]map[string]string, error) {
	mb, err := base.Masked()
	if err != nil {
		return nil, err
	}
	mh, err := head.Masked()
	if err != nil {
		return nil, err
	}
	sem, err := semanticView(mb, mh)
	if err != nil {
		return nil, err
	}
	for _, p := range draft.SecretChanges(base, head) {
		sem = append(sem, map[string]string{"path": p, "kind": "secret-changed"})
	}
	return sem, nil
}

func semanticView(base, head *model.Model) ([]map[string]string, error) {
	cs, err := draft.SemanticDiff(base, head)
	if err != nil {
		return nil, err
	}
	out := []map[string]string{}
	for _, c := range cs {
		out = append(out, map[string]string{"path": c.Path, "kind": c.Kind.String(), "old": c.Old, "new": c.New})
	}
	return out, nil
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	tag, err := ifMatch(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.pipeline.Reset(r.Context(), tag)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	v, err := s.draftView(r, d)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	w.Header().Set("ETag", etag(d.HeadID))
	writeJSON(w, http.StatusOK, v)
}
