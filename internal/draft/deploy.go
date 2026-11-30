package draft

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/store"
)

var (
	// ErrDeploymentRunning means another deployment is in progress (HTTP
	// 409 deployment_running).
	ErrDeploymentRunning = errors.New("draft: a deployment is running")
	// ErrEmptyDraft means the draft has nothing to deploy: its head is its
	// base (HTTP 409 empty_draft).
	ErrEmptyDraft = errors.New("draft: the draft is empty")
)

// CodeDrift is a deployment refused because the live file is not byte for
// byte the rendering of the last deployed revision, the draft's base
// (HTTP 409 drift).
const CodeDrift = "drift"

// Deploy runs a deployment of the draft head (architecture §9.1). One runs
// at a time: another while one runs gets ErrDeploymentRunning at once, and
// so does every write (Apply, Reset, Adopt) until it ends, so the head
// cannot move under it; reads go on. In order:
//
//  1. under the pipeline's lock: ifMatch must be the head's ETag
//     (ErrNoPrecondition, ErrPrecondition) and the draft not empty
//     (ErrEmptyDraft); drift check: the live file (d.ReadLive) must equal
//     the rendering of the base (live.RenderedEqual, GET /v1/live's
//     comparison), otherwise a *LiveMismatch with Code CodeDrift (Live nil
//     when the file does not parse) and nothing is written; the head is
//     rendered through render.SelfCheck and a deployment row is stored
//     DeploymentRunning;
//  2. without the lock: d.Install runs steps 3 to 6 (and 8), refusing with
//     deploy.ErrDrift if the live file changed since the drift check;
//  3. under the lock again, on success: the head becomes the base
//     (Store.Adopt) and the draft is emptied; a failure there is
//     ErrNotAdopted with the row applied. On failure the draft is kept.
//
// The row is updated at the end of every path after it was created, with
// the status, backup and secret-masked problems, and returned with
// Install's *deploy.Error, if any. A panic in Install is recorded as
// DeploymentFailed with the panic in the problems, then re-raised. Once
// the row exists, ctx's cancellation no longer stops the deployment.
func (p *Pipeline) Deploy(ctx context.Context, ifMatch string, d *deploy.Deployer) (out store.Deployment, derr error) {
	if !p.deploying.CompareAndSwap(false, true) {
		return store.Deployment{}, ErrDeploymentRunning
	}
	defer p.deploying.Store(false)
	pr, err := p.prepareDeploy(ctx, ifMatch, d)
	if err != nil {
		return store.Deployment{}, err
	}
	row := pr.row
	ctx = context.WithoutCancel(ctx)
	defer func() {
		v := recover()
		if v != nil && (row.Status == store.DeploymentRunning || row.Status == "") {
			row.Status = store.DeploymentFailed
			if !d.Untouched(row.ID, pr.liveSHA) {
				// The new file may be live: say so, never "failed".
				row.Status = store.DeploymentInterrupted
				if d.Log != nil {
					d.Log.Warn("deployment interrupted by a panic: the live file may hold either revision, check GET /v1/live",
						"deployment", row.ID, "revision", row.RevisionID)
				}
			}
			row.Problems = append(row.Problems, deploy.Mask(fmt.Sprintf("panic during the deployment: %v", v), pr.secrets))
		}
		row.Finished = time.Now().UTC()
		if err := p.Store.DeploymentUpdate(ctx, row); err != nil {
			derr = errors.Join(derr, fmt.Errorf("draft: record deployment %s as %s: %w", row.ID, row.Status, err))
		}
		out = row
		if v != nil {
			panic(v)
		}
	}()
	res, ierr := d.Install(ctx, deploy.Request{ID: row.ID, LiveSHA256: pr.liveSHA, Rendered: pr.rendered})
	row.Status, row.Backup = res.Status, res.Backup
	for _, l := range res.Problems {
		row.Problems = append(row.Problems, deploy.Mask(l, pr.secrets))
	}
	if ierr != nil {
		return row, maskedErr{err: ierr, msg: deploy.Mask(ierr.Error(), pr.secrets)}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	nd, err := p.Store.Adopt(ctx, row.RevisionID)
	if err != nil {
		// dhcpd serves the new file; only the draft's record lags.
		row.Problems = append(row.Problems, "the draft could not be emptied onto the deployed revision")
		return row, fmt.Errorf("%w: deployment %s: %w", ErrNotAdopted, row.ID, err)
	}
	p.retain(nd)
	return row, nil
}

// Deploying reports whether a Deploy is running: Apply, Reset and Adopt
// refuse with ErrDeploymentRunning meanwhile.
func (p *Pipeline) Deploying() bool { return p.deploying.Load() }

// ErrNotAdopted means a deployment was applied (dhcpd serves the new
// file) but Store.Adopt failed, so the draft still shows it as pending.
var ErrNotAdopted = errors.New("draft: deployment applied, but the draft was not adopted")

// prepared is a deployment ready for Install.
type prepared struct {
	row      store.Deployment
	rendered []byte
	liveSHA  string
	secrets  []string
}

// prepareDeploy is Deploy's step 1, under the pipeline's lock.
func (p *Pipeline) prepareDeploy(ctx context.Context, ifMatch string, d *deploy.Deployer) (prepared, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ifMatch == "" {
		return prepared{}, ErrNoPrecondition
	}
	dr, err := p.Store.Draft(ctx)
	if err != nil {
		return prepared{}, err
	}
	if ifMatch != ETag(dr.HeadID) {
		return prepared{}, ErrPrecondition
	}
	if dr.HeadID == dr.BaseID {
		return prepared{}, ErrEmptyDraft
	}
	base, err := p.snapshot(ctx, dr.BaseID)
	if err != nil {
		return prepared{}, err
	}
	head, err := p.snapshot(ctx, dr.HeadID)
	if err != nil {
		return prepared{}, err
	}
	b, err := d.ReadLive()
	if err != nil {
		return prepared{}, err
	}
	if eq, err := live.RenderedEqual(base.model, b); err != nil {
		return prepared{}, fmt.Errorf("draft: render base: %w", err)
	} else if !eq {
		return prepared{}, p.drift(base, head, b)
	}
	rendered, err := render.SelfCheck(head.model)
	if err != nil {
		return prepared{}, fmt.Errorf("draft: render head: %w", err)
	}
	rev, err := p.Store.Revision(ctx, dr.HeadID)
	if err != nil {
		return prepared{}, err
	}
	sum := sha256.Sum256(rendered)
	if hex.EncodeToString(sum[:]) != rev.RenderedSHA256 {
		return prepared{}, fmt.Errorf("draft: the head's rendering differs from its stored rendered_sha256")
	}
	row, err := p.Store.DeploymentCreate(ctx, store.Deployment{RevisionID: dr.HeadID, Status: store.DeploymentRunning,
		RenderedSHA256: rev.RenderedSHA256, Started: time.Now().UTC()})
	if err != nil {
		return prepared{}, fmt.Errorf("draft: record deployment: %w", err)
	}
	ls := sha256.Sum256(b)
	secrets := slices.Collect(maps.Values(keySecrets(base.model)))
	secrets = append(secrets, slices.Collect(maps.Values(keySecrets(head.model)))...)
	return prepared{row: row, rendered: rendered, liveSHA: hex.EncodeToString(ls[:]), secrets: secrets}, nil
}

// maskedErr keeps err's chain (errors.Is, errors.As) with a masked text.
type maskedErr struct {
	err error
	msg string
}

func (e maskedErr) Error() string { return e.msg }
func (e maskedErr) Unwrap() error { return e.err }

// drift is the *LiveMismatch of a live file that is not the rendered base.
func (p *Pipeline) drift(base, head *snapshot, b []byte) error {
	mb, err := copyModel(base)
	if err != nil {
		return err
	}
	mh, err := copyModel(head)
	if err != nil {
		return err
	}
	var lm *model.Model
	if m, _, err := model.FromFile(string(b)); err == nil {
		lm = m
	}
	return &LiveMismatch{Code: CodeDrift, Base: mb, Head: mh, Live: lm}
}
