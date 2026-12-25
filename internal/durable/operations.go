package durable

import (
	"context"
	"time"

	"github.com/oraclepython/mooring/internal/store"
)

// Operations saves what an operation writes through a Runner, so that it and
// DBOS's record of it commit in one transaction.
type Operations struct {
	Runner *Runner
	Store  *store.SQLite
}

// CommitOperation is Store.CommitOperation run as the durable operation op.ID.
// The draft change is announced after the commit only. It takes no notice of
// the context: like Do it answers once the operation is saved or has failed,
// or with ErrTooLate when the database stays locked.
func (o Operations) CommitOperation(_ context.Context, keyCut time.Time, expectHead string, rev store.Revision, ch *store.Change, op store.Operation) (store.Draft, error) {
	var out store.Draft
	err := o.Runner.Do(op.ID, func(ctx context.Context, tx store.SQLTx) (err error) {
		out, err = o.Store.CommitOperationIn(ctx, tx, keyCut, expectHead, rev, ch, op)
		return err
	})
	if err != nil {
		return store.Draft{}, err
	}
	if ch != nil {
		o.Store.AnnounceDraft()
	}
	return out, nil
}

// BeginDeployment is Store.DeploymentBegin run as the followed operation op.ID.
// It returns once that is saved and keeps Begin's promises, ErrTooLate
// included; it takes no notice of the context.
func (o Operations) BeginDeployment(_ context.Context, d store.Deployment, op store.Operation) error {
	return o.Runner.Begin(KindDeployment, op.ID, func(ctx context.Context, tx store.SQLTx) error {
		return o.Store.DeploymentBeginIn(ctx, tx, d, op)
	})
}
