package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

func driftRefusal(code, path, msg string) *draft.Refusal {
	return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: path, Code: code, Message: msg}}}
}

func unparseableRefusal(parseErr string) *draft.Refusal {
	return driftRefusal("live_unparseable", "", "dhcpd.conf does not parse ("+parseErr+"); fix the live file before changing the draft")
}

// mergeWithDrift looks up the recorded drift and trial-merges the draft's
// stored operations plus ops onto the live file. gated is false (and err nil)
// when no gate applies: no record, a kind other than drift or unparseable, or
// a record against an older base. err is a *draft.Refusal for live_unparseable
// and draft_not_replayable; otherwise gated is true and res is the merge.
func (s *Server) mergeWithDrift(ctx context.Context, ops []batchOp) (ev store.DriftEvent, res draft.MergeResult, gated bool, err error) {
	ev, err = s.store.DriftCurrent(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return ev, res, false, nil
	}
	if err != nil {
		return ev, res, false, err
	}
	switch ev.Kind {
	case store.DriftUnparseable:
		return ev, res, false, unparseableRefusal(ev.ParseError)
	case store.DriftDrift:
	default:
		return ev, res, false, nil
	}
	dr, err := s.store.Draft(ctx)
	if err != nil {
		return ev, res, false, err
	}
	if ev.BaseRevision != dr.BaseID { // recorded against an older base: stale until the re-check
		return ev, res, false, nil
	}
	draftOps, replayable, err := s.store.DraftOps(ctx)
	if err != nil {
		return ev, res, false, err
	}
	if !replayable {
		return ev, res, false, driftRefusal("draft_not_replayable", "",
			"the draft holds changes made before Mooring stored its operations; deploy or discard the draft before working on top of a hand-edited dhcpd.conf")
	}
	live, err := s.readLive()
	if err != nil {
		return ev, res, false, err
	}
	res, err = s.pipeline.TrialMerge(ctx, live, ev.Changed, s.mergeSteps(draftOps, ops))
	if errors.Is(err, draft.ErrLiveUnparseable) {
		return ev, res, false, unparseableRefusal(draft.ParseErrorText(err))
	}
	if err != nil {
		return ev, res, false, err
	}
	return ev, res, true, nil
}

// driftGate checks ops (the request's own operations) against a recorded
// drift: nil, nil when no gate applies or no overlap without drift; a
// warning finding when a drift is recorded and nothing overlaps; a
// *draft.Refusal (409) for live_unparseable, draft_not_replayable or
// drift_overlap. single is true for a single write (its step's error path is "").
func (s *Server) driftGate(ctx context.Context, ops []batchOp, single bool) (*model.SemanticFinding, error) {
	ev, res, gated, err := s.mergeWithDrift(ctx, ops)
	if err != nil || !gated {
		return nil, err
	}
	if len(res.Overlaps) > 0 {
		errs := make(validate.Errors, len(res.Overlaps))
		for i, o := range res.Overlaps {
			path, msg := "", o.Reason
			switch {
			case o.Index < 0 || (single && o.Batch):
			case o.Batch:
				path = "operations[" + strconv.Itoa(o.Index) + "]"
			default:
				path = "draft[" + strconv.Itoa(o.Index) + "]"
				msg += "; this change is already in the draft: discard the draft or edit dhcpd.conf back"
			}
			errs[i] = validate.FieldError{Path: path, Code: "drift_overlap", Message: msg}
		}
		return nil, &draft.Refusal{Status: http.StatusConflict, Errors: errs}
	}
	return &model.SemanticFinding{Check: "drift", Severity: model.SeverityWarning, Path: "dhcpd.conf",
		Msg: "live dhcpd.conf changed at " + ev.DetectedAt.UTC().Format("15:04") +
			" UTC, not by Mooring; this change does not overlap it. Reconcile before deploying."}, nil
}

// mergeSteps builds the trial merge's steps: the draft's stored operations
// then the batch ops, each planned afresh on every call.
func (s *Server) mergeSteps(draftOps []store.Op, batch []batchOp) draft.MergeSteps {
	build := func(ops []batchOp, stored bool) ([]draft.MergeStep, error) {
		out := make([]draft.MergeStep, len(ops))
		for i, op := range ops {
			p, err := s.planOp(op)
			if err != nil {
				if stored { // the op was accepted once; a rule or profile change since makes it unplannable
					return nil, driftRefusal("draft_not_replayable", capPath(op.Path),
						"a stored change of the draft can no longer be replayed ("+capPath(op.Path)+"); deploy or discard the draft")
				}
				return nil, fmt.Errorf("plan %s %s: %w", op.Method, capPath(op.Path), err)
			}
			out[i] = draft.MergeStep{Edit: p.edit, Entity: opEntity(op.Path, p.target.createdID)}
		}
		return out, nil
	}
	return func() ([]draft.MergeStep, []draft.MergeStep, error) {
		dops := make([]batchOp, len(draftOps))
		for i, o := range draftOps {
			dops[i] = batchOp{Method: o.Method, Path: o.Path, Body: o.Body}
		}
		ds, err := build(dops, true)
		if err != nil {
			return nil, nil, err
		}
		bs, err := build(batch, false)
		if err != nil {
			return nil, nil, err
		}
		return ds, bs, nil
	}
}

// opEntity is the entity an operation targets (ruling R7): the first
// <kind>=<uuid> segment of its path; "" for the global scope; a create's
// own id. A path with a name in the entity's place gives "" too, which is
// harmless: every write route refuses a name (TestWriteRoutesRefuseNames).
func opEntity(path, createdID string) string {
	if p, err := url.PathUnescape(path); err == nil {
		path = p
	}
	for _, seg := range strings.Split(strings.TrimPrefix(path, "/v1/"), "/") {
		if k, id, ok := strings.Cut(seg, "="); ok && k != "" && id != "" {
			return seg
		}
	}
	return createdID
}
