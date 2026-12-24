package api

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// The retention of deployments (leg 27): the expired rows and their backups
// go, under the policy of the Mooring settings. RunAudit's loop runs the
// clean-up; POST /v1/deployments/cleanup runs it on demand.

const (
	cleanupNoParams = "the clean-up takes no parameters; it uses the saved rules"
	// retentionDeleteTimeout bounds the delete of a row whose backups are
	// gone: it goes through also when the clean-up is being stopped.
	retentionDeleteTimeout = 5 * time.Second
)

type cleanFailure struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

type cleanResult struct {
	Removed int            `json:"removed"`
	Failed  []cleanFailure `json:"failed"`
}

func retentionPolicy(v store.MooringSettings) deploy.Policy {
	return deploy.Policy{Days: v.DeploymentDays, Keep: v.DeploymentKeep, MaxMonths: v.DeploymentMaxMonths}
}

// cleanDeployments removes the expired deployments under the saved rules. ok
// is false, and nothing is done, while an operation runs.
func (s *Server) cleanDeployments(ctx context.Context) (res cleanResult, ok bool, err error) {
	res.Failed = []cleanFailure{}
	if s.store == nil || s.pipeline == nil {
		return res, true, nil
	}
	ok = s.pipeline.Exclusive(func() {
		// cleared before the settings are read: a skip noted later is kept
		s.retentionPending.Store(false)
		err = s.removeExpired(ctx, &res)
	})
	if n := len(res.Failed); n > 0 {
		ids := make([]string, n)
		for i, f := range res.Failed {
			ids[i] = f.ID
		}
		slices.Sort(ids)
		title := "1 old deployment could not be removed"
		if n > 1 {
			title = fmt.Sprintf("%d old deployments could not be removed", n)
		}
		s.notifyDaily(context.WithoutCancel(ctx), s.clock(), "deployment-retention-failed", "warning",
			title, idsKey(ids), map[string]any{"ids": ids})
	}
	return res, ok, err
}

// removeExpired is the clean-up itself, oldest first; it must run under
// Exclusive. A deployment that cannot be removed is noted in res and stays.
func (s *Server) removeExpired(ctx context.Context, res *cleanResult) error {
	if s.cfg.LiveFile == "" {
		return nil
	}
	list, err := s.store.DeploymentList(ctx)
	if err != nil {
		return err
	}
	now := s.clock()
	if deploy.ClockBehind(list, now) {
		s.log.Warn("deployments not cleaned: the clock is behind a recorded deployment")
		return nil
	}
	// No helper: removing backups needs only the folders and the live name.
	d := &deploy.Deployer{ConfigDir: filepath.Dir(s.cfg.LiveFile), LiveName: filepath.Base(s.cfg.LiveFile),
		DataDir: s.cfg.DataDir, Log: s.log}
	for _, dep := range deploy.Expired(list, retentionPolicy(s.Mooring()), now) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if reason, err := s.removeDeployment(ctx, d, dep); err != nil {
			s.log.Error("deployment not removed by retention", "deployment", dep.ID, "reason", reason,
				"err_type", errType(err), "err", err)
			res.Failed = append(res.Failed, cleanFailure{ID: dep.ID, Reason: reason})
			continue
		}
		s.log.Info("deployment removed by retention", "deployment", dep.ID, "started", dep.Started, "status", dep.Status)
		res.Removed++
	}
	return nil
}

// removeDeployment removes dep's backups, then its record. reason is what may
// be answered about a failure: the error can carry a path.
func (s *Server) removeDeployment(ctx context.Context, d *deploy.Deployer, dep store.Deployment) (reason string, err error) {
	if err := d.RemoveBackups(dep); err != nil {
		switch msg := err.Error(); {
		case strings.Contains(msg, "remove backup: config folder:"):
			return "the backup in the config folder could not be removed", err
		case strings.Contains(msg, "remove backup: data folder:"):
			return "the backup in the data folder could not be removed", err
		default:
			return "its backup's name is not one of Mooring's", err
		}
	}
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), retentionDeleteTimeout)
	defer cancel()
	if err := s.store.DeploymentDelete(dctx, dep.ID); err != nil {
		return "the record could not be deleted", err
	}
	return "", nil
}

// retentionSignal asks RunAudit's loop for a pass; it never blocks.
func (s *Server) retentionSignal() {
	select {
	case s.retentionDue <- struct{}{}:
	default:
	}
}

// retentionAfter is the pipeline's end hook. The end of a hold counts only
// while a pass is owed: every pass ends one, and would start the next.
func (s *Server) retentionAfter(reason string) {
	if reason != draft.KindExclusive || s.retentionPending.Load() {
		s.retentionSignal()
	}
}

// retentionOnSettings signals a pass when one of the three rules changes.
func (s *Server) retentionOnSettings() {
	var last atomic.Value
	last.Store(retentionPolicy(s.Mooring()))
	s.OnMooringSettings(func(v store.MooringSettings) {
		if p := retentionPolicy(v); last.Swap(p) != p {
			s.retentionSignal()
		}
	})
}

// retentionWork reports whether a pass has anything to do. It takes no hold,
// which would refuse the edits and deployments of that moment; the pass itself
// reads the list again. A clock that is behind counts, for its warning.
func (s *Server) retentionWork(ctx context.Context) (bool, error) {
	if s.store == nil || s.cfg.LiveFile == "" {
		return false, nil
	}
	list, err := s.store.DeploymentList(ctx)
	if err != nil {
		return false, err
	}
	now := s.clock()
	return deploy.ClockBehind(list, now) || len(deploy.Expired(list, retentionPolicy(s.Mooring()), now)) > 0, nil
}

// retentionPass is the loop's clean-up. One skipped because an operation runs
// stays owed: that operation's end signals the loop.
func (s *Server) retentionPass(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	if due, err := s.retentionWork(ctx); err == nil && !due {
		s.retentionPending.Store(false)
		return
	}
	// set before the attempt: the holder may end before the attempt returns
	s.retentionPending.Store(true)
	if _, _, err := s.cleanDeployments(ctx); err != nil && ctx.Err() == nil {
		s.log.Error("deployment retention failed", "err_type", errType(err), "err", err)
	}
}

// retentionPreview is the answer of GET /v1/deployments/retention.
type retentionPreview struct {
	WouldRemove int        `json:"would_remove"`
	Oldest      *time.Time `json:"oldest,omitempty"`
	Days        int        `json:"days"`
	Keep        int        `json:"keep"`
	MaxMonths   int        `json:"max_months"`
}

// handleRetention is GET /v1/deployments/retention: what a clean-up would
// remove under the saved rules, or the ones given. It removes nothing.
func (s *Server) handleRetention(w http.ResponseWriter, r *http.Request) {
	q, v := r.URL.Query(), s.Mooring()
	for _, p := range []struct {
		param string
		dst   *int
	}{{"days", &v.DeploymentDays}, {"keep", &v.DeploymentKeep}, {"max_months", &v.DeploymentMaxMonths}} {
		if !q.Has(p.param) {
			continue
		}
		f := moptFields[slices.IndexFunc(moptFields, func(f moptField) bool { return f.name == "deployment_"+p.param })]
		n, err := strconv.Atoi(q.Get(p.param))
		if err != nil || n < f.min || n > f.max {
			writeProblem(w, http.StatusBadRequest, "", validate.Errors{{Path: p.param, Code: "invalid_range", Message: f.msg}}, nil)
			return
		}
		*p.dst = n
	}
	policy := retentionPolicy(v)
	out := retentionPreview{Days: policy.Days, Keep: policy.Keep, MaxMonths: policy.MaxMonths}
	if s.cfg.LiveFile != "" { // without one the clean-up does nothing
		list, err := s.store.DeploymentList(r.Context())
		if err != nil {
			s.failStore(w, r, err)
			return
		}
		if gone := deploy.Expired(list, policy, s.clock()); len(gone) > 0 {
			out.WouldRemove, out.Oldest = len(gone), &gone[0].Started
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// handleCleanup is POST /v1/deployments/cleanup.
func (s *Server) handleCleanup(w http.ResponseWriter, r *http.Request) {
	raw, err := readBody(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if r.URL.RawQuery != "" || len(raw) != 0 {
		writeProblem(w, http.StatusBadRequest, "", validate.Errors{{Code: "invalid_body", Message: cleanupNoParams}}, nil)
		return
	}
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(preserveDeadline)); err != nil {
		s.log.Debug("write deadline not extended", "err_type", errType(err))
	}
	res, ok, err := s.cleanDeployments(r.Context())
	switch {
	case !ok:
		s.writeDeployProblem(w, r, newDeployProblem(http.StatusConflict, "deployment_running", preservedBusy))
	case err != nil:
		s.failStore(w, r, err)
	default:
		writeJSON(w, http.StatusOK, res)
	}
}
