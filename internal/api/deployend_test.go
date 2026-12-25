package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/deploy/deploytest"
	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/store"
)

// The end fixtures: a change set fixture whose deployments are durable too.
func newEndFx(t *testing.T) *csFx {
	t.Helper()
	f := newCSFx(t)
	f.deploys = true
	f.restart(t)
	f.open()
	return f
}

// parkedWait stops its process for good after dhcpd was restarted.
type parkedWait struct {
	*deploytest.Helper
	reached chan struct{}
}

func (h parkedWait) WaitReady(context.Context, time.Time, time.Duration) error {
	h.reached <- struct{}{}
	select {}
}

// panicRestart is a run that breaks off in the first restart.
type panicRestart struct {
	*deploytest.Helper
	once *sync.Once
}

func (h panicRestart) Restart(ctx context.Context) (at time.Time, err error) {
	h.once.Do(func() { panic("broken off") })
	return h.Helper.Restart(ctx)
}

func (f *csFx) opStatus(t *testing.T, id string) string {
	t.Helper()
	op, err := f.st.OperationGet(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return op.Status
}

func (f *csFx) typeNotes(t *testing.T, typ string) []store.Notification {
	t.Helper()
	ns, _, _, err := f.st.Notifications(context.Background(), store.NotificationQuery{Type: typ, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	return ns
}

// TestChangeSetWaitsForDeployment: the change set's deployment asks, once;
// the change set waits and ends as the answer says.
func TestChangeSetWaitsForDeployment(t *testing.T) {
	for _, c := range []struct {
		name, status, reason string
		// answer ends the deployment d's question; newFile is the live file.
		answer func(t *testing.T, f *csFx, d *deploy.Deployer, id string)
	}{
		{"dhcpd loads the new file", store.OperationDone, "", func(t *testing.T, f *csFx, d *deploy.Deployer, _ string) {
			f.h.WaitErrs = nil
			if err := f.srv.pipeline.Relook(context.Background(), d); err != nil {
				t.Fatal(err)
			}
		}},
		{"acknowledged with the new file", store.OperationDone, "acknowledged", func(t *testing.T, f *csFx, _ *deploy.Deployer, id string) {
			if err := f.srv.pipeline.Acknowledge(context.Background(), id); err != nil {
				t.Fatal(err)
			}
		}},
		{"acknowledged with another file", store.OperationFailed, "", func(t *testing.T, f *csFx, _ *deploy.Deployer, id string) {
			writeText(t, f.path, "default-lease-time 60;\n")
			if err := f.srv.pipeline.Acknowledge(context.Background(), id); err != nil {
				t.Fatal(err)
			}
		}},
		{"the old file is loaded again", store.OperationFailed, "", func(t *testing.T, f *csFx, d *deploy.Deployer, _ string) {
			writeText(t, f.path, string(f.old))
			f.h.WaitErrs = nil
			if err := f.srv.pipeline.Relook(context.Background(), d); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newEndFx(t)
			never := errors.New("never ready")
			f.h.WaitErrs = []error{never, never, never}
			f.srv.helper = panicRestart{Helper: f.h, once: new(sync.Once)}
			id := f.begin(t, csOps)
			opWait(t, "the deployment asks", func() bool { return f.srv.pipeline.Unresolved() != "" })
			dep := f.srv.pipeline.Unresolved()
			opWait(t, "the run is over", func() bool { return !f.srv.pipeline.Deploying() })
			if st := f.opStatus(t, id); st != store.OperationRunning {
				t.Fatalf("the change set does not wait: %s", st)
			}
			if a, cs := f.typeNotes(t, "deployment-attention"), f.typeNotes(t, "change-set-attention"); len(a) != 1 || len(cs) != 0 {
				t.Fatalf("asked %d times and %d times", len(a), len(cs))
			}
			d, err := f.srv.deployer()
			if err != nil {
				t.Fatal(err)
			}
			c.answer(t, f, d, dep)
			op, st := f.ended(t, id)
			if op.Status != c.status || st.Reason != c.reason || st.Deployment != dep {
				t.Errorf("status %s reason %q deployment %s problems %v", op.Status, st.Reason, st.Deployment, st.Problems)
			}
			if c.status == store.OperationFailed && len(st.Problems) == 0 {
				t.Error("no problems of the row")
			}
			if len(f.deployments(t)) != 1 {
				t.Errorf("deployments %+v", f.deployments(t))
			}
		})
	}
}

// workflows counts the durable workflows by status.
func (f *csFx) workflows(t *testing.T) map[string]int {
	t.Helper()
	rows, err := f.st.DB().Query("SELECT status, count(*) FROM workflow_status GROUP BY status")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			t.Fatal(err)
		}
		out[s] = n
	}
	return out
}

// TestChangeSetDeploymentRestart: a change set begins its deployment inside
// its own step, as a workflow of its own, and a restart resumes both.
func TestChangeSetDeploymentRestart(t *testing.T) {
	t.Run("in one process", func(t *testing.T) {
		f := newEndFx(t)
		id := f.begin(t, csOps)
		if op, _ := f.ended(t, id); op.Status != store.OperationDone {
			t.Fatalf("operation %+v", op)
		}
		opWait(t, "both workflows end", func() bool { return f.workflows(t)["SUCCESS"] == 2 })
		if ds := f.deployments(t); len(ds) != 1 || f.opStatus(t, ds[0].ID) != store.OperationDone {
			t.Errorf("deployments %+v", ds)
		}
	})
	t.Run("stopped in the middle", func(t *testing.T) {
		f := newEndFx(t)
		reached := make(chan struct{}, 1)
		f.srv.helper = parkedWait{Helper: f.h, reached: reached}
		id := f.begin(t, csOps)
		<-reached
		opWait(t, "the deployment's id is stored", func() bool { _, st := f.op(t, id); return st.Deployment != "" })
		if n := f.workflows(t)["PENDING"]; n != 2 {
			t.Fatalf("%d pending workflows, want the change set's and the deployment's own", n)
		}
		f.h = &deploytest.Helper{Dir: f.dir, Live: "dhcpd.conf"}
		f.restart(t)
		f.open()
		op, st := f.ended(t, id)
		if op.Status != store.OperationDone {
			t.Errorf("operation %+v state %+v", op, st)
		}
		opWait(t, "both workflows end", func() bool { return f.workflows(t)["SUCCESS"] == 2 })
		ds := f.deployments(t)
		if len(ds) != 1 || ds[0].Status != store.DeploymentApplied {
			t.Errorf("deployments %+v", ds)
		}
		if calls := f.h.CallList(); slices.Contains(calls, "restart") {
			t.Errorf("restarted: %v", calls)
		}
	})
}

// TestOperationEventsOfDeployments: an event at the begin and at the end.
func TestOperationEventsOfDeployments(t *testing.T) {
	for _, c := range []struct {
		name, end string
		waitErrs  []error
	}{{"applied", "done", nil}, {"failed", "failed", []error{errors.New("never ready")}}} {
		t.Run(c.name, func(t *testing.T) {
			d := newDepFixture(t)
			d.h.WaitErrs = c.waitErrs
			hub := events.NewHub()
			d.srv.SetHub(hub)
			ch, cancel := hub.Subscribe()
			defer cancel()
			d.deploy(d.tag)
			var got []string
			for timeout := time.After(5 * time.Second); !slices.Contains(got, c.end); {
				select {
				case e := <-ch:
					if e.Name != "operation" {
						continue
					}
					m := e.Data.(map[string]any)
					if m["kind"] == store.OperationDeployment {
						got = append(got, m["status"].(string))
					}
				case <-timeout:
					t.Fatalf("events %v", got)
				}
			}
			if !slices.Equal(got, []string{"running", c.end}) {
				t.Errorf("events %v", got)
			}
		})
	}
}

// ask leaves a deployment in the store that needs an answer and loads it.
func ask(t *testing.T, d *depFixture) string {
	t.Helper()
	ctx := context.Background()
	dr := d.draftNow(t)
	id := uuid.NewV7().String()
	st, err := json.Marshal(draft.DeployState{Mode: "deploy", Base: dr.BaseID, Mark: deploy.MarkInstall, Reason: draft.ReasonNotLoaded})
	if err != nil {
		t.Fatal(err)
	}
	row := store.Deployment{ID: id, RevisionID: dr.HeadID, Status: store.DeploymentInterrupted, RenderedSHA256: "aa",
		Started: time.Now().UTC(), Finished: time.Now().UTC()}
	if err := d.srv.store.DeploymentBegin(ctx, row, store.Operation{ID: id, Kind: store.OperationDeployment,
		Status: store.OperationRunning, Result: st, CreatedAt: row.Started}); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.srv.store.OperationUpdate(ctx, store.OperationUpdate{ID: id, From: []string{store.OperationRunning},
		Status: store.OperationNeedsAttention, Result: st}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := d.srv.pipeline.LoadOpen(ctx); err != nil {
		t.Fatal(err)
	}
	return id
}

func wantUnresolved(t *testing.T, name, id string, w *httptest.ResponseRecorder) {
	t.Helper()
	var p struct {
		Title, Operation string
		Errors           []struct{ Code, Message string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || w.Code != 409 || len(p.Errors) != 1 ||
		p.Errors[0].Code != "deployment_unresolved" || p.Operation != id || p.Title != "A deployment waits for your answer" ||
		p.Errors[0].Message != "a deployment was interrupted and waits for an answer; changes resume when it has one" {
		t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
	}
}

// TestUnresolvedRefusals: every kind of write is refused while a deployment
// waits for an answer; reading and restarting dhcpd are not.
func TestUnresolvedRefusals(t *testing.T) {
	f := newEndFx(t)
	f.srv.RegisterPreserved()
	d := f.depFixture
	copyID, _ := body(t, d.keep("before"), 201)["id"].(string)
	first := f.draftNow(t).BaseID
	// A change set that is staged but not deployed, to be answered.
	f.srv.changes.deployHook = func(ctx context.Context) { <-ctx.Done() }
	cs := f.begin(t, csOps)
	f.restart(t)
	f.srv.RegisterPreserved()
	f.open()
	f.ended(t, cs)
	id := ask(t, f.depFixture)
	tag := draft.ETag(f.draftNow(t).HeadID)
	for _, c := range []struct {
		name, method, path, body string
	}{
		{"draft", "PATCH", "/v1/global", `{"options":[{"name":"domain-name","op":"option","value":"held.example"}]}`},
		{"draft reset", "DELETE", "/v1/draft", ""},
		{"batch", "POST", "/v1/draft/batch", batchBody(csOps)},
		{"deployment", "POST", "/v1/deployments", ""},
		{"restore", "POST", "/v1/deployments/" + first + "/restore", ""},
		{"preserved restore", "POST", "/v1/preserved/" + copyID + "/restore", ""},
		{"reconcile", "POST", "/v1/reconcile", ""},
		{"adopt", "POST", "/v1/live/adopt", ""},
		{"import", "POST", "/v1/import", "default-lease-time 60;\n"},
		{"import live", "POST", "/v1/import/live", ""},
		{"change set", "POST", "/v1/change-sets", batchBody(csOps)},
		{"change set answer", "POST", "/v1/operations/" + cs + "/resolve", `{"action":"deploy"}`},
	} {
		wantUnresolved(t, c.name, id, f.do(c.method, c.path, f.authHdr(), c.body, "If-Match", tag))
	}
	for _, path := range []string{"/v1/draft", "/v1/drift", "/v1/deployments"} {
		if w := f.do("GET", path, f.authHdr(), ""); w.Code != 200 {
			t.Errorf("GET %s: %d %s", path, w.Code, w.Body.String())
		}
	}
	if w := f.do("POST", "/v1/dhcpd/restart", f.authHdr(), ""); w.Code != 200 {
		t.Errorf("restart: %d %s", w.Code, w.Body.String())
	}
}

// historyOf counts the history entries of a deployment.
func historyOf(t *testing.T, st store.Store, id string) int {
	t.Helper()
	es, err := st.ListHistory(context.Background(), store.HistoryQuery{DeploymentID: id, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return len(es)
}

// noRecord fails when history is written apart from the deployment's end.
type noRecord struct {
	store.Store
	n *int
}

func (s noRecord) RecordHistory(ctx context.Context, es []store.HistoryEntry) error {
	*s.n++
	return s.Store.RecordHistory(ctx, es)
}

// TestHistoryOnce: the entries are stored once, with the deployment's end.
// finishFails refuses the first *left ends of a deployment.
type finishFails struct {
	store.Store
	left *int
}

func (f finishFails) DeploymentFinish(ctx context.Context, e store.DeploymentEnd) (store.Draft, *store.Notification, error) {
	if *f.left > 0 {
		*f.left--
		return store.Draft{}, nil, errors.New("database is locked")
	}
	return f.Store.DeploymentFinish(ctx, e)
}

// TestLookAfterHold: a look asked for while something else holds the pipeline
// is made when that ends.
func TestLookAfterHold(t *testing.T) {
	d := newDepFixture(t)
	d.h.RestartErrs, d.h.WaitErrs = []error{panicOnUse{}}, []error{errors.New("down")}
	func() {
		defer func() { _ = recover() }()
		d.deploy(d.tag)
	}()
	p := d.srv.pipeline
	opWait(t, "it asks", func() bool { return p.Unresolved() != "" && !p.Deploying() })
	d.srv.SetLook(func() { go d.srv.Relook(context.Background()) })
	before := len(d.h.CallList())
	p.Exclusive(func() {
		d.srv.DhcpdEvent(dhcpevent.Event{Type: dhcpevent.Started, Time: time.Now()})
		time.Sleep(50 * time.Millisecond) // the look finds the pipeline busy
		if n := len(d.h.CallList()); n != before {
			t.Errorf("%d calls during the hold", n-before)
		}
	})
	opWait(t, "the deployment is finished", func() bool { return p.Unresolved() == "" })
	opWait(t, "the looks end", func() bool { return !p.Deploying() })
}

func TestHistoryOnce(t *testing.T) {
	t.Run("a deployment", func(t *testing.T) {
		d := newDepFixture(t)
		apart := 0
		d.srv.store = noRecord{d.srv.store, &apart}
		id, _ := body(t, d.deploy(d.tag), 201)["id"].(string)
		if n := historyOf(t, d.srv.store, id); n != 1 || apart != 0 {
			t.Errorf("%d entries, %d written apart", n, apart)
		}
	})
	t.Run("a record that fails at first", func(t *testing.T) {
		d := newDepFixture(t)
		left := 2 // the end, and its second try without the entries
		d.srv.pipeline.Store = finishFails{d.srv.pipeline.Store, &left}
		if w := d.deploy(d.tag); w.Code != 500 {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		list, err := d.srv.store.DeploymentList(context.Background())
		if err != nil || len(list) != 1 {
			t.Fatal(list, err)
		}
		dep := list[0]
		if n := historyOf(t, d.srv.store, dep.ID); n != 1 || dep.Status != store.DeploymentApplied || d.srv.pipeline.Unresolved() != "" {
			t.Errorf("%d entries, row %+v", n, dep)
		}
	})
	t.Run("a finished deployment", func(t *testing.T) {
		f := newEndFx(t)
		reached := make(chan struct{}, 1)
		f.srv.helper = parkedWait{Helper: f.h, reached: reached}
		id := f.begin(t, csOps)
		<-reached
		f.h = &deploytest.Helper{Dir: f.dir, Live: "dhcpd.conf"}
		f.restart(t)
		apart := 0
		f.srv.store = noRecord{f.srv.store, &apart}
		f.open()
		f.ended(t, id)
		dep := f.deployments(t)[0].ID
		if n := historyOf(t, f.st, dep); n == 0 || apart != 0 {
			t.Errorf("%d entries, %d written apart", n, apart)
		}
		es, err := f.st.ListHistory(context.Background(), store.HistoryQuery{DeploymentID: dep, Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, e := range es {
			k := e.Entity + "/" + e.Action
			if seen[k] {
				t.Errorf("twice: %s", k)
			}
			seen[k] = true
		}
		gaps, err := f.st.HistoryGaps(context.Background(), 10)
		if err != nil || len(gaps) != 0 {
			t.Errorf("gaps %+v, %v", gaps, err)
		}
	})
}

// TestHistoryCheckSkipsOpen: an applied row that is still to be recorded is
// not a gap.
func TestHistoryCheckSkipsOpen(t *testing.T) {
	d := newDepFixture(t)
	body(t, d.deploy(d.tag), 201)
	ctx := context.Background()
	row := store.Deployment{ID: uuid.NewV7().String(), RevisionID: "r", Status: store.DeploymentApplied, RenderedSHA256: "aa",
		Started: time.Now().UTC(), Finished: time.Now().UTC().Add(time.Hour)}
	if err := d.srv.store.DeploymentBegin(ctx, row, store.Operation{ID: row.ID, Kind: store.OperationDeployment,
		Status: store.OperationRunning, Result: []byte(`{}`), CreatedAt: row.Started}); err != nil {
		t.Fatal(err)
	}
	if err := d.srv.HistoryCheckUnrecorded(ctx); err != nil {
		t.Fatal(err)
	}
	if gaps, err := d.srv.store.HistoryGaps(ctx, 10); err != nil || len(gaps) != 0 {
		t.Errorf("gaps %+v, %v", gaps, err)
	}
}

// TestRetentionSparesOpen: the clean-up leaves an open deployment and its
// backups.
func TestRetentionSparesOpen(t *testing.T) {
	for _, status := range []string{store.OperationRunning, store.OperationNeedsAttention} {
		t.Run(status, func(t *testing.T) {
			d := newDepFixture(t)
			ctx := context.Background()
			open := d.oldRow(t, 400*retDay, store.DeploymentInterrupted)
			closed := d.oldRow(t, 400*retDay, store.DeploymentFailed)
			for range 40 {
				d.oldRow(t, time.Hour, store.DeploymentApplied)
			}
			if err := d.srv.store.DeploymentDelete(ctx, open.ID); err != nil {
				t.Fatal(err)
			}
			if err := d.srv.store.DeploymentBegin(ctx, open, store.Operation{ID: open.ID, Kind: store.OperationDeployment,
				Status: store.OperationRunning, Result: []byte(`{}`), CreatedAt: open.Started}); err != nil {
				t.Fatal(err)
			}
			if status == store.OperationNeedsAttention {
				if ok, err := d.srv.store.OperationUpdate(ctx, store.OperationUpdate{ID: open.ID,
					From: []string{store.OperationRunning}, Status: status, Result: []byte(`{}`)}); err != nil || !ok {
					t.Fatal(ok, err)
				}
			}
			d.clean(t)
			if d.hasRow(closed.ID) {
				t.Fatal("the clean-up removed nothing; the test shows nothing")
			}
			if !d.hasRow(open.ID) || d.backupsLeft(open) != 2 {
				t.Errorf("row %v, backups %d", d.hasRow(open.ID), d.backupsLeft(open))
			}
		})
	}
}

// TestLifecycleUnresolved: an automatic deletion is not a failure while a
// deployment waits for an answer.
func TestLifecycleUnresolved(t *testing.T) {
	for _, when := range []string{"before the change", "before the deployment"} {
		t.Run(when, func(t *testing.T) {
			f, rows := delFx(t, true, 2)
			if when == "before the change" {
				ask(t, f.depFixture)
			} else {
				f.srv.afterApply = func() { ask(t, f.depFixture) }
			}
			f.srv.lifecycleDelete(t.Context(), rows)
			f.srv.afterApply = nil
			if n := notes(t, f.srv.store, "lifecycle-delete-failed"); len(n) != 0 {
				t.Errorf("notes %+v", n)
			}
			if !hasHost(t, f, rows[0].Host.ID) || draftEmpty(t, f) != (when == "before the change") {
				t.Errorf("draft empty %v", draftEmpty(t, f))
			}
			if set, err := f.srv.store.LifecycleSettingsGet(t.Context()); err != nil || !set.DeleteEnabled {
				t.Errorf("delete_enabled %+v, %v", set, err)
			}
			if _, found, err := f.srv.store.LifecycleStagedGet(t.Context()); err != nil || found != (when == "before the deployment") {
				t.Errorf("the staged deletion is remembered: %v, %v", found, err)
			}
			if strings.Contains(f.logs.String(), "lifecycle delete failed") {
				t.Error("logged as failed")
			}
		})
	}
}

// markFails refuses the storing of the mark.
type markFails struct{ store.Store }

func (s markFails) OperationUpdate(context.Context, store.OperationUpdate) (bool, error) {
	return false, errors.New("locked")
}

// TestMarkNotStored: the deployment is refused and nothing changed.
func TestMarkNotStored(t *testing.T) {
	d := newDepFixture(t)
	d.srv.pipeline.Store = markFails{d.srv.pipeline.Store}
	w := d.deploy(d.tag)
	p := struct {
		Errors []struct{ Code, Message string }
	}{}
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || w.Code != 500 || p.Errors[0].Code != "deploy_failed" ||
		!strings.HasSuffix(p.Errors[0].Message, "; nothing was changed") {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
	if d.liveNow(t) != string(d.old) {
		t.Error("the live file changed")
	}
}

func writeText(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o640); err != nil {
		t.Fatal(err)
	}
}
