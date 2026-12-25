package draft

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"
	"uuid"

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
	// ErrDraftNotEmpty means a restore was refused because the draft has
	// pending changes (HTTP 409 draft_not_empty).
	ErrDraftNotEmpty = errors.New("draft: the draft has changes")
	// ErrNotRestorable means the deployment did not install its revision
	// (it failed, was restored or interrupted; HTTP 409 not_restorable).
	ErrNotRestorable = errors.New("draft: the deployment did not install its revision")
	// ErrAlreadyCurrent means the revision to restore is already the
	// deployed one: the draft's base, or a revision whose rendering is the
	// base's byte for byte with the same site profiles (HTTP 409
	// already_current).
	ErrAlreadyCurrent = errors.New("draft: that revision is already the deployed one")
	// ErrUnknownDeployment means no deployment, and not the import
	// revision, has the id (HTTP 404).
	ErrUnknownDeployment = errors.New("draft: no such deployment")
)

// CodeDrift is a deployment refused because the live file is not
// semantically the last deployed revision, the draft's base
// (live.SemanticallyEqual; HTTP 409 drift). A file that differs from the
// rendered base in layout only is not drift.
const CodeDrift = "drift"

// The kinds of operation that take the deploying flag, as passed to the
// OnDeployStart and OnDeployEnd hooks.
const (
	KindDeployment = "deployment"
	KindRestart    = "restart"
	// KindExclusive is the end hooks' reason after Exclusive.
	KindExclusive = "exclusive"
)

// Deploy runs a deployment of the draft head (architecture §9.1). One runs
// at a time: another while one runs gets ErrDeploymentRunning at once, and
// so does every write (Apply, Reset, Adopt) until it ends, so the head
// cannot move under it; reads go on. In order:
//
//  1. under the pipeline's lock: ifMatch must be the head's ETag
//     (ErrNoPrecondition, ErrPrecondition) and the draft not empty
//     (ErrEmptyDraft); drift check: the live file (d.ReadLive) must be
//     semantically the base (live.SemanticallyEqual, GET /v1/drift's
//     rule: layout aside, comments and secrets included), otherwise a
//     *LiveMismatch with Code CodeDrift (Live nil when the file does not
//     parse) and nothing is written; the head is
//     rendered through render.SelfCheck and a deployment row is stored
//     DeploymentRunning;
//  2. without the lock: d.Install runs steps 3 to 6 (and 8), refusing with
//     deploy.ErrDrift if the live file changed since the drift check;
//  3. under the lock again, on success: the head becomes the base, the
//     draft is emptied and the row is set applied, in one transaction
//     (Store.DeploymentFinish); when the head renders exactly like the base
//     (only site-profile data changed) the deployment is record-only: no
//     file written, no dhcpd -t, no restart, the row is applied with
//     RecordOnly; a failure there is ErrNotAdopted, the row is returned
//     applied and saved on its own. On failure the draft is kept.
//
// The row is created together with the deployment's operation (kind
// store.OperationDeployment, the same id), whose DeployState follows the
// run: the two marks before the actions they name, and each step. The end
// is one transaction (Store.DeploymentFinish): row, draft, the history
// entries of p.Entries and the operation, done when applied and failed
// otherwise. A row left interrupted, and an applied one whose end cannot be
// stored, leave the operation running; the run's goroutine then decides it
// as EndDeployment would, before Wait returns.
//
// The row is saved at the end of every path after it was created (by step
// 3 when that succeeds), with the status, backup and secret-masked
// problems, and returned with Install's *deploy.Error, if any; when that
// save fails, the error also wraps ErrRowNotRecorded. A panic in Install is
// recorded with the panic in the problems, as DeploymentFailed when no mark
// was stored and as DeploymentInterrupted, then decided, otherwise; it is
// then re-raised. Once
// the row exists, ctx's cancellation no longer stops the deployment.
func (p *Pipeline) Deploy(ctx context.Context, ifMatch string, d *deploy.Deployer) (store.Deployment, error) {
	r, err := p.BeginDeploy(ctx, ifMatch, d)
	if err != nil {
		return store.Deployment{}, err
	}
	return r.Wait()
}

// BeginDeploy is Deploy's synchronous part: the deploying flag, the start
// hooks and the preparation (every refusal Deploy makes before the row
// exists is returned here, with a nil Run). The install then runs on its
// own goroutine; Run.Wait returns what Deploy would have.
func (p *Pipeline) BeginDeploy(ctx context.Context, ifMatch string, d *deploy.Deployer) (*Run, error) {
	if !p.deploying.CompareAndSwap(false, true) {
		return nil, ErrDeploymentRunning
	}
	if err := p.unresolvedErr(); err != nil {
		p.endDeploy(KindExclusive)
		return nil, err
	}
	started := false // the goroutine owns the flag once started
	defer func() {
		if !started {
			p.endDeploy(KindDeployment)
		}
	}()
	p.startDeploy(KindDeployment)
	pr, err := p.prepareDeploy(ctx, ifMatch, d)
	if err != nil {
		return nil, err
	}
	started = true
	return p.goInstall(ctx, d, pr), nil
}

// Restore returns to the state deployment id installed (architecture
// §9.5), the same way Deploy runs: one at a time, writes refused with
// ErrDeploymentRunning meanwhile. id is a deployment's id, or the id of
// the import revision (the import counts as a deployment). Under the
// pipeline's lock: ifMatch must be the head's ETag (ErrNoPrecondition,
// ErrPrecondition); the draft must be empty (ErrDraftNotEmpty); id must be
// not already the deployed revision (ErrAlreadyCurrent), an applied
// deployment (ErrNotRestorable) or the import revision, else
// ErrUnknownDeployment; the drift check and the row are Deploy's, so a
// live file that is not semantically the base is a *LiveMismatch with Code
// CodeDrift and nothing is written. That revision's rendering is then
// installed by deploy.Install; on success a new revision with cause
// store.CauseRollback (a copy of that revision re-encoded as a
// current-version model, parent the revision that
// was deployed) becomes the draft's base and head. History is not rewound.
// A revision that renders like the base but has other profiles is restored
// record-only, as in Deploy.
// The row's RevisionID is the restored revision. Deploy's row lifecycle,
// panic handling and errors apply.
func (p *Pipeline) Restore(ctx context.Context, ifMatch, id string, d *deploy.Deployer) (store.Deployment, error) {
	r, err := p.BeginRestore(ctx, ifMatch, id, d)
	if err != nil {
		return store.Deployment{}, err
	}
	return r.Wait()
}

// BeginRestore is Restore's synchronous part, as BeginDeploy is Deploy's.
func (p *Pipeline) BeginRestore(ctx context.Context, ifMatch, id string, d *deploy.Deployer) (*Run, error) {
	return p.beginRestore(ctx, ifMatch, p.deploymentTarget(id), d)
}

// RestoreRevision is Restore of the revision revisionID, whether or not a
// deployment row names it; what ends the rollback revision's summary
// ("restore of <what>"). A revision that does not exist is
// ErrUnknownDeployment.
func (p *Pipeline) RestoreRevision(ctx context.Context, ifMatch, revisionID, what string, d *deploy.Deployer) (store.Deployment, error) {
	r, err := p.BeginRestoreRevision(ctx, ifMatch, revisionID, what, d)
	if err != nil {
		return store.Deployment{}, err
	}
	return r.Wait()
}

// BeginRestoreRevision is RestoreRevision's synchronous part.
func (p *Pipeline) BeginRestoreRevision(ctx context.Context, ifMatch, revisionID, what string, d *deploy.Deployer) (*Run, error) {
	return p.beginRestore(ctx, ifMatch, p.revisionTarget(revisionID, what), d)
}

// restoreTarget finds the revision a restore installs and what the rollback
// revision's summary names.
type restoreTarget func(context.Context) (revID, what string, err error)

// beginRestore is the body of BeginRestore and BeginRestoreRevision.
func (p *Pipeline) beginRestore(ctx context.Context, ifMatch string, target restoreTarget, d *deploy.Deployer) (*Run, error) {
	if !p.deploying.CompareAndSwap(false, true) {
		return nil, ErrDeploymentRunning
	}
	if err := p.unresolvedErr(); err != nil {
		p.endDeploy(KindExclusive)
		return nil, err
	}
	started := false // the goroutine owns the flag once started
	defer func() {
		if !started {
			p.endDeploy(KindDeployment)
		}
	}()
	p.startDeploy(KindDeployment)
	pr, err := p.prepareRestore(ctx, ifMatch, target, d)
	if err != nil {
		return nil, err
	}
	started = true
	return p.goInstall(ctx, d, pr), nil
}

// Run is a deployment, restore or restart started by Begin*: Row is the
// recorded deployment row (zero for a restart); Wait blocks until it ends
// and returns what Deploy, Restore or Restart would have returned. A panic
// in the run is re-raised by Wait.
type Run struct {
	Row  store.Deployment
	done chan struct{}
	out  store.Deployment
	rr   RestartResult
	err  error
	pv   any // recovered panic value
}

// Done is closed when the run has ended.
func (r *Run) Done() <-chan struct{} {
	return r.done
}

// Wait blocks until the run ends; it panics with the run's panic, if any.
func (r *Run) Wait() (store.Deployment, error) {
	<-r.done
	if r.pv != nil {
		panic(r.pv)
	}
	return r.out, r.err
}

// WaitRestart is Wait for a run started by BeginRestart.
func (r *Run) WaitRestart() (RestartResult, error) {
	<-r.done
	if r.pv != nil {
		panic(r.pv)
	}
	return r.rr, r.err
}

// goInstall runs install on its own goroutine; endRun follows it, a panic
// included.
func (p *Pipeline) goInstall(ctx context.Context, d *deploy.Deployer, pr prepared) *Run {
	r := &Run{Row: pr.row, done: pr.done}
	ctx = context.WithoutCancel(ctx)
	rec := &deployRun{ctx: ctx, store: p.Store, log: p.log(), id: pr.row.ID, state: pr.state}
	go func() {
		defer close(r.done)
		defer p.endRun(ctx, d, rec)
		defer func() { r.pv = recover() }()
		r.out, r.err = p.install(ctx, d, pr, rec)
	}()
	return r
}

// appliedRow is row as the record step saves it, in the same transaction
// as the new base.
func appliedRow(row store.Deployment) store.Deployment {
	row.Status, row.Finished = store.DeploymentApplied, time.Now().UTC()
	return row
}

// install runs d.Install for the prepared deployment and finishes it: it
// calls finish on success, saves the row and ends the operation at the end of
// every path where finish did not and re-raises a panic after recording it.
// See Deploy.
func (p *Pipeline) install(ctx context.Context, caller *deploy.Deployer, pr prepared, rec *deployRun) (out store.Deployment, derr error) {
	row := pr.row
	ctx = context.WithoutCancel(ctx)
	// The caller's Deployer with the operation's progress added.
	d := new(*caller)
	d.Mark = func(mark, backup string) error {
		if err := rec.mark(mark, backup); err != nil {
			return err
		}
		if caller.Mark != nil {
			return caller.Mark(mark, backup)
		}
		return nil
	}
	d.OnStep = func(step, state string) {
		rec.step(step, state)
		caller.Step(step, state)
	}
	historyStored := false
	defer func() {
		v := recover()
		if v != nil && (row.Status == store.DeploymentRunning || row.Status == "") {
			row.Status = store.DeploymentFailed
			if rec.marked() {
				// The new file may be live: say so, never "failed".
				row.Status = store.DeploymentInterrupted
				if d.Log != nil {
					d.Log.Warn("deployment interrupted by a panic: the live file may hold either revision, check GET /v1/live",
						"deployment", row.ID, "revision", row.RevisionID)
				}
			}
			row.Problems = append(row.Problems, deploy.Mask(fmt.Sprintf("panic during the deployment: %v", v), pr.secrets))
		}
		// A finish that succeeded has saved the row with the base.
		if row.Finished.IsZero() {
			row.Finished = time.Now().UTC()
			if err := p.saveEnd(ctx, row, rec); err != nil {
				derr = errors.Join(derr, fmt.Errorf("%w: deployment %s as %s: %w", ErrRowNotRecorded, row.ID, row.Status, err))
			}
		}
		// With its operation still open it is not recorded: what ends it later
		// (decide) runs the hooks.
		if v == nil && row.Status == store.DeploymentApplied && rec.isClosed() {
			a := appliedOf(row, pr)
			a.HistoryStored = historyStored
			if p.runApplied(ctx, a, pr.secrets) {
				row.Problems = append(row.Problems, HistoryProblem)
				if err := p.Store.DeploymentUpdate(ctx, row); err != nil {
					derr = errors.Join(derr, fmt.Errorf("%w: deployment %s as %s: %w", ErrRowNotRecorded, row.ID, row.Status, err))
				}
			}
		}
		out = row
		if v != nil {
			panic(v)
		}
	}()
	finish := func(ctx context.Context, row *store.Deployment) (err error) {
		historyStored, err = p.finish(ctx, row, pr, rec)
		return err
	}
	if pr.recordOnly {
		row.Status = store.DeploymentApplied
		return row, p.record(ctx, d, &row, finish)
	}
	res, ierr := d.Install(ctx, deploy.Request{ID: row.ID, LiveSHA256: pr.liveSHA, Rendered: pr.rendered})
	row.Status, row.Backup = res.Status, res.Backup
	for _, l := range res.Problems {
		row.Problems = append(row.Problems, deploy.Mask(l, pr.secrets))
	}
	if ierr != nil {
		return row, maskedErr{err: ierr, msg: deploy.Mask(ierr.Error(), pr.secrets)}
	}
	return row, p.record(ctx, d, &row, finish)
}

// record runs finish as the record step.
func (p *Pipeline) record(ctx context.Context, d *deploy.Deployer, row *store.Deployment,
	finish func(context.Context, *store.Deployment) error) error {
	d.Step(deploy.StepRecord, deploy.StepStart)
	err := finish(ctx, row)
	if err != nil {
		d.Step(deploy.StepRecord, deploy.StepFailed)
	} else {
		d.Step(deploy.StepRecord, deploy.StepOK)
	}
	return err
}

// appliedOf describes the applied deployment row to Entries and the hooks.
func appliedOf(row store.Deployment, pr prepared) Applied {
	st := pr.state
	return Applied{Before: pr.before, After: pr.after, DeploymentID: row.ID, RevisionID: row.RevisionID,
		Cause: st.Cause, Actor: st.Actor, Via: st.Via, Automatic: st.Automatic, Reasons: st.Reasons}
}

// entries calls p.Entries without a lock and reports whether it succeeded; a
// failure or a panic is logged, and the history hooks do their work instead.
func (p *Pipeline) entries(a Applied, secrets []string) (out []store.HistoryEntry, ok bool) {
	if p.Entries == nil {
		return nil, false
	}
	defer func() {
		if v := recover(); v != nil {
			p.log().Warn("change history entries not built", "deployment", a.DeploymentID,
				"err", deploy.Mask(fmt.Sprintf("panic: %v", v), secrets))
			out, ok = nil, false
		}
	}()
	es, err := p.Entries(a)
	if err != nil {
		p.log().Warn("change history entries not built", "deployment", a.DeploymentID, "err", deploy.Mask(err.Error(), secrets))
		return nil, false
	}
	return es, true
}

// finish is the record step of a successful install: row applied, the draft
// moved, the history entries and the operation done, in one transaction. It
// reports whether the entries were stored with them. When the transaction
// fails with entries, it is tried once more without them.
func (p *Pipeline) finish(ctx context.Context, row *store.Deployment, pr prepared, rec *deployRun) (bool, error) {
	entries, stored := p.entries(appliedOf(*row, pr), pr.secrets)
	p.mu.Lock()
	defer p.mu.Unlock()
	done := appliedRow(*row)
	e := store.DeploymentEnd{Row: done, ExpectHead: pr.state.ExpectHead, History: entries}
	restore := pr.state.Mode == modeRestore
	if restore {
		e.Rollback = &store.Revision{Model: pr.model, ModelVersion: model.ModelVersion, RenderedSHA256: pr.rev.RenderedSHA256,
			Summary: "restore of " + pr.state.What}
	} else {
		e.Adopt = true
	}
	var dr store.Draft
	op, err := rec.end(done, true)
	if err == nil {
		e.Operation = op
		dr, _, err = p.Store.DeploymentFinish(ctx, e)
		if err != nil && len(entries) > 0 {
			p.log().Warn("change history not stored with the deployment", "deployment", row.ID,
				"err", deploy.Mask(err.Error(), pr.secrets))
			e.History, stored = nil, false
			dr, _, err = p.Store.DeploymentFinish(ctx, e)
		}
	}
	if err != nil {
		// dhcpd serves the new file; only the draft's record lags.
		if restore {
			row.Problems = append(row.Problems, "the rollback revision could not be recorded")
			return false, fmt.Errorf("%w: deployment %s: %w", ErrRollbackNotRecorded, row.ID, err)
		}
		row.Problems = append(row.Problems, "the draft could not be emptied onto the deployed revision")
		return false, fmt.Errorf("%w: deployment %s: %w", ErrNotAdopted, row.ID, err)
	}
	rec.close()
	*row = done
	p.retain(dr)
	return stored, nil
}

// saveEnd saves a row that finish did not: a failed or restored one with the
// end of its operation. An applied row whose end could not be stored, and an
// interrupted one, are saved on their own and the operation stays running;
// so does a failed one when the transaction fails.
func (p *Pipeline) saveEnd(ctx context.Context, row store.Deployment, rec *deployRun) error {
	if row.Status != store.DeploymentApplied && row.Status != store.DeploymentInterrupted {
		op, err := rec.end(row, false)
		if err == nil {
			_, _, err = p.Store.DeploymentFinish(ctx, store.DeploymentEnd{Row: row, Operation: op})
		}
		if err == nil {
			rec.close()
			return nil
		}
		p.log().Warn("the deployment's operation could not be ended", "deployment", row.ID,
			"error_type", fmt.Sprintf("%T", err))
	}
	return p.Store.DeploymentUpdate(ctx, row)
}

// log is p.Log or slog.Default().
func (p *Pipeline) log() *slog.Logger {
	if p.Log != nil {
		return p.Log
	}
	return slog.Default()
}

// RestartResult is how Restart ended.
type RestartResult struct {
	// RestartedAt is the helper's time just before the restart.
	RestartedAt time.Time
	// Ready is true when dhcpd came up and logged its start marker.
	Ready bool
	// Problems, when not Ready, are at most 20 secret-masked lines: dhcpd -t
	// on the live file, or the reason the wait failed.
	Problems []string
}

// maxRestartProblems caps RestartResult.Problems.
const maxRestartProblems = 20

// Restart restarts dhcpd through d.Helper and waits for its start marker,
// one at a time with deployments: it takes Deploy's deploying flag
// (ErrDeploymentRunning when that fails), runs the start hooks, and the
// end hooks run when it returns, both with KindRestart; Restarting reports
// true meanwhile. It needs no draft lock and no If-Match.
// A failed Helper.Restart is returned as the error. Any failure of the
// wait (dhcpd was restarted already) is a result with Ready false and, as
// Problems, the masked reason of the wait first, then the masked dhcpd -t
// output of the live file (or a note that it accepts the file).
func (p *Pipeline) Restart(ctx context.Context, d *deploy.Deployer) (RestartResult, error) {
	r, err := p.BeginRestart(ctx, d)
	if err != nil {
		return RestartResult{}, err
	}
	return r.WaitRestart()
}

// BeginRestart takes the deploying flag (ErrDeploymentRunning when that
// fails), marks the operation as a restart, runs the start hooks with
// KindRestart and runs the restart on its own goroutine, reporting through
// d.Step; Run.WaitRestart returns what Restart would have.
func (p *Pipeline) BeginRestart(ctx context.Context, d *deploy.Deployer) (*Run, error) {
	if !p.deploying.CompareAndSwap(false, true) {
		return nil, ErrDeploymentRunning
	}
	started := false // the goroutine owns the flag once started
	defer func() {
		if !started {
			p.endDeploy(KindRestart)
		}
	}()
	p.restarting.Store(true)
	p.startDeploy(KindRestart)
	r := &Run{done: make(chan struct{})}
	// The restart outlives an asynchronous request (leg 17d): never cancelled by it.
	ctx = context.WithoutCancel(ctx)
	started = true
	go func() {
		defer close(r.done)
		defer p.endDeploy(KindRestart)
		defer func() { r.pv = recover() }()
		r.rr, r.err = p.restart(ctx, d)
	}()
	return r, nil
}

// restart is Restart's work.
func (p *Pipeline) restart(ctx context.Context, d *deploy.Deployer) (RestartResult, error) {
	d.Step(deploy.StepRestart, deploy.StepStart)
	since, err := d.Helper.Restart(ctx)
	if err != nil {
		d.Step(deploy.StepRestart, deploy.StepFailed)
		return RestartResult{}, err
	}
	d.Step(deploy.StepRestart, deploy.StepOK)
	res := RestartResult{RestartedAt: since}
	wait := d.RestartWait
	if wait <= 0 {
		wait = deploy.DefaultRestartWait
	}
	d.Step(deploy.StepWaitReady, deploy.StepStart)
	werr := d.Helper.WaitReady(ctx, since, wait)
	if werr == nil {
		d.Step(deploy.StepWaitReady, deploy.StepOK)
		res.Ready = true
		return res, nil
	}
	d.Step(deploy.StepWaitReady, deploy.StepFailed)
	secrets := p.restartSecrets(ctx)
	lines := []string{"dhcpd did not report ready after the restart: " + werr.Error()}
	if resp, terr := d.Helper.Test(ctx, d.LiveName); terr != nil {
		lines = append(lines, terr.Error())
	} else if resp.RC != 0 {
		if out := strings.TrimSpace(resp.Output); out != "" {
			lines = append(lines, strings.Split(out, "\n")...)
		}
	} else {
		lines = append(lines, "dhcpd -t accepts the live file; see dhcpd's log or the events page")
	}
	for _, l := range lines {
		if len(res.Problems) == maxRestartProblems {
			break
		}
		res.Problems = append(res.Problems, deploy.Mask(l, secrets))
	}
	return res, nil
}

// restartSecrets are the key secrets of the draft's base and head, for
// masking; what cannot be read is skipped (deploy.Mask still applies).
func (p *Pipeline) restartSecrets(ctx context.Context) []string {
	dr, err := p.Store.Draft(ctx)
	if err != nil {
		return nil
	}
	var out []string
	for _, id := range []string{dr.BaseID, dr.HeadID} {
		if m, _, err := p.Revision(ctx, id); err == nil {
			out = append(out, slices.Collect(maps.Values(live.KeySecrets(m)))...)
		}
	}
	return out
}

// Exclusive runs f on the caller's goroutine while holding the deploying
// flag: meanwhile every operation that takes or checks the flag refuses with
// ErrDeploymentRunning. It returns false at once, f not run, when one is
// running. The end hooks then run with KindExclusive, also when f panics
// (the panic goes on). The start hooks are not run and Restarting stays
// false.
func (p *Pipeline) Exclusive(f func()) bool {
	if !p.deploying.CompareAndSwap(false, true) {
		return false
	}
	defer p.endDeploy(KindExclusive)
	// A write that passed the flag check before it was set still commits;
	// wait for it.
	p.mu.Lock()
	//lint:ignore SA2001 the lock is taken only to wait for its holder
	p.mu.Unlock()
	f()
	return true
}

// OnDeployEnd registers f to run, in its own goroutine, whenever the base
// may have changed or dhcpd was restarted: with KindDeployment after every
// Deploy or Restore that took the deploying flag has cleared it (whatever
// the outcome, refusals before the work included), with KindRestart the
// same way after a restart, with KindExclusive the same way after
// Exclusive, with "reconcile" after a recorded reconcile. Register before
// serving: it is not safe to call concurrently with Deploy, Restore,
// Restart, Exclusive or Reconcile.
func (p *Pipeline) OnDeployEnd(f func(reason string)) { p.deployEnd = append(p.deployEnd, f) }

// OnDeployStart registers f to run, synchronously, right after a Deploy or
// Restore (with KindDeployment) or a restart (with KindRestart) took the
// deploying flag (before any work, so before a refusal that happens
// later). Register before serving: it is not safe to call concurrently with
// Deploy, Restore or Restart.
func (p *Pipeline) OnDeployStart(f func(kind string)) { p.deployStart = append(p.deployStart, f) }

// startDeploy calls each registered start hook.
func (p *Pipeline) startDeploy(kind string) {
	for _, f := range p.deployStart {
		f(kind)
	}
}

// baseChanged starts each registered hook in its own goroutine.
func (p *Pipeline) baseChanged(reason string) {
	for _, f := range p.deployEnd {
		go f(reason)
	}
}

// endDeploy clears the restarting flag, then the deploying flag (the other
// order could clear the flag of a restart that has just begun), then starts
// the registered hooks.
func (p *Pipeline) endDeploy(kind string) {
	p.restarting.Store(false)
	p.held.Store(false)
	p.deploying.Store(false)
	p.wake()
	p.baseChanged(kind)
}

// SetDeployingForTest sets the deploying flag; tests of other packages use
// it to stand in for a running deployment.
func (p *Pipeline) SetDeployingForTest(v bool) { p.deploying.Store(v) }

// Deploying reports whether a Deploy, Restore, restart, answer, look or
// Exclusive is running, or an undecided deployment of an earlier process
// holds the flag: Apply, Reset, Adopt and Reconcile refuse with
// ErrDeploymentRunning meanwhile.
func (p *Pipeline) Deploying() bool { return p.deploying.Load() }

// Restarting reports whether the running operation is a restart.
func (p *Pipeline) Restarting() bool { return p.restarting.Load() }

// ErrRowNotRecorded means the deployment's row could not be updated at the
// end: its operation stays running and is decided from what is there (see
// EndDeployment). When only the later update that
// adds HistoryProblem fails, the row stays as saved, without that line. It
// is joined to the deployment's own error, if any.
var ErrRowNotRecorded = errors.New("draft: the deployment's row could not be updated")

// ErrNotAdopted means a deployment was applied (dhcpd serves the new
// file) but Store.DeploymentFinish failed, so the draft still shows it as
// pending; the row is then saved on its own.
var ErrNotAdopted = errors.New("draft: deployment applied, but the draft was not adopted")

// ErrRollbackNotRecorded means a restore was applied (dhcpd serves the
// restored revision) but the rollback revision could not be recorded, so
// the draft still points at the previous revision. It wraps ErrNotAdopted,
// but POST /v1/live/adopt cannot fix it.
var ErrRollbackNotRecorded = fmt.Errorf("%w: the rollback revision was not recorded", ErrNotAdopted)

// prepared is a deployment ready for Install.
type prepared struct {
	row      store.Deployment
	rendered []byte
	liveSHA  string
	secrets  []string
	// The target revision; a restore copies its rendering's hash.
	rev        store.Revision
	model      []byte // the restored model as a current-version document
	recordOnly bool   // the target renders like the base: nothing is installed
	// The models before and after.
	before, after *model.Model
	// The operation's state as it began: mode, cause, actor and the rest.
	state DeployState
	done  chan struct{} // closed when the run is over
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
	st := DeployState{Mode: modeDeploy, Cause: CauseDeploy, Base: dr.BaseID, ExpectHead: dr.HeadID}
	if cause, _, ok := automaticOf(ctx); ok {
		st.Cause = cause
	}
	return p.begin(ctx, d, base, head, dr.HeadID, st)
}

// deploymentTarget is Restore's lookup: the applied deployment id, or the
// import revision id.
func (p *Pipeline) deploymentTarget(id string) restoreTarget {
	return func(ctx context.Context) (string, string, error) {
		dep, err := p.Store.DeploymentGet(ctx, id)
		switch {
		case err == nil:
			if dep.Status != store.DeploymentApplied {
				return "", "", fmt.Errorf("%w: deployment %s is %s", ErrNotRestorable, id, dep.Status)
			}
			return dep.RevisionID, "deployment " + id, nil
		case errors.Is(err, store.ErrNotFound):
			// The import revision is a deployment without a row.
			r, err := p.Store.Revision(ctx, id)
			if errors.Is(err, store.ErrNotFound) || err == nil && r.Cause != store.CauseImport {
				return "", "", ErrUnknownDeployment
			}
			if err != nil {
				return "", "", err
			}
			return r.ID, "the import revision " + id, nil
		default:
			return "", "", err
		}
	}
}

// revisionTarget is RestoreRevision's lookup.
func (p *Pipeline) revisionTarget(revisionID, what string) restoreTarget {
	return func(ctx context.Context) (string, string, error) {
		r, err := p.Store.Revision(ctx, revisionID)
		if errors.Is(err, store.ErrNotFound) {
			return "", "", ErrUnknownDeployment
		}
		if err != nil {
			return "", "", err
		}
		return r.ID, what, nil
	}
}

// prepareRestore is Restore's first step, under the pipeline's lock.
func (p *Pipeline) prepareRestore(ctx context.Context, ifMatch string, lookup restoreTarget, d *deploy.Deployer) (prepared, error) {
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
	if dr.HeadID != dr.BaseID {
		return prepared{}, ErrDraftNotEmpty
	}
	revID, what, err := lookup(ctx)
	if err != nil {
		return prepared{}, err
	}
	if revID == dr.BaseID {
		return prepared{}, ErrAlreadyCurrent
	}
	// Identical bytes and profiles are already live too: a restore would
	// only restart. Identical bytes with other profiles are record-only.
	baseRev, err := p.Store.Revision(ctx, dr.BaseID)
	if err != nil {
		return prepared{}, err
	}
	targetRev, err := p.Store.Revision(ctx, revID)
	if err != nil {
		return prepared{}, err
	}
	base, err := p.snapshot(ctx, dr.BaseID)
	if err != nil {
		return prepared{}, err
	}
	target, err := p.snapshot(ctx, revID)
	if err != nil {
		return prepared{}, err
	}
	if targetRev.RenderedSHA256 != "" && targetRev.RenderedSHA256 == baseRev.RenderedSHA256 && target.model.ProfilesEqual(base.model) {
		return prepared{}, ErrAlreadyCurrent
	}
	// The rollback revision is a current-version copy: the target may be a
	// version-1 row, which the store refuses to write. Encoded here so a
	// failure refuses the restore before anything is installed.
	mj, err := target.model.MarshalJSON()
	if err != nil {
		return prepared{}, fmt.Errorf("draft: encode revision %s: %w", revID, err)
	}
	pr, err := p.begin(ctx, d, base, target, revID,
		DeployState{Mode: modeRestore, Cause: CauseRestore, Base: dr.BaseID, ExpectHead: dr.HeadID, What: what})
	if err != nil {
		return prepared{}, err
	}
	pr.model = mj
	return pr, nil
}

// begin is the part of both preparations after the preconditions: the
// drift check of the live file against the base (live.SemanticallyEqual),
// the render of target (revision targetID) and its stored hash, and the
// running row with its operation, begun from st; when target's stored hash
// equals the base revision's (st.Base) the row is RecordOnly and the
// result's recordOnly is set. Beginning is its last act.
func (p *Pipeline) begin(ctx context.Context, d *deploy.Deployer, base, target *snapshot, targetID string, st DeployState) (prepared, error) {
	b, err := d.ReadLive()
	if err != nil {
		return prepared{}, err
	}
	if eq, err := live.SemanticallyEqual(base.model, b); err != nil || !eq {
		// A file that does not import is drift too (Live nil).
		return prepared{}, p.drift(base, target, b)
	}
	rendered, err := render.SelfCheck(target.model)
	if err != nil {
		return prepared{}, fmt.Errorf("draft: render head: %w", err)
	}
	rev, err := p.Store.Revision(ctx, targetID)
	if err != nil {
		return prepared{}, err
	}
	sum := sha256.Sum256(rendered)
	if hex.EncodeToString(sum[:]) != rev.RenderedSHA256 {
		return prepared{}, fmt.Errorf("draft: the rendering of revision %s differs from its stored rendered_sha256", targetID)
	}
	baseRev, err := p.Store.Revision(ctx, st.Base)
	if err != nil {
		return prepared{}, err
	}
	recordOnly := rev.RenderedSHA256 != "" && rev.RenderedSHA256 == baseRev.RenderedSHA256
	ls := sha256.Sum256(b)
	secrets := slices.Collect(maps.Values(live.KeySecrets(base.model)))
	secrets = append(secrets, slices.Collect(maps.Values(live.KeySecrets(target.model)))...)
	st.Actor, st.Via = ActorOf(ctx)
	if _, reasons, ok := automaticOf(ctx); ok && st.Cause == CauseLifecycle {
		st.Automatic, st.Reasons = true, reasons
	}
	st.OldSHA256, st.NewSHA256, st.RecordOnly = hex.EncodeToString(ls[:]), rev.RenderedSHA256, recordOnly
	st.Steps = []DeployStep{}
	result, err := json.Marshal(st)
	if err != nil {
		return prepared{}, fmt.Errorf("draft: record deployment: %w", err)
	}
	row := store.Deployment{ID: uuid.NewV7().String(), RevisionID: targetID, Status: store.DeploymentRunning,
		RenderedSHA256: rev.RenderedSHA256, RecordOnly: recordOnly, Started: time.Now().UTC()}
	op := store.Operation{ID: row.ID, Kind: store.OperationDeployment, Status: store.OperationRunning,
		Subject: targetID, Result: result, CreatedAt: row.Started}
	beginOp := p.Store.DeploymentBegin
	if p.Ops != nil {
		beginOp = p.Ops.BeginDeployment
	}
	// Before the operation exists, so that EndDeployment waits for this run.
	done := p.addRun(row.ID)
	stored := false
	defer func() {
		if !stored {
			p.dropRun(row.ID)
			close(done)
		}
	}()
	if err := beginOp(ctx, row, op); err != nil {
		return prepared{}, fmt.Errorf("draft: record deployment: %w", err)
	}
	stored = true
	return prepared{row: row, rendered: rendered, liveSHA: st.OldSHA256, secrets: secrets, rev: rev, recordOnly: recordOnly,
		before: base.model, after: target.model, state: st, done: done}, nil
}

// maskedErr keeps err's chain (errors.Is, errors.As) with a masked text.
type maskedErr struct {
	err error
	msg string
}

func (e maskedErr) Error() string { return e.msg }
func (e maskedErr) Unwrap() error { return e.err }

// drift is the *LiveMismatch of a live file that is not semantically the
// base.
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
