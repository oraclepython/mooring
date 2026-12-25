package durable

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"

	"github.com/oraclepython/mooring/internal/store"
)

const (
	waitFailedMsg       = "waiting for the operation's outside work failed; it is tried again"
	waitStepFailedMsg   = "DBOS could not run or record the waiting step; the operation is closed all the same"
	closeFailedRetryMsg = "the operation's outcome could not be saved; it is tried again"
	closedPanicMsg      = "telling of the operation's end panicked"
)

// hostDNS, changeSet and deployment are the workflows of their kinds.
func (r *Runner) hostDNS(ctx dbos.Context, id string) (bool, error) {
	return r.followed(ctx, r.follow[KindHostDNS], id)
}

func (r *Runner) changeSet(ctx dbos.Context, id string) (bool, error) {
	return r.followed(ctx, r.follow[KindChangeSet], id)
}

func (r *Runner) deployment(ctx dbos.Context, id string) (bool, error) {
	return r.followed(ctx, r.follow[KindDeployment], id)
}

// operationID is the operation of the workflow id, which Again gave a suffix.
func operationID(id string) string {
	op, _, _ := strings.Cut(id, ".")
	return op
}

// followed is the workflow of Begin and Again: it saves, waits for the
// operation's outside work and saves the outcome. id is the workflow's. When ctx
// ends it stays open and the next start takes it up again.
func (r *Runner) followed(ctx dbos.Context, f Follow, id string) (saved bool, err error) {
	defer func() {
		// DBOS records no outcome of a workflow that returns this.
		if ctx.Err() != nil {
			err = ctx.Err()
		}
	}()
	saved, err = r.saveStep(ctx, id, func(context.Context, store.SQLTx, string) (bool, error) {
		r.log.Debug("operation was not saved before its process stopped; nothing to follow", "id", id)
		return false, nil
	})
	if err != nil || !saved {
		return saved, err
	}
	if err := ready(ctx, f); err != nil {
		return true, err
	}
	// The retries are inside the step: DBOS records only the end.
	waited := false
	if _, err := dbos.RunAsStep(ctx, func(c context.Context) (bool, error) {
		err := r.await(c, f, id)
		waited = err == nil
		return true, err
	}, dbos.WithStepName("wait")); err != nil {
		if ctx.Err() != nil {
			return true, err
		}
		// The step is lost but its number is used, so close follows at the same
		// one in a replay too. Never start a second "wait" step: it would take
		// close's number.
		r.failed(waitStepFailedMsg, id, err)
		if !waited {
			if err := r.await(ctx, f, id); err != nil {
				return true, err
			}
		}
	}
	return true, r.closeOperation(ctx, f, id)
}

// ready blocks until f may be called.
func ready(ctx context.Context, f Follow) error {
	select {
	case <-f.Ready:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// pause blocks for retryWait.
func (r *Runner) pause(ctx context.Context) error {
	select {
	case <-time.After(r.retryWait):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// await calls f.Wait until it succeeds or ctx ends.
func (r *Runner) await(ctx context.Context, f Follow, id string) error {
	for {
		err := r.guard(func() error { return f.Wait(ctx, operationID(id)) })
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.failed(waitFailedMsg, id, err)
		if err := r.pause(ctx); err != nil {
			return err
		}
	}
}

// closeOperation saves the outcome of the workflow id in the step "close", a new
// one for each try.
func (r *Runner) closeOperation(ctx dbos.Context, f Follow, id string) error {
	for {
		if err := ready(ctx, f); err != nil {
			return err
		}
		var ran bool
		var cause error
		closed, err := dbos.RunAsTransaction(ctx, r.source, func(c context.Context, tx dbos.Tx) (bool, error) {
			ran = true
			if cause = r.guard(func() error { return f.Close(c, dbos.SQLTx(tx), operationID(id)) }); cause != nil {
				return false, errCloseNotSaved
			}
			return true, nil
		}, dbos.WithStepName("close"))
		// closed is also true when a stop came right after the commit.
		if closed && ran {
			r.tellClosed(f, id)
		}
		if err == nil || closed {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// A refusal DBOS replays was logged and waited for by an earlier process.
		if _, refused := errors.AsType[notSaved](err); refused && !ran {
			continue
		}
		r.failed(closeFailedRetryMsg, id, cmp.Or(cause, err))
		if err := r.pause(ctx); err != nil {
			return err
		}
	}
}

func (r *Runner) tellClosed(f Follow, id string) {
	if f.Closed == nil {
		return
	}
	defer func() {
		// The panic's value may hold a secret: only the stack is logged.
		if recover() != nil {
			r.log.Error(closedPanicMsg, "id", id, "stack", string(debug.Stack()))
		}
	}()
	f.Closed(operationID(id))
}

// panicked is the error of a Wait or Close that panicked. It holds the stack
// only: the panic's value may hold a secret.
type panicked struct{ stack string }

func (panicked) Error() string { return "panicked" }

func (r *Runner) guard(f func() error) (err error) {
	defer func() {
		if recover() != nil {
			err = panicked{string(debug.Stack())}
		}
	}()
	return f()
}

// failed logs err's type, never its text, which may hold a secret.
func (r *Runner) failed(msg, id string, err error) {
	attrs := []any{"id", id, "type", fmt.Sprintf("%T", err)}
	if p, ok := errors.AsType[panicked](err); ok {
		attrs = append(attrs, "stack", p.stack)
	}
	r.log.Error(msg, attrs...)
}
