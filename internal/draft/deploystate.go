package draft

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/store"
)

// The modes of a DeployState.
const (
	modeDeploy  = "deploy"
	modeRestore = "restore"
)

// DeployState is the stored state of a deployment's operation (store.Operation.Result). It never holds a secret or a part of the configuration.
type DeployState struct {
	Mode       string            `json:"mode"` // "deploy" or "restore"
	Cause      string            `json:"cause"`
	Actor      string            `json:"actor,omitempty"`
	Via        string            `json:"via,omitempty"`
	Automatic  bool              `json:"automatic,omitempty"`
	Reasons    map[string]string `json:"reasons,omitempty"`
	What       string            `json:"what,omitempty"` // restore only, as in the rollback revision's summary
	Base       string            `json:"base"`           // the base before
	ExpectHead string            `json:"expect_head"`    // the draft's head at the start
	OldSHA256  string            `json:"old_sha256"`     // of the live file at the start
	NewSHA256  string            `json:"new_sha256"`
	RecordOnly bool              `json:"record_only,omitempty"`
	Mark       string            `json:"mark,omitempty"` // deploy.MarkInstall or MarkRestore once stored
	Backup     string            `json:"backup,omitempty"`
	Steps      []DeployStep      `json:"steps"`
	Reason     string            `json:"reason,omitempty"` // why it needs attention
	Problems   []string          `json:"problems,omitempty"`
}

// DeployStep is one step of a deployment as it started or ended.
type DeployStep struct {
	Step  string    `json:"step"`
	State string    `json:"state"`
	At    time.Time `json:"at"`
}

// StateOfDeployment is the stored state of a deployment's operation.
func StateOfDeployment(op store.Operation) (DeployState, error) {
	if op.Kind != store.OperationDeployment {
		return DeployState{}, fmt.Errorf("draft: operation %s is not a deployment", op.ID)
	}
	var st DeployState
	if err := json.Unmarshal(op.Result, &st); err != nil {
		return DeployState{}, fmt.Errorf("draft: decode the state of deployment %s: %w", op.ID, err)
	}
	return st, nil
}

// deployRun is the one writer of an open deployment's operation.
type deployRun struct {
	ctx   context.Context // never cancelled
	store store.Store
	log   *slog.Logger
	id    string

	mu     sync.Mutex
	status string // the operation's status; "" is running
	state  DeployState
	closed bool // the operation has ended: nothing more is stored
}

// current is the operation's status.
func (r *deployRun) current() string {
	return cmp.Or(r.status, store.OperationRunning)
}

// update is the change that gives the operation status and the state. It can
// be stored from the status it has now.
func (r *deployRun) update(status string, finished *time.Time) (*store.OperationUpdate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := json.Marshal(r.state)
	if err != nil {
		return nil, err
	}
	return &store.OperationUpdate{ID: r.id, From: []string{r.current()}, Status: status, Result: b, FinishedAt: finished}, nil
}

// clearReason forgets why the operation needed attention.
func (r *deployRun) clearReason() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state.Reason, r.state.Problems = "", nil
}

// isClosed reports whether this writer ended the operation.
func (r *deployRun) isClosed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

// marked reports whether a mark is stored: the live file may have changed.
func (r *deployRun) marked() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.Mark != ""
}

// save stores the state in the open operation. The caller holds r.mu.
func (r *deployRun) save() error {
	b, err := json.Marshal(r.state)
	if err != nil {
		return err
	}
	done, err := r.store.OperationUpdate(r.ctx, store.OperationUpdate{ID: r.id, From: []string{r.current()},
		Status: r.current(), Result: b})
	if err == nil && !done {
		err = store.ErrOperationMoved
	}
	return err
}

// mark is the Deployer's Mark: the action it names waits for it to be stored.
func (r *deployRun) mark(mark, backup string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	oldMark, oldBackup := r.state.Mark, r.state.Backup
	r.state.Mark, r.state.Backup = mark, backup
	if err := r.save(); err != nil {
		r.state.Mark, r.state.Backup = oldMark, oldBackup
		return err
	}
	return nil
}

// step is the Deployer's OnStep. A step that cannot be stored does not matter.
func (r *deployRun) step(step, state string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.state.Steps = append(r.state.Steps, DeployStep{Step: step, State: state, At: time.Now().UTC()})
	if err := r.save(); err != nil {
		r.log.Debug("deployment step not stored", "deployment", r.id, "step", step, "state", state,
			"error_type", fmt.Sprintf("%T", err))
	}
}

// end is the update that ends the operation as row ended. recorded adds the
// record step's success, which the transaction that stores it is.
func (r *deployRun) end(row store.Deployment, recorded bool) (*store.OperationUpdate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.state
	if recorded {
		st.Steps = append(st.Steps[:len(st.Steps):len(st.Steps)],
			DeployStep{Step: deploy.StepRecord, State: deploy.StepOK, At: time.Now().UTC()})
	}
	b, err := json.Marshal(st)
	if err != nil {
		return nil, err
	}
	status := store.OperationFailed
	if row.Status == store.DeploymentApplied {
		status = store.OperationDone
	}
	return &store.OperationUpdate{ID: r.id, From: []string{r.current()}, Status: status, Result: b,
		FinishedAt: new(row.Finished)}, nil
}

// close stops the storing of steps: the operation has ended.
func (r *deployRun) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
}
