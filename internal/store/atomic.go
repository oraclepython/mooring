package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"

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

// DeploymentBegin stores d, whose ID the caller made (a UUIDv7), and op, whose
// ID must be d.ID, in one transaction.
func (s *SQLite) DeploymentBegin(ctx context.Context, d Deployment, op Operation) error {
	return s.tx(ctx, func(tx *ent.Tx) error { return deploymentBeginTx(ctx, tx, d, op) })
}

// DeploymentBeginIn is DeploymentBegin in the caller's transaction, which it
// neither commits nor rolls back: on an error the caller must roll back.
func (s *SQLite) DeploymentBeginIn(ctx context.Context, tx SQLTx, d Deployment, op Operation) error {
	etx, err := joinTx(ctx, tx)
	if err != nil {
		return err
	}
	return deploymentBeginTx(ctx, etx, d, op)
}

func deploymentBeginTx(ctx context.Context, tx *ent.Tx, d Deployment, op Operation) error {
	// The version is the high half of the seventh byte.
	if u, err := uuid.Parse(d.ID); err != nil || u[6]>>4 != 7 {
		return fmt.Errorf("store: the deployment id %q is not a UUIDv7", d.ID)
	}
	if op.ID != d.ID {
		return fmt.Errorf("store: deployment %s cannot begin as operation %q", d.ID, op.ID)
	}
	if _, err := deploymentCreateTx(ctx, tx.Client(), d); err != nil {
		return err
	}
	return operationAddTx(ctx, tx, op)
}

// DeploymentEnd is everything the end of a deployment writes.
type DeploymentEnd struct {
	Row Deployment
	// At most one of these moves the draft. Adopt: ExpectHead becomes the base
	// (as Adopt). Rollback: Rollback becomes base and head (as Rollback).
	Adopt        bool
	Rollback     *Revision
	ExpectHead   string
	History      []HistoryEntry
	Notification *Notification
	// Operation updates the operation; nil leaves it. When its row is in none
	// of From, nothing at all is stored and the error is ErrOperationMoved.
	Operation *OperationUpdate
}

// ErrOperationMoved means an operation is not in a state the update expects.
var ErrOperationMoved = errors.New("store: the operation is no longer in that state")

// DeploymentFinish stores e in one transaction and returns the draft after it
// (also when it did not move) and the stored notification.
func (s *SQLite) DeploymentFinish(ctx context.Context, e DeploymentEnd) (Draft, *Notification, error) {
	if e.Adopt && e.Rollback != nil {
		return Draft{}, nil, errors.New("store: a deployment cannot both adopt and roll back")
	}
	var draft Draft
	var note *Notification
	err := s.tx(ctx, func(tx *ent.Tx) (err error) {
		if draft, err = deploymentDraftTx(ctx, tx, e); err != nil {
			return err
		}
		if err := deploymentUpdateTx(ctx, tx, e.Row); err != nil {
			return err
		}
		if err := recordHistoryTx(ctx, tx, e.History); err != nil {
			return err
		}
		if e.Notification != nil {
			n, err := notificationAddTx(ctx, tx, *e.Notification)
			if err != nil {
				return err
			}
			note = new(n)
		}
		if e.Operation == nil {
			return nil
		}
		done, err := operationUpdateTx(ctx, tx, *e.Operation)
		if err == nil && !done {
			err = ErrOperationMoved
		}
		return err
	})
	if err != nil {
		return Draft{}, nil, err
	}
	if e.Adopt || e.Rollback != nil {
		s.AnnounceDraft()
	}
	return draft, note, nil
}

// deploymentDraftTx moves the draft as e asks and returns it.
func deploymentDraftTx(ctx context.Context, tx *ent.Tx, e DeploymentEnd) (Draft, error) {
	switch {
	case e.Adopt:
		return adoptTx(ctx, tx, e.ExpectHead)
	case e.Rollback != nil:
		if _, err := rebaseTx(ctx, tx, e.ExpectHead, *e.Rollback, CauseRollback); err != nil {
			return Draft{}, err
		}
	}
	return readDraft(ctx, tx.Client())
}
