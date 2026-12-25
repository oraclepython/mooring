package durable

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"runtime/debug"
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

// hostDNS is the workflow of Begin: it saves the operation id, waits for its
// outside work and saves the outcome. When ctx ends it stays open and the next
// start takes it up again.
func (r *Runner) hostDNS(ctx dbos.Context, id string) (saved bool, err error) {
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
	if err := r.ready(ctx); err != nil {
		return true, err
	}
	// The retries are inside the step: DBOS records only the end.
	waited := false
	if _, err := dbos.RunAsStep(ctx, func(c context.Context) (bool, error) {
		err := r.await(c, id)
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
			if err := r.await(ctx, id); err != nil {
				return true, err
			}
		}
	}
	return true, r.closeOperation(ctx, id)
}

// ready blocks until Follow may be called.
func (r *Runner) ready(ctx context.Context) error {
	select {
	case <-r.follow.Ready:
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

// await calls Follow.Wait until it succeeds or ctx ends.
func (r *Runner) await(ctx context.Context, id string) error {
	for {
		err := r.guard(func() error { return r.follow.Wait(ctx, id) })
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

// closeOperation saves the outcome of id in the step "close", a new one for
// each try.
func (r *Runner) closeOperation(ctx dbos.Context, id string) error {
	for {
		if err := r.ready(ctx); err != nil {
			return err
		}
		var ran bool
		var cause error
		closed, err := dbos.RunAsTransaction(ctx, r.source, func(c context.Context, tx dbos.Tx) (bool, error) {
			ran = true
			if cause = r.guard(func() error { return r.follow.Close(c, dbos.SQLTx(tx), id) }); cause != nil {
				return false, errCloseNotSaved
			}
			return true, nil
		}, dbos.WithStepName("close"))
		// closed is also true when a stop came right after the commit.
		if closed && ran {
			r.tellClosed(id)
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

func (r *Runner) tellClosed(id string) {
	if r.follow.Closed == nil {
		return
	}
	defer func() {
		// The panic's value may hold a secret: only the stack is logged.
		if recover() != nil {
			r.log.Error(closedPanicMsg, "id", id, "stack", string(debug.Stack()))
		}
	}()
	r.follow.Closed(id)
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
