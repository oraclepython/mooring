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
	"github.com/oraclepython/mooring/internal/deploy"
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

// recordHistory is the pipeline's OnApplied hook: it stores the entries from
// a.Before to a.After in one transaction.
func (s *Server) recordHistory(ctx context.Context, a draft.Applied) error {
	es, err := s.historyEntries(a)
	if err != nil || len(es) == 0 {
		return err
	}
	return s.store.RecordHistory(ctx, es)
}

// historyEntries are the entries from a.Before to a.After (the pipeline's
// Entries).
func (s *Server) historyEntries(a draft.Applied) ([]store.HistoryEntry, error) {
	es, err := computeEntries(a.Before, a.After)
	if err != nil || len(es) == 0 {
		return nil, err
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
		return nil, err
	}
	return es, nil
}

// historyHook is the OnApplied hook: recordHistory, plus a hook-failed gap
// when it fails or panics (leg 21, B-150). The error is still returned, so
// the deployment keeps its problem line.
func (s *Server) historyHook(ctx context.Context, a draft.Applied) (err error) {
	if a.HistoryStored {
		return nil
	}
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("panic in history hook: %v", v)
		}
		if err != nil {
			s.addHistoryGap(context.WithoutCancel(ctx), store.HistoryGap{Kind: store.HistoryGapHookFailed,
				DeploymentID: a.DeploymentID, RevisionID: a.RevisionID,
				Detail: deploy.Mask(err.Error(), secretsOf(a.Before, a.After))})
		}
	}()
	return s.recordHistory(ctx, a)
}

// addHistoryGap stores g; a failure is logged, never returned.
func (s *Server) addHistoryGap(ctx context.Context, g store.HistoryGap) {
	out, err := s.store.HistoryGapAdd(ctx, g)
	if err != nil {
		s.log.Error("change history gap not recorded", "kind", g.Kind, "err_type", errType(err))
		return
	}
	s.log.Warn("change history gap recorded", "kind", out.Kind, "deployment", out.DeploymentID, "revision", out.RevisionID)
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
// table empty and the next start retries. A failure (not by ctx) is
// recorded as a backfill-failed history gap.
func (s *Server) HistoryBackfill(ctx context.Context) (func(context.Context) error, error) {
	empty, err := s.store.HistoryEmpty(ctx)
	if err != nil || !empty {
		return nil, err
	}
	cutoff := time.Now()
	s.historyBackfilling.Store(true)
	return func(ctx context.Context) error {
		defer s.historyBackfilling.Store(false)
		err := s.backfillBefore(ctx, cutoff)
		if err != nil && ctx.Err() == nil {
			s.addHistoryGap(context.WithoutCancel(ctx), store.HistoryGap{Kind: store.HistoryGapBackfillFailed,
				Detail: deploy.Mask(err.Error(), s.KnownSecrets())})
		}
		return err
	}, nil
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
		windowStart = cutoff.AddDate(0, 0, -days)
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

// HistoryCheckUnrecorded records a not-recorded gap for each applied
// deployment that finished, and each reconcile revision created, after the
// newest history entry and has no entry and no gap of its own: Mooring
// stopped between the change becoming applied and its history hook (leg 21,
// B-150). It does nothing while the history is empty (the backfill covers
// that). Call it before serving.
func (s *Server) HistoryCheckUnrecorded(ctx context.Context) error {
	rows, err := s.store.ListHistory(ctx, store.HistoryQuery{Limit: 1})
	if err != nil {
		return fmt.Errorf("history check: %w", err)
	}
	if len(rows) == 0 {
		return nil
	}
	newest := rows[0].Time
	deps, err := s.store.DeploymentList(ctx)
	if err != nil {
		return fmt.Errorf("history check: %w", err)
	}
	for _, d := range deps {
		if d.Status != store.DeploymentApplied || !d.Finished.After(newest) {
			continue
		}
		// An open one is still to be recorded.
		_, _, open, err := s.deploymentOp(ctx, d.ID)
		if err != nil {
			return fmt.Errorf("history check: %w", err)
		}
		if open {
			continue
		}
		if err := s.checkUnrecorded(ctx, d.ID, "", store.HistoryQuery{DeploymentID: d.ID}, store.HistoryGap{
			Kind: store.HistoryGapNotRecorded, DeploymentID: d.ID, RevisionID: d.RevisionID,
			Detail: "applied after the newest history entry, with no entries of its own: its changes may not have been recorded"}); err != nil {
			return err
		}
	}
	revs, err := s.store.Revisions(ctx)
	if err != nil {
		return fmt.Errorf("history check: %w", err)
	}
	for _, r := range revs {
		if r.Cause != store.CauseReconcile || !r.CreatedAt.After(newest) {
			continue
		}
		if err := s.checkUnrecorded(ctx, "", r.ID, store.HistoryQuery{RevisionID: r.ID}, store.HistoryGap{
			Kind: store.HistoryGapNotRecorded, RevisionID: r.ID,
			Detail: "reconciled after the newest history entry, with no entries of its own: its changes may not have been recorded"}); err != nil {
			return err
		}
	}
	return nil
}

// checkUnrecorded adds g when q matches no entry and no gap names the change.
func (s *Server) checkUnrecorded(ctx context.Context, depID, revID string, q store.HistoryQuery, g store.HistoryGap) error {
	n, err := s.store.HistoryCount(ctx, q)
	if err != nil {
		return fmt.Errorf("history check: %w", err)
	}
	if n > 0 {
		return nil
	}
	ex, err := s.store.HistoryGapExists(ctx, depID, revID)
	if err != nil {
		return fmt.Errorf("history check: %w", err)
	}
	if !ex {
		s.addHistoryGap(ctx, g)
	}
	return nil
}
