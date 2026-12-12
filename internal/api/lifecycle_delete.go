package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/lifecycle"
)

// lifecycleDelete is the deletion step at the end of an engine pass
// (ruling 15e-8): tracked hosts past the delete age leave the model in one
// draft change that is deployed as "mooring" with cause lifecycle. It
// holds behind a mass-deletion guard and waits for an open draft; every
// refusal is a notification, at most one a day per kind.
func (s *Server) lifecycleDelete(ctx context.Context, sts []lifecycle.Status, hosts []lifecycle.Host) {
	if s.store == nil || s.pipeline == nil {
		return
	}
	set, err := s.store.LifecycleSettingsGet(ctx)
	if err != nil {
		s.log.Error("lifecycle delete: settings unreadable", "err_type", errType(err))
		return
	}
	if !set.DeleteEnabled {
		s.lcStaged = nil
		return
	}
	if st := s.lcStaged; st != nil {
		d, err := s.store.Draft(ctx)
		if err != nil {
			s.log.Error("lifecycle delete: draft unreadable", "err_type", errType(err))
			return
		}
		if draft.ETag(d.HeadID) == st.etag {
			dep, err := s.deployer()
			if err != nil {
				s.lcStaged = nil
				s.lifecycleDeleteFailed(ctx, s.clock(), st.ids, st.names, err, nil)
				return
			}
			s.lifecycleDeploy(ctx, dep, st)
			return
		}
		s.lcStaged = nil // the draft changed: the normal logic decides
	}
	var ids, names []string
	reasons := map[string]string{}
	tracked := 0
	for i, h := range hosts {
		if h.Tracked {
			tracked++
		}
		if i >= len(sts) || !h.Tracked || !sts[i].DeleteEligible {
			continue
		}
		ids, names = append(ids, h.ID), append(names, h.Name)
		reasons[h.ID] = lifecycle.Reason(h, int(sts[i].Age/(24*time.Hour)))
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
			map[string]any{"ids": ids, "names": names})
		return
	}
	d, err := s.store.Draft(ctx)
	if err != nil {
		s.log.Error("lifecycle delete: draft unreadable", "err_type", errType(err))
		return
	}
	if d.HeadID != d.BaseID {
		s.notifyDaily(ctx, now, "lifecycle-delete-waiting", "warning",
			fmt.Sprintf("%d reservation(s) are due for deletion, waiting for the open draft to be deployed or reset", n),
			map[string]any{"ids": ids, "names": names})
		return
	}
	dep, err := s.deployer()
	if err != nil {
		s.lifecycleDeleteFailed(ctx, now, ids, names, err, nil)
		return
	}
	days := int(set.DeleteAfterDays)
	ctx = draft.WithAutomatic(draft.WithActor(ctx, "mooring", "lifecycle"), draft.CauseLifecycle, reasons)
	desc := draft.ChangeDesc{Method: "DELETE", Path: "/v1/reservations",
		Summary: fmt.Sprintf("lifecycle: delete %d reservation(s) not seen for %d days", n, days)}
	res, err := s.pipeline.Apply(ctx, draft.ETag(d.HeadID), desc, func(m *model.Model) error {
		for _, id := range ids {
			h, err := findHostByID(m, id)
			if err != nil {
				return err
			}
			h.remove()
		}
		return nil
	})
	if errors.Is(err, draft.ErrDeploymentRunning) {
		return // a deployment is running: the next pass retries
	}
	if err != nil {
		s.lifecycleDeleteFailed(ctx, now, ids, names, err, nil)
		return
	}
	if res.NoChange {
		return
	}
	s.lcStaged = &stagedDelete{etag: res.ETag, ids: ids, names: names, reasons: reasons, days: days}
	if s.afterApply != nil {
		s.afterApply()
	}
	s.lifecycleDeploy(ctx, dep, s.lcStaged)
}

// stagedDelete is a deletion staged in the draft whose deployment has not
// run yet (a deployment was running): the next pass deploys it again.
type stagedDelete struct {
	etag       string
	ids, names []string
	reasons    map[string]string
	days       int
}

// lifecycleDeploy deploys the staged deletion as "mooring"/lifecycle.
func (s *Server) lifecycleDeploy(ctx context.Context, dep *deploy.Deployer, st *stagedDelete) {
	ctx = draft.WithAutomatic(draft.WithActor(ctx, "mooring", "lifecycle"), draft.CauseLifecycle, st.reasons)
	defer s.publishDhcpd()
	row, err := s.pipeline.Deploy(ctx, st.etag, dep)
	if errors.Is(err, draft.ErrDeploymentRunning) {
		return // stays remembered: the next pass retries
	}
	s.lcStaged = nil
	if err != nil {
		s.lifecycleDeleteFailed(ctx, s.clock(), st.ids, st.names, err, row.Problems)
		return
	}
	s.recomputeLeaseSubnets(ctx)
	s.Notify(ctx, "lifecycle-deleted", "info",
		fmt.Sprintf("deleted %d reservation(s) not seen for %d days: %s", len(st.ids), st.days, strings.Join(st.names, ", ")), "",
		map[string]any{"ids": st.ids, "names": st.names, "deployment": row.ID})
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
		map[string]any{"ids": ids, "names": names, "problems": ps})
}

// notifyDaily adds a notification unless one of the type exists from the
// last 24 hours.
func (s *Server) notifyDaily(ctx context.Context, now time.Time, typ, severity, title string, detail any) {
	last, ok, err := s.store.NotificationLatest(ctx, typ)
	if err != nil {
		s.log.Error("notification state unreadable", "type", typ, "err_type", errType(err))
		return
	}
	if ok && now.Sub(last.Time) < 24*time.Hour {
		return
	}
	s.Notify(ctx, typ, severity, title, "", detail)
}
