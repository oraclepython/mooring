package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/store"
)

// opsKept is how many operations the ring keeps (none survive a restart of
// the API).
const opsKept = 20

// firstAckWindow is how long after a restart the first DHCPACK is waited for.
const firstAckWindow = 10 * time.Minute

// opStep is one step report of an operation.
type opStep struct {
	Step  string    `json:"step"`
	State string    `json:"state"`
	At    time.Time `json:"at"`
}

// opResult is the answer the blocking form of the request would have given.
type opResult struct {
	HTTPStatus int             `json:"http_status"`
	Body       json.RawMessage `json:"body"`
}

// operation is one asynchronous deployment, restore or restart.
type operation struct {
	mu        sync.Mutex
	ID, Kind  string // Kind "deployment" or "restart"
	Status    string // "running"; then the deployment status, or loaded/not_ready/failed
	Started   time.Time
	Finished  *time.Time
	Steps     []opStep
	Result    *opResult
	restartAt time.Time
	hub       *events.Hub
	// earlier are the steps stored before an answer began: shown, not
	// published again.
	earlier []opStep
}

// operations is the ring of the last opsKept operations, newest last.
type operations struct {
	mu   sync.Mutex
	list []*operation
}

func (o *operations) add(op *operation) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.list = append(o.list, op)
	if len(o.list) > opsKept {
		o.list = o.list[len(o.list)-opsKept:]
	}
}

func (o *operations) get(id string) *operation {
	o.mu.Lock()
	defer o.mu.Unlock()
	// Newest first: an answer has its deployment's id.
	for _, op := range slices.Backward(o.list) {
		if op.ID == id {
			return op
		}
	}
	return nil
}

func stepEvent(op *operation, st opStep) events.Event {
	return events.Event{Name: "deploy-step", Data: map[string]any{
		"id": op.ID, "kind": op.Kind, "step": st.Step, "state": st.State, "at": st.At}}
}

// addStep records a step and publishes it once the operation has an ID.
func (op *operation) addStep(st opStep) {
	op.mu.Lock()
	defer op.mu.Unlock()
	op.Steps = append(op.Steps, st)
	if st.Step == deploy.StepRestart && st.State == deploy.StepStart {
		op.restartAt = st.At
	}
	if op.ID != "" && op.hub != nil {
		op.hub.Publish(stepEvent(op, st))
	}
}

// setID gives the operation its ID and publishes the steps recorded before.
func (op *operation) setID(id string) {
	op.mu.Lock()
	defer op.mu.Unlock()
	op.ID = id
	if op.hub != nil {
		for _, st := range op.Steps {
			op.hub.Publish(stepEvent(op, st))
		}
	}
}

// snapshot copies the fields GET answers with.
func (op *operation) snapshot() (status string, steps []opStep, result *opResult, finished *time.Time) {
	op.mu.Lock()
	defer op.mu.Unlock()
	steps = append(slices.Clone(op.earlier), op.Steps...)
	if op.Result != nil {
		r := *op.Result
		result = &r
	}
	if op.Finished != nil {
		f := *op.Finished
		finished = &f
	}
	return op.Status, steps, result, finished
}

// hasStep reports whether the steps hold step/state.
func (op *operation) hasStep(step, state string) bool {
	op.mu.Lock()
	defer op.mu.Unlock()
	for _, st := range op.Steps {
		if st.Step == step && st.State == state {
			return true
		}
	}
	return false
}

// stepFn is the Deployer's OnStep for op.
func (s *Server) stepFn(op *operation) func(step, state string) {
	op.hub = s.hub
	return func(step, state string) { op.addStep(opStep{Step: step, State: state, At: s.clock().UTC()}) }
}

// finishOp stores the captured answer on op and publishes deploy-result.
func (s *Server) finishOp(op *operation, status string, cw *captureWriter) {
	now := s.clock().UTC()
	body := json.RawMessage(bytes.TrimSpace(cw.body.Bytes()))
	if !json.Valid(body) {
		body = json.RawMessage("null")
	}
	op.mu.Lock()
	op.Status, op.Finished = status, &now
	op.Result = &opResult{HTTPStatus: cw.status, Body: body}
	id, kind := op.ID, op.Kind
	op.mu.Unlock()
	if s.hub != nil {
		s.hub.Publish(events.Event{Name: "deploy-result", Data: map[string]any{
			"id": id, "kind": kind, "status": status, "http_status": cw.status, "body": body}})
	}
}

// prefersAsync is true when a Prefer header asks for respond-async.
func prefersAsync(r *http.Request) bool {
	for _, v := range r.Header.Values("Prefer") {
		for _, p := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(p), "respond-async") {
				return true
			}
		}
	}
	return false
}

// captureWriter is a ResponseWriter that keeps the answer.
type captureWriter struct {
	hdr    http.Header
	status int
	body   bytes.Buffer
}

func newCaptureWriter() *captureWriter {
	return &captureWriter{hdr: http.Header{}, status: http.StatusOK}
}

func (c *captureWriter) Header() http.Header         { return c.hdr }
func (c *captureWriter) Write(b []byte) (int, error) { return c.body.Write(b) }
func (c *captureWriter) WriteHeader(code int)        { c.status = code }

// guardOp runs the body of an async goroutine: a panic anywhere in it is
// logged (never its value) and still ends the operation with a 500
// internal_error deploy-result, so the console does not wait for ever.
func (s *Server) guardOp(op *operation, body func()) {
	defer func() {
		if recover() == nil {
			return
		}
		s.log.Error("asynchronous operation panicked", "operation", op.ID)
		cw := newCaptureWriter()
		cw.status = http.StatusInternalServerError
		_ = json.NewEncoder(&cw.body).Encode(newDeployProblem(http.StatusInternalServerError, "internal_error",
			"internal error during the operation").problem)
		s.finishOp(op, "failed", cw)
	}()
	body()
}

// guardWait runs wait, turning a panic into err (logged without its value).
func (s *Server) guardWait(wait func() error) (err error) {
	defer func() {
		if recover() != nil {
			s.log.Error("deployment panicked")
			err = errors.New("internal error during the deployment")
		}
	}()
	return wait()
}

// startAsyncDeploy answers 202 for a Begin* run and finishes it in the
// background. begin starts the run; tail renders the blocking answer.
func (s *Server) startAsyncDeploy(w http.ResponseWriter, r *http.Request, d *deploy.Deployer,
	begin func(context.Context) (*draft.Run, error), tail deployTailFunc) {
	op, run, err := s.beginInConsole(r.Context(), d, begin)
	if err != nil {
		s.failDeploy(w, r, store.Deployment{}, err)
		return
	}
	w.Header().Set("Location", "/v1/deployments/"+run.Row.ID)
	w.Header().Set("Preference-Applied", "respond-async")
	writeJSON(w, http.StatusAccepted, viewOfDeployment(run.Row))
	s.finishInConsole(r.Clone(context.WithoutCancel(r.Context())), op, run, tail, nil)
}

// deployTailFunc answers the end of a run: deployTail or restoreTail.
type deployTailFunc func(http.ResponseWriter, *http.Request, store.Deployment, error)

// beginInConsole starts a deployment run shown in the deploy console.
func (s *Server) beginInConsole(ctx context.Context, d *deploy.Deployer,
	begin func(context.Context) (*draft.Run, error)) (*operation, *draft.Run, error) {
	op := &operation{Kind: "deployment", Status: "running", Started: s.clock().UTC()}
	d.OnStep = s.stepFn(op)
	run, err := begin(ctx)
	if err != nil {
		s.publishDhcpd()
		return nil, nil, err
	}
	op.setID(run.Row.ID)
	s.ops.add(op)
	return op, run, nil
}

// finishInConsole waits for run in the background and stores its answer, as
// tail renders it for rr, on op. ended, when set, is called last, also after
// a panic: its row has no ID and cw is nil when the end is not known.
func (s *Server) finishInConsole(rr *http.Request, op *operation, run *draft.Run, tail deployTailFunc,
	ended func(row store.Deployment, err error, cw *captureWriter)) {
	go s.guardOp(op, func() {
		defer s.publishDhcpd()
		var row store.Deployment
		var err error
		var cw *captureWriter
		if ended != nil {
			defer func() { ended(row, err, cw) }()
		}
		err = s.guardWait(func() (e error) { row, e = run.Wait(); return })
		if err != nil && row.ID == "" {
			row = s.rowAfterPanic(rr.Context(), run.Row)
		}
		cw = newCaptureWriter()
		tail(cw, rr, row, err)
		status := string(row.Status)
		if status == "" {
			status = "failed"
		}
		if op.hasStep(deploy.StepWaitReady, deploy.StepOK) {
			s.armFirstAck(op) // before the result is published: a reader of it finds the ACK armed
		}
		s.finishOp(op, status, cw)
	})
}

// rowAfterPanic reads back the row of a run that panicked: the pipeline
// stored its real status (interrupted once the live file was touched). A row
// that cannot be read, or is not finished, is reported as failed.
func (s *Server) rowAfterPanic(ctx context.Context, row store.Deployment) store.Deployment {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	got, err := s.store.DeploymentGet(ctx, row.ID)
	if err != nil {
		s.log.Warn("deployment row not read back", "deployment", row.ID, "err_type", errType(err))
	} else if got.Status != "" && got.Status != store.DeploymentRunning {
		return got
	}
	row.Status = store.DeploymentFailed
	return row
}

// startAsyncRestart is startAsyncDeploy for a restart.
func (s *Server) startAsyncRestart(w http.ResponseWriter, r *http.Request, d *deploy.Deployer) {
	id, err := uuid.NewV7()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	op := &operation{ID: id.String(), Kind: "restart", Status: "running", Started: s.clock().UTC()}
	d.OnStep = s.stepFn(op)
	run, err := s.pipeline.BeginRestart(r.Context(), d)
	if err != nil {
		s.publishDhcpd()
		s.failRestart(w, r, err)
		return
	}
	s.ops.add(op)
	w.Header().Set("Location", "/v1/dhcpd/restarts/"+op.ID)
	w.Header().Set("Preference-Applied", "respond-async")
	writeJSON(w, http.StatusAccepted, map[string]any{"id": op.ID, "kind": "restart", "status": "running", "started": op.Started})
	rr := r.Clone(context.WithoutCancel(r.Context()))
	go s.guardOp(op, func() {
		defer s.publishDhcpd()
		var res draft.RestartResult
		err := s.guardWait(func() (e error) { res, e = run.WaitRestart(); return })
		cw := newCaptureWriter()
		s.restartTail(cw, rr, res, err)
		status := "failed"
		if err == nil {
			status = "not_ready"
			if res.Ready {
				status = "loaded"
			}
		}
		if status == "loaded" {
			s.armFirstAck(op)
		}
		s.finishOp(op, status, cw)
	})
}

// handleRestartGet is GET /v1/dhcpd/restarts/{id}.
func (s *Server) handleRestartGet(w http.ResponseWriter, r *http.Request) {
	op := s.ops.get(r.PathValue("id"))
	if op == nil || op.Kind != "restart" {
		s.writeDeployProblem(w, r, newDeployProblem(http.StatusNotFound, "not_found",
			"no such restart (only the last 20 operations are kept, and none across a restart of the API)"))
		return
	}
	status, steps, result, finished := op.snapshot()
	out := map[string]any{"id": op.ID, "kind": "restart", "status": status, "started": op.Started, "steps": steps}
	if finished != nil {
		out["finished"] = finished
	}
	if result != nil {
		out["result"] = result
	}
	writeJSON(w, http.StatusOK, out)
}

// firstAck is the one operation waiting for dhcpd's first DHCPACK.
type firstAck struct {
	mu    sync.Mutex
	op    *operation
	since time.Time
	until time.Time
}

// armFirstAck makes op the one operation waiting for the first ACK after
// its restart.
func (s *Server) armFirstAck(op *operation) {
	op.mu.Lock()
	since := op.restartAt
	op.mu.Unlock()
	s.ack.mu.Lock()
	defer s.ack.mu.Unlock()
	s.ack.op, s.ack.since, s.ack.until = op, since, s.clock().Add(firstAckWindow)
}

// FirstAckEvent adds the first-ack step to the waiting operation when a
// DHCPACK arrives after its restart.
func (s *Server) FirstAckEvent(e dhcpevent.Event) {
	s.ack.mu.Lock()
	op := s.ack.op
	if op == nil {
		s.ack.mu.Unlock()
		return
	}
	if s.clock().After(s.ack.until) {
		s.ack.op = nil
		s.ack.mu.Unlock()
		return
	}
	if e.Type != dhcpevent.DHCPAck || !e.Time.After(s.ack.since) {
		s.ack.mu.Unlock()
		return
	}
	s.ack.op = nil
	s.ack.mu.Unlock()
	op.addStep(opStep{Step: "first-ack", State: deploy.StepOK, At: s.clock().UTC()})
}
