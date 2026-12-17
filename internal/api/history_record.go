package api

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/history"
	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/store"
)

// backfillReason is the reason of every entry the start-up backfill writes.
const backfillReason = "recorded before the change history existed (backfill)"

// hostSnapshot is the stored snapshot of host id in m: the reservation
// body, masked.
func hostSnapshot(m *model.Model, id string) (json.RawMessage, error) {
	v, err := hostResource(id)(m)
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// secretsOf is the key secrets of the models (nil ones skipped).
func secretsOf(ms ...*model.Model) []string {
	var out []string
	for _, m := range ms {
		if m != nil {
			out = append(out, slices.Collect(maps.Values(live.KeySecrets(m)))...)
		}
	}
	return out
}

// computeEntries is the entries from before to after, ids not yet set.
func computeEntries(before, after *model.Model) ([]store.HistoryEntry, error) {
	return history.Compute(history.Input{Before: before, After: after, Snapshot: hostSnapshot, Secrets: secretsOf(before, after)})
}

// stamp gives each entry an id and sets the fields common to the batch.
func stamp(es []store.HistoryEntry, f func(*store.HistoryEntry)) error {
	for i := range es {
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		es[i].ID = id.String()
		es[i].By = "manual"
		f(&es[i])
	}
	return nil
}

// recordHistory is the pipeline's OnApplied hook: it computes the entries
// from a.Before to a.After and stores them in one transaction.
func (s *Server) recordHistory(ctx context.Context, a draft.Applied) error {
	es, err := computeEntries(a.Before, a.After)
	if err != nil {
		return err
	}
	if len(es) == 0 {
		return nil
	}
	now := time.Now().UTC()
	if err := stamp(es, func(e *store.HistoryEntry) {
		e.Time, e.DeploymentID, e.RevisionID, e.Cause, e.Actor, e.Via = now, a.DeploymentID, a.RevisionID, a.Cause, a.Actor, a.Via
		if a.Automatic {
			e.By = "automatic"
			if r, ok := a.Reasons[e.Entity]; ok {
				e.Reason = r
			}
		}
	}); err != nil {
		return err
	}
	return s.store.RecordHistory(ctx, es)
}

// step is one applied state on the backfill timeline.
type step struct {
	time         time.Time
	rank         int // tie order: import, reconcile, deployment
	revID        string
	deploymentID string
	cause        string // "" for an import baseline
}

// HistoryBackfill decides whether the history needs a backfill: it returns
// nil when there are entries. Otherwise it returns the function that records
// the deployments and reconciles that predate the change history, once; call
// this before serving, and run the function afterwards. The function skips
// every step at or after the moment of this decision (those are recorded by
// the hook). All entries are stored in one call, so a failure leaves the
// table empty and the next start retries.
func (s *Server) HistoryBackfill(ctx context.Context) (func(context.Context) error, error) {
	empty, err := s.store.HistoryEmpty(ctx)
	if err != nil || !empty {
		return nil, err
	}
	cutoff := time.Now()
	return func(ctx context.Context) error { return s.backfillBefore(ctx, cutoff) }, nil
}

func (s *Server) backfillBefore(ctx context.Context, cutoff time.Time) error {
	revs, err := s.store.Revisions(ctx)
	if err != nil {
		return err
	}
	deps, err := s.store.DeploymentList(ctx)
	if err != nil {
		return err
	}
	var steps []step
	imports := map[string]bool{}
	rollback := map[string]bool{}
	for _, r := range revs {
		switch r.Cause {
		case store.CauseImport:
			imports[r.ID] = true
			steps = append(steps, step{time: r.CreatedAt, rank: 0, revID: r.ID})
		case store.CauseReconcile:
			steps = append(steps, step{time: r.CreatedAt, rank: 1, revID: r.ID, cause: draft.CauseReconcile})
		case store.CauseRollback:
			rollback[r.ID] = true
		}
	}
	for _, d := range deps {
		if d.Status == store.DeploymentApplied {
			steps = append(steps, step{time: d.Finished, rank: 2, revID: d.RevisionID, deploymentID: d.ID, cause: draft.CauseDeploy})
		}
	}
	slices.SortStableFunc(steps, func(a, b step) int {
		if c := a.time.Compare(b.time); c != 0 {
			return c
		}
		if c := a.rank - b.rank; c != 0 {
			return c
		}
		return strings.Compare(cmp.Or(a.deploymentID, a.revID), cmp.Or(b.deploymentID, b.revID))
	})
	seen := map[string]bool{}
	for id := range imports {
		seen[id] = true
	}
	// Steps older than the retention window are walked only to classify the
	// later ones; the model is loaded for the last of them (the "previous" of
	// the first step in the window) and for the steps inside it.
	var windowStart time.Time
	if days := s.Mooring().HistoryDays; days > 0 {
		windowStart = cutoff.Add(-time.Duration(days) * 24 * time.Hour)
	}
	var all []store.HistoryEntry
	var prev *model.Model
	started := false
	lastOld := ""
	for _, st := range steps {
		if !st.time.Before(cutoff) {
			continue // recorded by the hook
		}
		if !started && st.cause != "" {
			continue // before the first import
		}
		started = true
		if st.rank == 2 && (seen[st.revID] || rollback[st.revID]) {
			st.cause = draft.CauseRestore
		}
		if st.rank == 2 {
			seen[st.revID] = true
		}
		if st.time.Before(windowStart) {
			lastOld = st.revID
			continue
		}
		if prev == nil && lastOld != "" {
			if prev, _, err = s.pipeline.Revision(ctx, lastOld); err != nil {
				return fmt.Errorf("history backfill: revision %s: %w", lastOld, err)
			}
		}
		m, _, err := s.pipeline.Revision(ctx, st.revID)
		if err != nil {
			return fmt.Errorf("history backfill: revision %s: %w", st.revID, err)
		}
		if prev != nil && st.cause != "" {
			es, err := computeEntries(prev, m)
			if err != nil {
				return err
			}
			if err := stamp(es, func(e *store.HistoryEntry) {
				e.Time, e.DeploymentID, e.RevisionID, e.Cause, e.Reason = st.time, st.deploymentID, st.revID, st.cause, backfillReason
			}); err != nil {
				return err
			}
			all = append(all, es...)
		}
		prev = m
	}
	if len(all) == 0 {
		return nil
	}
	return s.store.RecordHistory(ctx, all)
}
