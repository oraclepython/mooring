package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/lifecycle"
	"github.com/oraclepython/mooring/internal/store"
)

// lifecycleDelete is the deletion step at the end of an engine pass
// (ruling 15e-8): tracked hosts past the delete age leave the model in one
// draft change that is deployed as "mooring" with cause lifecycle. It
// holds behind a mass-deletion guard and waits for an open draft; every
// refusal is a notification, at most one a day per kind. It reports true when
// the next pass should come soon: a deployed deletion is still to be announced.
func (s *Server) lifecycleDelete(ctx context.Context, rows []LifecycleRow) (retry bool) {
	if s.store == nil || s.pipeline == nil {
		return
	}
	// A staged change that is already deployed is reported whatever the
	// settings say now.
	st, staged, err := s.store.LifecycleStagedGet(ctx)
	if err != nil {
		s.log.Error("lifecycle delete: staged row unreadable", "err_type", errType(err))
		return
	}
	if staged {
		depID, deployed, err := s.stagedDeployed(ctx, st)
		if err != nil {
			s.log.Error("lifecycle delete: deployment of the staged change unreadable", "err_type", errType(err))
			return
		}
		if deployed {
			s.log.Info("lifecycle delete: staged change already deployed")
			return s.finishStaged(ctx, st, depID)
		}
	}
	set, err := s.store.LifecycleSettingsGet(ctx)
	if err != nil {
		s.log.Error("lifecycle delete: settings unreadable", "err_type", errType(err))
		return
	}
	if !set.DeleteEnabled {
		if err := s.store.LifecycleStagedClear(ctx); err != nil {
			s.log.Error("lifecycle delete: staged row not cleared", "err_type", errType(err))
		}
		return
	}
	if s.ackLost.Load() {
		s.notifyDaily(ctx, s.clock(), "lifecycle-delete-held", "error",
			"automatic deletion held: a DHCPACK was lost; restart Mooring to resume deletion", "", nil)
		return
	}
	if staged {
		d, err := s.store.Draft(ctx)
		if err != nil {
			s.log.Error("lifecycle delete: draft unreadable", "err_type", errType(err))
			return
		}
		if d.HeadID == d.BaseID {
			// a deployment may have landed since the check above
			depID, deployed, err := s.stagedDeployed(ctx, st)
			if err != nil {
				s.log.Error("lifecycle delete: deployment of the staged change unreadable", "err_type", errType(err))
				return
			}
			if deployed {
				s.log.Info("lifecycle delete: staged change already deployed")
				return s.finishStaged(ctx, st, depID)
			}
			s.log.Info("lifecycle delete: staged change is no longer in the draft")
			s.clearStaged(ctx)
			return
		}
		if draft.ETag(d.HeadID) == st.ETag {
			if id, ok := stagedStillDue(st, rows); !ok {
				s.log.Info("lifecycle delete: staged host no longer due, draft reset", "id", id)
				s.resetStaged(ctx, st)
				return
			}
			dep, err := s.deployer()
			if err != nil {
				if ctx.Err() != nil {
					s.log.Info("lifecycle delete interrupted by shutdown")
					return
				}
				s.clearStaged(ctx)
				s.lifecycleDeleteFailed(ctx, s.clock(), st.IDs, st.Names, err, nil)
				return
			}
			return s.lifecycleDeploy(ctx, dep, st)
		}
		// The draft changed: the normal logic decides. The row is kept while
		// the staged change is still under the head, to be announced when the
		// draft is deployed.
		kept, err := s.hasAncestor(ctx, d.HeadID, strings.Trim(st.ETag, `"`))
		if err != nil {
			s.log.Error("lifecycle delete: revisions unreadable", "err_type", errType(err))
			return
		}
		if !kept {
			if err := s.store.LifecycleStagedClear(ctx); err != nil {
				s.log.Error("lifecycle delete: staged row not cleared", "err_type", errType(err))
				return
			}
		}
	}
	var ids, names []string
	reasons := map[string]string{}
	tracked := 0
	for _, r := range rows {
		h, st := r.Host, r.Status
		if h.Tracked {
			tracked++
		}
		if !h.Tracked || !st.DeleteEligible {
			continue
		}
		ids, names = append(ids, h.ID), append(names, h.Name)
		reasons[h.ID] = lifecycle.Reason(h, int(st.Age/(24*time.Hour)))
	}
	n := len(ids)
	if n == 0 {
		return
	}
	now := s.clock()
	if n > tracked/2 && n > 3 {
		s.log.Warn("lifecycle delete held by the mass-deletion guard", "count", n, "tracked", tracked)
		s.notifyDaily(ctx, now, "lifecycle-delete-held", "error",
			fmt.Sprintf("%d of %d tracked reservations are due for deletion at once: held, check the clock and last-seen data", n, tracked),
			idsKey(ids), map[string]any{"ids": ids, "names": names})
		return
	}
	d, err := s.store.Draft(ctx)
	if err != nil {
		s.log.Error("lifecycle delete: draft unreadable", "err_type", errType(err))
		return
	}
	if d.HeadID != d.BaseID {
		pids, pnames := []string{}, []string{}
		hm, _, err := s.pipeline.Revision(ctx, d.HeadID)
		if err != nil {
			s.log.Error("lifecycle delete: draft model unreadable", "err_type", errType(err))
		} else {
			for i, id := range ids {
				if _, err := findHostByID(hm, id); isNotFound(err) {
					pids, pnames = append(pids, id), append(pnames, names[i])
				}
			}
		}
		title := fmt.Sprintf("%d reservation(s) are due for deletion, waiting for the open draft to be deployed or reset", n)
		if len(pids) > 0 {
			title += fmt.Sprintf("; %d already deleted in the open draft and will ship with its deploy", len(pids))
		}
		s.notifyDaily(ctx, now, "lifecycle-delete-waiting", "warning", title, idsKey(ids)+"|"+idsKey(pids),
			map[string]any{"ids": ids, "names": names, "pending_ids": pids, "pending_names": pnames})
		return
	}
	dep, err := s.deployer()
	if err != nil {
		if ctx.Err() != nil {
			s.log.Info("lifecycle delete interrupted by shutdown")
			return
		}
		s.lifecycleDeleteFailed(ctx, now, ids, names, err, nil)
		return
	}
	days := int(set.DeleteAfterDays)
	ctx = draft.WithAutomatic(draft.WithActor(ctx, "mooring", "lifecycle"), draft.CauseLifecycle, reasons)
	remove := s.lcRemove
	if remove == nil {
		remove = func(m *model.Model, id string) error {
			h, err := findHostByID(m, id)
			if err != nil {
				return err
			}
			h.remove()
			return nil
		}
	}
	etag := draft.ETag(d.HeadID)
	var skipped map[string]bool
	var row store.LifecycleStaged // the staged deletion as last committed
	batch := new(store.LifecycleStaged)
	desc := draft.ChangeDesc{Method: "DELETE", Path: "/v1/reservations",
		Summary: fmt.Sprintf("lifecycle: delete %d reservation(s) not seen for %d days", n, days), Staged: batch}
	res, err := s.pipeline.Apply(ctx, etag, desc, func(m *model.Model) error {
		skipped = map[string]bool{}
		for _, id := range ids {
			if err := remove(m, id); err != nil {
				if isNotFound(err) {
					skipped[id] = true
					continue
				}
				return err
			}
		}
		var sids, snames []string
		for i, id := range ids {
			if !skipped[id] {
				sids, snames = append(sids, id), append(snames, names[i])
			}
		}
		*batch = s.stagedRow(sids, snames, reasons, days)
		return nil
	})
	var failed []map[string]string
	switch {
	case err == nil:
		ids, names = dropSkipped(s, ids, names, skipped)
		row = *batch
	case errors.Is(err, draft.ErrDeploymentRunning):
		return // a deployment is running: the next pass retries
	case errors.Is(err, draft.ErrPrecondition):
		s.draftChanged(ctx)
		return
	case ctx.Err() != nil:
		s.log.Info("lifecycle delete interrupted by shutdown")
		return
	default:
		// one host refused: apply the hosts one by one
		var okIDs, okNames []string
		for i, id := range ids {
			next := new(store.LifecycleStaged)
			one := draft.ChangeDesc{Method: desc.Method, Path: desc.Path,
				Summary: fmt.Sprintf("lifecycle: delete reservation %s not seen for %d days", names[i], days), Staged: next}
			skip := false
			r1, err := s.pipeline.Apply(ctx, etag, one, func(m *model.Model) error {
				skip = false
				if err := remove(m, id); err != nil {
					if isNotFound(err) {
						skip = true
						return nil
					}
					return err
				}
				*next = s.stagedRow(append(slices.Clone(okIDs), id), append(slices.Clone(okNames), names[i]), reasons, days)
				return nil
			})
			switch {
			case err == nil:
				if skip {
					s.log.Info("lifecycle delete: already removed", "id", id)
					continue
				}
				etag, res, row = r1.ETag, r1, *next
				okIDs, okNames = append(okIDs, id), append(okNames, names[i])
				continue
			case errors.Is(err, draft.ErrDeploymentRunning):
				s.reportFailed(ctx, now, failed, true)
				return
			case errors.Is(err, draft.ErrPrecondition):
				s.draftChanged(ctx)
				s.reportFailed(ctx, now, failed, true)
				return
			case ctx.Err() != nil:
				s.log.Info("lifecycle delete interrupted by shutdown")
				s.reportFailed(ctx, now, failed, false)
				return
			}
			failed = append(failed, map[string]string{"id": id, "name": names[i], "error": helperproto.Mask(err.Error())})
		}
		ids, names = okIDs, okNames
		res.NoChange = len(okIDs) == 0
	}
	s.reportFailed(ctx, now, failed, true)
	if res.NoChange || len(ids) == 0 {
		return
	}
	row.ETag = res.ETag
	if ctx.Err() != nil {
		s.log.Info("lifecycle delete interrupted by shutdown")
		return
	}
	if s.afterApply != nil {
		s.afterApply()
	}
	return s.lifecycleDeploy(ctx, dep, row)
}

// reportFailed logs the hosts whose deletion was refused and, when notify is
// set, raises the daily notification.
func (s *Server) reportFailed(ctx context.Context, now time.Time, failed []map[string]string, notify bool) {
	if len(failed) == 0 {
		return
	}
	var fids, fnames []string
	for _, f := range failed {
		fids, fnames = append(fids, f["id"]), append(fnames, f["name"])
	}
	s.log.Warn("lifecycle delete failed", "count", len(failed))
	if !notify {
		return
	}
	s.notifyDaily(ctx, now, "lifecycle-delete-failed", "error",
		fmt.Sprintf("automatic deletion of %d reservation(s) failed: %s", len(failed), failed[0]["error"]),
		idsKey(fids), map[string]any{"ids": fids, "names": fnames, "failed": failed})
}

// stagedRow is the staged deletion of ids, to be stored with the draft change
// (which sets its ETag); reasons are cut to the ids.
func (s *Server) stagedRow(ids, names []string, reasons map[string]string, days int) store.LifecycleStaged {
	rs := make(map[string]string, len(ids))
	for _, id := range ids {
		rs[id] = reasons[id]
	}
	return store.LifecycleStaged{IDs: ids, Names: names, Reasons: rs, Days: days, StagedAt: s.clock()}
}

// hasAncestor reports whether rev is the revision from or an ancestor of it. A
// chain that loops or misses a parent has no further ancestors.
func (s *Server) hasAncestor(ctx context.Context, from, rev string) (bool, error) {
	revs, err := s.store.Revisions(ctx)
	if err != nil {
		return false, err
	}
	parents := make(map[string]string, len(revs))
	for _, r := range revs {
		parents[r.ID] = r.ParentID
	}
	seen := map[string]bool{}
	for id := from; id != "" && !seen[id]; id = parents[id] {
		if id == rev {
			return true, nil
		}
		seen[id] = true
	}
	return false, nil
}

// stagedDeployed reports whether the staged revision is the draft's base or an
// ancestor of it, and the id of the applied deployment of that revision ("" when
// there is none).
func (s *Server) stagedDeployed(ctx context.Context, st store.LifecycleStaged) (string, bool, error) {
	d, err := s.store.Draft(ctx)
	if err != nil {
		return "", false, err
	}
	rev := strings.Trim(st.ETag, `"`)
	deployed, err := s.hasAncestor(ctx, d.BaseID, rev)
	if err != nil || !deployed {
		return "", false, err
	}
	deps, err := s.store.DeploymentList(ctx)
	if err != nil {
		return "", false, err
	}
	for _, dep := range deps {
		if dep.RevisionID == rev && dep.Status == store.DeploymentApplied {
			return dep.ID, true, nil
		}
	}
	return "", true, nil
}

// finishStaged reports a deployed staged deletion: the row goes and its
// notification is stored in one transaction. It reports true when that could
// not be stored and is still to be done.
func (s *Server) finishStaged(ctx context.Context, st store.LifecycleStaged, deploymentID string) bool {
	s.recomputeLeaseSubnets(ctx)
	detail := map[string]any{"ids": st.IDs, "names": st.Names}
	if deploymentID != "" {
		detail["deployment"] = deploymentID
	}
	n, err := s.store.LifecycleStagedFinish(ctx, s.newNotification("lifecycle-deleted", "info",
		fmt.Sprintf("deleted %d reservation(s) not seen for %d days: %s", len(st.IDs), st.Days, strings.Join(st.Names, ", ")), "", detail))
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.log.Info("lifecycle delete: staged row already finished")
	case err != nil:
		s.log.Error("lifecycle delete: result not stored, retried at the next pass", "err_type", errType(err))
		return true
	default:
		s.publishNotification(n)
	}
	return false
}

// stagedStillDue reports whether every staged host is still tracked and
// delete-eligible in this pass; else the first that is not.
func stagedStillDue(st store.LifecycleStaged, rows []LifecycleRow) (string, bool) {
	due := map[string]bool{}
	for _, r := range rows {
		if r.Host.Tracked && r.Status.DeleteEligible {
			due[r.Host.ID] = true
		}
	}
	for _, id := range st.IDs {
		if !due[id] {
			return id, false
		}
	}
	return "", true
}

// resetStaged drops the staged change from the draft (the head is our own
// change only: staging starts from an empty draft) and forgets the row.
func (s *Server) resetStaged(ctx context.Context, st store.LifecycleStaged) {
	_, err := s.pipeline.Reset(draft.WithActor(ctx, "mooring", "lifecycle"), st.ETag)
	switch {
	case err == nil:
		s.clearStaged(ctx)
	case errors.Is(err, draft.ErrDeploymentRunning):
	case errors.Is(err, draft.ErrPrecondition):
		s.draftChanged(ctx)
	case ctx.Err() != nil:
		s.log.Info("lifecycle delete interrupted by shutdown")
	default:
		s.log.Error("lifecycle delete: draft reset failed", "err_type", errType(err))
		s.clearStaged(ctx)
		s.lifecycleDeleteFailed(ctx, s.clock(), st.IDs, st.Names, err, nil)
	}
}

// draftChanged handles a lost ETag race: forget the staged row and let the
// next pass decide.
func (s *Server) draftChanged(ctx context.Context) {
	s.log.Info("lifecycle delete: draft changed, retrying")
	s.clearStaged(ctx)
	s.kick()
}

func (s *Server) clearStaged(ctx context.Context) {
	if err := s.store.LifecycleStagedClear(ctx); err != nil {
		s.log.Error("lifecycle delete: staged row not cleared", "err_type", errType(err))
	}
}

// dropSkipped removes the skipped ids (already gone from the model) from ids
// and names.
func dropSkipped(s *Server, ids, names []string, skipped map[string]bool) ([]string, []string) {
	if len(skipped) == 0 {
		return ids, names
	}
	var oi, on []string
	for i, id := range ids {
		if skipped[id] {
			s.log.Info("lifecycle delete: already removed", "id", id)
			continue
		}
		oi, on = append(oi, id), append(on, names[i])
	}
	return oi, on
}

// lifecycleDeploy deploys the staged deletion as "mooring"/lifecycle. It
// reports true as lifecycleDelete does.
func (s *Server) lifecycleDeploy(ctx context.Context, dep *deploy.Deployer, st store.LifecycleStaged) (retry bool) {
	ctx = draft.WithAutomatic(draft.WithActor(ctx, "mooring", "lifecycle"), draft.CauseLifecycle, st.Reasons)
	defer s.publishDhcpd()
	row, err := s.pipeline.Deploy(ctx, st.ETag, dep)
	if errors.Is(err, draft.ErrDeploymentRunning) {
		return // stays remembered: the next pass retries
	}
	if errors.Is(err, draft.ErrPrecondition) {
		s.draftChanged(ctx)
		return
	}
	if err != nil && ctx.Err() != nil {
		s.log.Info("lifecycle delete interrupted by shutdown")
		return
	}
	if errors.Is(err, draft.ErrEmptyDraft) {
		// someone else deployed the draft: the next pass sees what they shipped
		s.log.Info("lifecycle delete: draft already empty, decided at the next pass")
		return true
	}
	if err != nil && row.Status == store.DeploymentApplied {
		// e.g. the history line was not stored; an unmoved base is a failure
		_, deployed, derr := s.stagedDeployed(ctx, st)
		if derr != nil {
			s.log.Error("lifecycle delete: deployment of the staged change unreadable", "err_type", errType(derr))
			return true
		}
		if deployed {
			s.log.Warn("lifecycle delete: deployed, with an error", "err_type", errType(err))
			return s.finishStaged(ctx, st, row.ID)
		}
	}
	if err != nil {
		s.clearStaged(ctx)
		s.lifecycleDeleteFailed(ctx, s.clock(), st.IDs, st.Names, err, row.Problems)
		return
	}
	return s.finishStaged(ctx, st, row.ID)
}

// lifecycleDeleteFailed logs and notifies a refused or failed deletion; the
// text is masked as the deployment's problems are. A staged change stays in
// the draft.
func (s *Server) lifecycleDeleteFailed(ctx context.Context, now time.Time, ids, names []string, err error, problems []string) {
	msg := helperproto.Mask(err.Error())
	var ps []string
	for _, p := range problems {
		ps = append(ps, helperproto.Mask(p))
	}
	s.log.Warn("lifecycle delete failed", "count", len(ids), "err", msg)
	s.notifyDaily(ctx, now, "lifecycle-delete-failed", "error",
		fmt.Sprintf("automatic deletion of %d reservation(s) failed: %s", len(ids), msg),
		idsKey(ids), map[string]any{"ids": ids, "names": names, "problems": ps})
}

// notifyDaily adds a notification unless the latest of the type is from the
// last 24 hours and has the same key; the key is stored in the detail as "key".
func (s *Server) notifyDaily(ctx context.Context, now time.Time, typ, severity, title, key string, detail map[string]any) {
	last, ok, err := s.store.NotificationLatest(ctx, typ)
	if err != nil {
		s.log.Error("notification state unreadable", "type", typ, "err_type", errType(err))
		return
	}
	var lk struct {
		Key string `json:"key"`
	}
	if ok {
		_ = json.Unmarshal(last.Detail, &lk)
	}
	if ok && now.Sub(last.Time) < 24*time.Hour && lk.Key == key {
		return
	}
	if key != "" {
		if detail == nil {
			detail = map[string]any{}
		}
		detail["key"] = key
	}
	if detail == nil {
		s.Notify(ctx, typ, severity, title, "", nil)
		return
	}
	s.Notify(ctx, typ, severity, title, "", detail)
}

// idsKey is the sorted, comma-joined id list used as a notification key.
func idsKey(ids []string) string {
	c := slices.Clone(ids)
	slices.Sort(c)
	return strings.Join(c, ",")
}
