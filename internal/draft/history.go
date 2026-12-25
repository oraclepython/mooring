package draft

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/live"
)

// Applied is a revision that became the applied one (design §7): the
// previously applied model and the new one, why, and who.
type Applied struct {
	Before, After            *model.Model
	DeploymentID, RevisionID string            // DeploymentID "" for a reconcile
	Cause                    string            // CauseDeploy, CauseRestore or CauseReconcile
	Actor, Via               string            // from WithActor; "" when none
	Automatic                bool              // from WithAutomatic: Mooring's own deployment
	Reasons                  map[string]string // from WithAutomatic: entity id → reason
	// HistoryStored is true when Pipeline.Entries' entries were stored with
	// the deployment's end: a history hook has nothing left to write.
	HistoryStored bool
}

const (
	CauseDeploy    = "deploy"
	CauseRestore   = "restore"
	CauseReconcile = "reconcile"
	CauseLifecycle = "lifecycle"
)

// HistoryProblem is the problem line a failed OnApplied hook adds.
const HistoryProblem = "the change history could not be recorded"

// OnApplied registers f, called after a revision became applied; see Applied.
// f must not call the Pipeline. Hooks run in registration order; every hook runs.
func (p *Pipeline) OnApplied(f func(ctx context.Context, a Applied) error) {
	p.hookMu.Lock()
	defer p.hookMu.Unlock()
	p.applied = append(p.applied, f)
}

type actorKey struct{}

type actorVal struct{ actor, via string }

// WithActor returns ctx carrying the request's token id and how it
// authenticated.
func WithActor(ctx context.Context, actor, via string) context.Context {
	return context.WithValue(ctx, actorKey{}, actorVal{actor, via})
}

// ActorOf returns what WithActor stored; "", "" when unset.
func ActorOf(ctx context.Context) (actor, via string) {
	v, _ := ctx.Value(actorKey{}).(actorVal)
	return v.actor, v.via
}

type automaticKey struct{}

type automaticVal struct {
	cause   string
	reasons map[string]string
}

// WithAutomatic marks a deployment as Mooring's own: its cause is cause
// (CauseLifecycle) and reasons gives the history reason per host id.
func WithAutomatic(ctx context.Context, cause string, reasons map[string]string) context.Context {
	return context.WithValue(ctx, automaticKey{}, automaticVal{cause, reasons})
}

// automaticOf returns what WithAutomatic stored.
func automaticOf(ctx context.Context) (cause string, reasons map[string]string, ok bool) {
	v, ok := ctx.Value(automaticKey{}).(automaticVal)
	return v.cause, v.reasons, ok
}

// runApplied calls every OnApplied hook and reports whether any failed;
// each failure is logged at ERROR, masked.
func (p *Pipeline) runApplied(ctx context.Context, a Applied, secrets []string) (problem bool) {
	log := p.log()
	p.hookMu.Lock()
	hooks := slices.Clone(p.applied)
	p.hookMu.Unlock()
	for _, f := range hooks {
		if err := callHook(ctx, f, a); err != nil {
			problem = true
			log.Error("change history not recorded", "deployment", a.DeploymentID, "revision", a.RevisionID,
				"cause", a.Cause, "err", deploy.Mask(err.Error(), secrets))
		}
	}
	return problem
}

// callHook runs one hook; a panic is that hook's error, so a history
// failure never fails or crashes a deployment whose change is live.
func callHook(ctx context.Context, f func(context.Context, Applied) error, a Applied) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("panic in history hook: %v", v)
		}
	}()
	return f(ctx, a)
}

// appliedReconcile runs the hooks for a recorded reconcile and returns the
// problem lines to put on the Result.
func (p *Pipeline) appliedReconcile(ctx context.Context, before, after *model.Model, revID string) []string {
	secrets := slices.Collect(maps.Values(live.KeySecrets(before)))
	secrets = append(secrets, slices.Collect(maps.Values(live.KeySecrets(after)))...)
	actor, via := ActorOf(ctx)
	if p.runApplied(ctx, Applied{Before: before, After: after, RevisionID: revID, Cause: CauseReconcile, Actor: actor, Via: via}, secrets) {
		return []string{HistoryProblem}
	}
	return nil
}
