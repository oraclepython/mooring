package draft

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/store"
)

// What happens to a deployment or restore whose process stopped, and a
// person's answers to it. Deciding only looks and records: nothing here
// replaces the live file or restarts dhcpd except the answers finish and
// put_back.

// Reasons a deployment needs attention.
const (
	ReasonNotLoaded   = "not_loaded" // dhcpd does not run on the live file
	ReasonOtherFile   = "other_file" // the live file is neither the old nor the new one
	ReasonUnreadable  = "unreadable"
	ReasonHelper      = "helper_silent"
	ReasonNotRecorded = "not_recorded" // dhcpd runs on the file, but the end could not be stored
)

// Answers.
const (
	AnswerFinish      = "finish"
	AnswerPutBack     = "put_back"
	AnswerAcknowledge = "acknowledge"
)

// ErrAnswer is an answer that does not fit the unresolved deployment, or an
// id that is not the unresolved one: nothing was done.
var ErrAnswer = errors.New("draft: the answer does not fit a deployment that waits for one")

// UnresolvedError refuses a write while the deployment ID waits for an answer.
type UnresolvedError struct{ ID string }

func (e *UnresolvedError) Error() string {
	return "draft: deployment " + e.ID + " waits for an answer"
}

// The problem lines deciding adds to a row.
const (
	lineNotStarted   = "Mooring stopped before the file was replaced; nothing was installed"
	lineNotInstalled = "the new file was not installed"
	lineFinished     = "finished after a restart of Mooring"
	lineClosed       = "closed by hand"
	lineSuperseded   = "something else was deployed or adopted since; closed without a look"
)

// answerWait is the wait for dhcpd in Relook and the answers.
const answerWait = time.Second

// openStatuses are the statuses of an operation that has not ended.
var openStatuses = []string{store.OperationRunning, store.OperationNeedsAttention}

// openState is what the Pipeline knows of deployments that have not ended.
type openState struct {
	mu      sync.Mutex
	runs    map[string]chan struct{} // runs of this process, closed when over
	pending map[string]bool          // running operations of no run: they hold the flag
	waiting []string                 // operations that need attention, newest first
	freed   chan struct{}            // closed when the flag is next given up
	looking *look                    // the Relook that holds the flag
}

// LoadOpen finds the deployments an earlier process left open. Call it before serving and before DBOS may run them. While one is still running, the deploying flag is held, so that nothing writes before it is decided.
func (p *Pipeline) LoadOpen(ctx context.Context) error {
	found := map[string][]store.Operation{}
	for _, status := range openStatuses {
		ops, _, err := p.Store.OperationPage(ctx, store.OperationQuery{Kind: store.OperationDeployment, Status: status})
		if err != nil {
			return fmt.Errorf("draft: find open deployments: %w", err)
		}
		found[status] = ops
	}
	for _, op := range found[store.OperationNeedsAttention] {
		p.open.mu.Lock()
		p.open.waiting = append(p.open.waiting, op.ID)
		p.open.mu.Unlock()
	}
	for _, op := range found[store.OperationRunning] {
		p.setPending(op.ID, true)
	}
	if p.hasPending() && p.deploying.CompareAndSwap(false, true) {
		p.held.Store(true)
	}
	return nil
}

// Running reports whether work of this process is under way: a run, a restart, an answer or a look. Deploying is also true while an undecided deployment of an earlier process only holds the flag; a stop waits for Running, never for a mere hold.
func (p *Pipeline) Running() bool { return p.deploying.Load() && !p.held.Load() }

// RunsHere reports whether a run of this process holds the deployment id.
func (p *Pipeline) RunsHere(id string) bool { return p.run(id) != nil }

// Unresolved is the id of the deployment that waits for an answer, or "".
func (p *Pipeline) Unresolved() string {
	p.open.mu.Lock()
	defer p.open.mu.Unlock()
	if len(p.open.waiting) == 0 {
		return ""
	}
	return p.open.waiting[0]
}

// look is one Relook at an open question.
type look struct{ id string }

func (p *Pipeline) lookNow() *look {
	p.open.mu.Lock()
	defer p.open.mu.Unlock()
	return p.open.looking
}

func (p *Pipeline) setLook(from, to *look) {
	p.open.mu.Lock()
	defer p.open.mu.Unlock()
	if p.open.looking == from || to != nil {
		p.open.looking = to
	}
}

// afterLook takes the flag with take. A look at the question holds it for a
// second or so only, just after the question was asked, too: it is waited for,
// so that a person's answer or restart is not refused because of it.
func (p *Pipeline) afterLook(ctx context.Context, take func() bool) error {
	for {
		freed := p.freed()
		if take() {
			return nil
		}
		if p.lookNow() == nil {
			return ErrDeploymentRunning
		}
		select {
		case <-freed:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
}

// busyErr is the refusal of a write while the flag is held: a look holds it
// for an open question, which is then the reason to name.
func (p *Pipeline) busyErr() error {
	if p.lookNow() != nil {
		if err := p.unresolvedErr(); err != nil {
			return err
		}
	}
	return ErrDeploymentRunning
}

// unresolvedErr is the refusal of a write, or nil.
func (p *Pipeline) unresolvedErr() error {
	if id := p.Unresolved(); id != "" {
		return &UnresolvedError{ID: id}
	}
	return nil
}

func (p *Pipeline) setWaiting(id string, waits bool) {
	p.open.mu.Lock()
	defer p.open.mu.Unlock()
	if !waits {
		p.open.waiting = slices.DeleteFunc(p.open.waiting, func(v string) bool { return v == id })
	} else if !slices.Contains(p.open.waiting, id) {
		p.open.waiting = slices.Insert(p.open.waiting, 0, id)
	}
}

func (p *Pipeline) setPending(id string, pending bool) {
	p.open.mu.Lock()
	defer p.open.mu.Unlock()
	if !pending {
		delete(p.open.pending, id)
		return
	}
	if p.open.pending == nil {
		p.open.pending = map[string]bool{}
	}
	p.open.pending[id] = true
}

func (p *Pipeline) hasPending() bool {
	p.open.mu.Lock()
	defer p.open.mu.Unlock()
	return len(p.open.pending) > 0
}

func (p *Pipeline) isPending(id string) bool {
	p.open.mu.Lock()
	defer p.open.mu.Unlock()
	return p.open.pending[id]
}

// addRun notes a run of this process before its operation is stored.
func (p *Pipeline) addRun(id string) chan struct{} {
	p.open.mu.Lock()
	defer p.open.mu.Unlock()
	if p.open.runs == nil {
		p.open.runs = map[string]chan struct{}{}
	}
	done := make(chan struct{})
	p.open.runs[id] = done
	return done
}

func (p *Pipeline) dropRun(id string) {
	p.open.mu.Lock()
	defer p.open.mu.Unlock()
	delete(p.open.runs, id)
}

func (p *Pipeline) run(id string) chan struct{} {
	p.open.mu.Lock()
	defer p.open.mu.Unlock()
	return p.open.runs[id]
}

// freed is closed when the flag is next given up.
func (p *Pipeline) freed() <-chan struct{} {
	p.open.mu.Lock()
	defer p.open.mu.Unlock()
	if p.open.freed == nil {
		p.open.freed = make(chan struct{})
	}
	return p.open.freed
}

func (p *Pipeline) wake() {
	p.open.mu.Lock()
	defer p.open.mu.Unlock()
	if p.open.freed != nil {
		close(p.open.freed)
		p.open.freed = nil
	}
}

// claim takes the deploying flag for work on an open deployment: a free one,
// or one that is only held.
func (p *Pipeline) claim() bool {
	return p.held.CompareAndSwap(true, false) || p.deploying.CompareAndSwap(false, true)
}

// claimFree is claim for a look at a question: a flag held for an undecided
// deployment is left to EndDeployment.
func (p *Pipeline) claimFree() bool { return p.deploying.CompareAndSwap(false, true) }

// release gives the flag up: back to a hold while a running operation is
// undecided, else through endDeploy.
func (p *Pipeline) release(kind string) {
	if p.hasPending() {
		p.restarting.Store(false)
		p.held.Store(true)
		p.wake()
		return
	}
	p.endDeploy(kind)
}

// EndDeployment returns once the operation id is no longer running: it waits for its run in this process, or, when an earlier process began it, looks and decides. When ctx ends it returns its cause and decides nothing.
func (p *Pipeline) EndDeployment(ctx context.Context, id string, d *deploy.Deployer) error {
	for {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if done := p.run(id); done != nil {
			select {
			case <-done:
				continue
			case <-ctx.Done():
				return context.Cause(ctx)
			}
		}
		freed := p.freed()
		op, err := p.Store.OperationGet(ctx, id)
		if err != nil {
			return err
		}
		// The usual case, after a run of this process: nothing to claim.
		if op.Status != store.OperationRunning && !p.isPending(id) {
			return nil
		}
		if p.claim() {
			break
		}
		select {
		case <-freed:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
	kind := KindExclusive
	defer func() { p.release(kind) }()
	// Held until it is known not to run.
	p.setPending(id, true)
	op, err := p.Store.OperationGet(ctx, id)
	if err != nil {
		return err
	}
	if op.Status != store.OperationRunning {
		p.setPending(id, false)
		return nil
	}
	o, changed, err := p.openDeployment(ctx, op)
	if o != nil {
		changed, err = p.decide(ctx, o, d, 0, nil)
	}
	if changed {
		kind = KindDeployment
	}
	return err
}

// Relook looks again at the unresolved deployment and ends it when what it finds decides. It returns at once when there is none, and with ErrDeploymentRunning when an operation runs: then the look is still to be made.
func (p *Pipeline) Relook(ctx context.Context, d *deploy.Deployer) error {
	if p.Unresolved() == "" && !p.Deploying() {
		return nil
	}
	if !p.claimFree() {
		return ErrDeploymentRunning
	}
	kind := KindExclusive
	mine := &look{id: p.Unresolved()}
	p.setLook(nil, mine)
	defer func() {
		p.release(kind)
		p.setLook(mine, nil)
	}()
	id := mine.id
	if id == "" {
		return nil
	}
	op, err := p.Store.OperationGet(ctx, id)
	if err != nil {
		return err
	}
	if !slices.Contains(openStatuses, op.Status) {
		p.setWaiting(id, false)
		return nil
	}
	o, changed, err := p.openDeployment(ctx, op)
	if o != nil {
		changed, err = p.decide(ctx, o, d, answerWait, nil)
	}
	if changed {
		kind = KindDeployment
	}
	return err
}

// DeployActions are the answers that fit: finish and put_back need file old or new (put_back: a backup, and mark set); see §3.
func DeployActions(st DeployState) []string {
	var out []string
	switch st.Reason {
	case ReasonNotLoaded, ReasonHelper, ReasonNotRecorded:
		out = append(out, AnswerFinish)
	case ReasonOtherFile, ReasonUnreadable:
	default:
		return nil
	}
	if st.Backup != "" && st.Mark != "" {
		out = append(out, AnswerPutBack)
	}
	return append(out, AnswerAcknowledge)
}

// waitingDeployment loads the unresolved deployment id when answer fits it.
// One that newer work has superseded, or that cannot be answered any more, is
// closed instead: ErrAnswer, with closed set.
func (p *Pipeline) waitingDeployment(ctx context.Context, id, answer string) (o *openDeployment, closed bool, err error) {
	if id == "" || id != p.Unresolved() {
		return nil, false, ErrAnswer
	}
	op, err := p.Store.OperationGet(ctx, id)
	if err != nil {
		return nil, false, err
	}
	if op.Status != store.OperationNeedsAttention {
		return nil, false, ErrAnswer
	}
	o, closed, err = p.openDeployment(ctx, op)
	if o != nil {
		closed, err = p.supersede(ctx, o)
	}
	switch {
	case err != nil:
		return nil, false, err
	case closed || !slices.Contains(DeployActions(o.rec.state), answer):
		return nil, closed, ErrAnswer
	}
	return o, false, nil
}

// BeginAnswer starts finish or put_back for the unresolved deployment id, like BeginDeploy; Acknowledge closes it.
func (p *Pipeline) BeginAnswer(ctx context.Context, id, answer string, d *deploy.Deployer) (*Run, error) {
	if answer != AnswerFinish && answer != AnswerPutBack {
		return nil, ErrAnswer
	}
	if err := p.afterLook(ctx, p.claim); err != nil {
		return nil, err
	}
	kind := KindExclusive
	started := false // the goroutine owns the flag once started
	defer func() {
		if !started {
			p.release(kind)
		}
	}()
	o, closed, err := p.waitingDeployment(ctx, id, answer)
	if closed {
		kind = KindDeployment
	}
	if err != nil {
		return nil, err
	}
	p.startDeploy(KindDeployment)
	r := &Run{Row: o.row, done: make(chan struct{})}
	ctx = context.WithoutCancel(ctx)
	started = true
	go func() {
		defer close(r.done)
		defer p.release(KindDeployment)
		defer func() { r.pv = recover() }()
		r.out, r.err = p.answer(ctx, o, answer, d)
	}()
	return r, nil
}

// answer is BeginAnswer's work. Both answers look first, and act only when
// that does not end the deployment, and again afterwards. finish does not
// restart a dhcpd that runs on the file; put_back does not replace a file that
// somebody changed since the question was asked: that is a new question.
func (p *Pipeline) answer(ctx context.Context, o *openDeployment, answer string, caller *deploy.Deployer) (store.Deployment, error) {
	rec := o.rec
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
	var problems []string
	var rerr error
	asked := rec.state.Reason
	if _, err := p.decide(ctx, o, d, answerWait, nil); err != nil || rec.isClosed() {
		return o.row, err
	}
	if answer == AnswerFinish {
		if o.loaded {
			return o.row, nil
		}
		hash := ""
		switch o.look {
		case deploy.FileOld:
			hash = rec.state.OldSHA256
		case deploy.FileNew:
			hash = rec.state.NewSHA256
		}
		if hash == "" {
			return o.row, nil
		}
		problems, rerr = d.Finish(ctx, hash)
	} else {
		if now := rec.state.Reason; now != asked && (now == ReasonOtherFile || now == ReasonUnreadable) {
			return o.row, nil
		}
		dep := o.row
		dep.Backup = rec.state.Backup
		problems, rerr = d.PutBack(ctx, dep, rec.state.OldSHA256)
	}
	if rerr != nil && problems == nil {
		problems = []string{rerr.Error()}
	}
	for i, l := range problems {
		problems[i] = deploy.Mask(l, o.secrets)
	}
	if _, err := p.decide(ctx, o, d, answerWait, problems); err != nil {
		return o.row, errors.Join(rerr, err)
	}
	if rec.isClosed() || rerr == nil {
		return o.row, nil
	}
	return o.row, maskedErr{err: rerr, msg: deploy.Mask(rerr.Error(), o.secrets)}
}

// Acknowledge closes the unresolved deployment id without a look: the row
// stays as it is.
func (p *Pipeline) Acknowledge(ctx context.Context, id string) error {
	if err := p.afterLook(ctx, p.claim); err != nil {
		return err
	}
	kind := KindExclusive
	defer func() { p.release(kind) }()
	o, closed, err := p.waitingDeployment(ctx, id, AnswerAcknowledge)
	if closed {
		kind = KindDeployment
	}
	if err != nil {
		return err
	}
	row := o.row
	row.Problems = append(row.Problems, lineClosed)
	if err := p.cancel(ctx, o, row, time.Now().UTC()); err != nil {
		return err
	}
	kind = KindDeployment
	return nil
}

// openDeployment is one deployment being decided or answered. The deploying
// flag is held by its user.
type openDeployment struct {
	row     store.Deployment
	rec     *deployRun
	secrets []string
	look    deploy.FileState // what the last look found
	loaded  bool             // dhcpd ran on it
}

// The deployment of op. Without its row, or with a state that cannot be
// decoded, there is nothing to decide, ever: the operation is cancelled and o
// is nil, with closed set.
func (p *Pipeline) openDeployment(ctx context.Context, op store.Operation) (o *openDeployment, closed bool, err error) {
	if op.Kind != store.OperationDeployment {
		return nil, false, fmt.Errorf("draft: operation %s is not a deployment", op.ID)
	}
	st, err := StateOfDeployment(op)
	if err != nil {
		closed, err = p.abandon(ctx, op, err)
		return nil, closed, err
	}
	row, err := p.Store.DeploymentGet(ctx, op.ID)
	if errors.Is(err, store.ErrNotFound) {
		closed, err = p.abandon(ctx, op, err)
		return nil, closed, err
	}
	if err != nil {
		return nil, false, fmt.Errorf("draft: deployment %s: %w", op.ID, err)
	}
	o = &openDeployment{row: row, rec: &deployRun{ctx: context.WithoutCancel(ctx), store: p.Store, log: p.log(), id: op.ID,
		status: op.Status, state: st}}
	// The row of a run that stopped before its end does not name the backup.
	o.row.Backup = cmp.Or(o.row.Backup, st.Backup)
	// What cannot be read is not masked by it; deploy.Mask still applies.
	for _, id := range []string{st.Base, row.RevisionID} {
		if m, _, err := p.Revision(ctx, id); err == nil {
			o.secrets = append(o.secrets, slices.Collect(maps.Values(live.KeySecrets(m)))...)
		}
	}
	return o, false, nil
}

// abandon cancels op, its result as it is, because of cause.
func (p *Pipeline) abandon(ctx context.Context, op store.Operation, cause error) (bool, error) {
	done, err := p.Store.OperationUpdate(context.WithoutCancel(ctx), store.OperationUpdate{ID: op.ID, From: []string{op.Status},
		Status: store.OperationCancelled, Result: op.Result, FinishedAt: new(time.Now().UTC())})
	if err == nil && !done {
		err = store.ErrOperationMoved
	}
	if err != nil {
		return false, err
	}
	p.log().Warn("an open deployment cannot be decided and is closed", "deployment", op.ID,
		"error_type", fmt.Sprintf("%T", cause))
	p.forget(op.ID, store.OperationCancelled)
	return true, nil
}

// supersede closes o, without a look, when the draft's base is no longer the
// one it began on: something else was deployed, restored or adopted since
// (an older Mooring, after a rollback to it). It reports whether it did.
func (p *Pipeline) supersede(ctx context.Context, o *openDeployment) (bool, error) {
	dr, err := p.Store.Draft(ctx)
	if err != nil {
		return false, err
	}
	if dr.BaseID == o.rec.state.Base {
		return false, nil
	}
	row := o.row
	if row.Status == store.DeploymentRunning {
		row.Status = store.DeploymentInterrupted
	}
	now := time.Now().UTC()
	if row.Finished.IsZero() {
		row.Finished = now
	}
	row.Problems = append(slices.Clone(row.Problems), lineSuperseded)
	return true, p.cancel(ctx, o, row, now)
}

// cancel ends o's operation as cancelled and saves row with it.
func (p *Pipeline) cancel(ctx context.Context, o *openDeployment, row store.Deployment, at time.Time) error {
	u, err := o.rec.update(store.OperationCancelled, &at)
	if err != nil {
		return err
	}
	if _, _, err := p.Store.DeploymentFinish(context.WithoutCancel(ctx), store.DeploymentEnd{Row: row, Operation: u}); err != nil {
		return err
	}
	o.row = row
	p.closed(o, store.OperationCancelled)
	return nil
}

// closed notes that the operation of o has ended with status. It comes before
// the flag is released.
func (p *Pipeline) closed(o *openDeployment, status string) {
	o.rec.close()
	p.forget(o.row.ID, status)
}

// forget drops the ended operation id and tells of it.
func (p *Pipeline) forget(id, status string) {
	p.setPending(id, false)
	p.setWaiting(id, false)
	p.told(id, status, nil)
}

func (p *Pipeline) told(id, status string, n *store.Notification) {
	if p.Told != nil {
		p.Told(id, status, n)
	}
}

// decide brings o to what is true, looking at most wait for dhcpd (0:
// RestartWait), and reports whether anything was stored. repair, when not
// nil, are the problems of an answer's repair. It never changes the live file
// and never restarts dhcpd.
func (p *Pipeline) decide(ctx context.Context, o *openDeployment, d *deploy.Deployer, wait time.Duration, repair []string) (bool, error) {
	if superseded, err := p.supersede(ctx, o); superseded || err != nil {
		return superseded && err == nil, err
	}
	row, st := o.row, o.rec.state
	kept := context.WithoutCancel(ctx)
	// An applied row lacks only its record. A put-back a person chose since
	// is decided like any other.
	applied := row.Status == store.DeploymentApplied && st.Mark != deploy.MarkRestore
	switch {
	case row.Status == store.DeploymentFailed || row.Status == store.DeploymentRestored ||
		row.Status == store.DeploymentRestoreFailed:
		return p.endAs(kept, o, row)
	case !applied && st.Mark == "":
		row.Status = store.DeploymentFailed
		row.Problems = append(row.Problems, lineNotStarted)
		return p.endAs(kept, o, row)
	}
	l := d.Look(ctx, st.OldSHA256, st.NewSHA256, wait)
	if ctx.Err() != nil {
		return false, context.Cause(ctx)
	}
	o.look, o.loaded = l.File, l.Loaded
	found := l.File == deploy.FileOld || l.File == deploy.FileNew
	// A record-only deployment has no new file: the live one stays.
	isNew := l.File == deploy.FileNew || applied && st.RecordOnly && found
	reason := ""
	switch {
	case isNew && l.Loaded:
		changed, ok, err := p.finishStopped(kept, o)
		if ok || err != nil {
			return changed, err
		}
		reason = ReasonNotRecorded
	case applied:
		reason = ReasonNotRecorded
	case l.File == deploy.FileOld && l.Loaded:
		row.Status = store.DeploymentRestored
		if st.Mark == deploy.MarkInstall {
			row.Status = store.DeploymentFailed
			row.Problems = append(row.Problems, lineNotInstalled)
		}
		return p.endAs(kept, o, row)
	case l.File == deploy.FileOther:
		reason = ReasonOtherFile
	case !found:
		reason = ReasonUnreadable
	case l.Silent:
		reason = ReasonHelper
	default:
		reason = ReasonNotLoaded
	}
	problems := repair
	if problems == nil {
		for _, line := range l.Problems {
			problems = append(problems, deploy.Mask(line, o.secrets))
		}
	}
	return p.ask(kept, o, reason, problems, repair != nil)
}

// endAs ends the operation as failed with row; the draft stays as it is.
func (p *Pipeline) endAs(ctx context.Context, o *openDeployment, row store.Deployment) (bool, error) {
	if row.Finished.IsZero() || row.Status != o.row.Status {
		row.Finished = time.Now().UTC()
	}
	o.rec.clearReason()
	u, err := o.rec.update(store.OperationFailed, new(row.Finished))
	if err != nil {
		return false, err
	}
	if _, _, err := p.Store.DeploymentFinish(ctx, store.DeploymentEnd{Row: row, Operation: u}); err != nil {
		return false, err
	}
	o.row = row
	p.closed(o, store.OperationFailed)
	return true, nil
}

// finishStopped records o as a run records an applied deployment, then runs
// the OnApplied hooks. ok is false, with no error, when it cannot be recorded:
// a revision cannot be read or the record failed.
func (p *Pipeline) finishStopped(ctx context.Context, o *openDeployment) (changed, ok bool, err error) {
	st := o.rec.state
	pr, err := p.stopped(ctx, o)
	if err != nil {
		// No error: it would hold the writes for as long as it stays.
		p.log().Warn("a stopped deployment's revisions cannot be read", "deployment", o.row.ID,
			"error_type", fmt.Sprintf("%T", err))
		return false, false, nil
	}
	row := o.row
	row.Problems = append(slices.Clone(row.Problems), lineFinished)
	o.rec.clearReason()
	history, err := p.finish(ctx, &row, pr, o.rec)
	if err != nil {
		p.log().Warn("a stopped deployment could not be recorded", "deployment", row.ID,
			"err", deploy.Mask(err.Error(), o.secrets))
		o.rec.state.Reason, o.rec.state.Problems = st.Reason, st.Problems
		return false, false, nil
	}
	o.row = row
	p.closed(o, store.OperationDone)
	a := appliedOf(row, pr)
	a.HistoryStored = history
	if p.runApplied(ctx, a, o.secrets) {
		row.Problems = append(row.Problems, HistoryProblem)
		if err := p.Store.DeploymentUpdate(ctx, row); err != nil {
			return true, true, fmt.Errorf("%w: deployment %s: %w", ErrRowNotRecorded, row.ID, err)
		}
		o.row = row
	}
	return true, true, nil
}

// stopped is what finish needs of o, read back from its revisions.
func (p *Pipeline) stopped(ctx context.Context, o *openDeployment) (pr prepared, err error) {
	st := o.rec.state
	pr = prepared{secrets: o.secrets, state: st}
	if pr.before, _, err = p.Revision(ctx, st.Base); err != nil {
		return pr, err
	}
	if pr.after, _, err = p.Revision(ctx, o.row.RevisionID); err != nil {
		return pr, err
	}
	if st.Mode == modeRestore {
		if pr.rev, err = p.Store.Revision(ctx, o.row.RevisionID); err != nil {
			return pr, err
		}
		pr.model, err = pr.after.MarshalJSON()
	}
	return pr, err
}

// ask stores that o waits for a person because of reason. The same reason
// again stores nothing, unless an answer has new problems; only the first
// time is there a notification.
func (p *Pipeline) ask(ctx context.Context, o *openDeployment, reason string, problems []string, answered bool) (bool, error) {
	first := o.rec.status == store.OperationRunning
	if !first && o.rec.state.Reason == reason && !answered {
		p.setWaiting(o.row.ID, true)
		return false, nil
	}
	o.rec.state.Reason, o.rec.state.Problems = reason, problems
	row := o.row
	if row.Status != store.DeploymentApplied || o.rec.state.Mark == deploy.MarkRestore {
		row.Status = store.DeploymentInterrupted
	}
	if row.Finished.IsZero() {
		row.Finished = time.Now().UTC()
	}
	u, err := o.rec.update(store.OperationNeedsAttention, nil)
	if err != nil {
		return false, err
	}
	end := store.DeploymentEnd{Row: row, Operation: u}
	if first && p.Attention != nil {
		end.Notification = p.Attention(row, o.rec.state)
	}
	_, note, err := p.Store.DeploymentFinish(ctx, end)
	if err != nil {
		return false, err
	}
	o.row, o.rec.status = row, store.OperationNeedsAttention
	p.setWaiting(row.ID, true)
	p.setPending(row.ID, false)
	if first {
		p.told(row.ID, store.OperationNeedsAttention, note)
	}
	return true, nil
}

// endRun decides, in the run's goroutine, a run of this process that ended
// with its operation still running (a panic, an end that was not stored),
// then releases the flag.
func (p *Pipeline) endRun(ctx context.Context, d *deploy.Deployer, rec *deployRun) {
	defer p.release(KindDeployment)
	defer p.dropRun(rec.id)
	if rec.isClosed() {
		return
	}
	// Undecided until shown otherwise: a failure here leaves the flag held
	// for EndDeployment.
	p.setPending(rec.id, true)
	defer func() {
		if v := recover(); v != nil {
			p.log().Warn("the deployment could not be decided", "deployment", rec.id)
		}
	}()
	op, err := p.Store.OperationGet(ctx, rec.id)
	if err == nil && op.Status != store.OperationRunning {
		p.setPending(rec.id, false)
		return
	}
	var o *openDeployment
	if err == nil {
		o, _, err = p.openDeployment(ctx, op)
	}
	if o != nil {
		_, err = p.decide(ctx, o, d, 0, nil)
	}
	if err != nil {
		p.log().Warn("the deployment could not be decided", "deployment", rec.id, "error_type", fmt.Sprintf("%T", err))
	}
}
