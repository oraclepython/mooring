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
// at a time: another while one runs gets ErrDeploymentRunning at once. It
// then holds the pipeline's lock, so writes wait for it. In order:
//
//  1. ifMatch must be the head's ETag (ErrNoPrecondition, ErrPrecondition)
//     and the draft not empty (ErrEmptyDraft);
//  2. drift check: the live file (d.ReadLive) must equal the rendering of
//     the base (live.RenderedEqual, GET /v1/live's comparison); otherwise
//     a *LiveMismatch with Code CodeDrift (Live nil when the file does not
//     parse) and nothing is written;
//  3. the head is rendered through render.SelfCheck, a deployment row is
//     stored DeploymentRunning, and d.Install runs steps 3 to 6 (and 8);
//  4. on success the head becomes the base (Store.Adopt) and the draft is
//     emptied; on failure the draft is kept.
//
// The row is updated at the end of every path after it was created, with
// the status, backup and secret-masked problems; the row is returned with
// Install's *deploy.Error, if any. Once the row exists, ctx's cancellation
// no longer stops the deployment.
func (p *Pipeline) Deploy(ctx context.Context, ifMatch string, d *deploy.Deployer) (out store.Deployment, derr error) {
	if !p.deploying.CompareAndSwap(false, true) {
		return store.Deployment{}, ErrDeploymentRunning
	}
	defer p.deploying.Store(false)
	p.mu.Lock()
	defer p.mu.Unlock()
	if ifMatch == "" {
		return store.Deployment{}, ErrNoPrecondition
	}
	dr, err := p.Store.Draft(ctx)
	if err != nil {
		return store.Deployment{}, err
	}
	if ifMatch != ETag(dr.HeadID) {
		return store.Deployment{}, ErrPrecondition
	}
	if dr.HeadID == dr.BaseID {
		return store.Deployment{}, ErrEmptyDraft
	}
	base, err := p.snapshot(ctx, dr.BaseID)
	if err != nil {
		return store.Deployment{}, err
	}
	head, err := p.snapshot(ctx, dr.HeadID)
	if err != nil {
		return store.Deployment{}, err
	}
	b, err := d.ReadLive()
	if err != nil {
		return store.Deployment{}, err
	}
	if eq, err := live.RenderedEqual(base.model, b); err != nil {
		return store.Deployment{}, fmt.Errorf("draft: render base: %w", err)
	} else if !eq {
		return store.Deployment{}, p.drift(base, head, b)
	}
	rendered, err := render.SelfCheck(head.model)
	if err != nil {
		return store.Deployment{}, fmt.Errorf("draft: render head: %w", err)
	}
	rev, err := p.Store.Revision(ctx, dr.HeadID)
	if err != nil {
		return store.Deployment{}, err
	}
	sum := sha256.Sum256(rendered)
	if hex.EncodeToString(sum[:]) != rev.RenderedSHA256 {
		return store.Deployment{}, fmt.Errorf("draft: the head's rendering differs from its stored rendered_sha256")
	}
	row, err := p.Store.DeploymentCreate(ctx, store.Deployment{RevisionID: dr.HeadID, Status: store.DeploymentRunning,
		RenderedSHA256: rev.RenderedSHA256, Started: time.Now().UTC()})
	if err != nil {
		return store.Deployment{}, fmt.Errorf("draft: record deployment: %w", err)
	}
	ctx = context.WithoutCancel(ctx)
	secrets := slices.Collect(maps.Values(keySecrets(base.model)))
	secrets = append(secrets, slices.Collect(maps.Values(keySecrets(head.model)))...)
	defer func() {
		row.Finished = time.Now().UTC()
		if err := p.Store.DeploymentUpdate(ctx, row); err != nil {
			derr = errors.Join(derr, fmt.Errorf("draft: record deployment %s as %s: %w", row.ID, row.Status, err))
		}
		out = row
	}()
	res, ierr := d.Install(ctx, row.ID, rendered)
	row.Status, row.Backup = res.Status, res.Backup
	for _, l := range res.Problems {
		row.Problems = append(row.Problems, deploy.Mask(l, secrets))
	}
	if ierr != nil {
		return row, maskedErr{err: ierr, msg: deploy.Mask(ierr.Error(), secrets)}
	}
	nd, err := p.Store.Adopt(ctx, dr.HeadID)
	if err != nil {
		// dhcpd serves the new file; only the draft's record lags.
		row.Problems = append(row.Problems, "the draft could not be emptied onto the deployed revision")
		return row, fmt.Errorf("draft: deployment %s applied, but the draft was not adopted: %w", row.ID, err)
	}
	p.retain(nd)
	return row, nil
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
