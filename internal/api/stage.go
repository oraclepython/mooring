package api

import (
	"encoding/json"
	"net/http"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// handleStage is POST /v1/draft/batch/check: it checks one staged step with
// the batch queued so far (every step of the batch plans and applies, the
// staged step's own range values, and the drift gate's trial merge). It
// writes nothing; overlap between ranges is the batch test's job on the
// final state.
func (s *Server) handleStage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tag, err := ifMatch(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	b, err := readBody(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.store.Draft(ctx)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	if etag(d.HeadID) != tag {
		s.fail(w, r, draft.ErrPrecondition)
		return
	}
	var req struct {
		Operations []batchOp `json:"operations"`
		Step       *int      `json:"step"`
	}
	if err := decodeStrict(b, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if req.Step == nil {
		s.fail(w, r, validate.Errors{{Path: "step", Code: "required", Message: "step is the index of the staged operation"}})
		return
	}
	step := *req.Step
	if step < 0 || step >= len(req.Operations) {
		s.fail(w, r, validate.Errors{{Path: "step", Code: "invalid_value", Message: "step must be an index of operations"}})
		return
	}
	opsJSON, err := json.Marshal(struct {
		Operations []batchOp `json:"operations"`
	}{req.Operations})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	plan, steps, perr := s.planBatch(ctx, opsJSON)
	// R7-c, as the Prepare hook of handleBatch does it.
	if steps != nil {
		base, _, err := s.pipeline.Revision(ctx, d.BaseID)
		if err != nil {
			s.failStore(w, r, err)
			return
		}
		prior, _ := perr.(*draft.Refusal) // in-batch id errors, if any
		if err := checkBaseIDs(steps, base, prior); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if perr != nil {
		s.fail(w, r, perr)
		return
	}
	m, _, err := s.pipeline.Revision(ctx, d.HeadID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	for k := range plan {
		if err := plan[k].edit(m); err != nil {
			s.fail(w, r, indexedRefusal(k, err))
			return
		}
		// The staged step's values are judged on the model right after it.
		if k != step {
			continue
		}
		if errs := stageRangeErrors(m, req.Operations[step], step); len(errs) > 0 {
			s.fail(w, r, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: errs})
			return
		}
	}
	warn, err := s.driftGate(ctx, req.Operations, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var ws []model.SemanticFinding
	if warn != nil {
		ws = append(ws, *warn)
	}
	writeJSON(w, http.StatusOK, map[string]any{"step": step, "warnings": findingViews(ws)})
}
