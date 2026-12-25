package api

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// RegisterDeployments registers the deployment, change set, restore, validate, drift, reconcile and DDNS routes
// (none is batchable). h runs dhcpd -t, the restart and the wait; nil (no
// helper socket configured) makes every route that needs it answer 503
// helper_unavailable. The deployments write the live file's folder, so
// Config.LiveFile must name the file; the helper's timeouts in Config size
// the write deadline of POST /v1/deployments.
func (s *Server) RegisterDeployments(h deploy.Helper) {
	s.helper = h
	s.HandleFunc("POST /v1/deployments", s.handleDeploy)
	s.HandleFunc("POST /v1/change-sets", s.handleChangeSet)
	s.HandleFunc("GET /v1/operations", s.handleOperations)
	s.HandleFunc("GET /v1/engine", s.handleEngine)
	s.HandleFunc("GET /v1/operations/{id}", s.handleOperation)
	s.HandleFunc("POST /v1/operations/{id}/resolve", s.handleResolveOperation)
	s.HandleFunc("GET /v1/deployments/retention", s.handleRetention)
	s.HandleFunc("POST /v1/deployments/cleanup", s.handleCleanup)
	s.HandleFunc("GET /v1/deployments", s.handleDeployments)
	s.HandleFunc("GET /v1/deployments/{id}", s.handleDeployment)
	s.HandleFunc("GET /v1/deployments/{id}/file", s.handleDeploymentFile)
	s.HandleFunc("GET /v1/deployments/{id}/diff", s.handleDeploymentDiff)
	s.HandleFunc("POST /v1/deployments/{id}/restore", s.handleRestore)
	s.HandleFunc("POST /v1/draft/validate", s.handleValidate)
	s.HandleFunc("GET /v1/drift", s.handleDrift)
	s.HandleFunc("GET /v1/events", s.handleEvents)
	s.HandleFunc("POST /v1/reconcile", s.handleReconcile)
	s.HandleFunc("GET /v1/ddns", s.handleDDNS)
	s.HandleFunc("POST /v1/dhcpd/restart", s.handleDhcpdRestart)
	s.HandleFunc("GET /v1/dhcpd/restarts/{id}", s.handleRestartGet)
}

// deployer is the Deployer for the configured live file and helper, or the
// refusal to answer with.
func (s *Server) deployer() (*deploy.Deployer, error) {
	if s.deployerErr != nil {
		return nil, s.deployerErr
	}
	if s.cfg.LiveFile == "" {
		_, err := ReadLiveFile(s.cfg) // the 404 no_live_file refusal
		return nil, err
	}
	if s.helper == nil {
		return nil, errNoHelper
	}
	return &deploy.Deployer{ConfigDir: filepath.Dir(s.cfg.LiveFile), LiveName: filepath.Base(s.cfg.LiveFile),
		DataDir: s.cfg.DataDir, Helper: s.helper, RestartWait: time.Duration(s.Mooring().RestartWaitSeconds) * time.Second, Log: s.log}, nil
}

// errNoHelper is a Server without a helper.
var errNoHelper = errors.New("api: no helper socket configured")

// deployBudget is the longest a deployment can take under the configured
// timeouts; the write deadline of POST /v1/deployments is set from it.
func (s *Server) deployBudget() time.Duration {
	c := s.cfg
	c.RestartWait = time.Duration(s.Mooring().RestartWaitSeconds) * time.Second
	return c.DeployBudget()
}

// DeployBudget is deployBudget for cmd/mooring-api, which drains with it.
func (s *Server) DeployBudget() time.Duration { return s.deployBudget() }

// DeployBudget is the longest a deployment or restore can take under c's
// timeouts (deploy.SocketHelper.WorstCase): the write deadline of a
// deployment and the longest a stop waits for one.
func (c Config) DeployBudget() time.Duration {
	h := deploy.SocketHelper{HelperTimeout: c.HelperTimeout, Settle: c.ReadySettle, StopTimeout: c.TargetStop}
	return h.WorstCase(c.RestartWait)
}

// deploymentView is a deployment as shown.
type deploymentView struct {
	ID             string     `json:"id"`
	RevisionID     string     `json:"revision_id"`
	Status         string     `json:"status"`
	RenderedSHA256 string     `json:"rendered_sha256"`
	Backup         string     `json:"backup,omitempty"`
	RecordOnly     bool       `json:"record_only,omitempty"`
	Problems       []string   `json:"problems"`
	Started        time.Time  `json:"started"`
	Finished       *time.Time `json:"finished,omitempty"`
	// DDNSFailures, DDNSTruncated and DDNSUnavailable are set by GET
	// /v1/deployments/{id}?ddns=1 only (deploymentDDNS); DDNSTruncated
	// means the helper's scan hit its cap, so the count is a lower bound.
	DDNSFailures    *int   `json:"ddns_failures,omitempty"`
	DDNSTruncated   bool   `json:"ddns_failures_truncated,omitempty"`
	DDNSUnavailable string `json:"ddns_failures_unavailable,omitempty"`
	// Result belongs to an asynchronous operation or an answer still in the
	// server's ring of the last 20; never stored. Steps come from there too,
	// else from the stored operation.
	Steps  []opStep  `json:"steps,omitempty"`
	Result *opResult `json:"result,omitempty"`
	// Operation is set by GET /v1/deployments/{id} only, while the
	// deployment's operation runs or needs attention.
	Operation string `json:"operation,omitempty"`
	// Older and Newer are the neighbours in the list's order, set by GET
	// /v1/deployments/{id} only and absent at the ends.
	Older string `json:"older,omitempty"`
	Newer string `json:"newer,omitempty"`
}

func viewOfDeployment(d store.Deployment) deploymentView {
	v := deploymentView{ID: d.ID, RevisionID: d.RevisionID, Status: string(d.Status), RenderedSHA256: d.RenderedSHA256,
		Backup: d.Backup, RecordOnly: d.RecordOnly, Problems: maskLines(d.Problems), Started: d.Started}
	if !d.Finished.IsZero() {
		v.Finished = &d.Finished
	}
	return v
}

// maskLines masks dhcpd output lines again before they leave the API.
func maskLines(in []string) []string {
	out := make([]string, 0, len(in))
	for _, l := range in {
		out = append(out, helperproto.Mask(l))
	}
	return out
}

// deployProblem is a refused or failed deployment: the problem, the step
// and status, the masked problem lines, the masked semantic diff of a
// drift and the deployment's row once there is one.
type deployProblem struct {
	problem
	Step         string              `json:"step,omitempty"`
	DeployStatus string              `json:"deployment_status,omitempty"`
	Problems     []string            `json:"problems,omitempty"`
	SemanticDiff []map[string]string `json:"semantic_diff,omitempty"`
	Deployment   *deploymentView     `json:"deployment,omitempty"`
	Result       string              `json:"result,omitempty"`
	RestartedAt  *time.Time          `json:"restarted_at,omitempty"`
}

// deployTitles are the titles of the deployment problems by code; the code
// itself is in errors[].code.
var deployTitles = map[string]string{
	"deployment_unresolved": unresolvedTitle,
	"already_current":       "This revision is already deployed",
	"ddns_log_failed":       "The DNS update log could not be read",
	"deploy_failed":         "The deployment failed",
	"not_applied":           "The deployment was not applied",
	"deploy_unrecorded":     "The deployment ran but could not be recorded",
	"deployment_running":    "A deployment or restart is already running",
	"dhcpd_not_ready":       "dhcpd restarted but is not ready",
	"dhcpd_restart_failed":  "dhcpd could not be restarted",
	"dhcpd_test_failed":     "dhcpd refuses the configuration",
	"draft_not_empty":       "The draft has changes",
	"draft_unreadable":      "The restore was applied, but the draft could not be read",
	"drift":                 "dhcpd.conf was changed outside Mooring",
	"empty_draft":           "The draft has no changes to deploy",
	"helper_busy":           "The helper is busy",
	"helper_timeout":        "The helper did not answer in time",
	"helper_unavailable":    "The helper cannot be reached",
	"internal_error":        "Internal error",
	"live_unreadable":       "The live dhcpd.conf could not be read",
	"not_found":             "Not found",
	"not_imported":          "No configuration has been imported yet",
	"not_restorable":        "This deployment cannot be restored",
	"preserve_failed":       "The preserved copy could not be written or removed",
	"restore_failed":        "The deployment failed and the previous file could not be restored",
}

func newDeployProblem(status int, code, msg string) deployProblem {
	return deployProblem{problem: problem{Type: "about:blank", Title: cmp.Or(deployTitles[code], code), Status: status,
		Errors: validate.Errors{{Code: code, Message: msg}}}}
}

func (s *Server) writeDeployProblem(w http.ResponseWriter, r *http.Request, p deployProblem) {
	if p.Status >= 500 {
		s.log.Error("request refused", "method", r.Method, "path", capPath(r.URL.Path), "status", p.Status, "code", p.Errors[0].Code)
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

const unresolvedTitle = "A deployment waits for your answer"

// unresolvedProblem refuses a write while the deployment id waits for an answer.
func unresolvedProblem(id string) deployProblem {
	p := newDeployProblem(http.StatusConflict, "deployment_unresolved",
		"a deployment was interrupted and waits for an answer; changes resume when it has one")
	p.Operation = id
	return p
}

// writesHeld reports whether err refuses a write because a deployment runs or
// waits for an answer.
func writesHeld(err error) bool {
	_, unresolved := errors.AsType[*draft.UnresolvedError](err)
	return unresolved || errors.Is(err, draft.ErrDeploymentRunning)
}

// failDeployer answers a refusal of deployer().
func (s *Server) failDeployer(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errNoHelper) {
		s.writeDeployProblem(w, r, newDeployProblem(http.StatusServiceUnavailable, "helper_unavailable",
			"no helper is configured (MOORING_HELPER_SOCKET)"))
		return
	}
	s.fail(w, r, err)
}

// extendDeadline gives a deployment's response the worst case of its own
// steps: a deployment outlives the server's WriteTimeout. It is called after
// the cheap refusals, so they keep the server's deadline.
func (s *Server) extendDeadline(w http.ResponseWriter) {
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(s.deployBudget())); err != nil {
		s.log.Debug("write deadline not extended", "err_type", errType(err))
	}
}

// publishDhcpd tells the GUI stream that dhcpd may have restarted or the
// live file changed: it re-reads GET /v1/drift.
func (s *Server) publishDhcpd() {
	if s.hub != nil {
		s.hub.Publish(events.Event{Name: "dhcpd", Data: map[string]string{}})
	}
}

// handleDeploy is POST /v1/deployments (If-Match: the draft head).
func (s *Server) handleDeploy(w http.ResponseWriter, r *http.Request) {
	tag, err := ifMatch(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.deployer()
	if err != nil {
		s.failDeployer(w, r, err)
		return
	}
	if prefersAsync(r) {
		s.startAsyncDeploy(w, r, d, func(ctx context.Context) (*draft.Run, error) {
			return s.pipeline.BeginDeploy(ctx, tag, d)
		}, s.deployTail)
		return
	}
	defer s.publishDhcpd()
	s.extendDeadline(w)
	row, err := s.pipeline.Deploy(r.Context(), tag, d)
	s.deployTail(w, r, row, err)
}

// deployTail answers the end of a deployment, blocking or asynchronous.
func (s *Server) deployTail(w http.ResponseWriter, r *http.Request, row store.Deployment, err error) {
	if err != nil {
		s.failDeploy(w, r, row, err)
		return
	}
	s.recomputeLeaseSubnets(r.Context())
	w.Header().Set("ETag", etag(row.RevisionID))
	w.Header().Set("Location", "/v1/deployments/"+row.ID)
	writeJSON(w, http.StatusCreated, viewOfDeployment(row))
}

// handleRestore is POST /v1/deployments/{id}/restore (If-Match: the draft
// head). {id} is a deployment, or the import revision's id.
func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	tag, err := ifMatch(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.deployer()
	if err != nil {
		s.failDeployer(w, r, err)
		return
	}
	if prefersAsync(r) {
		s.startAsyncDeploy(w, r, d, func(ctx context.Context) (*draft.Run, error) {
			return s.pipeline.BeginRestore(ctx, tag, r.PathValue("id"), d)
		}, s.restoreTail)
		return
	}
	defer s.publishDhcpd()
	s.extendDeadline(w)
	row, err := s.pipeline.Restore(r.Context(), tag, r.PathValue("id"), d)
	s.restoreTail(w, r, row, err)
}

// restoreTail answers the end of a restore, blocking or asynchronous.
func (s *Server) restoreTail(w http.ResponseWriter, r *http.Request, row store.Deployment, err error) {
	if err != nil {
		s.failDeploy(w, r, row, err)
		return
	}
	s.recomputeLeaseSubnets(r.Context())
	dr, err := s.store.Draft(r.Context())
	if err != nil {
		s.log.Error("restore: draft not read back", "deployment", row.ID, "err_type", errType(err))
		p := newDeployProblem(http.StatusInternalServerError, "draft_unreadable",
			"the restore was applied and recorded: dhcpd serves the restored revision and the draft's base and head are its rollback revision, "+
				"but reading the draft back for the new ETag did not work; do not restore again, GET /v1/draft gives the ETag")
		v := viewOfDeployment(row)
		p.Deployment, p.DeployStatus = &v, v.Status
		s.writeDeployProblem(w, r, p)
		return
	}
	w.Header().Set("ETag", etag(dr.HeadID))
	w.Header().Set("Location", "/v1/deployments/"+row.ID)
	writeJSON(w, http.StatusCreated, viewOfDeployment(row))
}

// failDeploy answers the error of Pipeline.Deploy or Pipeline.Restore; row is the deployment's
// row when one was recorded.
func (s *Server) failDeploy(w http.ResponseWriter, r *http.Request, row store.Deployment, err error) {
	var mm *draft.LiveMismatch
	var de *deploy.Error
	var re *live.ReadError
	var p deployProblem
	var unresolved *draft.UnresolvedError
	switch {
	case errors.As(err, &unresolved):
		p = unresolvedProblem(unresolved.ID)
	case errors.Is(err, draft.ErrEmptyDraft):
		p = newDeployProblem(http.StatusConflict, "empty_draft", "the draft has no changes to deploy")
	case errors.Is(err, draft.ErrDraftNotEmpty):
		p = newDeployProblem(http.StatusConflict, "draft_not_empty",
			"the draft has pending changes; deploy or reset it before a restore, so no work is lost")
	case errors.Is(err, draft.ErrNotRestorable):
		p = newDeployProblem(http.StatusConflict, "not_restorable",
			"that deployment did not install its revision (it failed, was restored or was interrupted)")
	case errors.Is(err, draft.ErrUnknownDeployment):
		p = newDeployProblem(http.StatusNotFound, "not_found", "no such deployment")
	case errors.As(err, &mm) && mm.Code == draft.CodeDrift:
		p = newDeployProblem(http.StatusConflict, draft.CodeDrift,
			"the live file "+s.cfg.LiveFile+" is not the last deployed revision rendered; nothing was changed. Deployments stop until it is resolved")
		if mm.Live == nil {
			p.Errors[0].Message += " (the live file does not parse)"
		} else if p.SemanticDiff, err = maskedSemanticDiff(mm.Base, mm.Live); err != nil {
			s.fail(w, r, err)
			return
		}
	case errors.Is(err, draft.ErrAlreadyCurrent):
		p = newDeployProblem(http.StatusConflict, "already_current",
			"that revision is already the deployed one; nothing was installed or recorded")
	case errors.Is(err, draft.ErrRollbackNotRecorded):
		p = newDeployProblem(http.StatusInternalServerError, "deploy_unrecorded",
			"the restore was applied and dhcpd serves the restored revision, but recording the rollback revision failed; "+
				"the draft still points at the previous revision, so GET /v1/drift shows a difference. "+
				"Do not deploy; see Operations > Activity, where Mooring finishes the record or asks you")
		p.Step = "rollback"
	case errors.Is(err, draft.ErrNotAdopted):
		p = newDeployProblem(http.StatusInternalServerError, "deploy_unrecorded",
			"the deployment was applied and dhcpd serves the new file, but recording it failed at step adopt (the draft was not emptied); "+
				"see Operations > Activity, where Mooring finishes the record or asks you")
		p.Step = "adopt"
	case errors.Is(err, deploy.ErrDrift):
		p = newDeployProblem(http.StatusConflict, draft.CodeDrift,
			"the live file changed while the deployment started; nothing was changed")
		p.Step = deploy.StepRead
	case errors.As(err, &de):
		p = s.deployErrorProblem(de, err)
	case errors.As(err, &re):
		p = newDeployProblem(http.StatusServiceUnavailable, "live_unreadable", "the live file "+re.Path+" "+re.Why)
	case errors.Is(err, draft.ErrRowNotRecorded) && row.Status == store.DeploymentApplied:
		p = newDeployProblem(http.StatusInternalServerError, "deploy_unrecorded",
			"the deployment was applied and recorded, and dhcpd serves the new file, but a problem line about its change history "+
				"could not be stored; check the store before the next deployment")
		p.Step = "record"
	case errors.Is(err, store.ErrNotFound):
		p = newDeployProblem(http.StatusConflict, "not_imported", "nothing is imported yet; run POST /v1/import/live")
	default:
		s.failStore(w, r, err)
		return
	}
	if row.ID != "" {
		v := viewOfDeployment(row)
		p.Deployment = &v
		if p.DeployStatus == "" {
			p.DeployStatus = v.Status
		}
		if p.Problems == nil && len(v.Problems) > 0 && de != nil {
			p.Problems = v.Problems
		}
	}
	if p.Step != "record" && errors.Is(err, draft.ErrRowNotRecorded) {
		p.Problems = append(p.Problems, "the deployment row could not be updated: see Operations > Activity, where Mooring finishes the record or asks you")
	}
	s.writeDeployProblem(w, r, p)
}

// deployErrorProblem maps a failed Install to its problem.
func (s *Server) deployErrorProblem(de *deploy.Error, err error) deployProblem {
	var p deployProblem
	step := de.Step
	switch {
	case de.Status == store.DeploymentRestoreFailed:
		p = newDeployProblem(http.StatusInternalServerError, "restore_failed",
			"the deployment failed at step "+step+" and restoring the previous file failed at step "+de.RestoreStep+
				": dhcpd may be down or on an untested file; check GET /v1/live and the host now")
	case de.Status == store.DeploymentRestored:
		p = newDeployProblem(http.StatusBadGateway, "deploy_failed",
			"the deployment failed at step "+step+"; the previous file was restored and dhcpd came up on it")
	case errors.Is(err, deploy.ErrTestFailed):
		p = newDeployProblem(http.StatusUnprocessableEntity, "dhcpd_test_failed",
			"dhcpd -t refused the rendered file; nothing was changed")
	case errors.Is(err, deploy.ErrHelperUnavailable):
		p = newDeployProblem(http.StatusServiceUnavailable, "helper_unavailable",
			"the helper could not be reached at step "+step+"; nothing was changed")
	case errors.Is(err, deploy.ErrHelper):
		p = newDeployProblem(http.StatusBadGateway, "deploy_failed",
			"the deployment failed at step "+step+"; nothing was changed")
	default:
		p = newDeployProblem(http.StatusInternalServerError, "deploy_failed",
			"the deployment failed at step "+step+"; nothing was changed")
	}
	p.Step, p.DeployStatus = step, string(de.Status)
	return p
}

// handleDeployments is GET /v1/deployments, newest first.
func (s *Server) handleDeployments(w http.ResponseWriter, r *http.Request) {
	pg, ok := s.parsePageOrFail(w, r)
	if !ok {
		return
	}
	list, total, err := s.store.DeploymentPage(r.Context(), r.URL.Query().Get("q"), pg.limit, pg.offset)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	out := make([]deploymentView, len(list))
	for i, d := range list {
		out[i] = viewOfDeployment(d)
	}
	writeJSON(w, http.StatusOK, map[string]any{"deployments": out, "page": pageObject(total, pg)})
}

// handleDeployment is GET /v1/deployments/{id}. With ?ddns=1 it adds the
// DDNS failure count of the latest applied deployment (deploymentDDNS);
// without it the helper is not called and no ddns field is shown.
func (s *Server) handleDeployment(w http.ResponseWriter, r *http.Request) {
	d, err := s.store.DeploymentGet(r.Context(), r.PathValue("id"))
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	v := viewOfDeployment(d)
	list, i, err := s.neighbours(r.Context(), d.ID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	if i > 0 {
		v.Newer = list[i-1].ID
	}
	if i+1 < len(list) {
		v.Older = list[i+1].ID
	}
	op, found, open, err := s.deploymentOp(r.Context(), d.ID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	if open {
		v.Operation = op.ID
	}
	if console := s.ops.get(d.ID); console != nil && console.Kind == "deployment" {
		_, v.Steps, v.Result, _ = console.snapshot()
	} else if found {
		if st, err := draft.StateOfDeployment(op); err == nil {
			v.Steps = storedSteps(st)
		}
	}
	if r.URL.Query().Get("ddns") == "1" {
		if err := s.deploymentDDNS(r.Context(), &v, d); err != nil {
			s.failDDNS(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, v)
}

// handleValidate is POST /v1/draft/validate: render the draft head and run
// dhcpd -t on it through the helper; nothing is installed. While a
// deployment runs it is 409 deployment_running: the one-at-a-time helper
// would queue it behind the restart.
func (s *Server) handleValidate(w http.ResponseWriter, r *http.Request) {
	d, err := s.deployer()
	if err != nil {
		s.failDeployer(w, r, err)
		return
	}
	if s.pipeline.Deploying() {
		s.fail(w, r, draft.ErrDeploymentRunning)
		return
	}
	dr, err := s.store.Draft(r.Context())
	if errors.Is(err, store.ErrNotFound) {
		s.failDeploy(w, r, store.Deployment{}, err)
		return
	}
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	head, fnds, err := s.pipeline.Revision(r.Context(), dr.HeadID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	var errFindings []model.SemanticFinding
	for _, f := range fnds {
		if f.Severity == model.SeverityError {
			errFindings = append(errFindings, f)
		}
	}
	findings := findingViews(errFindings)
	out, err := render.SelfCheck(head)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := d.Validate(r.Context(), out)
	var de *deploy.Error
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "problems": []string{}, "findings": findings})
	case errors.As(err, &de) && errors.Is(err, deploy.ErrTestFailed):
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "problems": maskLines(res.Problems), "findings": findings})
	case errors.As(err, &de):
		p := s.deployErrorProblem(de, err)
		p.Errors[0].Message = "validate could not run dhcpd -t: step " + de.Step + " failed; nothing was changed"
		p.Problems = maskLines(res.Problems)
		p.DeployStatus = "" // validate records no deployment
		if p.Errors[0].Code == "deploy_failed" {
			p.Title = "The validation could not run" // validate never speaks of a deployment
		}
		s.writeDeployProblem(w, r, p)
	default:
		s.fail(w, r, err)
	}
}

// driftView is the body of GET /v1/drift.
type driftView struct {
	Drift          bool                `json:"drift"`
	RenderedEqual  bool                `json:"rendered_equal"`
	SemanticDiff   []map[string]string `json:"semantic_diff"`
	LiveSHA256     string              `json:"live_sha256"`
	DeployedSHA256 string              `json:"deployed_sha256"`
	ParseError     string              `json:"parse_error,omitempty"`
	// IDFindings and IDCounts are the id findings (W-id-*) of the live
	// file; they never change Drift. Empty when the file is the base's
	// rendering byte for byte (all markers are there).
	IDFindings []map[string]any `json:"id_findings"`
	IDCounts   map[string]int   `json:"id_counts"`
	// Current is the automatic check's current record; null when none.
	Current *driftCurrentView `json:"current"`
	// Dhcpd says whether dhcpd has loaded the live file.
	Dhcpd dhcpdLoadView `json:"dhcpd"`
}

// liveFromFile imports the live file for GET /v1/drift; tests count its
// calls.
var liveFromFile = model.FromFile

// handleDrift is GET /v1/drift: whether the live file is not semantically
// the last deployed revision, the draft's base (live.SemanticallyEqual:
// layout aside, comments and secrets included; a file that does not import
// is drift), whether it is that revision's rendering byte for byte
// (rendered_equal), the masked semantic diff from that revision to the
// live file, and both SHA-256s.
func (s *Server) handleDrift(w http.ResponseWriter, r *http.Request) {
	before, berr := fileChangedAt(s.cfg.LiveFile)
	b, err := s.readLive()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	dr, err := s.store.Draft(r.Context())
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, http.StatusConflict, "", validate.Errors{{Code: "not_imported",
			Message: "nothing is imported yet; run POST /v1/import/live"}}, nil)
		return
	}
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	base, _, err := s.pipeline.Revision(r.Context(), dr.BaseID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	rev, err := s.store.Revision(r.Context(), dr.BaseID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	same, err := live.RenderedEqual(base, b)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	eq := same
	var lm *model.Model
	var perr error
	var idf []model.IDFinding
	if !same {
		// One import serves the drift rule and the diff. A file that does
		// not import is drift, with its parse error.
		var rep *model.ImportReport
		if lm, rep, perr = liveFromFile(string(b)); perr == nil {
			idf = rep.IDs
			if len(idf) == 0 {
				idf = missingMarkers(base, b)
			}
			eq, _ = live.ModelsEqual(base, lm)
		}
	}
	cur, err := s.currentDrift(r.Context())
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	if cur != nil && cur.Kind == string(store.DriftDrift) {
		_, res, gated, merr := s.mergeWithDrift(r.Context(), nil)
		var ref *draft.Refusal
		if merr != nil && !errors.As(merr, &ref) {
			// The overlap hint is auxiliary: the drift view is the way out of a drift and must not fail on it.
			s.log.Warn("drift: draft overlap check failed", "err", merr)
		}
		if merr == nil && gated {
			for _, o := range res.Overlaps {
				if !o.Batch {
					cur.DraftOverlap = append(cur.DraftOverlap, driftOverlapView{Index: o.Index, Reason: o.Reason})
				}
			}
		}
	}
	sum := sha256.Sum256(b)
	changed, cerr := fileChangedAt(s.cfg.LiveFile)
	hst := s.dhcpdStatus(r.Context())
	// The file is read first and its change time later, so a write in between
	// pairs the old content's hash with a new time: equal to the loaded hash,
	// it would read as loaded. The hash counts only if the time was the same
	// before the read.
	liveSHA := ""
	if berr == nil && before.Equal(changed) {
		liveSHA = hex.EncodeToString(sum[:])
	}
	started, _ := s.dhcpdStarted(r.Context(), hst)
	v := driftView{Dhcpd: dhcpdLoad(hst, changed, cerr, started.Time, s.gate(), loadedFileSHA(started), liveSHA), Current: cur, Drift: !eq, RenderedEqual: same, SemanticDiff: []map[string]string{}, LiveSHA256: hex.EncodeToString(sum[:]), DeployedSHA256: rev.RenderedSHA256,
		IDFindings: idFindingViews(idf), IDCounts: map[string]int{}}
	for _, f := range idf {
		v.IDCounts[f.Code]++
	}
	switch {
	case eq:
	case perr != nil:
		v.ParseError = parseErrorText(perr)
	default:
		if v.SemanticDiff, err = maskedSemanticDiff(base, lm); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, v)
}

// missingMarkers is what a live file without any marker line is missing: the
// importer reports nothing for it (a first import has no markers), but until
// the first deployment that writes markers every block lacks one, so drift
// reports W-id-missing for each marker the base's rendering holds. Such a
// finding has the id and no line. A file with a marker line gets none here.
func missingMarkers(base *model.Model, liveBytes []byte) []model.IDFinding {
	marker := func(line string) (string, bool) { return model.MarkerID(strings.TrimSpace(line)) }
	for line := range strings.Lines(string(liveBytes)) {
		if _, ok := marker(line); ok {
			return nil
		}
	}
	out, err := render.Render(base)
	if err != nil {
		return nil
	}
	var fs []model.IDFinding
	for line := range strings.Lines(string(out)) {
		if id, ok := marker(line); ok {
			fs = append(fs, model.IDFinding{Code: "W-id-missing", ID: id})
		}
	}
	return fs
}
