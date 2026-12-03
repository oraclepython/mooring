package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// ddnsMargin keeps a since the API sends inside the helper's 7-day window
// for the time the request takes to get there.
const ddnsMargin = time.Minute

// ddnsWindowStart is the oldest since the API sends at now.
func ddnsWindowStart(now time.Time) time.Time {
	return now.Add(-helperproto.DDNSWindow + ddnsMargin)
}

// ddnsBody is the body of GET /v1/ddns.
type ddnsBody struct {
	Since     time.Time             `json:"since"`
	Failures  []helperproto.LogLine `json:"failures"`
	Total     int                   `json:"total"`
	Truncated bool                  `json:"truncated"`
	Partial   bool                  `json:"partial"`
}

// handleDDNS is GET /v1/ddns?since=: the newest helperproto.MaxDDNSLines
// of dhcpd's DDNS failure log lines since since (default: the last applied
// deployment's start, or the start of the helper's 7-day window when that
// is older or there is none), masked, in time order; total counts every
// match, truncated says total exceeds the lines shown, partial that the
// helper's scan hit its cap (total is then a lower bound). A busy helper
// is 409 helper_busy. Computed on each read; nothing is stored.
func (s *Server) handleDDNS(w http.ResponseWriter, r *http.Request) {
	if s.helper == nil {
		s.failDeployer(w, r, errNoHelper)
		return
	}
	now := time.Now()
	var since time.Time
	if q := r.URL.Query().Get("since"); q != "" {
		t, err := time.Parse(time.RFC3339Nano, q)
		var msg string
		switch {
		case err != nil:
			msg = "since must be an RFC 3339 time with a zone, such as 2026-11-30T12:00:00Z"
		case t.After(now):
			msg = "since is in the future"
		case t.Before(ddnsWindowStart(now)):
			msg = "since must be within the last 7 days (less one minute): the helper reads no further back"
		}
		if msg != "" {
			writeProblem(w, http.StatusBadRequest, "", validate.Errors{{Code: "bad_since", Message: msg}}, nil)
			return
		}
		since = t
	} else {
		list, err := s.store.DeploymentList(r.Context())
		if err != nil {
			s.failStore(w, r, err)
			return
		}
		for _, d := range list { // newest first
			if d.Status == store.DeploymentApplied && !d.RecordOnly {
				since = d.Started
				break
			}
		}
		if lo := ddnsWindowStart(now); since.Before(lo) {
			since = lo
		}
	}
	if s.pipeline.Deploying() {
		s.fail(w, r, draft.ErrDeploymentRunning)
		return
	}
	resp, err := s.helper.DDNSLog(r.Context(), since)
	if err != nil {
		s.failDDNS(w, r, err)
		return
	}
	secrets := s.knownSecrets(r.Context())
	out := make([]helperproto.LogLine, 0, len(resp.Lines))
	for _, l := range resp.Lines {
		out = append(out, helperproto.LogLine{Time: l.Time, Line: deploy.Mask(l.Line, secrets)})
	}
	total := max(resp.Total, len(out))
	writeJSON(w, http.StatusOK, ddnsBody{Since: since.UTC(), Failures: out, Total: total,
		Truncated: total > len(out) || resp.Truncated, Partial: resp.Truncated})
}

// failDDNS answers a failed DDNSLog: 409 helper_busy when the helper runs
// another request (a DDNS read never waits for one), 503
// helper_unavailable when it could not be reached, else 502
// ddns_log_failed with the masked reason.
func (s *Server) failDDNS(w http.ResponseWriter, r *http.Request, err error) {
	if deploy.IsBusy(err) {
		s.writeDeployProblem(w, r, newDeployProblem(http.StatusConflict, "helper_busy",
			"the helper is running another request (a deployment step or another DDNS read); DDNS reads never wait, try again"))
		return
	}
	if isDial(err) {
		s.writeDeployProblem(w, r, newDeployProblem(http.StatusServiceUnavailable, "helper_unavailable",
			"the helper could not be reached"))
		return
	}
	s.writeDeployProblem(w, r, newDeployProblem(http.StatusBadGateway, "ddns_log_failed",
		"reading dhcpd's DDNS failures failed: "+deploy.Mask(err.Error(), s.knownSecrets(r.Context()))))
}

// isDial reports whether err is a failure to dial the helper's socket.
func isDial(err error) bool {
	var oe *net.OpError
	return errors.As(err, &oe) && oe.Op == "dial"
}

// knownSecrets are the key secrets the API knows: the draft's base and
// head and the live file. A DDNS line holding one is masked even without
// the secret keyword. What cannot be read is skipped; helperproto.Mask
// still applies.
func (s *Server) knownSecrets(ctx context.Context) []string {
	var out []string
	if s.store != nil && s.pipeline != nil {
		if dr, err := s.store.Draft(ctx); err == nil {
			for _, id := range []string{dr.BaseID, dr.HeadID} {
				if m, _, err := s.pipeline.Revision(ctx, id); err == nil {
					for _, v := range live.KeySecrets(m) {
						out = append(out, v)
					}
				}
			}
		}
	}
	if b, err := s.readLive(); err == nil {
		out = append(out, deploy.Secrets(b)...)
	}
	return out
}

// deploymentDDNS fills v's DDNS failure count for GET
// /v1/deployments/{id}?ddns=1: only the latest applied deployment is
// counted, with the helper's total of matches since its start; any other
// gets DDNSUnavailable ("not applied", "record-only" or "superseded") without a helper
// call, as does one that cannot be counted, with the reason. A busy
// helper is returned as an error (409 helper_busy).
func (s *Server) deploymentDDNS(ctx context.Context, v *deploymentView, d store.Deployment) error {
	unavailable := func(why string) { v.DDNSUnavailable = "not counted: " + why }
	if d.Status != store.DeploymentApplied {
		unavailable("not applied")
		return nil
	}
	if d.RecordOnly {
		unavailable("record-only (dhcpd was not restarted)")
		return nil
	}
	list, err := s.store.DeploymentList(ctx)
	if err != nil {
		unavailable("the deployment list could not be read")
		return nil
	}
	for _, o := range list {
		if o.ID != d.ID && o.Status == store.DeploymentApplied && !o.RecordOnly && o.Started.After(d.Started) {
			unavailable("superseded by a later applied deployment")
			return nil
		}
	}
	if s.helper == nil {
		unavailable("no helper is configured (MOORING_HELPER_SOCKET)")
		return nil
	}
	if d.Started.Before(ddnsWindowStart(time.Now())) {
		unavailable("the deployment started more than 7 days ago; the helper reads 7 days of log")
		return nil
	}
	if s.pipeline.Deploying() {
		unavailable("a deployment is running")
		return nil
	}
	resp, err := s.helper.DDNSLog(ctx, d.Started)
	switch {
	case deploy.IsBusy(err):
		return err
	case isDial(err):
		unavailable("the helper could not be reached")
		return nil
	case err != nil:
		unavailable(deploy.Mask(err.Error(), s.knownSecrets(ctx)))
		return nil
	}
	n := max(resp.Total, len(resp.Lines))
	v.DDNSFailures, v.DDNSTruncated = &n, resp.Truncated
	return nil
}
