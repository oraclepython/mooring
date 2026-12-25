package store

import (
	"context"
	"slices"
	"time"

	"github.com/oraclepython/mooring/internal/store/ent"
)

// HostTransition is a host going stale or active again, with everything that records it.
type HostTransition struct {
	HostID       string
	Since        time.Time  // TrackedSince of a row that must be created; used only when StaleAt is set
	StaleAt      *time.Time // nil clears the mark
	History      []HistoryEntry
	Notification *Notification // nil: none
	DNSJobs      []DNSJob      // enqueued like DNSJobEnqueue (merged by kind and target)
}

// HostTransitionApply stores t in one transaction, all or nothing. It cancels
// a running dns-records operation of the host.
func (s *SQLite) HostTransitionApply(ctx context.Context, t HostTransition) (*Notification, error) {
	var out *Notification
	err := s.tx(ctx, func(tx *ent.Tx) (err error) {
		if err := cancelRunningTx(ctx, tx, t.HostID, time.Now()); err != nil {
			return err
		}
		out, _, err = hostTransitionTx(ctx, tx, t)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// hostTransitionTx stores t and returns its notification and the ids of the
// DNS jobs it enqueued or merged into.
func hostTransitionTx(ctx context.Context, tx *ent.Tx, t HostTransition) (*Notification, []string, error) {
	if t.StaleAt != nil {
		if _, err := hostEnsureTx(ctx, tx, t.HostID, t.Since); err != nil {
			return nil, nil, err
		}
	}
	if err := hostMarkTx(ctx, tx, t.HostID, t.StaleAt); err != nil {
		return nil, nil, err
	}
	if err := recordHistoryTx(ctx, tx, t.History); err != nil {
		return nil, nil, err
	}
	var out *Notification
	if t.Notification != nil {
		n, err := notificationAddTx(ctx, tx, *t.Notification)
		if err != nil {
			return nil, nil, err
		}
		out = new(n)
	}
	ids := []string{}
	for _, j := range t.DNSJobs {
		stored, err := dnsJobEnqueueTx(ctx, tx, j)
		if err != nil {
			return nil, nil, err
		}
		if !slices.Contains(ids, stored.ID) {
			ids = append(ids, stored.ID)
		}
	}
	return out, ids, nil
}

// LifecycleStagedFinish deletes the staged row and adds n in one transaction.
func (s *SQLite) LifecycleStagedFinish(ctx context.Context, n Notification) (Notification, error) {
	var out Notification
	err := s.tx(ctx, func(tx *ent.Tx) error {
		deleted, err := tx.LifecycleStaged.Delete().Exec(ctx)
		if err != nil {
			return err
		}
		if deleted == 0 {
			return ErrNotFound
		}
		out, err = notificationAddTx(ctx, tx, n)
		return err
	})
	if err != nil {
		return Notification{}, err
	}
	return out, nil
}

// AdoptDeployment is Adopt and DeploymentUpdate(d) in one transaction.
func (s *SQLite) AdoptDeployment(ctx context.Context, expectHead string, d Deployment) (Draft, error) {
	var out Draft
	err := s.draftTx(ctx, func(tx *ent.Tx) (err error) {
		if out, err = adoptTx(ctx, tx, expectHead); err != nil {
			return err
		}
		return deploymentUpdateTx(ctx, tx, d)
	})
	if err != nil {
		return Draft{}, err
	}
	return out, nil
}

// RollbackDeployment is Rollback and DeploymentUpdate(d) in one transaction.
func (s *SQLite) RollbackDeployment(ctx context.Context, expectHead string, rev Revision, d Deployment) (Revision, error) {
	var out Revision
	err := s.draftTx(ctx, func(tx *ent.Tx) (err error) {
		if out, err = rebaseTx(ctx, tx, expectHead, rev, CauseRollback); err != nil {
			return err
		}
		return deploymentUpdateTx(ctx, tx, d)
	})
	if err != nil {
		return Revision{}, err
	}
	return out, nil
}
