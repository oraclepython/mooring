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
func (p *Pipeline) Reconcile(ctx context.Context, ifMatch string, read func() ([]byte, error)) (Result, []byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.deploying.Load() {
		return Result{}, nil, ErrDeploymentRunning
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
	if d.HeadID != d.BaseID {
		return Result{}, nil, ErrDraftNotEmpty
	}
	live, err := read()
	if err != nil {
		return Result{}, nil, err
	}
	r, err := p.reconcile(ctx, d, live)
	return r, live, err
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
	if errs := validate.RefuseMasked("", m); len(errs) > 0 {
		return Result{}, &Refusal{Status: http.StatusUnprocessableEntity, Errors: errs}
	}
	if err := m.Validate(); err != nil {
		return Result{}, &Refusal{Status: http.StatusUnprocessableEntity,
			Errors: validate.Errors{{Code: CodeInvalidModel, Message: err.Error()}}}
	}
	core, next, err := p.analyze(m)
	if err != nil {
		return Result{}, err
	}
	// Profile findings never refuse a reconcile: the live file is what it
	// is, and its profile errors are adopted as pre-existing.
	if nf := NewFindings(base.findings, core, nil); len(nf) > 0 {
		return Result{}, &Refusal{Status: http.StatusUnprocessableEntity, Findings: nf}
	}
	out, err := render.SelfCheck(m)
	if errors.Is(err, render.ErrReimport) {
		return Result{}, &Refusal{Status: http.StatusUnprocessableEntity,
			Errors: validate.Errors{{Code: CodeReimport, Message: "the live file's rendering is refused on re-import: " +
				strings.TrimPrefix(err.Error(), render.ErrReimport.Error()+": ")}}}
	}
	if err != nil {
		// The message names the first differing path only, never values.
		return Result{}, &Refusal{Status: http.StatusUnprocessableEntity,
			Errors: validate.Errors{{Code: CodeSelfCheck, Message: "the live file does not round-trip: " + err.Error()}}}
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
	return Result{Draft: nd, ETag: ETag(rev.ID), Warnings: warn, PreExisting: pre, Identities: ids, IDFindings: rep.IDs}, nil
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
