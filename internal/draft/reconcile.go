package draft

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// Reconcile records a hand-edited live file as the new base (architecture
// §9.4, leg-8c design §2); nothing is deployed or restarted. Under the
// pipeline's lock, and
// refused with ErrDeploymentRunning while a Deploy or Restore runs: ifMatch
// must be the head's ETag (ErrNoPrecondition, ErrPrecondition) and the
// draft empty (ErrDraftNotEmpty: its changes are stored without values and
// cannot be replayed onto another base). Only then is the live file read
// with read, still under the lock; its error is returned as is, and the
// bytes read are returned on every later path (for the audit SHA-256).
// The file goes through the import
// rules: a file the importer refuses wraps ErrLiveUnparseable; one
// semantically equal to the base (layout aside, comments and secrets
// included) records nothing and sets NoChange. Otherwise a *Refusal (422)
// for a masked secret, an invalid model, an Error finding the base does not
// have (R24) or a file Mooring cannot render back to the same model (the
// round trip); then a revision with cause store.CauseReconcile, parent the
// base and the file's secrets kept, becomes base and head. A refusal leaves
// everything unchanged.
func (p *Pipeline) Reconcile(ctx context.Context, ifMatch string, read func() ([]byte, error), steps MergeSteps) (Result, []byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.deploying.Load() {
		return Result{}, nil, ErrDeploymentRunning
	}
	if err := p.unresolvedErr(); err != nil {
		return Result{}, nil, err
	}
	if ifMatch == "" {
		return Result{}, nil, ErrNoPrecondition
	}
	d, err := p.Store.Draft(ctx)
	if err != nil {
		return Result{}, nil, err
	}
	if ifMatch != ETag(d.HeadID) {
		return Result{}, nil, ErrPrecondition
	}
	if d.HeadID != d.BaseID && steps == nil {
		return Result{}, nil, ErrDraftNotEmpty
	}
	live, err := read()
	if err != nil {
		return Result{}, nil, err
	}
	var r Result
	if d.HeadID != d.BaseID {
		r, err = p.reconcileRebase(ctx, d, live, steps)
	} else {
		r, err = p.reconcile(ctx, d, live)
	}
	if err == nil && !r.NoChange {
		p.baseChanged("reconcile")
	}
	return r, live, err
}

// OverlapError is a reconcile refused because the draft overlaps the hand
// edit (ruling R9); nothing was recorded.
type OverlapError struct{ Overlaps []Overlap }

func (e *OverlapError) Error() string { return "draft: the draft overlaps the hand edit" }

// checkLive runs reconcile's validation of the imported live model m against
// base: masked secret, Validate, new Error findings (R24), round trip. It
// returns the core and all findings of m and its rendering.
func (p *Pipeline) checkLive(base *snapshot, m *model.Model) (core, next []model.SemanticFinding, out []byte, err error) {
	if errs := validate.RefuseMasked("", m); len(errs) > 0 {
		return nil, nil, nil, &Refusal{Status: http.StatusUnprocessableEntity, Errors: errs}
	}
	if err := m.Validate(); err != nil {
		return nil, nil, nil, &Refusal{Status: http.StatusUnprocessableEntity,
			Errors: validate.Errors{{Code: CodeInvalidModel, Message: err.Error()}}}
	}
	core, next, err = p.analyze(m)
	if err != nil {
		return nil, nil, nil, err
	}
	// Profile findings never refuse a reconcile: the live file is what it
	// is, and its profile errors are adopted as pre-existing.
	if nf := NewFindings(base.findings, core, nil); len(nf) > 0 {
		return nil, nil, nil, &Refusal{Status: http.StatusUnprocessableEntity, Findings: nf}
	}
	out, err = render.SelfCheck(m)
	return core, next, out, selfCheckRefusal(err)
}

// selfCheckRefusal turns a SelfCheck error into the usual refusal.
func selfCheckRefusal(err error) error {
	if errors.Is(err, render.ErrReimport) {
		return &Refusal{Status: http.StatusUnprocessableEntity,
			Errors: validate.Errors{{Code: CodeReimport, Message: "the live file's rendering is refused on re-import: " +
				strings.TrimPrefix(err.Error(), render.ErrReimport.Error()+": ")}}}
	}
	if err != nil {
		// The message names the first differing path only, never values.
		return &Refusal{Status: http.StatusUnprocessableEntity,
			Errors: validate.Errors{{Code: CodeSelfCheck, Message: "the live file does not round-trip: " + err.Error()}}}
	}
	return nil
}

// reconcileRebase is Reconcile for a non-empty draft: the draft's steps are
// replayed onto the imported live file. Overlaps return *OverlapError and
// record nothing; otherwise the live file becomes the base and the draft
// replayed on it the head, the draft's changes kept.
func (p *Pipeline) reconcileRebase(ctx context.Context, d store.Draft, live []byte, steps MergeSteps) (Result, error) {
	base, err := p.snapshot(ctx, d.BaseID)
	if err != nil {
		return Result{}, err
	}
	m, rep, ids, err := p.importLiveIDs(base, live)
	if err != nil {
		return Result{}, err
	}
	if same, err := sameModel(base.model, m); err != nil {
		return Result{}, err
	} else if same {
		return Result{Draft: d, ETag: ETag(d.HeadID), NoChange: true, IDFindings: rep.IDs}, nil
	}
	changed, err := DriftChanges(base.model, m)
	if err != nil {
		return Result{}, err
	}
	mr, _, err := p.trialMerge(ctx, d, live, changed, steps)
	if err != nil {
		return Result{}, err
	}
	if len(mr.Overlaps) > 0 {
		return Result{}, &OverlapError{Overlaps: mr.Overlaps}
	}
	liveCore, baseNext, out, err := p.checkLive(base, m)
	if err != nil {
		return Result{}, err
	}
	js, err := m.MarshalJSON()
	if err != nil {
		return Result{}, fmt.Errorf("draft: encode: %w", err)
	}
	hm, err := decodeModel(js)
	if err != nil {
		return Result{}, err
	}
	ds, _, err := steps()
	if err != nil {
		return Result{}, err
	}
	for _, s := range ds {
		if err := s.Edit(hm); err != nil {
			return Result{}, fmt.Errorf("draft: replay: %w", err)
		}
	}
	headCore, next, err := p.analyze(hm)
	if err != nil {
		return Result{}, err
	}
	if nf := NewFindings(liveCore, headCore, nil); len(nf) > 0 {
		return Result{}, &Refusal{Status: http.StatusUnprocessableEntity, Findings: nf}
	}
	hout, err := render.SelfCheck(hm)
	if err := selfCheckRefusal(err); err != nil {
		return Result{}, err
	}
	hjs, err := hm.MarshalJSON()
	if err != nil {
		return Result{}, fmt.Errorf("draft: encode: %w", err)
	}
	bsum, hsum := sha256.Sum256(out), sha256.Sum256(hout)
	nd, err := p.Store.ReconcileRebase(ctx, d.HeadID,
		store.Revision{Model: js, ModelVersion: model.ModelVersion, RenderedSHA256: hex.EncodeToString(bsum[:]), Summary: "reconcile of the live file"},
		store.Revision{Model: hjs, ModelVersion: model.ModelVersion, RenderedSHA256: hex.EncodeToString(hsum[:]), Summary: "draft replayed onto the reconciled live file"})
	switch {
	case errors.Is(err, store.ErrStale):
		return Result{}, ErrPrecondition
	case err != nil:
		return Result{}, fmt.Errorf("draft: record reconcile: %w", err)
	}
	p.snaps[nd.BaseID] = &snapshot{json: js, model: m, findings: baseNext}
	p.snaps[nd.HeadID] = &snapshot{json: hjs, model: hm, findings: next}
	p.retain(nd)
	var warn, pre []model.SemanticFinding
	for _, f := range next {
		if f.Severity == model.SeverityWarning {
			warn = append(warn, f)
		} else {
			pre = append(pre, f)
		}
	}
	return Result{Draft: nd, ETag: ETag(nd.HeadID), Warnings: warn, PreExisting: pre, Identities: ids, IDFindings: rep.IDs,
		Problems: p.appliedReconcile(ctx, base.model, m, nd.BaseID)}, nil
}

// reconcile is Reconcile after the preconditions and the read, under the
// pipeline's lock; d is the (empty) draft.
func (p *Pipeline) reconcile(ctx context.Context, d store.Draft, live []byte) (Result, error) {
	base, err := p.snapshot(ctx, d.BaseID)
	if err != nil {
		return Result{}, err
	}
	m, rep, ids, err := p.importLiveIDs(base, live)
	if err != nil {
		return Result{}, err
	}
	if same, err := sameModel(base.model, m); err != nil {
		return Result{}, err
	} else if same {
		return Result{Draft: d, ETag: ETag(d.HeadID), NoChange: true, IDFindings: rep.IDs}, nil
	}
	_, next, out, err := p.checkLive(base, m)
	if err != nil {
		return Result{}, err
	}
	js, err := m.MarshalJSON()
	if err != nil {
		return Result{}, fmt.Errorf("draft: encode: %w", err)
	}
	sum := sha256.Sum256(out)
	rev, err := p.Store.Reconcile(ctx, d.HeadID, store.Revision{Model: js, ModelVersion: model.ModelVersion,
		RenderedSHA256: hex.EncodeToString(sum[:]), Summary: "reconcile of the live file"})
	switch {
	case errors.Is(err, store.ErrStale):
		return Result{}, ErrPrecondition
	case errors.Is(err, store.ErrDraftNotEmpty):
		return Result{}, ErrDraftNotEmpty
	case err != nil:
		return Result{}, fmt.Errorf("draft: record reconcile: %w", err)
	}
	nd := store.Draft{BaseID: rev.ID, HeadID: rev.ID}
	p.snaps[rev.ID] = &snapshot{json: js, model: m, findings: next}
	p.retain(nd)
	var warn, pre []model.SemanticFinding
	for _, f := range next {
		if f.Severity == model.SeverityWarning {
			warn = append(warn, f)
		} else {
			pre = append(pre, f)
		}
	}
	return Result{Draft: nd, ETag: ETag(rev.ID), Warnings: warn, PreExisting: pre, Identities: ids, IDFindings: rep.IDs,
		Problems: p.appliedReconcile(ctx, base.model, m, rev.ID)}, nil
}

// importLive imports live as reconcile does: parsed, the base's profile data
// carried over, ids carried from base (markers, then CarryIDs). A parse
// error wraps ErrLiveUnparseable.
func (p *Pipeline) importLive(base *snapshot, live []byte) (*model.Model, *model.ImportReport, error) {
	m, rep, _, err := p.importLiveIDs(base, live)
	return m, rep, err
}

// importLiveIDs is importLive that also returns the identities CarryIDs matched.
func (p *Pipeline) importLiveIDs(base *snapshot, live []byte) (*model.Model, *model.ImportReport, []model.Identity, error) {
	m, rep, err := model.FromFile(string(live))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%w: %w", ErrLiveUnparseable, err)
	}
	// The live file cannot hold profile data: the new base keeps the old
	// base's (leg 9a).
	m.Profiles = maps.Clone(base.model.Profiles)
	// The new base keeps the group and block IDs of the old one, matched
	// by name, then by content, then by anchor path; an item matching none
	// keeps its own ID or gets a fresh one (model.CarryIDs, legs 7a, 7b).
	ids := m.CarryIDs(base.model, rep.Marked)
	return m, rep, ids, nil
}
