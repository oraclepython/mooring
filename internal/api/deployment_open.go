package api

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
)

// Deployments and restores as operations: their beginning and end as the
// server sees them, the durable workflow's part, and the looks. Nothing here
// replaces the live file or restarts dhcpd.

// answerReadWait bounds the read of an operation after its answer.
const answerReadWait = 5 * time.Second

// deploymentOps begins a deployment's row and operation (durable.Operations).
type deploymentOps interface {
	BeginDeployment(context.Context, store.Deployment, store.Operation) error
}

// openDeployments is what the Server knows of deployments that have not ended.
type openDeployments struct {
	ops  deploymentOps   // nil: the pipeline's store
	stop context.Context // ends with the stop signal; nil: never
	look func()          // starts Relook in the background; nil: no looks

	mu      sync.Mutex
	begun   map[string]bool // begun by this process, their end not yet told
	moved   chan struct{}   // closed when a deployment's operation may have changed
	looking bool
	again   bool
	missed  bool // a look found the pipeline busy: look when that ends

	answers map[string]string // the answer that runs, by deployment id

	noHelper sync.Once
}

// SetDeploymentOps sets what begins a deployment's row and operation; call it
// before serving.
func (s *Server) SetDeploymentOps(o deploymentOps) { s.open.ops = o }

// SetStop gives the context that ends with the stop signal: it ends a look
// that waits for dhcpd. Call it before serving.
func (s *Server) SetStop(ctx context.Context) { s.open.stop = ctx }

// SetLook sets what starts Relook in the background; call it before serving.
func (s *Server) SetLook(look func()) { s.open.look = look }

// LookAgain asks for another look at the deployment that waits for an answer.
func (s *Server) LookAgain() {
	if s.open.look != nil {
		s.open.look()
	}
}

// hookDeployments gives p the server's hooks for open deployments.
func (s *Server) hookDeployments(p *draft.Pipeline) {
	p.Ops = beginDeployment{s}
	p.Entries = s.historyEntries
	p.Attention = s.deploymentAttention
	p.Told = s.deploymentTold
	p.OnDeployEnd(s.deploymentsEnded)
	p.OnDeployEnd(s.lookIfMissed)
}

// beginDeployment is the pipeline's Ops: it tells of the new operation.
type beginDeployment struct{ s *Server }

func (b beginDeployment) BeginDeployment(ctx context.Context, d store.Deployment, op store.Operation) error {
	s := b.s
	begin := s.pipeline.Store.DeploymentBegin
	if s.open.ops != nil {
		begin = s.open.ops.BeginDeployment
	}
	if err := begin(ctx, d, op); err != nil {
		return err
	}
	s.open.mu.Lock()
	if s.open.begun == nil {
		s.open.begun = map[string]bool{}
	}
	s.open.begun[op.ID] = true
	s.open.mu.Unlock()
	s.publishOperation(op.ID, store.OperationDeployment, store.OperationRunning, "")
	return nil
}

// forgetBegun drops id and reports whether it was still to be told of.
func (s *Server) forgetBegun(id string) bool {
	s.open.mu.Lock()
	defer s.open.mu.Unlock()
	was := s.open.begun[id]
	delete(s.open.begun, id)
	return was
}

// deploymentAttention is the pipeline's Attention.
func (s *Server) deploymentAttention(row store.Deployment, st draft.DeployState) *store.Notification {
	title := "A deployment needs your answer"
	if st.Mode == "restore" {
		title = "A restore needs your answer"
	}
	return new(s.newNotification("deployment-attention", "error", title, row.ID, map[string]any{"operation": row.ID,
		"deployment": row.ID, "revision": row.RevisionID, "reason": st.Reason, "problems": maskLines(st.Problems)}))
}

// deploymentTold is the pipeline's Told. It runs while the deploying flag is
// held, so it calls nothing of the pipeline.
func (s *Server) deploymentTold(id, status string, n *store.Notification) {
	s.forgetBegun(id)
	if n != nil {
		s.publishNotification(*n)
	}
	s.publishOperation(id, store.OperationDeployment, status, "")
	s.signalDeployments()
}

// deploymentsEnded tells of the runs that ended by themselves: Told does not.
func (s *Server) deploymentsEnded(string) {
	s.open.mu.Lock()
	ids := slices.Collect(maps.Keys(s.open.begun))
	s.open.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, id := range ids {
		op, err := s.store.OperationGet(ctx, id)
		if err != nil || op.Status == store.OperationRunning {
			continue
		}
		if s.forgetBegun(id) {
			s.publishOperation(id, store.OperationDeployment, op.Status, "")
		}
	}
	s.signalDeployments()
}

// deploymentsMoved is closed when a deployment's operation may next have
// changed; take it before reading the operation.
func (s *Server) deploymentsMoved() <-chan struct{} {
	s.open.mu.Lock()
	defer s.open.mu.Unlock()
	if s.open.moved == nil {
		s.open.moved = make(chan struct{})
	}
	return s.open.moved
}

func (s *Server) signalDeployments() {
	s.open.mu.Lock()
	defer s.open.mu.Unlock()
	if s.open.moved != nil {
		close(s.open.moved)
		s.open.moved = nil
	}
}

// deploymentOp is the operation of the deployment id; found is false for a row
// without one. open reports that it has not ended.
func (s *Server) deploymentOp(ctx context.Context, id string) (op store.Operation, found, open bool, err error) {
	op, err = s.store.OperationGet(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return op, false, false, nil
	}
	if err != nil || op.Kind != store.OperationDeployment {
		return op, false, false, err
	}
	return op, true, op.Status == store.OperationRunning || op.Status == store.OperationNeedsAttention, nil
}

// awaitDeploymentEnd returns once the deployment id has no open operation.
func (s *Server) awaitDeploymentEnd(ctx context.Context, id string) (op store.Operation, found bool, err error) {
	for {
		moved := s.deploymentsMoved()
		op, found, open, err := s.deploymentOp(ctx, id)
		if err != nil || !open {
			return op, found, err
		}
		select {
		case <-moved:
		case <-ctx.Done():
			return op, found, context.Cause(ctx)
		}
	}
}

// DeploymentWait is the durable workflow's wait: it returns once the
// deployment's operation is no longer running (draft.Pipeline.EndDeployment).
// Without a helper it cannot be decided and the wait lasts until ctx ends.
func (s *Server) DeploymentWait(ctx context.Context, id string) error {
	d, err := s.deployer()
	if err != nil {
		op, found, _, err := s.deploymentOp(ctx, id)
		if err != nil || !found || op.Status != store.OperationRunning {
			return err
		}
		s.open.noHelper.Do(func() {
			s.log.Warn("a deployment is still open; it is decided once the helper is configured", "deployment", id)
		})
		<-ctx.Done()
		return context.Cause(ctx)
	}
	// The stop ends a look, never the wait for a run of this process, which
	// the stop waits for.
	look, stop := ctx, s.open.stop
	if stop != nil && !s.pipeline.RunsHere(id) {
		c, cancel := context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(stop, cancel)()
		look = c
	}
	err = s.pipeline.EndDeployment(look, id, d)
	if err != nil && ctx.Err() == nil && look.Err() != nil {
		// The next start decides.
		<-ctx.Done()
		return context.Cause(ctx)
	}
	return err
}

// DeploymentClose only confirms the end, which the pipeline wrote.
func (s *Server) DeploymentClose(ctx context.Context, tx store.SQLTx, id string) error {
	op, err := s.dnsOps.store.OperationGetIn(ctx, tx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if op.Status == store.OperationRunning {
		return errors.New("api: the deployment's operation is still running")
	}
	return nil
}

// missedLook has the look made when what holds the pipeline ends, or at once
// when it just has: then lookIfMissed may have come too early.
func (s *Server) missedLook() {
	s.open.mu.Lock()
	defer s.open.mu.Unlock()
	s.open.missed = true
	if !s.pipeline.Deploying() {
		s.open.missed, s.open.again = false, true
	}
}

// lookIfMissed makes the look that found the pipeline busy.
func (s *Server) lookIfMissed(string) {
	s.open.mu.Lock()
	missed := s.open.missed
	s.open.missed = false
	s.open.mu.Unlock()
	if missed {
		s.LookAgain()
	}
}

// Relook looks again at the deployment that waits for an answer. One runs at
// a time: a call during it returns at once and it looks once more.
func (s *Server) Relook(ctx context.Context) {
	s.open.mu.Lock()
	if s.open.looking {
		s.open.again = true
		s.open.mu.Unlock()
		return
	}
	s.open.looking = true
	for {
		s.open.again = false
		s.open.mu.Unlock()
		if d, err := s.deployer(); err == nil {
			err := s.pipeline.Relook(ctx, d)
			if errors.Is(err, draft.ErrDeploymentRunning) {
				s.missedLook()
			} else if err != nil && ctx.Err() == nil {
				s.log.Warn("the deployment could not be looked at again", "err_type", errType(err))
			}
		}
		s.open.mu.Lock()
		if !s.open.again || ctx.Err() != nil {
			break
		}
	}
	s.open.looking = false
	s.open.mu.Unlock()
}
