package draft

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/deploy/deploytest"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/store"
)

// opStore calls a hook before each DeploymentFinish and OperationUpdate; a
// hook's error fails the call, which then stores nothing.
type opStore struct {
	store.Store
	update func(store.OperationUpdate) error
	finish func(store.DeploymentEnd) error
}

func (s opStore) OperationUpdate(ctx context.Context, u store.OperationUpdate) (bool, error) {
	if s.update != nil {
		if err := s.update(u); err != nil {
			return false, err
		}
	}
	return s.Store.OperationUpdate(ctx, u)
}

func (s opStore) DeploymentFinish(ctx context.Context, e store.DeploymentEnd) (store.Draft, *store.Notification, error) {
	if s.finish != nil {
		if err := s.finish(e); err != nil {
			return store.Draft{}, nil, err
		}
	}
	return s.Store.DeploymentFinish(ctx, e)
}

type opsFunc func(context.Context, store.Deployment, store.Operation) error

func (f opsFunc) BeginDeployment(ctx context.Context, d store.Deployment, op store.Operation) error {
	return f(ctx, d, op)
}

func (f *deployFixture) operation(t *testing.T, id string) (store.Operation, DeployState) {
	t.Helper()
	op, err := f.st.OperationGet(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	st, err := StateOfDeployment(op)
	if err != nil {
		t.Fatal(err)
	}
	return op, st
}

func (f *deployFixture) draft(t *testing.T) store.Draft {
	t.Helper()
	d, err := f.st.Draft(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func stepNames(st DeployState) string {
	var out []string
	for _, s := range st.Steps {
		out = append(out, s.Step+":"+s.State)
	}
	return strings.Join(out, " ")
}

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

const installSteps = "test:start test:ok backup:start backup:ok install:start install:ok restart:start restart:ok wait-ready:start wait-ready:ok record:start record:ok"

// blockedRun begins a run with the helper held at the restart and returns
// the run, the operation as it is then and the release.
func (f *deployFixture) blockedRun(t *testing.T, begin func() (*Run, error)) (*Run, store.Operation, DeployState, func()) {
	t.Helper()
	started, release := make(chan struct{}, 4), make(chan struct{})
	f.h.RestartStarted, f.h.RestartRelease = started, release
	run, err := begin()
	if err != nil {
		t.Fatal(err)
	}
	<-started
	op, st := f.operation(t, run.Row.ID)
	return run, op, st, func() { close(release) }
}

func checkEnded(t *testing.T, f *deployFixture, row store.Deployment) DeployState {
	t.Helper()
	op, st := f.operation(t, row.ID)
	if op.Status != store.OperationDone || op.FinishedAt == nil || !op.FinishedAt.Equal(row.Finished) {
		t.Errorf("operation %s finished %v, row finished %v", op.Status, op.FinishedAt, row.Finished)
	}
	if got := stepNames(st); got != installSteps {
		t.Errorf("steps %q", got)
	}
	last := op.CreatedAt
	for _, s := range st.Steps {
		if s.At.Before(last) {
			t.Errorf("step %s:%s at %v, before %v", s.Step, s.State, s.At, last)
		}
		last = s.At
	}
	return st
}

func TestDeployOperation(t *testing.T) {
	f := setupDeploy(t)
	before := f.draft(t)
	got := f.stepLog()
	ctx := WithActor(context.Background(), "token-1", "bearer")
	run, op, st, release := f.blockedRun(t, func() (*Run, error) { return f.p.BeginDeploy(ctx, f.tag, f.d) })
	if op.ID != run.Row.ID || op.Kind != store.OperationDeployment || op.Status != store.OperationRunning ||
		op.Subject != run.Row.RevisionID || op.FinishedAt != nil || !op.CreatedAt.Equal(run.Row.Started) {
		t.Errorf("operation %+v, row %+v", op, run.Row)
	}
	want := DeployState{Mode: "deploy", Cause: CauseDeploy, Actor: "token-1", Via: "bearer", Base: before.BaseID,
		ExpectHead: before.HeadID, OldSHA256: sha(f.old), NewSHA256: run.Row.RenderedSHA256, Mark: deploy.MarkInstall}
	if st.Mode != want.Mode || st.Cause != want.Cause || st.Actor != want.Actor || st.Via != want.Via || st.Base != want.Base ||
		st.ExpectHead != want.ExpectHead || st.OldSHA256 != want.OldSHA256 || st.NewSHA256 != want.NewSHA256 || st.Mark != want.Mark ||
		st.Backup == "" || st.RecordOnly || st.Automatic || st.What != "" {
		t.Errorf("state %+v, want %+v", st, want)
	}
	if s := stepNames(st); !strings.HasSuffix(s, "install:ok restart:start") {
		t.Errorf("steps while running %q", s)
	}
	release()
	row, err := run.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if end := checkEnded(t, f, row); end.Backup != row.Backup {
		t.Errorf("backup %q, row %q", end.Backup, row.Backup)
	}
	if s := strings.Join(*got, " "); s != installSteps {
		t.Errorf("the caller's OnStep got %q", s)
	}

	t.Run("automatic", func(t *testing.T) {
		f := setupDeploy(t)
		ctx := WithAutomatic(context.Background(), CauseLifecycle, map[string]string{"host-1": "stale"})
		row, err := f.p.Deploy(ctx, f.tag, f.d)
		if err != nil {
			t.Fatal(err)
		}
		if _, st := f.operation(t, row.ID); st.Cause != CauseLifecycle || !st.Automatic || st.Reasons["host-1"] != "stale" {
			t.Errorf("state %+v", st)
		}
	})
}

func TestRestoreOperation(t *testing.T) {
	f := setupDeploy(t)
	imported := f.draft(t).BaseID
	first, err := f.p.Deploy(context.Background(), f.tag, f.d)
	if err != nil {
		t.Fatal(err)
	}
	newLive, before := f.live(t), f.draft(t)
	run, op, st, release := f.blockedRun(t, func() (*Run, error) {
		return f.p.BeginRestore(context.Background(), ETag(before.HeadID), imported, f.d)
	})
	if op.Status != store.OperationRunning || op.Subject != imported || op.ID == first.ID {
		t.Errorf("operation %+v", op)
	}
	if st.Mode != "restore" || st.Cause != CauseRestore || st.What != "the import revision "+imported || st.Base != before.BaseID ||
		st.ExpectHead != before.HeadID || st.OldSHA256 != sha(newLive) || st.NewSHA256 != sha(f.old) || st.Mark != deploy.MarkInstall || st.Backup == "" {
		t.Errorf("state %+v", st)
	}
	release()
	row, err := run.Wait()
	if err != nil {
		t.Fatal(err)
	}
	checkEnded(t, f, row)
}

func TestDeployOperationEnds(t *testing.T) {
	failWait := errors.New("wait failed")
	for _, c := range []struct {
		name   string
		script func(*deploytest.Helper)
		status store.DeploymentStatus
		mark   string
	}{
		{"test refused", func(h *deploytest.Helper) { h.TestResp = helperproto.Response{RC: 1, Output: "bad"} }, store.DeploymentFailed, ""},
		{"restored", func(h *deploytest.Helper) { h.WaitErrs = []error{failWait} }, store.DeploymentRestored, deploy.MarkRestore},
		{"restore failed", func(h *deploytest.Helper) { h.WaitErrs = []error{failWait, failWait} }, store.DeploymentRestoreFailed, deploy.MarkRestore},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := setupDeploy(t)
			c.script(f.h)
			row, err := f.p.Deploy(context.Background(), f.tag, f.d)
			if err == nil || row.Status != c.status {
				t.Fatalf("%+v %v", row, err)
			}
			op, st := f.operation(t, row.ID)
			if op.Status != store.OperationFailed || op.FinishedAt == nil {
				t.Errorf("operation %s finished %v", op.Status, op.FinishedAt)
			}
			if st.Mark != c.mark || st.Backup != row.Backup || (c.mark != "") != (st.Backup != "") || len(st.Steps) == 0 {
				t.Errorf("state %+v, row backup %q", st, row.Backup)
			}
		})
	}
	t.Run("interrupted by a panic", func(t *testing.T) {
		f := setupDeploy(t)
		f.h.RestartErrs = []error{panicErr{}}
		f.h.WaitErrs = []error{failWait}
		func() {
			defer func() { _ = recover() }()
			_, _ = f.p.Deploy(context.Background(), f.tag, f.d)
		}()
		rows := f.rows(t)
		if len(rows) != 1 || rows[0].Status != store.DeploymentInterrupted {
			t.Fatalf("rows %+v", rows)
		}
		if op, _ := f.operation(t, rows[0].ID); op.Status != store.OperationNeedsAttention || op.FinishedAt != nil {
			t.Errorf("operation %s finished %v", op.Status, op.FinishedAt)
		}
	})
}

// markAtRestart records the stored state at each Restart.
type markAtRestart struct {
	*deploytest.Helper
	see func()
}

func (h markAtRestart) Restart(ctx context.Context) (time.Time, error) {
	h.see()
	return h.Helper.Restart(ctx)
}

func TestMarkStoredBeforeRename(t *testing.T) {
	f := setupDeploy(t)
	f.h.WaitErrs = []error{errors.New("wait failed")}
	want, _ := f.renderedHead(t)
	var id string
	// The live file as each mark is stored: not yet replaced.
	live := map[string]string{}
	f.p.Store = opStore{Store: f.st, update: func(u store.OperationUpdate) error {
		st, err := StateOfDeployment(store.Operation{Kind: store.OperationDeployment, Result: u.Result})
		if err != nil {
			return err
		}
		if _, seen := live[st.Mark]; !seen && st.Mark != "" {
			live[st.Mark] = f.live(t)
		}
		return nil
	}}
	var atRestart []DeployState
	f.d.Helper = markAtRestart{f.h, func() {
		_, st := f.operation(t, id)
		atRestart = append(atRestart, st)
	}}
	// The Deployer's Mark returns to the action right after this: the mark
	// is stored by then, not only by a later step.
	var marked []string
	f.d.Mark = func(mark, backup string) error {
		if _, st := f.operation(t, id); st.Mark != mark || st.Backup != backup {
			t.Errorf("mark %q not stored: state has %q %q", mark, st.Mark, st.Backup)
		}
		marked = append(marked, mark)
		return nil
	}
	release := make(chan struct{})
	f.h.Release = release
	run, err := f.p.BeginDeploy(context.Background(), f.tag, f.d)
	if err != nil {
		t.Fatal(err)
	}
	id = run.Row.ID
	close(release)
	row, _ := run.Wait()
	if !slices.Equal(marked, []string{deploy.MarkInstall, deploy.MarkRestore}) {
		t.Errorf("the caller's Mark got %v", marked)
	}
	if live[deploy.MarkInstall] != f.old || live[deploy.MarkRestore] != want {
		t.Errorf("a mark was stored after its rename: %d marks", len(live))
	}
	if len(atRestart) != 2 {
		t.Fatalf("restarts %d", len(atRestart))
	}
	for i, mark := range []string{deploy.MarkInstall, deploy.MarkRestore} {
		if st := atRestart[i]; st.Mark != mark || st.Backup != row.Backup || row.Backup == "" {
			t.Errorf("at restart %d: mark %q backup %q, want %q %q", i, st.Mark, st.Backup, mark, row.Backup)
		}
	}
}

func TestMarkNotStored(t *testing.T) {
	for _, moved := range []bool{false, true} {
		f := setupDeploy(t)
		f.p.Store = opStore{Store: f.st, update: func(u store.OperationUpdate) error {
			st, _ := StateOfDeployment(store.Operation{Kind: store.OperationDeployment, Result: u.Result})
			if st.Mark == "" {
				return nil
			}
			if !moved {
				return errors.New("disk full")
			}
			// The operation is no longer running: the update finds nothing.
			op, _ := f.operation(t, u.ID)
			_, err := f.st.OperationUpdate(context.Background(), store.OperationUpdate{ID: u.ID, From: []string{store.OperationRunning},
				Status: store.OperationNeedsAttention, Result: op.Result})
			return err
		}}
		row, err := f.p.Deploy(context.Background(), f.tag, f.d)
		if !errors.Is(err, deploy.ErrMark) || row.Status != store.DeploymentFailed {
			t.Fatalf("moved %v: %+v %v", moved, row, err)
		}
		if f.live(t) != f.old || slices.Contains(f.h.CallList(), "restart") {
			t.Errorf("moved %v: the live file was touched or dhcpd restarted: %v", moved, f.h.CallList())
		}
		if rows := f.rows(t); len(rows) != 1 || rows[0].Status != store.DeploymentFailed {
			t.Errorf("moved %v: rows %+v", moved, rows)
		}
		op, st := f.operation(t, row.ID)
		if want := map[bool]string{false: store.OperationFailed, true: store.OperationNeedsAttention}[moved]; op.Status != want || st.Mark != "" {
			t.Errorf("moved %v: operation %s mark %q, want %s", moved, op.Status, st.Mark, want)
		}
	}
}

func TestStepNotStored(t *testing.T) {
	f := setupDeploy(t)
	want, _ := f.renderedHead(t)
	got := f.stepLog()
	refused := 0
	// Only the updates that store a mark succeed.
	marks := map[string]bool{}
	f.p.Store = opStore{Store: f.st, update: func(u store.OperationUpdate) error {
		st, _ := StateOfDeployment(store.Operation{Kind: store.OperationDeployment, Result: u.Result})
		if st.Mark != "" && !marks[st.Mark] {
			marks[st.Mark] = true
			return nil
		}
		refused++
		return errors.New("disk full")
	}}
	row, err := f.p.Deploy(context.Background(), f.tag, f.d)
	if err != nil || row.Status != store.DeploymentApplied || len(row.Problems) != 0 || f.live(t) != want {
		t.Fatalf("%+v %v", row, err)
	}
	if refused == 0 || strings.Join(*got, " ") != installSteps {
		t.Errorf("refused %d, caller's steps %v", refused, *got)
	}
	if op, _ := f.operation(t, row.ID); op.Status != store.OperationDone {
		t.Errorf("operation %s", op.Status)
	}
}

func TestBeginFails(t *testing.T) {
	f := setupDeploy(t)
	before := f.listing(t)
	boom := errors.New("too late")
	f.p.Ops = opsFunc(func(context.Context, store.Deployment, store.Operation) error { return boom })
	run, err := f.p.BeginDeploy(context.Background(), f.tag, f.d)
	if run != nil || !errors.Is(err, boom) || !strings.HasPrefix(err.Error(), "draft: record deployment: ") {
		t.Fatalf("run %v err %v", run, err)
	}
	if rows := f.rows(t); len(rows) != 0 || !slices.Equal(f.listing(t), before) || f.live(t) != f.old || len(f.h.CallList()) != 0 || f.p.Deploying() {
		t.Fatalf("rows %v listing %v calls %v deploying %v", rows, f.listing(t), f.h.CallList(), f.p.Deploying())
	}
	f.p.Ops = nil
	if _, err := f.p.Deploy(context.Background(), f.tag, f.d); err != nil {
		t.Fatal(err)
	}
}

// refuseEntries fails the first end that carries history entries.
func refuseEntries(calls *int) func(store.DeploymentEnd) error {
	refused := false
	return func(e store.DeploymentEnd) error {
		*calls++
		if len(e.History) > 0 && !refused {
			refused = true
			return errors.New("disk full")
		}
		return nil
	}
}

func oneEntry(a Applied) ([]store.HistoryEntry, error) {
	return []store.HistoryEntry{{ID: "h-" + a.DeploymentID, DeploymentID: a.DeploymentID, RevisionID: a.RevisionID,
		Cause: a.Cause, Time: time.Now().UTC(), Entity: "host-1", Kind: "host", Action: "changed"}}, nil
}

func (f *deployFixture) history(t *testing.T) []store.HistoryEntry {
	t.Helper()
	es, err := f.st.ListHistory(context.Background(), store.HistoryQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func TestEndAtomic(t *testing.T) {
	for _, restore := range []bool{false, true} {
		f := setupDeploy(t)
		imported := f.draft(t).BaseID
		if restore {
			if _, err := f.p.Deploy(context.Background(), f.tag, f.d); err != nil {
				t.Fatal(err)
			}
		}
		before := f.draft(t)
		calls := 0
		f.p.Store = opStore{Store: f.st, finish: refuseEntries(&calls)}
		f.p.Entries = oneEntry
		got := appliedLog(f.p)
		var row store.Deployment
		var err error
		if restore {
			row, err = f.p.Restore(context.Background(), ETag(before.HeadID), imported, f.d)
		} else {
			row, err = f.p.Deploy(context.Background(), f.tag, f.d)
		}
		if err != nil || row.Status != store.DeploymentApplied || calls != 2 {
			t.Fatalf("restore %v: %+v %v, %d ends", restore, row, err, calls)
		}
		if len(*got) != 1 || (*got)[0].HistoryStored || len(f.history(t)) != 0 {
			t.Errorf("restore %v: hook %+v, history %v", restore, *got, f.history(t))
		}
		after := f.draft(t)
		if restore {
			rb, err := f.st.Revision(context.Background(), after.BaseID)
			if err != nil || after.HeadID != after.BaseID || rb.ParentID != before.BaseID {
				t.Errorf("rollback revision %+v draft %+v %v", rb.ParentID, after, err)
			}
		} else if after.BaseID != before.HeadID || after.HeadID != before.HeadID {
			t.Errorf("draft %+v, was %+v", after, before)
		}
		if op, _ := f.operation(t, row.ID); op.Status != store.OperationDone {
			t.Errorf("operation %s", op.Status)
		}
	}
}

func TestEntriesStored(t *testing.T) {
	f := setupDeploy(t)
	var seen Applied
	f.p.Entries = func(a Applied) ([]store.HistoryEntry, error) {
		// Without the pipeline's lock.
		if !f.p.mu.TryLock() {
			return nil, errors.New("locked")
		}
		f.p.mu.Unlock()
		seen = a
		return oneEntry(a)
	}
	got := appliedLog(f.p)
	row, err := f.p.Deploy(WithActor(context.Background(), "token-1", "bearer"), f.tag, f.d)
	if err != nil {
		t.Fatal(err)
	}
	if seen.DeploymentID != row.ID || seen.RevisionID != row.RevisionID || seen.Cause != CauseDeploy || seen.Actor != "token-1" ||
		seen.Before == nil || seen.After == nil {
		t.Errorf("entries of %+v", seen)
	}
	if len(*got) != 1 || !(*got)[0].HistoryStored {
		t.Errorf("hook %+v", *got)
	}
	if es := f.history(t); len(es) != 1 || es[0].DeploymentID != row.ID {
		t.Errorf("history %+v", es)
	}

	for name, entries := range map[string]func(Applied) ([]store.HistoryEntry, error){
		"panic": func(Applied) ([]store.HistoryEntry, error) { panic("entries exploded") },
		"error": func(Applied) ([]store.HistoryEntry, error) { return nil, errors.New("no entries") },
	} {
		t.Run(name, func(t *testing.T) {
			f := setupDeploy(t)
			f.p.Entries = entries
			got := appliedLog(f.p)
			row, err := f.p.Deploy(context.Background(), f.tag, f.d)
			if err != nil || row.Status != store.DeploymentApplied {
				t.Fatalf("%+v %v", row, err)
			}
			if len(*got) != 1 || (*got)[0].HistoryStored {
				t.Errorf("hook %+v", *got)
			}
			if op, _ := f.operation(t, row.ID); op.Status != store.OperationDone {
				t.Errorf("operation %s", op.Status)
			}
		})
	}
}

func TestEndNotStored(t *testing.T) {
	full := func(store.DeploymentEnd) error { return errors.New("disk full") }
	t.Run("applied", func(t *testing.T) {
		f := setupDeploy(t)
		f.p.Store = opStore{Store: f.st, finish: full}
		row, err := f.p.Deploy(context.Background(), f.tag, f.d)
		if !errors.Is(err, ErrNotAdopted) || errors.Is(err, ErrRowNotRecorded) {
			t.Fatalf("%+v %v", row, err)
		}
		if rows := f.rows(t); rows[0].Status != store.DeploymentApplied || len(rows[0].Problems) != 1 {
			t.Errorf("rows %+v", rows)
		}
		if op, _ := f.operation(t, row.ID); op.Status != store.OperationRunning {
			t.Errorf("operation %s", op.Status)
		}
	})
	t.Run("failed", func(t *testing.T) {
		f := setupDeploy(t)
		f.h.TestResp = helperproto.Response{RC: 1, Output: "bad"}
		f.p.Store = opStore{Store: f.st, finish: full}
		row, err := f.p.Deploy(context.Background(), f.tag, f.d)
		if !errors.Is(err, deploy.ErrTestFailed) || errors.Is(err, ErrRowNotRecorded) {
			t.Fatalf("%+v %v", row, err)
		}
		if rows := f.rows(t); rows[0].Status != store.DeploymentFailed {
			t.Errorf("rows %+v", rows)
		}
		if op, _ := f.operation(t, row.ID); op.Status != store.OperationRunning {
			t.Errorf("operation %s", op.Status)
		}
	})
}

func TestStateHoldsNoSecret(t *testing.T) {
	out := "line 25: secret " + ns10Secret + ";\n" + ns10Secret + "\n"
	for name, script := range map[string]func(*deploytest.Helper){
		"applied": func(*deploytest.Helper) {},
		"test":    func(h *deploytest.Helper) { h.TestResp = helperproto.Response{RC: 1, Output: out} },
		"restore failed": func(h *deploytest.Helper) {
			e := &deploy.HelperError{Op: helperproto.OpWaitReady, RC: helperproto.RCNotRun, Output: out}
			h.WaitErrs = []error{e, e}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := setupDeploy(t)
			script(f.h)
			m, _, err := model.FromFile(f.old)
			if err != nil {
				t.Fatal(err)
			}
			secrets := []string{ns10Secret}
			for _, s := range live.KeySecrets(m) {
				secrets = append(secrets, s)
			}
			row, _ := f.p.Deploy(context.Background(), f.tag, f.d)
			op, st := f.operation(t, row.ID)
			if len(st.Steps) == 0 {
				t.Fatal("no steps stored")
			}
			for i, s := range secrets {
				if s != "" && strings.Contains(string(op.Result), s) {
					t.Errorf("secret %d is in the state", i)
				}
			}
		})
	}
}

func TestRecordOnlyOperation(t *testing.T) {
	f := setupDeploy(t)
	tag := f.profileOnly(t)
	row, err := f.p.Deploy(context.Background(), tag, f.d)
	if err != nil {
		t.Fatal(err)
	}
	op, st := f.operation(t, row.ID)
	if op.Status != store.OperationDone || !st.RecordOnly || st.Mark != "" || st.Backup != "" || stepNames(st) != "record:start record:ok" {
		t.Errorf("operation %s state %+v", op.Status, st)
	}
}
