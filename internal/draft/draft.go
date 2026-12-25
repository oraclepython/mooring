// Package draft is the write pipeline every API write goes through: it copies
// the draft head, applies the edit, validates the result, checks it against
// the base relative to its findings (R24), renders it through the self-check
// and commits it atomically. A refused write leaves the draft unchanged.
package draft

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"uuid"

	"github.com/oraclepython/mooring/internal/conf/equiv"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/profile"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

var (
	// ErrPrecondition means If-Match names a revision that is not the draft
	// head (HTTP 412).
	ErrPrecondition = errors.New("draft: If-Match does not match the draft head")
	// ErrNoPrecondition means a write came without If-Match (HTTP 428).
	ErrNoPrecondition = errors.New("draft: If-Match is required")
)

// Codes of the FieldErrors the pipeline itself produces.
const (
	// CodeInvalidModel is a result Model.Validate refuses.
	CodeInvalidModel = "invalid_model"
	// CodeSelfCheck is a result that does not survive render.SelfCheck
	// through a render or diff defect (500).
	CodeSelfCheck = "self_check"
	// CodeReimport is a result whose rendering the importer refuses
	// (render.ErrReimport): the edit caused it (422).
	CodeReimport = "reimport"
	// CodeAnchorMoved is a result whose rendering re-reads a comment at
	// another anchor or position (422).
	CodeAnchorMoved = "anchor_moved"
)

// Refusal is a write the pipeline refused, with the HTTP status it maps to:
// 400 for L1 values, 422 for L2 statement text, Validate, new L3 errors
// and a rendering the importer refuses, 500 for any other failed render
// self-check. Errors and Findings never hold a
// secret.
type Refusal struct {
	Status   int
	Errors   validate.Errors
	Findings []model.SemanticFinding
}

// Error summarises the refusal.
func (r *Refusal) Error() string {
	switch {
	case len(r.Errors) > 0:
		return fmt.Sprintf("draft: refused (%d): %v", r.Status, r.Errors)
	case len(r.Findings) > 0:
		return fmt.Sprintf("draft: refused (%d): %s at %s", r.Status, r.Findings[0].Check, r.Findings[0].Path)
	}
	return fmt.Sprintf("draft: refused (%d)", r.Status)
}

// ChangeDesc describes a write for the change list: the request's method,
// path and a summary without body values; the summary may name entities by
// id, which the pipeline replaces by their names. Host renames are not
// described: the pipeline finds them by comparing the models by id.
type ChangeDesc struct {
	Method  string
	Path    string
	Summary string
	// Body is the effective request body stored for replay (ids the API
	// assigned included, secrets verbatim); nil for a request without one.
	Body json.RawMessage
	// Ops are a batch's operations in order, each with its effective body.
	Ops []store.Op
	// Prepare, when set, is called by Pipeline.check under the pipeline
	// lock, before edit, with the head and the base models the check holds
	// (read-only: it must not mutate them). A returned error aborts like
	// an edit error: a *Refusal keeps its status and errors.
	Prepare func(head, base *model.Model) error
	// Staged is stored with the change in one transaction
	// (store.Change.Staged); edit may fill it: it is read after edit ran.
	// Not stored when the change is not committed.
	Staged *store.LifecycleStaged
	// Save, when set, stores the write in place of Store.Commit. Apply calls
	// it under the pipeline lock after every check, also for a write that
	// changes nothing (w.Change nil). An error stores nothing.
	Save func(ctx context.Context, w Write) (store.Draft, error)
}

// Write is a checked write, ready to be stored.
type Write struct {
	ExpectHead     string
	Revision       store.Revision // ID already set; zero when Change is nil
	Change         *store.Change  // nil: identical to the head (Ruling R16)
	Result         Result         // as Apply returns it, ETag included; Draft is still the one before the save
	Before         *model.Model   // the head as read, a copy of its own
	BeforeFindings []model.SemanticFinding
	After          *model.Model // read-only
}

// Result is an accepted write: the new draft, its ETag, the change's effects,
// the Warning-severity findings of the new head and the pre-existing Error
// findings it still carries (returned, never blocking).
type Result struct {
	Draft       store.Draft
	ETag        string
	Effects     []Effect
	Warnings    []model.SemanticFinding
	PreExisting []model.SemanticFinding
	// Identities are the identity outcomes of a reconcile, one per entity
	// (POST /v1/reconcile answers them).
	Identities []model.Identity
	// IDFindings are the id findings (W-id-*) of the live file a reconcile
	// imported, in file order.
	IDFindings []model.IDFinding
	// NoChange is set when the result equalled the head (Ruling R16):
	// nothing was stored and Draft and ETag are the unchanged head's.
	NoChange bool
	// Problems are the masked problem lines of a recorded reconcile, e.g.
	// HistoryProblem.
	Problems []string
}

// Pipeline runs writes against Store one at a time. The zero value with a
// Store set is ready to use.
type Pipeline struct {
	Store store.Store
	// CommentPlaces lists every comment of a model with the anchor and
	// position its API names it by; nil uses model.CommentAnchors (the
	// model path and kind).
	CommentPlaces func(*model.Model) []CommentPlace
	// Profile is the site profile whose checks and effects join the core's;
	// nil: no site profile.
	Profile profile.Profile
	// Log logs history failures; nil uses slog.Default().
	Log *slog.Logger
	// Ops begins a deployment's row and operation; nil uses
	// Store.DeploymentBegin.
	Ops interface {
		BeginDeployment(context.Context, store.Deployment, store.Operation) error
	}
	// Entries builds the history entries stored with an applied deployment's
	// end; nil: none. It is called without the pipeline's lock.
	Entries     func(Applied) ([]store.HistoryEntry, error)
	mu          sync.Mutex
	hookMu      sync.Mutex                             // guards applied (runApplied runs under mu in a reconcile)
	deployEnd   []func(string)                         // OnDeployEnd hooks
	deployStart []func(string)                         // OnDeployStart hooks
	applied     []func(context.Context, Applied) error // OnApplied hooks
	deploying   atomic.Bool                            // a Deploy, Restore or restart is running
	held        atomic.Bool                            // deploying is only held for an undecided deployment
	open        openState                              // deployments that have not ended
	restarting  atomic.Bool                            // the running operation is a restart
	snaps       map[string]*snapshot                   // decoded revisions by ID
	// Attention makes the notification of a deployment that needs attention;
	// nil: none. Told is called after the commit of every change of an
	// operation's status that deciding or an answer makes.
	Attention func(row store.Deployment, st DeployState) *store.Notification
	Told      func(id, status string, n *store.Notification)
}

// analyze runs the core semantic checks and the site profile's: core is
// the core's findings, all adds the profile's.
func (p *Pipeline) analyze(m *model.Model) (core, all []model.SemanticFinding, err error) {
	core, err = semantic.Analyze(m)
	if err != nil {
		return nil, nil, fmt.Errorf("draft: analyze: %w", err)
	}
	model.WithEntityIDs(m, core)
	if p.Profile == nil {
		return core, core, nil
	}
	pf, err := p.Profile.Check(m)
	if err != nil {
		return nil, nil, fmt.Errorf("draft: profile check: %w", err)
	}
	return core, append(slices.Clone(core), model.WithEntityIDs(m, pf)...), nil
}

// Analyze returns the findings of m: the core checks' and the site profile's.
func (p *Pipeline) Analyze(m *model.Model) ([]model.SemanticFinding, error) {
	_, all, err := p.analyze(m)
	return all, err
}

// ProfileEffects is the site profile's effects of the change from base to
// head; nil without a profile.
func (p *Pipeline) ProfileEffects(base, head *model.Model) []Effect {
	if p.Profile == nil {
		return nil
	}
	var out []Effect
	for _, e := range p.Profile.Effects(base, head) {
		out = append(out, Effect{ID: e.ID, Subject: e.Subject, Key: e.Key, Old: e.Old, New: e.New, Kind: EffectKind(e.Kind)})
	}
	return out
}

// ETag is the entity tag of revision id: the ID in double quotes.
func ETag(id string) string { return `"` + id + `"` }

// Apply runs one write; while a Deploy runs it returns ErrDeploymentRunning. Under the pipeline's lock it checks ifMatch against
// the draft head (ErrNoPrecondition when empty, ErrPrecondition when stale),
// decodes a deep copy of the head, runs edit on it, then Model.Validate, the
// L3 check relative to the head's findings (with the host renames found by id applied), the render self-check (render.Reimport, then render.CompareStructure, then the comment check: a comment re-read at another anchor or position is a 422 anchor_moved, a lost one a 500 self_check, then render.Compare; a re-import refusal is a 422, any other failure a 500) and a Store.Commit of the
// result with desc as its change. edit may return a *Refusal, which is passed
// through, or validate.Errors, which become a 400 refusal (422 for L2 codes);
// any other error is returned as is. A result with no semantic difference
// from the head and no secret change is not committed: Apply returns the
// head with NoChange set (Ruling R16). A refusal or error at any stage leaves
// the draft unchanged.
func (p *Pipeline) Apply(ctx context.Context, ifMatch string, desc ChangeDesc, edit func(*model.Model) error) (Result, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.deploying.Load() {
		return Result{}, ErrDeploymentRunning
	}
	if err := p.unresolvedErr(); err != nil {
		return Result{}, err
	}
	pr, err := p.check(ctx, ifMatch, desc, edit)
	if err != nil {
		return Result{}, err
	}
	d, m, out, b, next, effects, warn, pre := pr.d, pr.m, pr.out, pr.b, pr.next, pr.effects, pr.warn, pr.pre
	// Ruling R16: a result semantically identical to the head, secrets and
	// profile data included, commits nothing.
	same, err := pr.noChange()
	if err != nil {
		return Result{}, err
	}
	if same {
		res := Result{Draft: d, ETag: ETag(d.HeadID), Effects: effects, Warnings: warn, PreExisting: pre, NoChange: true}
		if desc.Save == nil {
			return res, nil
		}
		res.Draft, err = save(ctx, desc, pr, Write{ExpectHead: d.HeadID, Result: res})
		if err != nil {
			return Result{}, commitError(err)
		}
		return res, nil
	}
	sum := sha256.Sum256(out)
	summary := nameIDs(desc.Summary, pr.head.model, m)
	rev := store.Revision{Model: b, ModelVersion: model.ModelVersion, RenderedSHA256: hex.EncodeToString(sum[:]), Summary: summary}
	ch := store.Change{Method: desc.Method, Path: desc.Path, Summary: summary, Result: "accepted", Renames: HostRenames(pr.head.model, m), Body: desc.Body, Ops: desc.Ops, Staged: desc.Staged}
	var nd store.Draft
	if desc.Save == nil {
		nd, err = p.Store.Commit(ctx, d.HeadID, rev, ch)
	} else {
		rev.ID = uuid.NewV7().String()
		res := Result{Draft: d, ETag: ETag(rev.ID), Effects: effects, Warnings: warn, PreExisting: pre}
		nd, err = save(ctx, desc, pr, Write{ExpectHead: d.HeadID, Revision: rev, Change: &ch, Result: res})
	}
	if err != nil {
		return Result{}, commitError(err)
	}
	p.snaps[nd.HeadID] = &snapshot{json: b, model: m, findings: next}
	p.retain(nd)
	return Result{Draft: nd, ETag: ETag(nd.HeadID), Effects: effects, Warnings: warn, PreExisting: pre}, nil
}

// save completes w from pr and hands it to desc.Save.
func save(ctx context.Context, desc ChangeDesc, pr *checked, w Write) (store.Draft, error) {
	w.Before = new(model.Model)
	if err := w.Before.UnmarshalJSON(pr.head.json); err != nil {
		return store.Draft{}, fmt.Errorf("decode head: %w", err)
	}
	w.BeforeFindings, w.After = pr.head.findings, pr.m
	return desc.Save(ctx, w)
}

// commitError is Apply's error for a failed commit.
func commitError(err error) error {
	if errors.Is(err, store.ErrStale) {
		return ErrPrecondition
	}
	return fmt.Errorf("draft: commit: %w", err)
}

// checked is what Apply and Preview share: the draft, the edited model with
// its rendering and encoding, and the checks' results.
type checked struct {
	d       store.Draft
	m       *model.Model
	head    *snapshot
	out, b  []byte
	next    []model.SemanticFinding
	effects []Effect
	warn    []model.SemanticFinding
	pre     []model.SemanticFinding
}

// noChange reports a result identical to the head (Ruling R16), secrets
// and profile data included.
func (pr *checked) noChange() (bool, error) {
	same, err := equiv.Diff(pr.head.model, pr.m)
	if err != nil {
		return false, fmt.Errorf("draft: diff: %w", err)
	}
	return len(same) == 0 && len(SecretChanges(pr.head.model, pr.m)) == 0 && pr.head.model.ProfilesEqual(pr.m), nil
}

// check runs everything of a write up to the R16 no-change decision and the
// commit; the caller holds p.mu.
func (p *Pipeline) check(ctx context.Context, ifMatch string, desc ChangeDesc, edit func(*model.Model) error) (*checked, error) {
	if ifMatch == "" {
		return nil, ErrNoPrecondition
	}
	d, err := p.Store.Draft(ctx)
	if err != nil {
		return nil, err
	}
	if ifMatch != ETag(d.HeadID) {
		return nil, ErrPrecondition
	}
	head, err := p.snapshot(ctx, d.HeadID)
	if err != nil {
		return nil, err
	}
	m := new(model.Model)
	if err := m.UnmarshalJSON(head.json); err != nil {
		return nil, fmt.Errorf("draft: decode head: %w", err)
	}
	baseSnap, err := p.snapshot(ctx, d.BaseID)
	if err != nil {
		return nil, err
	}
	if desc.Prepare != nil {
		if err := desc.Prepare(head.model, baseSnap.model); err != nil {
			return nil, editRefusal(err)
		}
	}
	if err := edit(m); err != nil {
		return nil, editRefusal(err)
	}
	if err := m.Validate(); err != nil {
		return nil, &Refusal{Status: http.StatusUnprocessableEntity,
			Errors: validate.Errors{{Code: CodeInvalidModel, Message: err.Error()}}}
	}
	// Blocking is relative to the head: every accepted head holds only the
	// base's errors (renamed where hosts were renamed), so comparing with the
	// head is R24, and a rename's mapping carries forward to later writes.
	baseF := head.findings
	_, next, err := p.analyze(m)
	if err != nil {
		return nil, err
	}
	if nf := NewFindings(baseF, next, HostRenames(head.model, m)); len(nf) > 0 {
		return nil, &Refusal{Status: http.StatusUnprocessableEntity, Findings: nf}
	}
	out, again, err := render.Reimport(m)
	if err == nil {
		// Structure first, so a render defect is a self_check and not a
		// misleading anchor_moved; then every write, comment write or
		// not, keeps each comment at its anchor and position (leg-6b §3,
		// D6); then the rest must match.
		err = render.CompareStructure(m, again)
		if err == nil {
			if err := p.commentCheck(m, again); err != nil {
				return nil, err
			}
			err = render.Compare(m, again)
		}
	}
	if errors.Is(err, render.ErrReimport) {
		// The edit made a model the importer refuses (a definition, width
		// or order the checker refuses); the message names the check only.
		return nil, &Refusal{Status: http.StatusUnprocessableEntity,
			Errors: validate.Errors{{Code: CodeReimport, Message: "the result is refused on re-import: " + strings.TrimPrefix(err.Error(), render.ErrReimport.Error()+": ")}}}
	}
	if err != nil {
		// SelfCheck's message names the first differing path only, never
		// values or secrets.
		return nil, &Refusal{Status: http.StatusInternalServerError,
			Errors: validate.Errors{{Code: CodeSelfCheck, Message: err.Error()}}}
	}
	b, err := m.MarshalJSON()
	if err != nil {
		return nil, fmt.Errorf("draft: encode: %w", err)
	}
	effects, err := p.DraftEffects(baseSnap.model, m)
	if err != nil {
		return nil, err
	}
	warn, pre := split(baseF, next, HostRenames(head.model, m))
	return &checked{d: d, m: m, head: head, out: out, b: b, next: next, effects: effects, warn: warn, pre: pre}, nil
}

// DraftEffects are the effects of a draft whose base is base and head is
// head: what the write answers and the draft view show, built here and
// nowhere else. A secret change is an effect too (base-relative, never with
// its values); reference effects replace the plain changes they explain.
func (p *Pipeline) DraftEffects(base, head *model.Model) ([]Effect, error) {
	effects, err := Effects(base, head, HostRenames(base, head))
	if err != nil {
		return nil, err
	}
	effects = append(effects, SecretEffects(base, head)...)
	effects = WithReferences(effects, ReferenceEffects(base, head))
	return append(effects, p.ProfileEffects(base, head)...), nil
}

// Preview runs Apply's checks on a write and stores nothing: the batch dry
// run. Result is what Apply would return (Draft and ETag are the unchanged
// draft's, NoChange set when the result equals the head); Head is the
// would-be head model, unmasked. It refuses as Apply does, but never with
// ErrDeploymentRunning, and never commits or caches a snapshot.
func (p *Pipeline) Preview(ctx context.Context, ifMatch string, desc ChangeDesc, edit func(*model.Model) error) (PreviewResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pr, err := p.check(ctx, ifMatch, desc, edit)
	if err != nil {
		return PreviewResult{}, err
	}
	same, err := pr.noChange()
	if err != nil {
		return PreviewResult{}, err
	}
	return PreviewResult{
		Result: Result{Draft: pr.d, ETag: ETag(pr.d.HeadID), Effects: pr.effects, Warnings: pr.warn, PreExisting: pr.pre, NoChange: same},
		Head:   pr.m,
	}, nil
}

// PreviewResult is a Preview: the Result Apply would give and the would-be
// head model.
type PreviewResult struct {
	Result
	Head *model.Model
}

// editRefusal maps an error from an edit func to the pipeline's error.
func editRefusal(err error) error {
	var ref *Refusal
	if errors.As(err, &ref) {
		return ref
	}
	var errs validate.Errors
	if !errors.As(err, &errs) {
		return err
	}
	status := http.StatusBadRequest
	for _, e := range errs {
		switch e.Code {
		case validate.CodeInvalidStatement, validate.CodeNotAllowed, validate.CodeWrongKind:
			status = http.StatusUnprocessableEntity
		}
	}
	return &Refusal{Status: status, Errors: errs}
}

// renamer rewrites the Host(old) subjects of finding IDs to Host(new) in one
// pass, so chained renames (a to b, b to c) do not compound.
func renamer(renames map[string]string) *strings.Replacer {
	var pairs []string
	for o, n := range renames {
		pairs = append(pairs, "Host("+o+")", "Host("+n+")")
	}
	return strings.NewReplacer(pairs...)
}

// Codes of the adopt refusals (HTTP 409).
const (
	// CodeLiveReformatted is a live file semantically equal to the draft
	// head but not byte for byte its rendering.
	CodeLiveReformatted = "live_reformatted"
	// CodeLiveDrift is a live file equal to neither the base nor the head.
	CodeLiveDrift = "live_drift"
)

// ErrLiveUnparseable wraps the importer's refusal of the live file during
// an adopt (HTTP 422). The wrapped error names the check or the line and
// column, never the text of a line.
var ErrLiveUnparseable = errors.New("draft: the live file does not import")

// LiveMismatch is an adopt refused because the live file is not the
// rendered head (Code CodeLiveReformatted or CodeLiveDrift), or a
// deployment refused because it is not semantically the base (Code CodeDrift;
// Live is nil when the file does not parse). Base, Head and Live are the
// models compared, unmasked; callers mask them before showing any of them.
type LiveMismatch struct {
	Code             string
	Base, Head, Live *model.Model
}

// Error names the code only.
func (e *LiveMismatch) Error() string {
	if e.Code == CodeDrift {
		return "draft: deployment refused: " + e.Code
	}
	return "draft: adopt refused: " + e.Code
}

// Adopt records a supervised install; while a Deploy runs it returns
// ErrDeploymentRunning. Under the pipeline's lock it checks
// ifMatch against the draft head (ErrNoPrecondition when empty,
// ErrPrecondition when stale), then calls read for the live file's bytes,
// so the bytes it judges are the bytes it records. Live bytes equal to the
// rendered head make the head the new base (Store.Adopt) and empty the
// draft; NoChange is set when the head already was the base. A live file
// semantically equal to the base (nothing installed) changes nothing and
// sets NoChange. Otherwise it returns a *LiveMismatch: CodeLiveReformatted
// when the file is semantically equal to the head, CodeLiveDrift when not.
// A read error is returned as is; a file the importer refuses wraps
// ErrLiveUnparseable.
func (p *Pipeline) Adopt(ctx context.Context, ifMatch string, read func() ([]byte, error)) (Result, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.deploying.Load() {
		return Result{}, ErrDeploymentRunning
	}
	if err := p.unresolvedErr(); err != nil {
		return Result{}, err
	}
	if ifMatch == "" {
		return Result{}, ErrNoPrecondition
	}
	d, err := p.Store.Draft(ctx)
	if err != nil {
		return Result{}, err
	}
	if ifMatch != ETag(d.HeadID) {
		return Result{}, ErrPrecondition
	}
	b, err := read()
	if err != nil {
		return Result{}, err
	}
	head, err := p.snapshot(ctx, d.HeadID)
	if err != nil {
		return Result{}, err
	}
	out, err := render.Render(head.model)
	if err != nil {
		return Result{}, fmt.Errorf("draft: render head: %w", err)
	}
	if bytes.Equal(out, b) {
		if d.BaseID == d.HeadID {
			return Result{Draft: d, ETag: ETag(d.HeadID), NoChange: true}, nil
		}
		nd, err := p.Store.Adopt(ctx, d.HeadID)
		if errors.Is(err, store.ErrStale) {
			return Result{}, ErrPrecondition
		}
		if err != nil {
			return Result{}, fmt.Errorf("draft: adopt: %w", err)
		}
		p.retain(nd)
		return Result{Draft: nd, ETag: ETag(nd.HeadID)}, nil
	}
	live, _, err := model.FromFile(string(b))
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrLiveUnparseable, err)
	}
	base, err := p.snapshot(ctx, d.BaseID)
	if err != nil {
		return Result{}, err
	}
	if same, err := sameModel(base.model, live); err != nil {
		return Result{}, err
	} else if same {
		return Result{Draft: d, ETag: ETag(d.HeadID), NoChange: true}, nil
	}
	code := CodeLiveDrift
	if same, err := sameModel(head.model, live); err != nil {
		return Result{}, err
	} else if same {
		code = CodeLiveReformatted
	}
	mb, err := copyModel(base)
	if err != nil {
		return Result{}, err
	}
	mh, err := copyModel(head)
	if err != nil {
		return Result{}, err
	}
	return Result{}, &LiveMismatch{Code: code, Base: mb, Head: mh, Live: live}
}

// sameModel reports whether a and b are the same for drift: it is
// live.ModelsEqual, so reconcile and drift can never disagree.
func sameModel(a, b *model.Model) (bool, error) {
	same, err := live.ModelsEqual(a, b)
	if err != nil {
		return false, fmt.Errorf("draft: %w", err)
	}
	return same, nil
}

// copyModel is a deep copy of a cached snapshot's model, decoded from its
// JSON, so callers cannot touch the cache.
func copyModel(s *snapshot) (*model.Model, error) {
	m := new(model.Model)
	if err := m.UnmarshalJSON(s.json); err != nil {
		return nil, fmt.Errorf("draft: decode revision: %w", err)
	}
	return m, nil
}
