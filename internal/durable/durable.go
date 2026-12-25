// Package durable runs Mooring's operations through DBOS: what an operation
// writes and DBOS's own record of it commit in one transaction of mooring.db,
// so after a crash an operation is completely in or completely absent.
package durable

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/gob"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	_ "github.com/dbos-inc/dbos-transact-golang/dbos/driver/sqlite" // SQLite system database

	"github.com/oraclepython/mooring/internal/store"
)

// workflowVersion is DBOS's application version. Raise it only when the
// workflow's steps change. It must not be the build version: DBOS recovers
// only its own version's work, so every upgrade would leave work behind.
const workflowVersion = "1"

const (
	// maxWait is how long Do waits for the database to let the save begin.
	// DBOS retries a locked database without end, and the caller holds its
	// lock meanwhile. No save begins, or begins again, after it.
	maxWait    = 10 * time.Second
	pruneBatch = 500
	// recoveryWait bounds Start's wait for one recovered operation.
	recoveryWait = 30 * time.Second
	// retryWait is the pause before a failed Wait or Close is tried again.
	retryWait = time.Minute
	// maxIDs is how many ids one log line names.
	maxIDs = 20

	operationName = "operation"
)

// ErrTooLate is Do's error when the save could not begin in time: nothing was
// saved and nothing will be.
var ErrTooLate = errors.New("the operation could not be saved in time; nothing was applied")

// notSaved is the only error DBOS is given, so no reason, which may hold a
// secret, reaches its tables.
type notSaved struct{ Message string }

func (e notSaved) Error() string { return e.Message }

func init() { gob.Register(notSaved{}) }

var errNotSaved = notSaved{"the operation was not saved"}

var errCloseNotSaved = notSaved{"the outcome was not saved"}

var errNotRun = errors.New("the save did not run")

// Save writes everything of one operation in tx, which DBOS commits. It must
// not commit, wait or call out. It runs again when the transaction has to be
// retried.
type Save func(ctx context.Context, tx store.SQLTx) error

// Follow finishes the operations begun with Runner.Begin.
type Follow struct {
	// Ready is closed when Wait and Close may be called: recovered operations wait for it.
	Ready <-chan struct{}
	// Wait returns nil when the operation's outside work has ended. It may run again after a restart.
	Wait func(ctx context.Context, id string) error
	// Close writes the outcome in tx, which DBOS commits. It may run again if the transaction is retried.
	Close func(ctx context.Context, tx store.SQLTx, id string) error
	// Closed is called after that commit; it is not repeated after a crash.
	Closed func(id string)
}

// Config is what Start needs; every field but Follow is required.
type Config struct {
	DB  *sql.DB
	Log *slog.Logger
	// Abandoned closes an operation a stopped process left behind.
	Abandoned func(ctx context.Context, tx store.SQLTx, id string) error
	// Follow is needed by Begin only.
	Follow Follow
}

// Runner runs operations. Make one with Start.
type Runner struct {
	dbos       dbos.Context
	source     *dbos.DataSource
	log        *slog.Logger
	abandoned  func(ctx context.Context, tx store.SQLTx, id string) error
	stopping   atomic.Bool
	jobs       sync.Map // id → *job; never given to DBOS
	maxWait    time.Duration
	pruneBatch int
	follow     Follow
	retryWait  time.Duration
}

// job is one Do or Begin in flight. It stays in Runner.jobs until its save's step ended.
type job struct {
	save     Save
	deadline time.Time     // the save does not begin after it
	done     chan struct{} // closed when the step's transaction has ended

	mu             sync.Mutex // begin and giveUp exclude each other
	begun, givenUp bool

	// Written by the workflow, read after done is closed.
	saved   bool
	err     error // the Save's
	stepErr error // DBOS's
}

// begin reports whether the save may run.
func (j *job) begin() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.givenUp || !time.Now().Before(j.deadline) {
		return false
	}
	j.begun = true
	return true
}

// giveUp makes sure the save never runs, unless it began already.
func (j *job) giveUp() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.begun {
		j.givenUp = true
	}
	return j.givenUp
}

// outcome is Do's and Begin's answer once done is closed.
func (j *job) outcome(id string) error {
	switch {
	case j.saved:
		return nil
	case j.err != nil:
		return j.err
	}
	return fmt.Errorf("durable: operation %s: %w", id, j.stepErr)
}

// Start launches DBOS on cfg.DB. Operations a stopped process left behind are
// closed through cfg.Abandoned before it returns. ctx's cancellation does not
// reach DBOS: end the Runner with Stop.
func Start(ctx context.Context, cfg Config) (*Runner, error) {
	for _, v := range os.Environ() {
		if name, _, _ := strings.Cut(v, "="); strings.HasPrefix(name, "DBOS_") {
			return nil, fmt.Errorf("the environment variable %s is set: DBOS variables can redirect or rename it; unset it", name)
		}
	}
	r := &Runner{log: cfg.Log, abandoned: cfg.Abandoned, maxWait: maxWait, pruneBatch: pruneBatch,
		follow: cfg.Follow, retryWait: retryWait}
	log := slog.New(dbosHandler{cfg.Log.Handler(), &r.stopping}).With("component", "dbos")
	c, err := dbos.NewContext(context.WithoutCancel(ctx), dbos.Config{AppName: "mooring", ExecutorID: "mooring-api",
		ApplicationVersion: workflowVersion, SQLiteSystemDB: cfg.DB, Logger: log})
	if err != nil {
		return nil, err
	}
	r.dbos = c
	if err := r.launch(cfg.DB); err != nil {
		return nil, errors.Join(err, r.Stop(5*time.Second))
	}
	if err := r.settle(); err != nil {
		return nil, errors.Join(err, r.Stop(5*time.Second))
	}
	return r, nil
}

func (r *Runner) launch(db *sql.DB) error {
	source, err := dbos.NewDataSource(r.dbos, db)
	if err != nil {
		return err
	}
	r.source = source
	dbos.RegisterWorkflow(r.dbos, r.operation, dbos.WithWorkflowName(operationName))
	// It may be open through any number of restarts: the default limit of
	// recoveries would end it in silence. A negative one is never reached.
	dbos.RegisterWorkflow(r.dbos, r.hostDNS, dbos.WithWorkflowName("host-dns"), dbos.WithMaxRecoveryAttempts(-1))
	return dbos.Launch(r.dbos)
}

// settle waits for the operations Launch recovers, but not for the followed
// ones, which may be open for hours. It warns of those that another version
// left, which DBOS never runs.
func (r *Runner) settle() error {
	open, err := dbos.ListWorkflows(r.dbos,
		dbos.WithFilterStatus(dbos.WorkflowStatusPending, dbos.WorkflowStatusEnqueued, dbos.WorkflowStatusDelayed),
		dbos.WithFilterLoadInput(false), dbos.WithFilterLoadOutput(false))
	if err != nil {
		return fmt.Errorf("list open operations: %w", err)
	}
	var left []string
	for _, w := range open {
		if w.ApplicationVersion != workflowVersion {
			left = append(left, w.ID)
			continue
		}
		if w.Name != operationName {
			continue
		}
		h, err := dbos.RetrieveWorkflow[bool](r.dbos, w.ID)
		if err == nil {
			_, err = h.GetResult(dbos.WithHandleTimeout(recoveryWait), dbos.WithHandlePollingInterval(50*time.Millisecond))
		}
		if err != nil {
			r.log.Error("an operation left by a stopped process could not be closed", "id", w.ID, "err", err)
		}
	}
	if len(left) > 0 {
		r.log.Warn("operations left by another version of Mooring will not run",
			"count", len(left), "ids", left[:min(len(left), maxIDs)])
	}
	return nil
}

// operation is the workflow of Do: it saves the operation id in one step.
func (r *Runner) operation(ctx dbos.Context, id string) (bool, error) {
	return r.saveStep(ctx, id, r.abandon)
}

// saveStep runs the save of id's job in the step "save", and tells a waiting Do
// or Begin as soon as that step is committed or has failed. Without a job the
// workflow was recovered and lost decides.
func (r *Runner) saveStep(ctx dbos.Context, id string, lost func(context.Context, store.SQLTx, string) (bool, error)) (saved bool, err error) {
	if v, ok := r.jobs.Load(id); ok {
		j := v.(*job)
		defer func() {
			j.saved, j.stepErr = saved, err
			r.jobs.CompareAndDelete(id, j)
			close(j.done)
		}()
	}
	return dbos.RunAsTransaction(ctx, r.source, func(c context.Context, tx dbos.Tx) (bool, error) {
		saved, err := r.step(c, dbos.SQLTx(tx), id, lost)
		if err != nil {
			return false, errNotSaved
		}
		return saved, nil
	}, dbos.WithStepName("save"))
}

// abandon closes the operation of Do whose save died with its process.
func (r *Runner) abandon(ctx context.Context, tx store.SQLTx, id string) (bool, error) {
	if err := r.abandoned(ctx, tx, id); err != nil {
		r.log.Error("abandoned operation not recorded", "id", id, "err", err)
		return false, err
	}
	r.log.Warn("operation abandoned by a stopped process; nothing was applied", "id", id)
	return true, nil
}

func (r *Runner) step(ctx context.Context, tx store.SQLTx, id string,
	lost func(context.Context, store.SQLTx, string) (bool, error)) (saved bool, err error) {
	v, ok := r.jobs.Load(id)
	if !ok { // recovered: the Save died with its process
		return lost(ctx, tx, id)
	}
	j := v.(*job)
	defer func() {
		// The panic's value may hold a secret: only the stack is logged.
		if recover() != nil {
			r.log.Error("saving an operation panicked", "id", id, "stack", string(debug.Stack()))
			err = errors.New("saving the operation panicked")
		}
		j.err = err
	}()
	if !j.begin() {
		return false, ErrTooLate
	}
	err = j.save(ctx, tx)
	return err == nil, err
}

// Do runs save and commits what it wrote together with DBOS's record of the
// operation id. It returns nil as soon as that is committed, also when DBOS
// then fails to mark the operation finished, which the next Start does. It
// returns save's error unchanged, ErrTooLate when the database did not let
// save begin within maxWait, and refuses an empty or an already used id. It
// takes no context: once save has begun it waits for its outcome.
func (r *Runner) Do(id string, save Save) error {
	return r.submit(id, save, r.operation)
}

// Begin is Do for an operation that is not finished when it is saved: it
// promises about save what Do does and returns at save's commit. The operation
// then stays open, across restarts, until Config.Follow has waited for it and
// closed it.
func (r *Runner) Begin(id string, save Save) error {
	if r.follow.Ready == nil || r.follow.Wait == nil || r.follow.Close == nil {
		return errors.New("durable: Begin needs Config.Follow")
	}
	return r.submit(id, save, r.hostDNS)
}

// submit saves the operation id through the workflow wf.
func (r *Runner) submit(id string, save Save, wf dbos.Workflow[string, bool]) error {
	if id == "" {
		return errors.New("durable: an operation needs an id")
	}
	j := &job{save: save, deadline: time.Now().Add(r.maxWait), done: make(chan struct{})}
	late := time.NewTimer(r.maxWait)
	defer late.Stop()
	if _, running := r.jobs.LoadOrStore(id, j); running {
		return fmt.Errorf("durable: operation %s is already running", id)
	}
	// Its own goroutine: DBOS waits for a locked database before the step.
	ended := make(chan error, 1)
	go func() { ended <- r.run(id, j, wf) }()
	for {
		select {
		case <-j.done:
			return j.outcome(id)
		case <-late.C:
			if j.giveUp() {
				return ErrTooLate
			}
		case err := <-ended:
			// The step did not run, or a stop cut the wait for it short.
			select {
			case <-j.done:
			default:
				if j.giveUp() {
					return fmt.Errorf("durable: operation %s: %w", id, cmp.Or(err, errNotRun))
				}
				<-j.done
			}
			return j.outcome(id)
		}
	}
}

// run runs the workflow wf of j to its end.
func (r *Runner) run(id string, j *job, wf dbos.Workflow[string, bool]) error {
	h, err := dbos.RunWorkflow(r.dbos, wf, id, dbos.WithWorkflowID(id),
		dbos.WithWorkflowIDReusePolicy(dbos.WorkflowIDReusePolicyReject))
	if err != nil {
		r.jobs.CompareAndDelete(id, j) // there is no workflow to do it
		return err
	}
	if _, err = h.GetResult(); err == nil {
		return nil
	}
	select {
	case <-j.done:
		if j.saved && !r.stopping.Load() {
			r.log.Error("operation saved, but DBOS could not close its record; it is closed at the next start",
				"id", id, "err", err)
		}
	default:
	}
	return err
}

// Prune deletes DBOS's records of the operations completed before before and
// returns how many.
func (r *Runner) Prune(ctx context.Context, before time.Time) (int, error) {
	var n int
	for {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		old, err := dbos.ListWorkflows(r.dbos, dbos.WithFilterCompletedBefore(before),
			dbos.WithFilterLimit(r.pruneBatch), dbos.WithFilterLoadInput(false), dbos.WithFilterLoadOutput(false))
		if err != nil || len(old) == 0 {
			return n, err
		}
		ids := make([]string, len(old))
		for i, w := range old {
			ids[i] = w.ID
		}
		if err := dbos.DeleteWorkflows(r.dbos, ids); err != nil {
			return n, err
		}
		n += len(ids)
		if len(ids) < r.pruneBatch {
			return n, nil
		}
	}
}

// Stop ends DBOS, waiting at most timeout for each of its parts. The database
// stays open.
func (r *Runner) Stop(timeout time.Duration) error {
	r.stopping.Store(true)
	return dbos.Shutdown(r.dbos, timeout)
}

// dbosHandler passes on DBOS's log records: INFO as DEBUG and, once the stop
// began, everything as DEBUG (DBOS reports its own cancelling as an error).
type dbosHandler struct {
	slog.Handler
	stopping *atomic.Bool
}

func (h dbosHandler) level(l slog.Level) slog.Level {
	if l == slog.LevelInfo || h.stopping.Load() {
		return slog.LevelDebug
	}
	return l
}

func (h dbosHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.Handler.Enabled(ctx, h.level(l))
}

func (h dbosHandler) Handle(ctx context.Context, rec slog.Record) error {
	level := h.level(rec.Level)
	if !h.Handler.Enabled(ctx, level) {
		return nil
	}
	rec.Level = level
	return h.Handler.Handle(ctx, rec)
}

func (h dbosHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return dbosHandler{h.Handler.WithAttrs(a), h.stopping}
}

func (h dbosHandler) WithGroup(name string) slog.Handler {
	return dbosHandler{h.Handler.WithGroup(name), h.stopping}
}
