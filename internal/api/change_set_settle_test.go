package api

// How a change set ends after a restart, a reconcile, a reset or a
// deployment by a person.

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/deploy/deploytest"
	"github.com/oraclepython/mooring/internal/store"
)

// stillOpen settles and checks that the change set keeps its question.
func (f *csFx) stillOpen(t *testing.T, id, reason string) {
	t.Helper()
	if err := f.srv.settleChangeSets(t.Context()); err != nil {
		t.Fatal(err)
	}
	if op, st := f.op(t, id); op.Status != store.OperationNeedsAttention || st.Reason != reason || op.FinishedAt != nil {
		t.Fatalf("operation %+v state %+v, want needs_attention %s", op, st, reason)
	}
}

// reconcileHost adds a host to the live file by hand and reconciles.
func (f *csFx) reconcileHost(t *testing.T, host, mac string) {
	t.Helper()
	f.writeLive(t, f.liveNow(t)+"host "+host+" {\n  hardware ethernet "+mac+";\n}\n")
	body(t, f.reconcileNow(t), 201)
}

func (f *csFx) reconcileNow(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	return f.do("POST", "/v1/reconcile", f.authHdr(), "", "If-Match", f.etagNow(t))
}

func (f *csFx) writeLive(t *testing.T, content string) {
	t.Helper()
	if err := os.WriteFile(f.path, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
}

func (f *csFx) deployByPerson(t *testing.T) string {
	t.Helper()
	return body(t, f.deploy(f.etagNow(t)), 201)["id"].(string)
}

func (f *csFx) resetDraft(t *testing.T) {
	t.Helper()
	if _, err := f.srv.pipeline.Reset(t.Context(), f.etagNow(t)); err != nil {
		t.Fatal(err)
	}
}

func (f *csFx) settled(t *testing.T, id, status, reason, deployment string) {
	t.Helper()
	if err := f.srv.settleChangeSets(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.closedAs(t, id, status, reason, deployment)
}

func TestSettleReconcileKeepsOpen(t *testing.T) {
	const mac1, mac2 = "02:00:00:00:00:91", "02:00:00:00:00:92"
	t.Run("then deployed", func(t *testing.T) {
		f, id := stoppedCS(t)
		f.reconcileHost(t, "hand1", mac1)
		f.stillOpen(t, id, reasonNotDeployed)
		for _, a := range []string{answerDeploy, answerDiscard} {
			if w := f.resolve(id, a); w.Code != 409 || problemCode(t, w.Body.String()) != "draft_changed" {
				t.Errorf("%s: %d %s", a, w.Code, w.Body.String())
			}
		}
		for _, k := range []string{"replayed", "before"} {
			if _, ok := body(t, f.do("GET", "/v1/operations/"+id, f.authHdr(), ""), 200)[k]; ok {
				t.Errorf("the API shows %s", k)
			}
		}
		dep := f.deployByPerson(t)
		f.settled(t, id, "done", "deployed_otherwise", dep)
	})
	t.Run("twice", func(t *testing.T) {
		f, id := stoppedCS(t)
		f.reconcileHost(t, "hand1", mac1)
		f.reconcileHost(t, "hand2", mac2)
		f.stillOpen(t, id, reasonNotDeployed)
		dep := f.deployByPerson(t)
		f.settled(t, id, "done", "deployed_otherwise", dep)
	})
	t.Run("edited, then deployed", func(t *testing.T) {
		f, id := stoppedCS(t)
		f.reconcileHost(t, "hand1", mac1)
		patchDomain(t, f.fixture, f.etagNow(t))
		f.stillOpen(t, id, reasonNotDeployed)
		dep := f.deployByPerson(t)
		f.settled(t, id, "done", "deployed_otherwise", dep)
	})
	t.Run("reset", func(t *testing.T) {
		f, id := stoppedCS(t)
		f.reconcileHost(t, "hand1", mac1)
		f.resetDraft(t)
		f.settled(t, id, "cancelled", "discarded_otherwise", "")
	})
}

// The reconcile and the note of what it replayed are one step for whoever
// decides about the change sets.
func TestSettleReconcileWaitsForAnswering(t *testing.T) {
	f, _ := stoppedCS(t)
	f.writeLive(t, f.liveNow(t)+"host hand1 {\n  hardware ethernet 02:00:00:00:00:91;\n}\n")
	before, tag := f.draftNow(t), f.etagNow(t)
	f.srv.changes.answering.Lock()
	done := make(chan int)
	go func() { done <- f.do("POST", "/v1/reconcile", f.authHdr(), "", "If-Match", tag).Code }()
	var code int
	select {
	case code = <-done:
		t.Error("the reconcile did not wait while the change sets were being decided")
		f.srv.changes.answering.Unlock()
	case <-time.After(5 * time.Second):
		if d := f.draftNow(t); d.HeadID != before.HeadID {
			t.Error("the draft was rebased while the change sets were being decided")
		}
		f.srv.changes.answering.Unlock()
		code = <-done
	}
	if code != 201 {
		t.Errorf("reconcile: %d", code)
	}
}

type noOperationUpdate struct{ store.Store }

func (noOperationUpdate) OperationUpdate(context.Context, store.OperationUpdate) (bool, error) {
	return false, errors.New("disk full")
}

func TestSettleReconcileNoteNotStored(t *testing.T) {
	f, _ := stoppedCS(t)
	f.writeLive(t, f.liveNow(t)+"host hand1 {\n  hardware ethernet 02:00:00:00:00:91;\n}\n")
	f.srv.store = noOperationUpdate{f.srv.store}
	if w := f.reconcileNow(t); w.Code != 201 {
		t.Fatalf("reconcile: %d %s", w.Code, w.Body.String())
	}
	if log := f.logs.String(); !strings.Contains(log, "open change sets not marked after the reconcile") {
		t.Errorf("not logged: %s", log)
	}
}

func TestSettleInterruptedReset(t *testing.T) {
	for _, c := range []struct {
		name, want string
		live       func(t *testing.T, f *csFx)
	}{
		{"live holds the change", "done", func(*testing.T, *csFx) {}},
		{"live does not", "cancelled", func(t *testing.T, f *csFx) { f.writeLive(t, string(f.old)) }},
		{"live unreadable", "cancelled", func(t *testing.T, f *csFx) {
			if err := os.Remove(f.path); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, id := interruptedCS(t)
			f.resetDraft(t)
			f.stillOpen(t, id, reasonInterrupted)
			c.live(t, f)
			m := body(t, f.resolve(id, "acknowledge"), 200)
			if m["status"] != c.want || m["reason"] != "acknowledged" {
				t.Errorf("view %v, want %s", m, c.want)
			}
			if logged := strings.Contains(f.logs.String(), "live file not read for the acknowledge"); logged != (c.name == "live unreadable") {
				t.Errorf("logged %v", logged)
			}
		})
	}
}

func TestSettleInterruptedThenDeployed(t *testing.T) {
	f, id := interruptedCS(t)
	f.writeLive(t, string(f.old))
	// A new process with its own helper: the old one's restart still hangs.
	f.h = &deploytest.Helper{Dir: f.dir, Live: "dhcpd.conf"}
	f.restart(t)
	f.open()
	dep := f.deployByPerson(t)
	if err := f.srv.settleChangeSets(t.Context()); err != nil {
		t.Fatal(err)
	}
	if op, st := f.op(t, id); op.Status != store.OperationDone || st.Reason != "deployed_otherwise" || st.Deployment != dep || op.FinishedAt == nil {
		t.Errorf("operation %+v state %+v", op, st)
	}
}

// onDeployHook runs act once, before the change set's own BeginDeploy.
func (f *csFx) onDeployHook(act func()) {
	var once atomic.Bool
	f.srv.changes.deployHook = func(context.Context) {
		if once.CompareAndSwap(false, true) {
			act()
		}
	}
}

func TestChangeSetPersonDeploysFirst(t *testing.T) {
	f := newCSDNSFx(t)
	var w *httptest.ResponseRecorder
	f.onDeployHook(func() {
		d, err := f.st.Draft(context.Background())
		if err != nil {
			t.Error(err)
			return
		}
		w = f.deploy(`"` + d.HeadID + `"`)
	})
	id := f.moveH1(t)
	op, st := f.ended(t, id)
	ds := f.deployments(t)
	if w.Code != 201 || len(ds) != 1 || op.Status != store.OperationDone || st.Deployment != ds[0].ID ||
		st.Stage != stageDNS || st.Problem != nil || !f.hasNewRecords() {
		t.Errorf("person %d, operation %+v state %+v", w.Code, op, st)
	}
	f.noNotes(t)
}

type listSignal struct {
	store.Store
	armed  atomic.Bool
	listed chan struct{}
}

func (s *listSignal) DeploymentList(ctx context.Context) ([]store.Deployment, error) {
	rows, err := s.Store.DeploymentList(ctx)
	if s.armed.CompareAndSwap(true, false) {
		close(s.listed)
	}
	return rows, err
}

func TestChangeSetPersonDeploymentStillRunning(t *testing.T) {
	f := newCSDNSFx(t)
	started, gate, person := make(chan struct{}, 4), make(chan struct{}), make(chan int, 1)
	f.h.RestartStarted, f.h.RestartRelease = started, gate
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	spy := &listSignal{Store: f.srv.store, listed: make(chan struct{})}
	f.srv.store = spy
	f.onDeployHook(func() {
		d, err := f.st.Draft(context.Background())
		if err != nil {
			t.Error(err)
			return
		}
		go func() { person <- f.deploy(`"` + d.HeadID + `"`).Code }()
		<-started
		spy.armed.Store(true)
	})
	id := f.moveH1(t)
	opWait(t, "the refusal is looked at", func() bool {
		select {
		case <-spy.listed:
			return true
		default:
			op, _ := f.op(t, id)
			return op.Status != store.OperationRunning
		}
	})
	f.stop()
	if op, st := f.op(t, id); op.Status != store.OperationRunning || st.Outcome != "" || st.Stage != stageDeploying {
		t.Fatalf("operation %+v state %+v", op, st)
	}
	release()
	if code := <-person; code != 201 {
		t.Fatalf("person: %d", code)
	}
	f.srv.store = spy.Store
	f.restart(t)
	f.open()
	op, st := f.ended(t, id)
	if ds := f.deployments(t); len(ds) != 1 || op.Status != store.OperationDone || st.Deployment != ds[0].ID ||
		st.Stage != stageDNS || !f.hasNewRecords() {
		t.Errorf("operation %+v state %+v", op, st)
	}
}

// Something that holds the deploy flag without deploying still fails it.
func TestChangeSetExclusiveAtBegin(t *testing.T) {
	f := newCSFx(t)
	release, in := make(chan struct{}), make(chan struct{})
	f.onDeployHook(func() {
		go f.srv.pipeline.Exclusive(func() { close(in); <-release })
		<-in
	})
	id := f.begin(t, csOps)
	op, st := f.ended(t, id)
	close(release)
	if op.Status != store.OperationFailed || st.Problem == nil || st.Problem.Code != "deployment_running" {
		t.Errorf("operation %+v state %+v", op, st)
	}
}

// The order of the deployments by their start does not say which one is the
// change set's own.
func TestChangeSetClockBack(t *testing.T) {
	f := newCSFx(t)
	ctx := t.Context()
	row, err := f.st.DeploymentCreate(ctx, store.Deployment{RevisionID: f.draftNow(t).BaseID,
		Status: store.DeploymentRunning, Started: time.Now().Add(time.Hour).UTC()})
	if err != nil {
		t.Fatal(err)
	}
	row.Status, row.Finished = store.DeploymentApplied, row.Started
	if err := f.st.DeploymentUpdate(ctx, row); err != nil {
		t.Fatal(err)
	}
	id, release := f.stopWhileDeploying(t)
	release()
	f.restart(t)
	f.open()
	op, st := f.ended(t, id)
	if op.Status != store.OperationDone || st.Reason != "" || st.Deployment == row.ID || st.Deployment == "" {
		t.Errorf("operation %+v state %+v", op, st)
	}
	f.noNotes(t)
}

// A second answer does not take an earlier deployment of its revision for its own.
func TestChangeSetAnswerAfterEarlierRow(t *testing.T) {
	f, id := stoppedCS(t)
	ctx := t.Context()
	_, st := f.op(t, id)
	row, err := f.st.DeploymentCreate(ctx, store.Deployment{RevisionID: st.Revision, Status: store.DeploymentRunning, Started: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	row.Status, row.Finished = store.DeploymentFailed, row.Started
	if err := f.st.DeploymentUpdate(ctx, row); err != nil {
		t.Fatal(err)
	}
	reached := make(chan struct{})
	f.srv.changes.deployHook = func(ctx context.Context) {
		close(reached)
		<-ctx.Done()
	}
	body(t, f.resolve(id, "deploy"), 202)
	<-reached
	f.restart(t)
	f.open()
	op, st := f.ended(t, id)
	if op.Status != store.OperationNeedsAttention || st.Reason != reasonNotDeployed || st.Deployment != "" {
		t.Errorf("operation %+v state %+v", op, st)
	}
}

// The change set's own deployment is not "deployed otherwise": the draft
// adopting it leaves the question to the acknowledge.
func TestSettleInterruptedOwnAdopted(t *testing.T) {
	f, id := interruptedCS(t)
	_, st := f.op(t, id)
	row, err := f.st.DeploymentGet(t.Context(), st.Deployment)
	if err != nil {
		t.Fatal(err)
	}
	row.Status, row.Finished = store.DeploymentApplied, row.Started
	if err := f.st.DeploymentUpdate(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Adopt(t.Context(), f.draftNow(t).HeadID); err != nil {
		t.Fatal(err)
	}
	f.stillOpen(t, id, reasonInterrupted)
}

// Of several deployments by persons, the newest tells how it ended.
func TestChangeSetPersonDeploysTwiceFirst(t *testing.T) {
	f := newCSFx(t)
	f.h.WaitErrs = []error{errors.New("never ready")}
	var codes []int
	f.onDeployHook(func() {
		for range 2 {
			d, err := f.st.Draft(context.Background())
			if err != nil {
				t.Error(err)
				return
			}
			codes = append(codes, f.deploy(`"`+d.HeadID+`"`).Code)
		}
	})
	id := f.begin(t, csOps)
	op, st := f.ended(t, id)
	ds := f.deployments(t)
	if len(ds) != 2 || op.Status != store.OperationDone || st.Deployment != ds[0].ID {
		t.Errorf("persons %v, operation %+v state %+v", codes, op, st)
	}
}
