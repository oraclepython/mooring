package api

// A change set stages a batch, deploys it and follows its DNS records as one
// operation "change-set", which survives a stop. Mooring never starts its
// deployment in another process than the one that accepted it.

import (
	"context"
	stdjson "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/dnsrec"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/durable"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// The stages of a change set: each is stored before the action it names.
const (
	stageStaged    = "staged"
	stageDeploying = "deploying"
	stageDNS       = "dns"
)

// Why a change set needs attention.
const (
	reasonNotDeployed = "not_deployed"
	reasonInterrupted = "interrupted"
)

// changeSetState is the Result of a change set.
type changeSetState struct {
	Stage string `json:"stage"`
	// Start is the id of the API process that accepted the change set.
	Start    string `json:"start"`
	Actor    string `json:"actor"`
	Via      string `json:"via"`
	Base     string `json:"base"`
	Revision string `json:"revision"`
	// Before are the deployments of Revision that existed when a second answer
	// stored the stage deploying: none of them is this run's. A first run has
	// none, as its revision was new.
	Before []string `json:"before"`
	// Replayed is the head that last carried the change over to a new base (a
	// reconcile with the change pending); "" if none did.
	Replayed   string     `json:"replayed"`
	Deployment string     `json:"deployment"`
	Zones      []string   `json:"zones"`
	Jobs       []string   `json:"jobs"`
	Outcome    string     `json:"outcome"` // a status of the operation; "" while running
	Reason     string     `json:"reason"`
	Problem    *opProblem `json:"problem"`  // masked
	Problems   []string   `json:"problems"` // the deployment's lines, masked
	Left       []string   `json:"left"`
	// Attempt numbers the runs of the change set; absent means 1.
	Attempt int `json:"attempt,omitempty"`
	// Answer is the batch's masked answer.
	Answer jsontext.Value `json:"answer"`
}

// opProblem is the code and message of a refusal or a failure.
type opProblem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// changeSets is the Server's part in the change sets.
type changeSets struct {
	start string // the id of this process

	// Tests: before BeginDeploy, and in Close.
	deployHook func(context.Context)
	closeHook  func(context.Context) error

	// answering is held while a resolve or the settling decides about the
	// change sets that need attention.
	answering sync.Mutex
	// moved, of size 1, signals RunChangeSets that the draft moved.
	moved chan struct{}

	mu sync.Mutex
	// runs are the deployments this process started, by operation id.
	runs map[string]*changeSetRun
	// saving holds the run back until the change set's first event is out.
	saving map[string]chan struct{}
	closed map[string]closedChangeSet // until published
}

// changeSetRun is a started deployment. row, err and problem are set when
// done is closed.
type changeSetRun struct {
	done    chan struct{}
	row     store.Deployment // no ID: the end is not known
	err     error
	problem *opProblem
}

// closedChangeSet is what ChangeSetClose left for ChangeSetClosed.
type closedChangeSet struct {
	status, stage string
	// recheck: the draft may have moved while the change set was still running.
	recheck bool
	n       *store.Notification
}

// publishOperation tells the GUI stream of a stored change of an operation.
func (s *Server) publishOperation(id, kind, status, stage string) {
	if s.hub != nil {
		s.hub.Publish(events.Event{Name: "operation",
			Data: map[string]any{"id": id, "kind": kind, "status": status, "stage": stage}})
	}
}

// handleChangeSet is POST /v1/change-sets (body and If-Match of a batch).
func (s *Server) handleChangeSet(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Has("dry_run") {
		s.fail(w, r, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: "dry_run",
			Code: "invalid_value", Message: "a change set has no dry run; test the batch"}}})
		return
	}
	req, unlock, ok := s.readBatchRequest(w, r, false, store.OperationChangeSet, s.answerRepeatedChangeSet)
	if !ok {
		return
	}
	defer unlock()
	if s.dnsOps.transitions == nil {
		writeProblem(w, http.StatusServiceUnavailable, "", validate.Errors{{Code: "operations_unavailable",
			Message: "change sets need durable operations, and none are configured"}}, nil)
		return
	}
	if _, err := s.deployer(); err != nil {
		s.failDeployer(w, r, err)
		return
	}
	b := s.buildBatch(r.Context(), req.body)
	var answer batchAnswer
	var op store.Operation
	// The pipeline's lock is held, so the draft cannot move.
	b.desc.Save = func(ctx context.Context, wr draft.Write) (store.Draft, error) {
		d, err := s.store.Draft(ctx)
		if err != nil {
			return store.Draft{}, err
		}
		switch {
		case d.HeadID != d.BaseID:
			return store.Draft{}, &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Code: "draft_not_empty",
				Message: "the draft has pending changes; deploy or reset it before a change set, so no work is lost"}}}
		case wr.Change == nil:
			return store.Draft{}, &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Code: "no_change",
				Message: "the batch changes nothing; nothing was staged or deployed"}}}
		}
		if answer, err = s.batchAnswer(ctx, b, wr); err != nil {
			return store.Draft{}, err
		}
		actor, via := draft.ActorOf(ctx)
		result, err := json.Marshal(changeSetState{Stage: stageStaged, Start: s.changes.start, Actor: actor, Via: via,
			Base: d.BaseID, Revision: wr.Revision.ID, Answer: answer.json})
		if err != nil {
			return store.Draft{}, err
		}
		now := s.clock().UTC()
		op = store.Operation{ID: uuid.NewV7().String(), Kind: store.OperationChangeSet, Status: store.OperationRunning,
			Subject: wr.Revision.ID, Key: req.key, BodySHA256: req.bodyHash, ETag: wr.Result.ETag, Result: result, CreatedAt: now}
		return s.saveChangeSet(ctx, wr, op)
	}
	res, ok := s.applyBatch(w, r, req.tag, b)
	if !ok {
		return
	}
	s.logFindings(answer.pre, answer.warnings)
	v, err := s.changeSetView(r.Context(), op)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	w.Header().Set("ETag", res.ETag)
	w.Header().Set("Location", "/v1/operations/"+op.ID)
	writeJSON(w, http.StatusAccepted, v)
}

// saveChangeSet saves the staged revision of wr with the operation op, whose
// run then begins.
func (s *Server) saveChangeSet(ctx context.Context, wr draft.Write, op store.Operation) (store.Draft, error) {
	st := s.dnsOps.store
	var out store.Draft
	err := s.startChangeSetRun(op.ID, func() error {
		err := s.dnsOps.transitions.Begin(durable.KindChangeSet, op.ID, func(ctx context.Context, tx store.SQLTx) (err error) {
			out, err = st.CommitOperationIn(ctx, tx, op.CreatedAt.Add(-idempotencyWindow), wr.ExpectHead, wr.Revision, wr.Change, op)
			return err
		})
		if err == nil {
			st.AnnounceDraft()
		}
		return err
	})
	if err != nil {
		return store.Draft{}, err
	}
	return out, nil
}

// startChangeSetRun saves a run of the change set id through submit. The run
// waits until the event of the staged change set is out.
func (s *Server) startChangeSetRun(id string, submit func() error) error {
	c := &s.changes
	saved := make(chan struct{})
	c.mu.Lock()
	if c.saving == nil {
		c.saving = map[string]chan struct{}{}
	}
	c.saving[id] = saved
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.saving, id)
		close(saved)
	}()
	if err := submit(); err != nil {
		return err
	}
	s.publishOperation(id, store.OperationChangeSet, store.OperationRunning, stageStaged)
	return nil
}

// changeSetView is a change set as shown.
type changeSetView struct {
	ID         string             `json:"id"`
	Kind       string             `json:"kind"`
	Status     string             `json:"status"`
	Stage      string             `json:"stage"`
	Created    time.Time          `json:"created"`
	Finished   *time.Time         `json:"finished,omitempty"`
	Actor      string             `json:"actor,omitempty"`
	Via        string             `json:"via,omitempty"`
	Revision   string             `json:"revision"`
	Deployment string             `json:"deployment,omitempty"`
	Reason     string             `json:"reason,omitempty"`
	Problem    *opProblem         `json:"problem,omitempty"`
	Problems   []string           `json:"problems"`
	DNS        changeSetDNSView   `json:"dns"`
	Answer     stdjson.RawMessage `json:"answer"`
	Repeated   bool               `json:"repeated,omitempty"`
}

type changeSetDNSView struct {
	Zones   []string `json:"zones"`
	Waiting int      `json:"waiting"` // jobs still queued
	Left    []string `json:"left"`
}

func stateOfChangeSet(op store.Operation) (st changeSetState, err error) {
	if err := json.Unmarshal(op.Result, &st); err != nil {
		return st, fmt.Errorf("change set state: %w", err)
	}
	return st, nil
}

func (s *Server) changeSetView(ctx context.Context, op store.Operation) (changeSetView, error) {
	st, err := stateOfChangeSet(op)
	if err != nil {
		return changeSetView{}, err
	}
	v := changeSetView{ID: op.ID, Kind: op.Kind, Status: op.Status, Stage: st.Stage, Created: op.CreatedAt.UTC(),
		Finished: op.FinishedAt, Actor: st.Actor, Via: st.Via, Revision: st.Revision, Deployment: st.Deployment,
		Reason: st.Reason, Problem: st.Problem, Problems: append([]string{}, st.Problems...),
		DNS:    changeSetDNSView{Zones: append([]string{}, st.Zones...), Left: append([]string{}, st.Left...)},
		Answer: stdjson.RawMessage(st.Answer)}
	if len(st.Jobs) > 0 {
		if v.DNS.Waiting, err = s.dnsOps.store.DNSJobsLeft(ctx, st.Jobs); err != nil {
			return changeSetView{}, err
		}
	}
	return v, nil
}

// answerRepeatedChangeSet answers with the change set op as it is now.
func (s *Server) answerRepeatedChangeSet(w http.ResponseWriter, r *http.Request, op store.Operation) {
	v, err := s.changeSetView(r.Context(), op)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	v.Repeated = true
	w.Header().Set("ETag", op.ETag)
	writeJSON(w, http.StatusOK, v)
}

// runningChangeSet is the change set id while it is running.
func (s *Server) runningChangeSet(ctx context.Context, id string) (st changeSetState, running bool, err error) {
	op, err := s.dnsOps.store.OperationGet(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return st, false, nil
	}
	if err != nil || op.Status != store.OperationRunning {
		return st, false, err
	}
	st, err = stateOfChangeSet(op)
	return st, err == nil, err
}

// storeChangeSet stores st on the running change set id. false: it is no
// longer running, so no longer ours.
func (s *Server) storeChangeSet(ctx context.Context, id string, st changeSetState) (bool, error) {
	result, err := json.Marshal(st)
	if err != nil {
		return false, err
	}
	ok, err := s.dnsOps.store.OperationUpdate(ctx, store.OperationUpdate{ID: id,
		From: []string{store.OperationRunning}, Status: store.OperationRunning, Result: result})
	if ok {
		s.publishOperation(id, store.OperationChangeSet, store.OperationRunning, st.Stage)
	}
	return ok, err
}

// decide stores the outcome of the change set id, which Close writes.
func (s *Server) decide(ctx context.Context, id string, st changeSetState, outcome, reason string) error {
	st.Outcome, st.Reason = outcome, reason
	if _, err := s.storeChangeSet(ctx, id, st); err != nil {
		return err
	}
	s.dropRun(id)
	return nil
}

func (s *Server) runOf(id string) *changeSetRun {
	s.changes.mu.Lock()
	defer s.changes.mu.Unlock()
	return s.changes.runs[id]
}

func (s *Server) dropRun(id string) {
	s.changes.mu.Lock()
	defer s.changes.mu.Unlock()
	delete(s.changes.runs, id)
}

// ChangeSetWait runs the change set id until its outcome is stored or it is
// not running. It may run again, in this process or a later one; only the
// process that accepted it starts its deployment. When ctx ends it returns
// its cause and writes nothing more.
func (s *Server) ChangeSetWait(ctx context.Context, id string) error {
	s.changes.mu.Lock()
	saved := s.changes.saving[id]
	s.changes.mu.Unlock()
	if saved != nil {
		select {
		case <-saved:
		case <-ctx.Done():
		}
	}
	err := s.runChangeSet(ctx, id)
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

func (s *Server) runChangeSet(ctx context.Context, id string) error {
	st, running, err := s.runningChangeSet(ctx, id)
	if err != nil || !running || st.Outcome != "" {
		return err
	}
	switch st.Stage {
	case stageStaged:
		if st.Start != s.changes.start {
			return s.decide(ctx, id, st, store.OperationNeedsAttention, reasonNotDeployed)
		}
		return s.deployChangeSet(ctx, id, st)
	case stageDeploying:
		if run := s.runOf(id); run != nil {
			return s.awaitDeployment(ctx, id, st, run)
		}
		return s.foundDeployment(ctx, id, st)
	case stageDNS:
		return s.changeSetDNS(ctx, id, st)
	}
	return fmt.Errorf("change set: unknown stage %q", st.Stage)
}

// deployChangeSet deploys the staged revision, shown in the deploy console.
func (s *Server) deployChangeSet(ctx context.Context, id string, st changeSetState) error {
	st.Before = nil
	if st.Attempt > 1 {
		rows, err := s.store.DeploymentList(ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.RevisionID == st.Revision {
				st.Before = append(st.Before, row.ID)
			}
		}
	}
	st.Stage = stageDeploying
	if ok, err := s.storeChangeSet(ctx, id, st); err != nil || !ok {
		return err
	}
	if s.changes.deployHook != nil {
		s.changes.deployHook(ctx)
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	// The deployment is not ctx's: a stop lets it go on.
	actx := draft.WithActor(context.WithoutCancel(ctx), st.Actor, st.Via)
	rr, err := http.NewRequestWithContext(actx, http.MethodPost, "/v1/change-sets", nil)
	if err != nil {
		return err
	}
	refused := newCaptureWriter()
	d, err := s.deployer()
	if err != nil {
		s.failDeployer(refused, rr, err)
		st.Problem = problemOfAnswer(refused)
		return s.decide(ctx, id, st, store.OperationFailed, "")
	}
	op, started, err := s.beginInConsole(actx, d, func(ctx context.Context) (*draft.Run, error) {
		return s.pipeline.BeginDeploy(ctx, draft.ETag(st.Revision), d)
	})
	if err != nil {
		// A person may have deployed this revision since the change set
		// staged it: then their deployment is the change set's.
		if errors.Is(err, draft.ErrEmptyDraft) || writesHeld(err) {
			row, found, lerr := s.ownDeployment(ctx, st)
			if lerr != nil {
				return lerr
			}
			if found {
				return s.deploymentOver(ctx, id, st, row, nil, nil)
			}
		}
		s.failDeploy(refused, rr, store.Deployment{}, err)
		st.Problem = problemOfAnswer(refused)
		if errors.Is(err, draft.ErrPrecondition) {
			st.Problem = &opProblem{Code: "draft_changed",
				Message: "the draft was changed after the change set was staged; nothing was deployed"}
		}
		return s.decide(ctx, id, st, store.OperationFailed, "")
	}
	run := &changeSetRun{done: make(chan struct{})}
	s.changes.mu.Lock()
	if s.changes.runs == nil {
		s.changes.runs = map[string]*changeSetRun{}
	}
	s.changes.runs[id] = run
	s.changes.mu.Unlock()
	s.finishInConsole(rr, op, started, s.deployTail, func(row store.Deployment, err error, cw *captureWriter) {
		defer close(run.done)
		if cw == nil {
			return // a panic: the row decides
		}
		run.row, run.err = row, err
		if err != nil {
			run.problem = problemOfAnswer(cw)
		}
	})
	st.Deployment = started.Row.ID
	if ok, err := s.storeChangeSet(ctx, id, st); err != nil || !ok {
		return err
	}
	return s.awaitDeployment(ctx, id, st, run)
}

// problemOfAnswer is the masked code and message of the problem in cw. A
// problem without a code (500) is named by its status.
func problemOfAnswer(cw *captureWriter) *opProblem {
	var p struct {
		Title  string `json:"title"`
		Errors []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := stdjson.Unmarshal(cw.body.Bytes(), &p); err == nil && len(p.Errors) > 0 {
		return &opProblem{Code: p.Errors[0].Code, Message: helperproto.Mask(p.Errors[0].Message)}
	}
	title := http.StatusText(cw.status)
	return &opProblem{Code: strings.ReplaceAll(strings.ToLower(title), " ", "_"), Message: title}
}

// awaitDeployment waits for a deployment this process started.
func (s *Server) awaitDeployment(ctx context.Context, id string, st changeSetState, run *changeSetRun) error {
	select {
	case <-run.done:
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if run.row.ID == "" {
		return s.foundDeployment(ctx, id, st)
	}
	return s.deploymentOver(ctx, id, st, run.row, run.err, run.problem)
}

// ownDeployment is the change set's deployment: one of its revision that is
// not in Before, the newest by the list if there are several.
func (s *Server) ownDeployment(ctx context.Context, st changeSetState) (store.Deployment, bool, error) {
	rows, err := s.store.DeploymentList(ctx) // newest first
	if err != nil {
		return store.Deployment{}, false, err
	}
	i := slices.IndexFunc(rows, func(row store.Deployment) bool {
		return row.RevisionID == st.Revision && !slices.Contains(st.Before, row.ID)
	})
	if i < 0 {
		return store.Deployment{}, false, nil
	}
	return rows[i], true, nil
}

// foundDeployment goes on from the deployment's row. Without one, BeginDeploy
// was not reached or its refusal was not stored.
func (s *Server) foundDeployment(ctx context.Context, id string, st changeSetState) error {
	row, found, err := s.ownDeployment(ctx, st)
	if err != nil {
		return err
	}
	if !found {
		return s.decide(ctx, id, st, store.OperationNeedsAttention, reasonNotDeployed)
	}
	return s.deploymentOver(ctx, id, st, row, nil, nil)
}

// deploymentOver waits while row's deployment has an open operation, which
// asks a person itself, then goes on from what the row says. err and problem
// are the run's.
func (s *Server) deploymentOver(ctx context.Context, id string, st changeSetState,
	row store.Deployment, err error, problem *opProblem) error {
	op, found, werr := s.awaitDeploymentEnd(ctx, row.ID)
	if werr != nil {
		return werr
	}
	if !found {
		return s.deploymentEnded(ctx, id, st, row, err, problem)
	}
	if row, werr = s.store.DeploymentGet(ctx, row.ID); werr != nil {
		return werr
	}
	switch {
	case op.Status == store.OperationDone:
		err, problem = nil, nil
	// Closed by hand, or overtaken: the live file says whether it is in.
	case op.Status == store.OperationCancelled &&
		(row.Status == store.DeploymentInterrupted || row.Status == store.DeploymentRunning):
		st.Deployment, st.Problem = row.ID, nil
		holds, lerr := s.liveHolds(ctx, row.ID)
		if lerr != nil {
			return lerr
		}
		if holds {
			return s.decide(ctx, id, st, store.OperationDone, reasonAcknowledged)
		}
		st.Problems = maskLines(row.Problems)
		return s.decide(ctx, id, st, store.OperationFailed, "")
	case op.Status == store.OperationCancelled:
		err, problem = nil, nil
	}
	return s.deploymentEnded(ctx, id, st, row, err, problem)
}

// deploymentEnded goes on from the end of the change set's deployment; err
// and problem are the run's, nil when only the row is known.
func (s *Server) deploymentEnded(ctx context.Context, id string, st changeSetState,
	row store.Deployment, err error, problem *opProblem) error {
	st.Deployment, st.Problem = row.ID, problem
	switch row.Status {
	case store.DeploymentApplied:
		if err != nil { // applied, but not recorded in full
			return s.decide(ctx, id, st, store.OperationNeedsAttention, reasonInterrupted)
		}
		st.Stage = stageDNS
		if ok, err := s.storeChangeSet(ctx, id, st); err != nil || !ok {
			return err
		}
		s.dropRun(id)
		return s.changeSetDNS(ctx, id, st)
	case store.DeploymentFailed, store.DeploymentRestored:
		st.Problems = maskLines(row.Problems)
		return s.decide(ctx, id, st, store.OperationFailed, "")
	case store.DeploymentInterrupted, store.DeploymentRestoreFailed:
		st.Problems = maskLines(row.Problems)
		return s.decide(ctx, id, st, store.OperationNeedsAttention, reasonInterrupted)
	}
	return fmt.Errorf("change set: deployment %s is %s", row.ID, row.Status)
}

// changeSetDNS queues a sweep of every zone the change set changed and waits
// until those jobs ended.
func (s *Server) changeSetDNS(ctx context.Context, id string, st changeSetState) error {
	if len(st.Jobs) == 0 {
		before, after, err := s.changeSetRecords(ctx, st)
		if err != nil {
			return err
		}
		zones := dnsrec.ZonesChanged(before, after)
		if len(zones) == 0 || s.dns == nil {
			return s.decide(ctx, id, st, store.OperationDone, "")
		}
		for _, z := range zones {
			// The sweep the deployment queued is merged with this one.
			j, err := s.dns.Enqueue(ctx, dnsrec.JobSweep, z, st.Actor, time.Now())
			if err != nil {
				return err
			}
			st.Jobs = append(st.Jobs, j.ID)
		}
		st.Zones = zones
		if ok, err := s.storeChangeSet(ctx, id, st); err != nil || !ok {
			return err
		}
		s.dns.Wake()
	}
	err := s.waitJobs(ctx, id, func(op store.Operation) ([]string, error) {
		st, err := stateOfChangeSet(op)
		return st.Jobs, err
	})
	if err != nil {
		return err
	}
	return s.decide(ctx, id, st, store.OperationDone, "")
}

// changeSetRecords are the records wanted by the base and by the revision of
// the change set. It takes no lock of the pipeline.
func (s *Server) changeSetRecords(ctx context.Context, st changeSetState) (before, after []semantic.DesiredRecord, err error) {
	b, err := s.revisionModel(ctx, st.Base)
	if err != nil {
		return nil, nil, fmt.Errorf("change set base: %w", err)
	}
	a, err := s.revisionModel(ctx, st.Revision)
	if err != nil {
		return nil, nil, fmt.Errorf("change set revision: %w", err)
	}
	return desiredOf(b), desiredOf(a), nil
}

// differingRecords are the records that only one of a and b has.
func differingRecords(a, b []semantic.DesiredRecord) []store.DNSWanted {
	wanted := func(rs []semantic.DesiredRecord) []store.DNSWanted {
		out := make([]store.DNSWanted, len(rs))
		for i, d := range rs {
			out[i] = store.DNSWanted{Zone: d.Zone, Name: d.Record.Name, Type: d.Record.Type, Value: d.Record.Value}
		}
		return out
	}
	x, y := wanted(a), wanted(b)
	only := func(of, other []store.DNSWanted) []store.DNSWanted {
		return slices.DeleteFunc(slices.Clone(of), func(r store.DNSWanted) bool { return slices.Contains(other, r) })
	}
	return append(only(x, y), only(y, x)...)
}

// changeSetNote is the notification of a change set's end; typ is "" for
// none.
func changeSetNote(st changeSetState) (typ, severity, title string) {
	switch {
	case st.Outcome == store.OperationFailed:
		line := "the deployment failed"
		if st.Problem != nil {
			line, _, _ = strings.Cut(st.Problem.Message, "\n")
		} else if len(st.Problems) > 0 {
			line, _, _ = strings.Cut(st.Problems[0], "\n")
		}
		return "change-set-failed", "error", "Change set not deployed: " + line
	case st.Reason == reasonNotDeployed:
		return "change-set-attention", "error",
			"A change set is staged but not deployed: Mooring stopped before the deployment. Deploy or discard it."
	case st.Reason == reasonInterrupted:
		return "change-set-attention", "error", "The deployment of a change set was interrupted: check the live file and dhcpd"
	case len(st.Left) > 0:
		verb := "are"
		if len(st.Left) == 1 {
			verb = "is"
		}
		return "change-set-dns-left", "warning",
			fmt.Sprintf("Change set deployed, but %d of its DNS records %s not done", len(st.Left), verb)
	}
	return "", "", ""
}

// ChangeSetClose writes the end of the change set id in tx: its status, the
// records left and the notification. It writes nothing for one that is not
// running or has no outcome. It may run again for one id.
func (s *Server) ChangeSetClose(ctx context.Context, tx store.SQLTx, id string) error {
	op, err := s.dnsOps.store.OperationGetIn(ctx, tx, id)
	if errors.Is(err, store.ErrNotFound) {
		s.takeClosedChangeSet(id)
		return nil
	}
	if err != nil {
		return err
	}
	if op.Status != store.OperationRunning {
		// The same status: an earlier run committed, what it left is still to
		// publish. Another: that run was rolled back.
		s.changes.mu.Lock()
		defer s.changes.mu.Unlock()
		if s.changes.closed[id].status != op.Status {
			delete(s.changes.closed, id)
		}
		return nil
	}
	s.takeClosedChangeSet(id)
	st, err := stateOfChangeSet(op)
	if err != nil || st.Outcome == "" {
		return err
	}
	if s.changes.closeHook != nil {
		if err := s.changes.closeHook(ctx); err != nil {
			return err
		}
	}
	if st.Outcome == store.OperationDone {
		before, after, err := s.changeSetRecords(ctx, st)
		if err != nil {
			return err
		}
		if st.Left, err = s.dnsOps.store.DNSRecordsOpenIn(ctx, tx, differingRecords(before, after)); err != nil {
			return err
		}
	}
	result, err := json.Marshal(st)
	if err != nil {
		return err
	}
	u := store.OperationUpdate{ID: id, From: []string{store.OperationRunning}, Status: st.Outcome, Result: result}
	if st.Outcome != store.OperationNeedsAttention {
		u.FinishedAt = new(s.clock().UTC())
	}
	if ok, err := s.dnsOps.store.OperationUpdateIn(ctx, tx, u); err != nil || !ok {
		return err
	}
	closed := closedChangeSet{status: st.Outcome, stage: st.Stage, recheck: st.Reason == reasonNotDeployed}
	if typ, severity, title := changeSetNote(st); typ != "" {
		n, err := s.dnsOps.store.NotificationAddIn(ctx, tx, s.newNotification(typ, severity, title, id,
			map[string]any{"operation": id, "deployment": st.Deployment, "revision": st.Revision,
				"problem": st.Problem, "left": st.Left}))
		if err != nil {
			return err
		}
		closed.n = &n
	}
	s.changes.mu.Lock()
	defer s.changes.mu.Unlock()
	if s.changes.closed == nil {
		s.changes.closed = map[string]closedChangeSet{}
	}
	s.changes.closed[id] = closed
	return nil
}

func (s *Server) takeClosedChangeSet(id string) (closedChangeSet, bool) {
	s.changes.mu.Lock()
	defer s.changes.mu.Unlock()
	c, ok := s.changes.closed[id]
	delete(s.changes.closed, id)
	return c, ok
}

// ChangeSetClosed tells of the committed close of the change set id.
func (s *Server) ChangeSetClosed(id string) {
	c, ok := s.takeClosedChangeSet(id)
	if !ok {
		return
	}
	if c.n != nil {
		s.publishNotification(*c.n)
	}
	s.publishOperation(id, store.OperationChangeSet, c.status, c.stage)
	if c.recheck {
		s.draftMoved()
	}
}
