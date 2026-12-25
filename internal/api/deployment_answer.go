package api

// A deployment's operation as it is read, and a person's answer to one that
// needs attention.

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

var errActionNotPossible = &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Code: "action_not_possible",
	Message: "the operation does not take this answer"}}}

// deploymentDetail is a deployment as GET /v1/operations/{id} shows it. What
// is read from its row or its state is absent when that cannot be read.
type deploymentDetail struct {
	operationItem
	Mode             string   `json:"mode,omitempty"`
	Deployment       string   `json:"deployment"`
	DeploymentStatus string   `json:"deployment_status,omitempty"`
	Revision         string   `json:"revision,omitempty"`
	Steps            []opStep `json:"steps"`
	Problems         []string `json:"problems"`
	Backup           string   `json:"backup,omitempty"`
	Actor            string   `json:"actor,omitempty"`
	Via              string   `json:"via,omitempty"`
	Actions          []string `json:"actions"`
	Answering        string   `json:"answering,omitempty"`
}

// storedSteps are the steps of a deployment's state as they are shown.
func storedSteps(st draft.DeployState) []opStep {
	out := make([]opStep, len(st.Steps))
	for i, v := range st.Steps {
		out[i] = opStep(v)
	}
	return out
}

func (s *Server) deploymentDetail(ctx context.Context, op store.Operation, item operationItem) (deploymentDetail, error) {
	v := deploymentDetail{operationItem: item, Deployment: op.ID, Steps: []opStep{}, Problems: []string{}, Actions: []string{}}
	row, err := s.store.DeploymentGet(ctx, op.ID)
	switch {
	case err == nil:
		v.DeploymentStatus, v.Revision, v.Backup = string(row.Status), row.RevisionID, row.Backup
	case !errors.Is(err, store.ErrNotFound):
		return v, err
	}
	st, err := draft.StateOfDeployment(op)
	if err != nil {
		s.log.Warn("state of a deployment not read", "deployment", op.ID, "err_type", errType(err))
		return v, nil
	}
	v.Mode, v.Actor, v.Via = st.Mode, st.Actor, st.Via
	v.Steps, v.Problems = storedSteps(st), maskLines(st.Problems)
	if st.Backup != "" {
		v.Backup = st.Backup
	}
	if op.Status == store.OperationNeedsAttention {
		v.Actions = append(v.Actions, draft.DeployActions(st)...)
		v.Answering = s.answering(op.ID)
	}
	return v, nil
}

// answering is the answer that runs for the deployment id, or "".
func (s *Server) answering(id string) string {
	s.open.mu.Lock()
	defer s.open.mu.Unlock()
	return s.open.answers[id]
}

// setAnswering notes the answer that runs for id; "" forgets it.
func (s *Server) setAnswering(id, answer string) {
	s.open.mu.Lock()
	defer s.open.mu.Unlock()
	if answer == "" {
		delete(s.open.answers, id)
		return
	}
	if s.open.answers == nil {
		s.open.answers = map[string]string{}
	}
	s.open.answers[id] = answer
}

// resolveDeployment answers the deployment op, which needs attention.
func (s *Server) resolveDeployment(w http.ResponseWriter, r *http.Request, op store.Operation, action string) {
	// A state that does not read takes no answer; a look closes it.
	st, err := draft.StateOfDeployment(op)
	if err != nil {
		s.fail(w, r, errActionNotPossible)
		return
	}
	if !slices.Contains(draft.DeployActions(st), action) {
		s.fail(w, r, errActionNotPossible)
		return
	}
	if action == draft.AnswerAcknowledge {
		if err := s.pipeline.Acknowledge(context.WithoutCancel(r.Context()), op.ID); err != nil {
			s.failAnswer(w, r, op.ID, err)
			return
		}
		s.writeOperation(w, r, http.StatusOK, op.ID)
		return
	}
	d, err := s.deployer()
	if err != nil {
		s.failDeployer(w, r, err)
		return
	}
	console := &operation{ID: op.ID, Kind: "deployment", Status: "running", Started: s.clock().UTC(), earlier: storedSteps(st)}
	d.OnStep = s.stepFn(console)
	run, err := s.pipeline.BeginAnswer(r.Context(), op.ID, action, d)
	if err != nil {
		s.failAnswer(w, r, op.ID, err)
		return
	}
	s.setAnswering(op.ID, action)
	s.ops.add(console)
	w.Header().Set("Location", "/v1/operations/"+op.ID)
	s.writeOperation(w, r, http.StatusAccepted, op.ID)
	s.finishInConsole(r.Clone(context.WithoutCancel(r.Context())), console, run, s.answerTail(st.Mode, action),
		func(store.Deployment, error, *captureWriter) { s.answerEnded(op.ID) })
}

// failAnswer answers the refusal of BeginAnswer or Acknowledge.
func (s *Server) failAnswer(w http.ResponseWriter, r *http.Request, id string, err error) {
	if !errors.Is(err, draft.ErrAnswer) {
		s.failStore(w, r, err)
		return
	}
	// The question may have closed since it was read.
	op, gerr := s.store.OperationGet(r.Context(), id)
	switch {
	case gerr != nil:
		s.failStore(w, r, gerr)
	case op.Status != store.OperationNeedsAttention:
		s.fail(w, r, errOperationNotOpen)
	default:
		s.fail(w, r, errActionNotPossible)
	}
}

// answerEnded follows the run of an answer. A question that is still open was
// not told of (deploymentTold).
func (s *Server) answerEnded(id string) {
	s.setAnswering(id, "")
	ctx, cancel := context.WithTimeout(context.Background(), answerReadWait)
	defer cancel()
	op, _, open, err := s.deploymentOp(ctx, id)
	if err != nil {
		s.log.Warn("answered deployment not read back", "deployment", id, "err_type", errType(err))
		return
	}
	if open {
		s.publishOperation(id, store.OperationDeployment, op.Status, "")
		s.signalDeployments()
	}
}

// answerTail renders the end of an answer's run for the deploy console: an
// applied one as a deployment or restore of mode does, a put_back that put the
// old file back as 200, any other as a problem.
func (s *Server) answerTail(mode, action string) deployTailFunc {
	return func(w http.ResponseWriter, r *http.Request, row store.Deployment, err error) {
		op, _, open, rerr := s.deploymentOp(r.Context(), row.ID)
		var p deployProblem
		switch {
		case rerr == nil && open:
			p = unresolvedProblem(row.ID)
			if st, serr := draft.StateOfDeployment(op); serr == nil {
				p.Problems = maskLines(st.Problems)
			}
		case err != nil:
			s.failDeploy(w, r, row, err)
			return
		case action == draft.AnswerPutBack && row.Status == store.DeploymentRestored:
			writeJSON(w, http.StatusOK, viewOfDeployment(row))
			return
		case row.Status != store.DeploymentApplied:
			p = newDeployProblem(http.StatusConflict, "not_applied", "the deployment ended as "+string(row.Status))
			p.Title, p.Problems = "The deployment ended as "+string(row.Status), maskLines(row.Problems)
		case mode == "restore":
			s.restoreTail(w, r, row, nil)
			return
		default:
			s.deployTail(w, r, row, nil)
			return
		}
		v := viewOfDeployment(row)
		p.Deployment, p.DeployStatus = &v, v.Status
		s.writeDeployProblem(w, r, p)
	}
}
