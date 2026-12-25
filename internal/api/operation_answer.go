package api

// Operations are listed and read, a change set that needs attention is
// answered by a person or closed when the draft has moved past it, and an
// answer to a deployment is handed on (deployment_answer.go).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	stdjson "encoding/json"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/dnsrec"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/durable"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// Why a change set that needed attention is closed.
const (
	reasonDiscarded          = "discarded"
	reasonAcknowledged       = "acknowledged"
	reasonDeployedOtherwise  = "deployed_otherwise"
	reasonDiscardedOtherwise = "discarded_otherwise"
)

// The answers to a change set that needs attention. acknowledge is also one of
// a deployment's (draft.AnswerAcknowledge).
const (
	answerDeploy      = "deploy"
	answerDiscard     = "discard"
	answerAcknowledge = "acknowledge"
)

var errOperationNotOpen = &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Code: "operation_not_open",
	Message: "the operation is not waiting for an answer"}}}

// operationItem is what every operation shows; a list shows no more.
type operationItem struct {
	ID       string     `json:"id"`
	Kind     string     `json:"kind"`
	Status   string     `json:"status"`
	Stage    string     `json:"stage"`
	Created  time.Time  `json:"created"`
	Finished *time.Time `json:"finished,omitempty"`
	Title    string     `json:"title"`
	Reason   string     `json:"reason,omitempty"`
}

// storedOperation is what a title needs of the stored result of any kind.
// Rows of an older version may lack every field.
type storedOperation struct {
	Stage  string                `json:"stage"`
	Reason string                `json:"reason"`
	Action string                `json:"action"`
	Host   string                `json:"host"`
	Answer struct{ storedBatch } `json:"answer"`
	storedBatch
}

type storedBatch struct {
	Results []struct{} `json:"results"`
}

func itemOfOperation(op store.Operation) operationItem {
	var r storedOperation
	// A result that does not read leaves the title without its details.
	if err := json.Unmarshal(op.Result, &r); err != nil {
		r = storedOperation{}
	}
	it := operationItem{ID: op.ID, Kind: op.Kind, Status: op.Status, Created: op.CreatedAt.UTC(), Finished: op.FinishedAt}
	steps := func(what string, b storedBatch) string {
		switch len(b.Results) {
		case 0:
			return what
		case 1:
			return what + " of 1 step"
		}
		return fmt.Sprintf("%s of %d steps", what, len(b.Results))
	}
	switch op.Kind {
	case store.OperationBatch:
		it.Title = steps("Batch", r.storedBatch)
	case store.OperationChangeSet:
		it.Title, it.Stage, it.Reason = steps("Change set", r.Answer.storedBatch), r.Stage, r.Reason
	case store.OperationDeployment:
		it.Title = "Deployment"
		if st, err := draft.StateOfDeployment(op); err == nil {
			it.Reason = st.Reason
			if st.Mode == "restore" {
				it.Title = "Restore of " + st.What
			}
		}
	case store.OperationDNSRecords:
		it.Title = "DNS records"
		switch r.Action {
		case recordsRemove:
			it.Title = "Remove the DNS records"
		case recordsRestore:
			it.Title = "Restore the DNS records"
		}
		if r.Host != "" {
			it.Title += " of " + r.Host
		}
	}
	return it
}

func invalidQuery(path, message string) error {
	return &draft.Refusal{Status: http.StatusUnprocessableEntity,
		Errors: validate.Errors{{Path: path, Code: "invalid_value", Message: message}}}
}

// handleOperations is GET /v1/operations, newest first.
func (s *Server) handleOperations(w http.ResponseWriter, r *http.Request) {
	pg, ok := s.parsePageOrFail(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	kind, status := q.Get("kind"), q.Get("status")
	if q.Has("kind") && !slices.Contains([]string{store.OperationBatch, store.OperationDNSRecords, store.OperationChangeSet,
		store.OperationDeployment}, kind) {
		s.fail(w, r, invalidQuery("kind", "kind must be batch, dns-records, change-set or deployment"))
		return
	}
	if q.Has("status") && !slices.Contains([]string{store.OperationRunning, store.OperationDone, store.OperationFailed,
		store.OperationCancelled, store.OperationNeedsAttention}, status) {
		s.fail(w, r, invalidQuery("status", "status must be running, done, failed, cancelled or needs_attention"))
		return
	}
	ops, total, err := s.store.OperationPage(r.Context(), store.OperationQuery{Kind: kind, Status: status, Limit: pg.limit, Offset: pg.offset})
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	out := make([]operationItem, len(ops))
	for i, op := range ops {
		out[i] = itemOfOperation(op)
	}
	writeJSON(w, http.StatusOK, map[string]any{"operations": out, "page": pageObject(total, pg)})
}

// changeSetDetail is a change set as GET /v1/operations/{id} shows it.
type changeSetDetail struct {
	changeSetView
	Title   string   `json:"title"`
	Actions []string `json:"actions"`
}

type batchDetail struct {
	operationItem
	Answer stdjson.RawMessage `json:"answer,omitempty"`
}

type dnsDetail struct {
	operationItem
	Host struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"host"`
	Action string           `json:"action"`
	DNS    changeSetDNSView `json:"dns"`
}

// actionsOf are the answers a change set waits for.
func actionsOf(status, reason string) []string {
	if status == store.OperationNeedsAttention {
		switch reason {
		case reasonNotDeployed:
			return []string{answerDeploy, answerDiscard}
		case reasonInterrupted:
			return []string{answerAcknowledge}
		}
	}
	return []string{}
}

func (s *Server) operationDetail(ctx context.Context, op store.Operation) (any, error) {
	item := itemOfOperation(op)
	switch op.Kind {
	case store.OperationChangeSet:
		v, err := s.changeSetView(ctx, op)
		if err != nil {
			return nil, err
		}
		return changeSetDetail{changeSetView: v, Title: item.Title, Actions: actionsOf(op.Status, v.Reason)}, nil
	case store.OperationDNSRecords:
		return s.dnsRecordsDetail(ctx, op, item)
	case store.OperationDeployment:
		return s.deploymentDetail(ctx, op, item)
	}
	return batchDetail{operationItem: item, Answer: stdjson.RawMessage(op.Result)}, nil
}

// dnsRecordsDetail shows the zones and the number of the jobs still queued.
func (s *Server) dnsRecordsDetail(ctx context.Context, op store.Operation, item operationItem) (dnsDetail, error) {
	var st store.DNSRecordsState
	if len(op.Result) > 0 {
		var err error
		if st, err = recordsState(op); err != nil {
			return dnsDetail{}, err
		}
	}
	v := dnsDetail{operationItem: item, Action: st.Action, DNS: changeSetDNSView{Zones: []string{}, Left: append([]string{}, st.Left...)}}
	v.Host.ID, v.Host.Name = op.Subject, st.Host
	if len(st.Jobs) == 0 {
		return v, nil
	}
	jobs, err := s.store.DNSJobs(ctx)
	if err != nil {
		return dnsDetail{}, err
	}
	for _, j := range jobs {
		if !slices.Contains(st.Jobs, j.ID) {
			continue
		}
		v.DNS.Waiting++
		if j.Kind == dnsrec.JobSweep {
			v.DNS.Zones = append(v.DNS.Zones, j.Target)
		}
	}
	slices.Sort(v.DNS.Zones)
	v.DNS.Zones = slices.Compact(v.DNS.Zones)
	return v, nil
}

// operationOrFail reads the operation of the request's path.
func (s *Server) operationOrFail(w http.ResponseWriter, r *http.Request) (store.Operation, bool) {
	op, err := s.store.OperationGet(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, http.StatusNotFound, "", validate.Errors{{Code: "not_found", Message: "no such operation"}}, nil)
		return op, false
	}
	if err != nil {
		s.failStore(w, r, err)
		return op, false
	}
	return op, true
}

// writeOperation answers with the operation as it is now.
func (s *Server) writeOperation(w http.ResponseWriter, r *http.Request, status int, id string) {
	op, err := s.store.OperationGet(r.Context(), id)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	v, err := s.operationDetail(r.Context(), op)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	writeJSON(w, status, v)
}

// handleOperation is GET /v1/operations/{id}.
func (s *Server) handleOperation(w http.ResponseWriter, r *http.Request) {
	op, ok := s.operationOrFail(w, r)
	if !ok {
		return
	}
	s.writeOperation(w, r, http.StatusOK, op.ID)
}

// readAnswer is the action of a resolve request.
func readAnswer(r *http.Request) (string, error) {
	raw, err := readBody(r)
	if err != nil {
		return "", err
	}
	if !stdjson.Valid(raw) {
		return "", badBody("body")
	}
	var req struct {
		Action string `json:"action"`
	}
	if err := decodeStrict(raw, &req); err != nil {
		return "", &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: "body",
			Code: "invalid_body", Message: `the body must be {"action": "deploy", "discard", "acknowledge", "finish" or "put_back"}`}}}
	}
	if !slices.Contains([]string{answerDeploy, answerDiscard, answerAcknowledge, draft.AnswerFinish, draft.AnswerPutBack}, req.Action) {
		return "", invalidQuery("action", "action must be deploy, discard, acknowledge, finish or put_back")
	}
	return req.Action, nil
}

// handleResolveOperation is POST /v1/operations/{id}/resolve: a person's
// answer to a change set or a deployment that needs attention. It takes no
// If-Match, as the operation names its revision.
func (s *Server) handleResolveOperation(w http.ResponseWriter, r *http.Request) {
	action, err := readAnswer(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// One at a time, and not while the change sets are settled.
	s.changes.answering.Lock()
	defer s.changes.answering.Unlock()
	op, ok := s.operationOrFail(w, r)
	if !ok {
		return
	}
	if op.Kind == store.OperationDeployment && op.Status == store.OperationNeedsAttention {
		s.resolveDeployment(w, r, op, action)
		return
	}
	var st changeSetState
	if op.Kind == store.OperationChangeSet && op.Status == store.OperationNeedsAttention {
		if st, err = stateOfChangeSet(op); err != nil {
			s.failStore(w, r, err)
			return
		}
	}
	actions := actionsOf(op.Status, st.Reason)
	switch {
	case len(actions) == 0:
		s.fail(w, r, errOperationNotOpen)
		return
	case !slices.Contains(actions, action):
		s.fail(w, r, errActionNotPossible)
		return
	}
	d, err := s.store.Draft(r.Context())
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	if action != answerAcknowledge && (d.HeadID != st.Revision || d.BaseID != st.Base) {
		s.fail(w, r, &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Code: "draft_changed",
			Message: "the draft was changed since; deploy or reset it on the draft page"}}})
		return
	}
	switch action {
	case answerDeploy:
		s.resolveDeploy(w, r, op.ID, st)
	case answerDiscard:
		if _, err := s.pipeline.Reset(r.Context(), draft.ETag(st.Revision)); err != nil {
			s.failStore(w, r, err)
			return
		}
		s.resolveClosed(w, r, op.ID, st, store.OperationCancelled, reasonDiscarded)
	case answerAcknowledge:
		parents, err := s.parents(r.Context())
		if err != nil {
			s.failStore(w, r, err)
			return
		}
		status := store.OperationCancelled
		live := parents.carries(d.BaseID, st)
		if !live {
			// The draft did not adopt it; the live file may hold it all the same.
			if live, err = s.liveHolds(r.Context(), st.Deployment); err != nil {
				s.failStore(w, r, err)
				return
			}
		}
		if live {
			status = store.OperationDone
		}
		s.resolveClosed(w, r, op.ID, st, status, reasonAcknowledged)
	}
}

// liveHolds reports whether the live file is what the deployment id installed.
// A live file that cannot be read does not count.
func (s *Server) liveHolds(ctx context.Context, id string) (bool, error) {
	row, err := s.store.DeploymentGet(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	b, err := s.readLive()
	if err != nil {
		s.log.Warn("live file not read for the acknowledge", "err_type", errType(err))
		return false, nil
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]) == row.RenderedSHA256, nil
}

// resolveClosed ends the change set id as answered.
func (s *Server) resolveClosed(w http.ResponseWriter, r *http.Request, id string, st changeSetState, status, reason string) {
	// The draft may have been reset already: a client that goes away must not
	// leave the question open.
	ok, err := s.closeChangeSet(context.WithoutCancel(r.Context()), id, st, status, reason)
	switch {
	case err != nil:
		s.failStore(w, r, err)
	case !ok:
		s.fail(w, r, errOperationNotOpen)
	default:
		s.writeOperation(w, r, http.StatusOK, id)
	}
}

// closeChangeSet ends a change set that needs attention; false: it no longer
// does. It raises no notification.
func (s *Server) closeChangeSet(ctx context.Context, id string, st changeSetState, status, reason string) (bool, error) {
	st.Outcome, st.Reason = status, reason
	result, err := json.Marshal(st)
	if err != nil {
		return false, err
	}
	ok, err := s.store.OperationUpdate(ctx, store.OperationUpdate{ID: id, From: []string{store.OperationNeedsAttention},
		Status: status, Result: result, FinishedAt: new(s.clock().UTC())})
	if ok {
		s.publishOperation(id, store.OperationChangeSet, status, st.Stage)
	}
	return ok, err
}

// resolveDeploy takes the change set id up again: it runs as a new one does,
// started by this process for whoever answers.
func (s *Server) resolveDeploy(w http.ResponseWriter, r *http.Request, id string, st changeSetState) {
	if s.dnsOps.transitions == nil {
		writeProblem(w, http.StatusServiceUnavailable, "", validate.Errors{{Code: "operations_unavailable",
			Message: "change sets need durable operations, and none are configured"}}, nil)
		return
	}
	if _, err := s.deployer(); err != nil {
		s.failDeployer(w, r, err)
		return
	}
	if s.pipeline.Deploying() {
		s.fail(w, r, draft.ErrDeploymentRunning)
		return
	}
	if id := s.pipeline.Unresolved(); id != "" {
		s.fail(w, r, &draft.UnresolvedError{ID: id})
		return
	}
	// Stored first: a number is used up also when its save fails.
	st.Attempt = max(st.Attempt, 1) + 1
	result, err := json.Marshal(st)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	ok, err := s.store.OperationUpdate(r.Context(), store.OperationUpdate{ID: id,
		From: []string{store.OperationNeedsAttention}, Status: store.OperationNeedsAttention, Result: result})
	if err == nil && !ok {
		err = errOperationNotOpen
	}
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	next := st
	next.Stage, next.Start = stageStaged, s.changes.start
	next.Actor, next.Via = draft.ActorOf(r.Context())
	next.Outcome, next.Reason, next.Deployment, next.Problem, next.Problems = "", "", "", nil, nil
	if result, err = json.Marshal(next); err != nil {
		s.failStore(w, r, err)
		return
	}
	db := s.dnsOps.store
	err = s.startChangeSetRun(id, func() error {
		return s.dnsOps.transitions.Again(durable.KindChangeSet, id, next.Attempt, func(ctx context.Context, tx store.SQLTx) error {
			ok, err := db.OperationUpdateIn(ctx, tx, store.OperationUpdate{ID: id,
				From: []string{store.OperationNeedsAttention}, Status: store.OperationRunning, Result: result})
			if err == nil && !ok {
				err = errOperationNotOpen
			}
			return err
		})
	})
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	w.Header().Set("Location", "/v1/operations/"+id)
	s.writeOperation(w, r, http.StatusAccepted, id)
}

// revisionParents maps a revision to the one it came from.
type revisionParents map[string]string

// parents reads them without the models.
func (s *Server) parents(ctx context.Context) (revisionParents, error) {
	revs, err := s.store.Revisions(ctx)
	if err != nil {
		return nil, err
	}
	p := make(revisionParents, len(revs))
	for _, r := range revs {
		p[r.ID] = r.ParentID
	}
	return p, nil
}

// descends reports whether id is from or comes after it.
func (p revisionParents) descends(id, from string) bool {
	for ; id != ""; id = p[id] {
		if id == from {
			return true
		}
	}
	return false
}

// carries reports whether id holds the change set's change by descent: it is,
// or comes after, the staged revision or the head that replayed it.
func (p revisionParents) carries(id string, st changeSetState) bool {
	return p.descends(id, st.Revision) || p.descends(id, st.Replayed)
}

// reconcile is Pipeline.Reconcile. When it replayed a pending draft on a new
// base, the change sets that need attention learn the new head before anyone
// else decides about them. The pipeline's lock is taken after answering, as in
// a discard.
func (s *Server) reconcile(ctx context.Context, tag string, steps draft.MergeSteps) (draft.Result, []byte, error) {
	s.changes.answering.Lock()
	defer s.changes.answering.Unlock()
	res, live, err := s.pipeline.Reconcile(ctx, tag, s.readLive, steps)
	if err == nil && !res.NoChange && res.Draft.HeadID != res.Draft.BaseID {
		// tag named the old head, or the reconcile had been refused.
		if merr := s.noteReplayed(context.WithoutCancel(ctx), strings.Trim(tag, `"`), res.Draft.HeadID); merr != nil {
			s.log.Error("open change sets not marked after the reconcile", "err_type", errType(merr))
		}
	}
	return res, live, err
}

// noteReplayed stores newHead as Replayed on every change set that needs
// attention and whose change oldHead held: it is still pending. The caller
// holds answering.
func (s *Server) noteReplayed(ctx context.Context, oldHead, newHead string) error {
	open, _, err := s.store.OperationPage(ctx, store.OperationQuery{Kind: store.OperationChangeSet, Status: store.OperationNeedsAttention})
	if err != nil || len(open) == 0 {
		return err
	}
	parents, err := s.parents(ctx)
	if err != nil {
		return err
	}
	for _, op := range open {
		st, err := stateOfChangeSet(op)
		if err != nil {
			return err
		}
		if !parents.carries(oldHead, st) {
			continue
		}
		st.Replayed = newHead
		result, err := json.Marshal(st)
		if err != nil {
			return err
		}
		if _, err := s.store.OperationUpdate(ctx, store.OperationUpdate{ID: op.ID,
			From: []string{store.OperationNeedsAttention}, Status: store.OperationNeedsAttention, Result: result}); err != nil {
			return err
		}
	}
	return nil
}

// draftMoved tells RunChangeSets to look again. It never blocks and reads
// nothing: it may run under the pipeline's lock.
func (s *Server) draftMoved() {
	select {
	case s.changes.moved <- struct{}{}:
	default:
	}
}

// RunChangeSets closes the change sets whose question the draft has answered,
// once at its start and then whenever the draft moved, until ctx ends.
func (s *Server) RunChangeSets(ctx context.Context) {
	for {
		if err := s.settleChangeSets(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("open change sets not checked against the draft", "err_type", errType(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-s.changes.moved:
		}
	}
}

// settleChangeSets closes every change set that needs attention and whose
// question the ordinary means have answered. One whose deployment was
// interrupted is closed only by a later deployment; else by a person's
// acknowledge.
func (s *Server) settleChangeSets(ctx context.Context) error {
	s.changes.answering.Lock()
	defer s.changes.answering.Unlock()
	open, _, err := s.store.OperationPage(ctx, store.OperationQuery{Kind: store.OperationChangeSet, Status: store.OperationNeedsAttention})
	if err != nil || len(open) == 0 {
		return err
	}
	d, err := s.store.Draft(ctx)
	if err != nil {
		return err
	}
	parents, err := s.parents(ctx)
	if err != nil {
		return err
	}
	rows, err := s.store.DeploymentList(ctx) // newest first
	if err != nil {
		return err
	}
	for _, op := range open {
		st, err := stateOfChangeSet(op)
		if err != nil {
			return err
		}
		deployed := parents.carries(d.BaseID, st)
		other := -1 // an applied deployment of the change that is not its own
		if deployed {
			other = slices.IndexFunc(rows, func(row store.Deployment) bool {
				return row.Status == store.DeploymentApplied && row.ID != st.Deployment && parents.carries(row.RevisionID, st)
			})
		}
		status, reason := store.OperationDone, reasonDeployedOtherwise
		switch {
		case other >= 0:
			st.Deployment = rows[other].ID
		case st.Reason != reasonNotDeployed:
			continue
		case deployed:
		case d.HeadID != d.BaseID:
			continue
		default:
			status, reason = store.OperationCancelled, reasonDiscardedOtherwise
		}
		if _, err := s.closeChangeSet(ctx, op.ID, st, status, reason); err != nil {
			return err
		}
	}
	return nil
}
