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
	Truncated bool                  `json:"truncated"`
}

// handleDDNS is GET /v1/ddns?since=: dhcpd's DDNS failure log lines since
// since (default: the last applied deployment's start, or the start of the
// helper's 7-day window when that is older or there is none), masked, at
// most helperproto.MaxDDNSLines; truncated says there were more. Computed
// on each read; nothing is stored.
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
			if d.Status == store.DeploymentApplied {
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
	lines, truncated, err := s.helper.DDNSLog(r.Context(), since)
	if err != nil {
		s.failDDNS(w, r, err)
		return
	}
	secrets := s.knownSecrets(r.Context())
	out := make([]helperproto.LogLine, 0, len(lines))
	for _, l := range lines {
		out = append(out, helperproto.LogLine{Time: l.Time, Line: deploy.Mask(l.Line, secrets)})
	}
	writeJSON(w, http.StatusOK, ddnsBody{Since: since.UTC(), Failures: out, Truncated: truncated})
}

// failDDNS answers a failed DDNSLog: 503 helper_unavailable when the
// helper could not be reached, else 502 ddns_log_failed with the masked
// reason.
func (s *Server) failDDNS(w http.ResponseWriter, r *http.Request, err error) {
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

// deploymentDDNS fills v's DDNS failure count: the matching lines from the
// deployment's start up to the next deployment's start (or now). When it
// cannot be counted, DDNSUnavailable says why.
func (s *Server) deploymentDDNS(ctx context.Context, v *deploymentView, d store.Deployment) {
	unavailable := func(why string) { v.DDNSUnavailable = "not counted: " + why }
	if s.helper == nil {
		unavailable("no helper is configured (MOORING_HELPER_SOCKET)")
		return
	}
	list, err := s.store.DeploymentList(ctx)
	if err != nil {
		unavailable("the deployment list could not be read")
		return
	}
	var until time.Time
	for _, o := range list {
		if o.ID != d.ID && o.Started.After(d.Started) && (until.IsZero() || o.Started.Before(until)) {
			until = o.Started
		}
	}
	if d.Started.Before(ddnsWindowStart(time.Now())) {
		unavailable("the deployment started more than 7 days ago; the helper reads 7 days of log")
		return
	}
	if s.pipeline.Deploying() {
		unavailable("a deployment is running")
		return
	}
	lines, truncated, err := s.helper.DDNSLog(ctx, d.Started)
	if err != nil {
		if isDial(err) {
			unavailable("the helper could not be reached")
		} else {
			unavailable(deploy.Mask(err.Error(), s.knownSecrets(ctx)))
		}
		return
	}
	n := 0
	for _, l := range lines {
		t, err := time.Parse(time.RFC3339Nano, l.Time)
		if err == nil && !until.IsZero() && !t.Before(until) {
			truncated = false // the window ended before the helper's cap
			break
		}
		n++
	}
	v.DDNSFailures, v.DDNSTruncated = &n, truncated
}
