package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/draft"
)

// restartBody is the 200 answer of POST /v1/dhcpd/restart.
type restartBody struct {
	Result      string `json:"result"`
	RestartedAt string `json:"restarted_at"`
}

// handleDhcpdRestart is POST /v1/dhcpd/restart (no body, no If-Match): it
// restarts dhcpd through the helper and waits for its start marker, one at
// a time with deployments. 200 loaded; 409 deployment_running; 503
// helper_unavailable; 502 dhcpd_not_ready (with dhcpd -t's masked lines) or
// dhcpd_restart_failed; 504 helper_timeout.
func (s *Server) handleDhcpdRestart(w http.ResponseWriter, r *http.Request) {
	d, err := s.deployer()
	if err != nil {
		s.failDeployer(w, r, err)
		return
	}
	if prefersAsync(r) {
		s.startAsyncRestart(w, r, d)
		return
	}
	defer s.publishDhcpd()
	s.extendDeadline(w)
	res, err := s.pipeline.Restart(r.Context(), d)
	s.restartTail(w, r, res, err)
}

// restartTail answers the end of a restart, blocking or asynchronous.
func (s *Server) restartTail(w http.ResponseWriter, r *http.Request, res draft.RestartResult, err error) {
	if err != nil {
		s.failRestart(w, r, err)
		return
	}
	at := res.RestartedAt.UTC()
	if !res.Ready {
		p := newDeployProblem(http.StatusBadGateway, "dhcpd_not_ready",
			"dhcpd was restarted but did not come up; the live file's dhcpd -t output is in problems")
		p.Result, p.RestartedAt, p.Problems = "not_ready", &at, s.maskRestartLines(r.Context(), res.Problems)
		s.writeDeployProblem(w, r, p)
		return
	}
	writeJSON(w, http.StatusOK, restartBody{Result: "loaded", RestartedAt: at.Format(time.RFC3339Nano)})
}

// failRestart answers a failed Pipeline.Restart.
func (s *Server) failRestart(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, draft.ErrDeploymentRunning):
		s.writeDeployProblem(w, r, newDeployProblem(http.StatusConflict, "deployment_running",
			"a deployment or another restart is running"))
	case deploy.IsBusy(err):
		s.writeDeployProblem(w, r, newDeployProblem(http.StatusConflict, "helper_busy",
			"the helper is running another request; try again"))
	case isDial(err):
		s.writeDeployProblem(w, r, newDeployProblem(http.StatusServiceUnavailable, "helper_unavailable",
			"the helper could not be reached"))
	case errors.Is(err, context.DeadlineExceeded):
		s.writeDeployProblem(w, r, newDeployProblem(http.StatusGatewayTimeout, "helper_timeout",
			"the helper did not answer in time"))
	default:
		s.writeDeployProblem(w, r, newDeployProblem(http.StatusBadGateway, "dhcpd_restart_failed",
			"restarting dhcpd failed: "+deploy.Mask(err.Error(), s.knownSecrets(r.Context()))))
	}
}

// maskRestartLines masks lines with every secret the API knows, the live
// file's included, on top of the pipeline's masking.
func (s *Server) maskRestartLines(ctx context.Context, in []string) []string {
	secrets := s.knownSecrets(ctx)
	out := make([]string, 0, len(in))
	for _, l := range in {
		out = append(out, deploy.Mask(l, secrets))
	}
	return out
}
