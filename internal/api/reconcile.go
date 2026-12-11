package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// handleReconcile is POST /v1/reconcile (If-Match: the draft head): records
// the hand-edited live file as a revision with cause reconcile on top of
// the base, which it becomes (draft.Pipeline.Reconcile); nothing is
// deployed or restarted. 201 with the draft view, changed true, the new
// revision and the masked semantic diff from the replaced base to it; 200 changed false when there is no drift; 409 draft_not_empty,
// deployment_running or not_imported; 422 live_unparseable or the import
// refusal (findings, re-import, round trip, masked secret); 404
// no_live_file and 503 live_unreadable from reading the file, which happens
// under the pipeline's lock after the preconditions. The audit row carries
// the SHA-256 of the bytes read, when the file was read.
func (s *Server) handleReconcile(w http.ResponseWriter, r *http.Request) {
	tag, err := ifMatch(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var steps draft.MergeSteps
	if d, derr := s.store.Draft(r.Context()); derr == nil && len(d.Changes) > 0 {
		ops, ok, oerr := s.store.DraftOps(r.Context())
		if oerr != nil {
			s.failStore(w, r, oerr)
			return
		}
		if !ok {
			writeProblem(w, http.StatusConflict, "reconcile refused", validate.Errors{{Code: "draft_not_replayable",
				Message: "the draft holds changes made before Mooring stored its operations; deploy or discard the draft before a reconcile, so no work is lost"}}, nil)
			return
		}
		steps = s.mergeSteps(ops, nil)
	}
	res, b, err := s.pipeline.Reconcile(r.Context(), tag, s.readLive, steps)
	if b != nil {
		noteLiveSHA256(r, b)
	}
	var oe *draft.OverlapError
	switch {
	case errors.As(err, &oe):
		o := oe.Overlaps[0]
		path := ""
		if o.Index >= 0 {
			path = fmt.Sprintf("draft[%d]", o.Index)
		}
		writeProblem(w, http.StatusConflict, "reconcile refused", validate.Errors{{Code: "drift_overlap", Path: path, Message: o.Reason}}, nil)
		return
	case errors.Is(err, draft.ErrDraftNotEmpty):
		writeProblem(w, http.StatusConflict, "reconcile refused", validate.Errors{{Code: "draft_not_empty",
			Message: "the draft has pending changes; deploy or reset it before a reconcile, so no work is lost"}}, nil)
		return
	case errors.Is(err, draft.ErrLiveUnparseable):
		writeProblem(w, http.StatusUnprocessableEntity, "reconcile refused", validate.Errors{{Code: "live_unparseable",
			Message: "the live file " + s.cfg.LiveFile + " does not import: " + parseErrorText(err)}}, nil)
		return
	case errors.Is(err, store.ErrNotFound):
		writeProblem(w, http.StatusConflict, "", validate.Errors{{Code: "not_imported",
			Message: "nothing is imported yet; run POST /v1/import/live"}}, nil)
		return
	case err != nil:
		s.failStore(w, r, err)
		return
	}
	if !res.NoChange {
		s.recomputeLeaseSubnets(r.Context())
	}
	v, err := s.draftView(r, res.Draft)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	v["changed"] = !res.NoChange
	v["id_findings"] = idFindingViews(res.IDFindings)
	idents := []map[string]any{}
	for _, id := range res.Identities {
		idents = append(idents, map[string]any{"id": id.ID, "kind": string(id.Kind), "outcome": id.Outcome, "subject": id.Path})
	}
	v["identities"] = idents
	v["problems"] = append([]string{}, res.Problems...)
	w.Header().Set("ETag", res.ETag)
	if res.NoChange {
		writeJSON(w, http.StatusOK, v)
		return
	}
	rev, err := s.store.Revision(r.Context(), res.Draft.BaseID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	v["revision"] = metaOf(rev)
	// What was recorded: the masked semantic diff from the replaced base.
	from, _, err := s.pipeline.Revision(r.Context(), rev.ParentID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	to, _, err := s.pipeline.Revision(r.Context(), rev.ID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	if v["semantic_diff"], err = maskedSemanticDiff(from, to); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}
