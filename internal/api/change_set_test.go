package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/deploy/deploytest"
	"github.com/oraclepython/mooring/internal/dnsclient"
	"github.com/oraclepython/mooring/internal/dnsclient/dnstest"
	"github.com/oraclepython/mooring/internal/dnsrec"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/durable"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

// csOps changes one global option.
const csOps = `[{"method":"PATCH","path":"/v1/global","body":{"options":[{"name":"domain-name","op":"option","value":"set.example"}]}}]`

// csFx is a deployment fixture with an empty draft, change sets run by a
// real durable.Runner.
type csFx struct {
	*depFixture
	st     *store.SQLite
	events <-chan events.Event
	ready  chan struct{}
	stop   func() // ends the runners; the deployment's goroutine goes on
	dnsSrv *dnstest.Server
	writes atomic.Bool
	port   atomic.Int64
	skew   atomic.Int64
	// deploys: the deployments are durable operations too.
	deploys bool
}

func newCSFx(t *testing.T) *csFx {
	t.Helper()
	d := newDepFixture(t)
	w := d.do("DELETE", "/v1/draft", d.authHdr(), "", "If-Match", d.tag)
	body(t, w, 200)
	d.tag = w.Header().Get("ETag")
	f := &csFx{depFixture: d, st: sqliteOf(d.fixture)}
	f.writes.Store(true)
	f.start(t)
	f.open()
	return f
}

// start is a process start of f.srv; f.open lets the change sets run.
func (f *csFx) start(t *testing.T) {
	t.Helper()
	srv := f.srv
	hub := events.NewHub()
	srv.SetHub(hub)
	ch, cancelSub := hub.Subscribe()
	f.events = ch
	ready := make(chan struct{})
	f.ready = ready
	follow := map[string]durable.Follow{
		durable.KindChangeSet: {Ready: ready, Wait: srv.ChangeSetWait, Close: srv.ChangeSetClose, Closed: srv.ChangeSetClosed},
	}
	if f.deploys {
		follow[durable.KindDeployment] = durable.Follow{Ready: ready, Wait: srv.DeploymentWait, Close: srv.DeploymentClose}
	}
	ops, err := durable.Start(t.Context(), durable.Config{DB: f.st.DB(), Log: srv.log,
		Abandoned: func(context.Context, store.SQLTx, string) error { return nil }, Follow: follow})
	if err != nil {
		t.Fatal(err)
	}
	srv.SetTransitions(ops, f.st)
	srv.SetEngine(ops)
	if f.deploys {
		srv.SetDeploymentOps(durable.Operations{Runner: ops, Store: f.st})
	}
	var runner *dnsrec.Runner
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	if f.dnsSrv != nil {
		quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
		runner = &dnsrec.Runner{Store: f.st, Writes: f.writes.Load, Log: quiet,
			Applied:  srv.appliedModel,
			Settings: f.st.LifecycleSettingsGet,
			Now:      func() time.Time { return time.Now().Add(time.Duration(f.skew.Load())) },
			Client: func(_ semantic.ZoneConf, key dnsclient.Key) dnsrec.DNS {
				return &dnsclient.Client{Server: "127.0.0.1", Port: int(f.port.Load()), Key: key, Timeout: 2 * time.Second}
			}}
		srv.SetDNS(runner)
		runner.Ended = srv.DNSJobEnded
		go func() { runner.Run(ctx); close(done) }()
	} else {
		close(done)
	}
	stopped := false
	f.stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		<-done
		if err := ops.Stop(10 * time.Second); err != nil {
			t.Error(err)
		}
		cancelSub()
	}
	t.Cleanup(f.stop)
}

func (f *csFx) open() { close(f.ready) }

// restart stops the runners and makes a new Server and Pipeline on the same
// database, as a new process does. The change sets wait for f.open.
func (f *csFx) restart(t *testing.T) {
	t.Helper()
	f.stop()
	old := f.srv
	srv := NewServer(old.cfg, old.store, &draft.Pipeline{Store: old.store, Log: old.log}, old.log)
	srv.noAutoSeed = true
	srv.RegisterGlobal()
	srv.RegisterReservations()
	srv.RegisterBatch()
	srv.RegisterDeployments(f.h)
	f.srv = srv
	if f.deploys {
		srv.RegisterRead()
		if err := srv.pipeline.LoadOpen(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	f.start(t)
}

func (f *csFx) post(tag, ops string, hdr ...string) *httptest.ResponseRecorder {
	return f.do("POST", "/v1/change-sets", f.authHdr(), batchBody(ops), append([]string{"If-Match", tag}, hdr...)...)
}

// begin posts ops and returns the change set's id.
func (f *csFx) begin(t *testing.T, ops string) string {
	t.Helper()
	m := body(t, f.post(f.tag, ops), 202)
	return m["id"].(string)
}

func (f *csFx) op(t *testing.T, id string) (store.Operation, changeSetState) {
	t.Helper()
	op, err := f.st.OperationGet(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	st, err := stateOfChangeSet(op)
	if err != nil {
		t.Fatal(err)
	}
	return op, st
}

// ended waits until the change set left running and DBOS finished it.
func (f *csFx) ended(t *testing.T, id string) (store.Operation, changeSetState) {
	t.Helper()
	opWait(t, "the change set ends", func() bool {
		op, _ := f.op(t, id)
		return op.Status != store.OperationRunning && f.query(t, "SELECT count(*) FROM workflow_status WHERE status = 'PENDING'") == 0
	})
	return f.op(t, id)
}

func (f *csFx) query(t *testing.T, q string) int {
	t.Helper()
	var n int
	if err := f.st.DB().QueryRowContext(context.Background(), q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (f *csFx) deployments(t *testing.T) []store.Deployment {
	t.Helper()
	ds, err := f.st.DeploymentList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

func (f *csFx) draftNow(t *testing.T) store.Draft {
	t.Helper()
	d, err := f.st.Draft(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// wantNotes checks that exactly one notification of typ was stored, and no
// other change-set one, and returns it.
func (f *csFx) wantNote(t *testing.T, id, typ, severity, title string) store.Notification {
	t.Helper()
	var all []store.Notification
	for _, k := range []string{"change-set-failed", "change-set-attention", "change-set-dns-left"} {
		all = append(all, notes(t, f.st, k)...)
	}
	if len(all) != 1 {
		t.Fatalf("notifications %+v, want one %s", all, typ)
	}
	n := all[0]
	if n.Type != typ || n.Severity != severity || !strings.HasPrefix(n.Title, title) || n.Entity != id {
		t.Fatalf("notification %s %s %q %q, want %s %s %q %q", n.Type, n.Severity, n.Title, n.Entity, typ, severity, title, id)
	}
	return n
}

func (f *csFx) noNotes(t *testing.T) {
	t.Helper()
	for _, k := range []string{"change-set-failed", "change-set-attention", "change-set-dns-left"} {
		if ns := notes(t, f.st, k); len(ns) != 0 {
			t.Fatalf("notifications %+v", ns)
		}
	}
}

// operationEvents reads the hub's operation events until one of status.
func operationEvents(t *testing.T, ch <-chan events.Event, until string) []string {
	t.Helper()
	var out []string
	timeout := time.After(20 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Name != "operation" {
				continue
			}
			m := ev.Data.(map[string]any)
			// Its own events come on their own goroutine: TestOperationEventsOfDeployments.
			if m["kind"] == store.OperationDeployment {
				continue
			}
			s := fmt.Sprintf("%v/%v/%v", m["kind"], m["status"], m["stage"])
			if len(out) == 0 || out[len(out)-1] != s {
				out = append(out, s)
			}
			if m["status"] == until {
				return out
			}
		case <-timeout:
			t.Fatalf("no operation event of status %s; got %v", until, out)
		}
	}
}

func TestChangeSetDone(t *testing.T) {
	f := newCSFx(t)
	w := f.post(f.tag, csOps)
	m := body(t, w, 202)
	id := m["id"].(string)
	d := f.draftNow(t)
	if w.Header().Get("Location") != "/v1/operations/"+id || w.Header().Get("ETag") == "" || w.Header().Get("ETag") == f.tag {
		t.Errorf("headers %v", w.Header())
	}
	if m["kind"] != "change-set" || m["status"] != "running" || m["stage"] != "staged" || m["actor"] != f.tokID || m["revision"] == "" || m["created"] == nil {
		t.Errorf("view %v", m)
	}
	answer, _ := m["answer"].(map[string]any)
	if results, _ := answer["results"].([]any); len(results) != 1 {
		t.Errorf("answer %v", m["answer"])
	}
	for _, k := range []string{"start", "before", "replayed", "jobs", "repeated"} {
		if _, ok := m[k]; ok {
			t.Errorf("view shows %s", k)
		}
	}
	got := operationEvents(t, f.events, "done")
	want := []string{"change-set/running/staged", "change-set/running/deploying", "change-set/running/dns", "change-set/done/dns"}
	if !slices.Equal(got, want) {
		t.Errorf("events %v, want %v", got, want)
	}
	op, st := f.ended(t, id)
	ds := f.deployments(t)
	if op.Status != store.OperationDone || op.FinishedAt == nil || st.Outcome != "done" || st.Reason != "" || st.Problem != nil {
		t.Errorf("operation %+v state %+v", op, st)
	}
	if len(ds) != 1 || ds[0].Status != store.DeploymentApplied || st.Deployment != ds[0].ID || ds[0].RevisionID != st.Revision || op.Subject != st.Revision {
		t.Fatalf("deployments %+v, state %+v", ds, st)
	}
	if d = f.draftNow(t); d.HeadID != d.BaseID || d.HeadID != st.Revision || !strings.Contains(f.liveNow(t), "set.example") {
		t.Errorf("draft %+v", d)
	}
	one := body(t, f.do("GET", "/v1/deployments/"+ds[0].ID, f.authHdr(), ""), 200)
	res, _ := one["result"].(map[string]any)
	if steps, _ := one["steps"].([]any); res["http_status"] != float64(201) || len(steps) == 0 {
		t.Errorf("console: %v", one)
	}
	f.noNotes(t)
}

func TestChangeSetRefusals(t *testing.T) {
	f := newCSFx(t)
	nothing := func(t *testing.T, before store.Draft) {
		t.Helper()
		if now := f.draftNow(t); now.HeadID != before.HeadID || now.BaseID != before.BaseID {
			t.Errorf("the draft moved: %+v → %+v", before, now)
		}
		if n := f.query(t, "SELECT count(*) FROM operations"); n != 0 {
			t.Errorf("%d operations stored", n)
		}
		if ds := f.deployments(t); len(ds) != 0 {
			t.Errorf("deployments %+v", ds)
		}
	}
	refused := func(t *testing.T, w *httptest.ResponseRecorder, status int, code, msg string) {
		t.Helper()
		body(t, w, status)
		if code != "" && problemCode(t, w.Body.String()) != code || !strings.Contains(w.Body.String(), msg) {
			t.Errorf("body %s, want %s %q", w.Body.String(), code, msg)
		}
	}
	before := f.draftNow(t)
	t.Run("no change", func(t *testing.T) {
		refused(t, f.post(f.tag, `[{"method":"PATCH","path":"/v1/global","body":{}}]`), 409, "no_change",
			"the batch changes nothing; nothing was staged or deployed")
		nothing(t, before)
	})
	t.Run("stale", func(t *testing.T) {
		refused(t, f.post(draft.ETag("stale"), csOps), 412, "", "")
		nothing(t, before)
	})
	t.Run("bad step", func(t *testing.T) {
		refused(t, f.post(f.tag, `[{"method":"PATCH","path":"/v1/nothing","body":{}}]`), 422, "", "operations[0]")
		nothing(t, before)
	})
	t.Run("dry run", func(t *testing.T) {
		w := f.do("POST", "/v1/change-sets?dry_run=true", f.authHdr(), batchBody(csOps), "If-Match", f.tag)
		refused(t, w, 422, "invalid_value", "a change set has no dry run; test the batch")
		if !strings.Contains(w.Body.String(), `"dry_run"`) {
			t.Errorf("body %s", w.Body.String())
		}
		nothing(t, before)
	})
	t.Run("no helper", func(t *testing.T) {
		f.srv.deployerErr = errNoHelper
		defer func() { f.srv.deployerErr = nil }()
		refused(t, f.post(f.tag, csOps), 503, "helper_unavailable", "")
		nothing(t, before)
	})
	t.Run("no transitions", func(t *testing.T) {
		tr := f.srv.dnsOps.transitions
		f.srv.dnsOps.transitions = nil
		defer func() { f.srv.dnsOps.transitions = tr }()
		refused(t, f.post(f.tag, csOps), 503, "operations_unavailable", "")
		nothing(t, before)
	})
	t.Run("deployment running", func(t *testing.T) {
		started, release := make(chan struct{}), make(chan struct{})
		f.h.Started, f.h.Release = started, release
		tag := patchDomain(t, f.fixture, f.tag)
		if w := f.do("POST", "/v1/deployments", f.authHdr(), "", "If-Match", tag, "Prefer", "respond-async"); w.Code != 202 {
			t.Fatalf("deploy: %d %s", w.Code, w.Body.String())
		}
		<-started
		refused(t, f.post(tag, csOps), 409, "deployment_running", "")
		if n := f.query(t, "SELECT count(*) FROM operations WHERE kind != 'deployment'"); n != 0 {
			t.Errorf("%d operations stored", n)
		}
		close(release)
		opWait(t, "the deployment ends", func() bool { return !f.srv.pipeline.Deploying() })
		f.h.Started, f.h.Release = nil, nil
	})
	t.Run("draft not empty", func(t *testing.T) {
		now := f.etagNow(t)
		tag := patchDomainTo(t, f.depFixture, now, "pending.example")
		before, rows := f.draftNow(t), len(f.deployments(t))
		calls := len(f.h.CallList())
		refused(t, f.post(tag, csOps), 409, "draft_not_empty",
			"the draft has pending changes; deploy or reset it before a change set, so no work is lost")
		if now := f.draftNow(t); now.HeadID != before.HeadID || f.query(t, "SELECT count(*) FROM operations WHERE kind != 'deployment'") != 0 {
			t.Errorf("something was stored: %+v", now)
		}
		if len(f.deployments(t)) != rows || len(f.h.CallList()) != calls {
			t.Errorf("a deployment was started")
		}
	})
}

func TestChangeSetDeployRefusedByDrift(t *testing.T) {
	f := newCSFx(t)
	f.handEdit(t)
	id := f.begin(t, csOps)
	op, st := f.ended(t, id)
	if op.Status != store.OperationFailed || st.Outcome != "failed" || st.Reason != "" || st.Problem == nil || st.Problem.Code != "drift" {
		t.Fatalf("operation %+v problem %+v", op, st.Problem)
	}
	f.wantNote(t, id, "change-set-failed", "error", "Change set not deployed: the live file ")
	if d := f.draftNow(t); d.HeadID != st.Revision || d.BaseID == st.Revision {
		t.Errorf("the draft does not keep the change: %+v", d)
	}
	if len(f.h.CallList()) != 0 || len(f.deployments(t)) != 0 {
		t.Errorf("helper %v", f.h.CallList())
	}
}

func TestChangeSetInstallFails(t *testing.T) {
	f := newCSFx(t)
	f.h.WaitErrs = []error{errors.New("never ready")}
	id := f.begin(t, csOps)
	op, st := f.ended(t, id)
	ds := f.deployments(t)
	if op.Status != store.OperationFailed || op.FinishedAt == nil || st.Problem == nil || st.Problem.Code != "deploy_failed" ||
		len(ds) != 1 || st.Deployment != ds[0].ID || len(st.Problems) == 0 {
		t.Fatalf("operation %+v state %+v deployments %+v", op, st, ds)
	}
	n := f.wantNote(t, id, "change-set-failed", "error", "Change set not deployed: the deployment failed at step ")
	for _, k := range []string{`"operation":"` + id, `"deployment":"` + ds[0].ID, `"revision":"` + st.Revision, `"problem"`, `"left"`} {
		if !strings.Contains(string(n.Detail), k) {
			t.Errorf("detail %s lacks %s", n.Detail, k)
		}
	}
	if d := f.draftNow(t); d.HeadID != st.Revision || d.BaseID == st.Revision {
		t.Errorf("the draft does not keep the change: %+v", d)
	}
}

func TestChangeSetDraftChangedMeanwhile(t *testing.T) {
	f := newCSFx(t)
	f.restart(t) // not opened: the run waits
	w := f.post(f.tag, csOps)
	id := body(t, w, 202)["id"].(string)
	patchDomain(t, f.fixture, w.Header().Get("ETag"))
	f.open()
	op, st := f.ended(t, id)
	if op.Status != store.OperationFailed || st.Problem == nil || st.Problem.Code != "draft_changed" ||
		st.Problem.Message != "the draft was changed after the change set was staged; nothing was deployed" {
		t.Fatalf("operation %+v problem %+v", op, st.Problem)
	}
	f.wantNote(t, id, "change-set-failed", "error", "Change set not deployed: the draft was changed after the change set was staged; nothing was deployed")
	if len(f.h.CallList()) != 0 {
		t.Errorf("helper %v", f.h.CallList())
	}
}

func TestChangeSetRepeatedKey(t *testing.T) {
	f := newCSFx(t)
	f.restart(t)
	w := f.post(f.tag, csOps, "Idempotency-Key", "K1")
	id := body(t, w, 202)["id"].(string)
	staged := w.Header().Get("ETag")
	again := f.post(f.tag, csOps, "Idempotency-Key", "K1")
	m := body(t, again, 200)
	if m["id"] != id || m["repeated"] != true || m["status"] != "running" || m["stage"] != "staged" || again.Header().Get("ETag") != staged {
		t.Errorf("while running: %v %v", m, again.Header())
	}
	f.open()
	f.ended(t, id)
	m = body(t, f.post(f.tag, csOps, "Idempotency-Key", "K1"), 200)
	if m["id"] != id || m["repeated"] != true || m["status"] != "done" || m["finished"] == nil {
		t.Errorf("when done: %v", m)
	}
	if n, ds := f.query(t, "SELECT count(*) FROM operations WHERE kind != 'deployment'"), f.deployments(t); n != 1 || len(ds) != 1 {
		t.Errorf("%d operations, deployments %+v", n, ds)
	}
	other := f.post(f.tag, strings.Replace(csOps, "set.example", "other.example", 1), "Idempotency-Key", "K1")
	body(t, other, 422)
	if problemCode(t, other.Body.String()) != codeKeyReused {
		t.Errorf("another body: %s", other.Body.String())
	}
}

func TestChangeSetKeyOfOtherKind(t *testing.T) {
	refused := func(t *testing.T, w *httptest.ResponseRecorder) {
		t.Helper()
		body(t, w, 422)
		if problemCode(t, w.Body.String()) != codeKeyReused {
			t.Errorf("body %s", w.Body.String())
		}
	}
	t.Run("batch then change set", func(t *testing.T) {
		f := newCSFx(t)
		body(t, f.keyed(f.tag, csOps, "K2"), 200)
		refused(t, f.post(f.tag, csOps, "Idempotency-Key", "K2"))
		if len(f.deployments(t)) != 0 {
			t.Error("deployed")
		}
	})
	t.Run("change set then batch", func(t *testing.T) {
		f := newCSFx(t)
		id := body(t, f.post(f.tag, csOps, "Idempotency-Key", "K3"), 202)["id"].(string)
		f.ended(t, id)
		refused(t, f.keyed(f.tag, csOps, "K3"))
	})
}

func TestChangeSetNoSecret(t *testing.T) {
	const secret = "Q0hBTkdFU0VUU0VDUkVUMTIzNA=="
	f := newCSFx(t)
	f.h.TestResp = helperproto.Response{RC: 1, Output: `dhcpd.conf line 3: secret "` + secret + `";`}
	id := f.begin(t, `[{"method":"POST","path":"/v1/keys","body":{"name":"cs-key","algorithm":"hmac-sha256","secret":"`+secret+`"}}]`)
	_, st := f.ended(t, id)
	if st.Problem == nil || st.Problem.Code != "dhcpd_test_failed" || len(st.Problems) == 0 {
		t.Fatalf("state %+v", st)
	}
	view := f.post(f.tag, csOps).Body.String() // refused; nothing of the key in it
	f.stop()
	var found []string
	tables := []string{"operations", "notifications"}
	rows, err := f.st.DB().Query("SELECT name FROM sqlite_master WHERE type = 'table' AND (name LIKE 'workflow%' OR name LIKE 'operation_%' OR name LIKE 'notification%' OR name LIKE 'dbos%' OR name LIKE 'event%' OR name LIKE 'stream%')")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, n)
	}
	rows.Close()
	if !slices.Contains(tables, "workflow_status") {
		t.Fatalf("tables %v", tables)
	}
	for _, table := range tables {
		if dumpHolds(t, f.st.DB(), table, secret) {
			found = append(found, table)
		}
	}
	if len(found) > 0 {
		t.Errorf("the secret is in %v", found)
	}
	if strings.Contains(f.logs.String(), secret) || strings.Contains(view, secret) {
		t.Error("the secret is in the log or an answer")
	}
}

// dumpHolds reports whether any value of the table holds s.
func dumpHolds(t *testing.T, db *sql.DB, table, s string) bool {
	t.Helper()
	rows, err := db.Query(`SELECT * FROM "` + table + `"`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for _, v := range vals {
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			if strings.Contains(fmt.Sprint(v), s) {
				return true
			}
		}
	}
	return false
}

// stoppedBeforeDeploying checks the end of a change set that was stopped
// before its deployment: nothing was deployed and dhcpd was never called.
func (f *csFx) stoppedBeforeDeploying(t *testing.T, id string) {
	t.Helper()
	op, st := f.ended(t, id)
	if calls := f.h.CallList(); len(calls) != 0 {
		t.Fatalf("Mooring deployed because it came back up: the helper was called %v", calls)
	}
	if op.Status != store.OperationNeedsAttention || op.FinishedAt != nil || st.Outcome != "needs_attention" || st.Reason != "not_deployed" {
		t.Errorf("operation %+v state %+v", op, st)
	}
	if ds := f.deployments(t); len(ds) != 0 {
		t.Errorf("deployments %+v", ds)
	}
	if d := f.draftNow(t); d.HeadID != st.Revision || d.BaseID == st.Revision {
		t.Errorf("draft %+v", d)
	}
	f.wantNote(t, id, "change-set-attention", "error",
		"A change set is staged but not deployed: Mooring stopped before the deployment. Deploy or discard it.")
}

func TestChangeSetStopAfterSave(t *testing.T) {
	f := newCSFx(t)
	f.restart(t) // the run never starts
	id := f.begin(t, csOps)
	f.restart(t)
	f.open()
	f.stoppedBeforeDeploying(t, id)
}

func TestChangeSetStopBeforeBeginDeploy(t *testing.T) {
	f := newCSFx(t)
	reached := make(chan struct{})
	f.srv.changes.deployHook = func(ctx context.Context) {
		close(reached)
		<-ctx.Done()
	}
	id := f.begin(t, csOps)
	<-reached
	f.restart(t)
	if _, st := f.op(t, id); st.Stage != "deploying" || st.Outcome != "" {
		t.Fatalf("state %+v", st)
	}
	f.open()
	f.stoppedBeforeDeploying(t, id)
}

// Within one process: a deploying change set with no kept run and no row
// (its refusal was not stored) is not deployed again.
func TestChangeSetRetryWithoutRow(t *testing.T) {
	f := newCSFx(t)
	var once atomic.Bool
	reached := make(chan struct{})
	f.srv.changes.deployHook = func(ctx context.Context) {
		if once.CompareAndSwap(false, true) {
			close(reached)
			<-ctx.Done()
		}
	}
	id := f.begin(t, csOps)
	<-reached
	f.stop()
	if err := f.srv.ChangeSetWait(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if _, st := f.op(t, id); st.Outcome != "needs_attention" || st.Reason != "not_deployed" || len(f.h.CallList()) != 0 {
		t.Errorf("state %+v, helper %v", st, f.h.CallList())
	}
}

// stopWhileDeploying stops the process while dhcpd restarts; release lets
// the old process's deployment go on.
func (f *csFx) stopWhileDeploying(t *testing.T) (id string, release func()) {
	t.Helper()
	started, gate := make(chan struct{}, 4), make(chan struct{})
	f.h.RestartStarted, f.h.RestartRelease = started, gate
	id = f.begin(t, csOps)
	<-started
	old := f.srv.pipeline
	var once atomic.Bool
	release = func() {
		if once.CompareAndSwap(false, true) {
			close(gate)
			opWait(t, "the old deployment ends", func() bool { return !old.Running() })
		}
	}
	t.Cleanup(release)
	opWait(t, "the deployment's id is stored", func() bool { _, st := f.op(t, id); return st.Deployment != "" })
	f.stop()
	if _, st := f.op(t, id); st.Stage != "deploying" || st.Outcome != "" || st.Deployment == "" {
		t.Fatalf("a stopped wait wrote: %+v", st)
	}
	return id, release
}

// dropDeploymentOps leaves the rows as before deployments had operations.
func (f *csFx) dropDeploymentOps(t *testing.T) {
	t.Helper()
	if _, err := f.st.DB().Exec("DELETE FROM operations WHERE kind = ?", store.OperationDeployment); err != nil {
		t.Fatal(err)
	}
}

func TestChangeSetStopDeployingThenApplied(t *testing.T) {
	f := newCSFx(t)
	id, release := f.stopWhileDeploying(t)
	release()
	calls := len(f.h.CallList())
	f.restart(t)
	f.open()
	op, st := f.ended(t, id)
	if op.Status != store.OperationDone || st.Deployment != f.deployments(t)[0].ID || len(f.deployments(t)) != 1 || len(f.h.CallList()) != calls {
		t.Errorf("operation %+v state %+v helper %v", op, st, f.h.CallList())
	}
	f.noNotes(t)
}

func TestChangeSetStopDeployingThenFailed(t *testing.T) {
	f := newCSFx(t)
	f.h.WaitErrs = []error{errors.New("never ready")}
	id, release := f.stopWhileDeploying(t)
	release()
	calls := len(f.h.CallList())
	f.restart(t)
	f.open()
	op, st := f.ended(t, id)
	if op.Status != store.OperationFailed || st.Outcome != "failed" || len(st.Problems) == 0 || len(f.deployments(t)) != 1 || len(f.h.CallList()) != calls {
		t.Errorf("operation %+v state %+v helper %v", op, st, f.h.CallList())
	}
	f.wantNote(t, id, "change-set-failed", "error", "Change set not deployed: ")
}

func TestChangeSetStopDeployingThenInterrupted(t *testing.T) {
	f := newCSFx(t)
	id, _ := f.stopWhileDeploying(t)
	f.dropDeploymentOps(t)
	if n, err := deploy.MarkInterrupted(context.Background(), f.st, f.srv.log); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	calls := len(f.h.CallList())
	f.restart(t)
	f.open()
	op, st := f.ended(t, id)
	if op.Status != store.OperationNeedsAttention || st.Reason != "interrupted" || len(f.h.CallList()) != calls {
		t.Errorf("status %s reason %s problems %v helper %v", op.Status, st.Reason, st.Problems, f.h.CallList())
	}
	f.wantNote(t, id, "change-set-attention", "error", "The deployment of a change set was interrupted: check the live file and dhcpd")
	// An old question can still be acknowledged.
	if w := f.do("POST", "/v1/operations/"+id+"/resolve", f.authHdr(), `{"action":"acknowledge"}`); w.Code != 200 {
		t.Errorf("acknowledge: %d %s", w.Code, w.Body.String())
	}
}

// A stop around the close: the outcome is stored, the close is rolled back,
// and there is one notification, also after further starts.
func TestChangeSetStopAroundClose(t *testing.T) {
	f := newCSFx(t)
	f.h.WaitErrs = []error{errors.New("never ready")}
	reached := make(chan struct{})
	f.srv.changes.closeHook = func(ctx context.Context) error {
		close(reached)
		<-ctx.Done()
		return ctx.Err()
	}
	id := f.begin(t, csOps)
	<-reached
	f.stop()
	if op, st := f.op(t, id); op.Status != store.OperationRunning || st.Outcome != "failed" {
		t.Fatalf("operation %+v state %+v", op, st)
	}
	f.noNotes(t)
	calls := len(f.h.CallList())
	f.restart(t)
	f.open()
	op, _ := f.ended(t, id)
	if op.Status != store.OperationFailed || len(f.h.CallList()) != calls {
		t.Fatalf("operation %+v", op)
	}
	f.wantNote(t, id, "change-set-failed", "error", "Change set not deployed: ")
	f.restart(t)
	f.open()
	// A repeated close, as after a retried transaction, writes nothing more.
	tx, err := f.st.DB().BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.ChangeSetClose(context.Background(), tx, id); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	f.srv.ChangeSetClosed(id)
	f.wantNote(t, id, "change-set-failed", "error", "Change set not deployed: ")
}

// newCSDNSFx is newCSFx on a configuration whose host h1 has DNS records.
func newCSDNSFx(t *testing.T) *csFx {
	t.Helper()
	src := dnsWireHead + "subnet 10.0.0.0 netmask 255.255.0.0 { ddns-domainname \"wired.example\"; " +
		"host h1 { hardware ethernet " + h1MAC + "; ddns-hostname \"h1\"; fixed-address 10.0.1.5; } range 10.0.2.10 10.0.2.20; }\n"
	lf, path := liveFixture(t, src)
	lf.srv.noAutoSeed = true
	body(t, lf.do("POST", "/v1/import/live", lf.authHdr(), ""), 201)
	writeExport(t, lf, path, "")
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	lf.srv.cfg.DataDir = t.TempDir()
	lf.srv.RegisterReservations()
	lf.srv.RegisterBatch()
	h := &deploytest.Helper{Dir: strings.TrimSuffix(path, "/dhcpd.conf"), Live: "dhcpd.conf"}
	lf.srv.RegisterDeployments(h)
	d := &depFixture{fixture: lf, path: path, dir: h.Dir, h: h, tag: lf.etagNow(t)}
	f := &csFx{depFixture: d, st: sqliteOf(lf),
		dnsSrv: dnstest.Start(t, "k.", "c2VjcmV0", "wired.example.", "0.10.in-addr.arpa.")}
	f.writes.Store(true)
	f.port.Store(int64(f.dnsSrv.Port))
	f.start(t)
	f.open()
	return f
}

func (f *csFx) moveH1(t *testing.T) string {
	t.Helper()
	return f.begin(t, f.at(t, `[{"method":"PATCH","path":"/v1/reservations/{host:h1}","body":{"fixed_addresses":["10.0.1.7"]}}]`))
}

func (f *csFx) hasNewRecords() bool {
	return f.dnsSrv.Has("h1.wired.example.", "A", "10.0.1.7") &&
		f.dnsSrv.Has("7.1.0.10.in-addr.arpa.", "PTR", "h1.wired.example.")
}

func TestChangeSetDNSDone(t *testing.T) {
	f := newCSDNSFx(t)
	id := f.moveH1(t)
	op, st := f.ended(t, id)
	if op.Status != store.OperationDone || !slices.Equal(st.Zones, []string{"0.10.in-addr.arpa.", "wired.example."}) ||
		len(st.Jobs) != 2 || len(st.Left) != 0 || !f.hasNewRecords() {
		t.Errorf("operation %+v state %+v", op, st)
	}
	f.noNotes(t)
}

func TestChangeSetDNSLeft(t *testing.T) {
	f := newCSDNSFx(t)
	f.writes.Store(false)
	id := f.moveH1(t)
	op, st := f.ended(t, id)
	k := len(st.Left)
	if op.Status != store.OperationDone || k < 2 {
		t.Fatalf("operation %+v state %+v", op, st)
	}
	f.wantNote(t, id, "change-set-dns-left", "warning", fmt.Sprintf("Change set deployed, but %d of its DNS records are not done", k))
}

func TestChangeSetDNSServerDown(t *testing.T) {
	f := newCSDNSFx(t)
	f.unreachableDNS(t)
	id := f.moveH1(t)
	opWait(t, "the change set queues its jobs", func() bool { _, st := f.op(t, id); return len(st.Jobs) == 2 })
	f.failedJobs(t)
	op, st := f.op(t, id)
	if op.Status != store.OperationRunning || st.Stage != "dns" || st.Outcome != "" {
		t.Fatalf("operation %+v state %+v", op, st)
	}
	view := body(t, f.srvView(t, id), 200)
	if dns, _ := view["dns"].(map[string]any); dns["waiting"] != float64(2) {
		t.Errorf("view %v", view)
	}
	f.dnsBack()
	op, _ = f.ended(t, id)
	if op.Status != store.OperationDone || !f.hasNewRecords() {
		t.Errorf("operation %+v", op)
	}
	f.noNotes(t)
}

func TestChangeSetStopInDNS(t *testing.T) {
	f := newCSDNSFx(t)
	f.unreachableDNS(t)
	waiting := make(chan struct{}, 16)
	f.srv.dnsOps.waitHook = func() { waiting <- struct{}{} }
	id := f.moveH1(t)
	reached(t, waiting)
	f.failedJobs(t)
	calls := len(f.h.CallList())
	f.restart(t)
	_, before := f.op(t, id)
	f.port.Store(int64(f.dnsSrv.Port))
	f.skew.Store(int64(2 * time.Hour))
	f.open()
	f.srv.dns.Wake()
	op, st := f.ended(t, id)
	if op.Status != store.OperationDone || !slices.Equal(st.Jobs, before.Jobs) || len(st.Jobs) != 2 || len(f.h.CallList()) != calls || !f.hasNewRecords() {
		t.Errorf("operation %+v state %+v before %+v", op, st, before)
	}
}

func (f *csFx) unreachableDNS(t *testing.T) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.port.Store(int64(l.Addr().(*net.TCPAddr).Port))
	l.Close()
}

func (f *csFx) failedJobs(t *testing.T) {
	t.Helper()
	opWait(t, "the jobs fail", func() bool {
		js, err := f.st.DNSJobs(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return len(js) == 2 && !slices.ContainsFunc(js, func(j store.DNSJob) bool {
			return j.Attempts == 0 || !j.NotBefore.After(time.Now())
		})
	})
}

func (f *csFx) dnsBack() {
	f.port.Store(int64(f.dnsSrv.Port))
	f.skew.Store(int64(2 * time.Hour))
	f.srv.dns.Wake()
}

// srvView is the view of the change set as a repeated request answers it.
func (f *csFx) srvView(t *testing.T, id string) *httptest.ResponseRecorder {
	t.Helper()
	op, _ := f.op(t, id)
	w := httptest.NewRecorder()
	f.srv.answerRepeatedChangeSet(w, httptest.NewRequest(http.MethodPost, "/v1/change-sets", nil), op)
	return w
}

func TestChangeSetOperationEventsOfRecords(t *testing.T) {
	f := newDNSOpFx(t, false)
	hub := events.NewHub()
	f.srv.SetHub(hub)
	ch, cancel := hub.Subscribe()
	defer cancel()
	f.goStale(t)
	got := operationEvents(t, ch, "done")
	want := []string{"dns-records/running/", "dns-records/done/"}
	if !slices.Equal(got, want) {
		t.Errorf("events %v, want %v", got, want)
	}
	f.closed(t)
}

func TestChangeSetTitles(t *testing.T) {
	for _, c := range []struct {
		st    changeSetState
		title string
	}{
		{changeSetState{Outcome: "failed", Problem: &opProblem{Message: "first\nsecond"}}, "Change set not deployed: first"},
		{changeSetState{Outcome: "done", Left: []string{"a"}}, "Change set deployed, but 1 of its DNS records is not done"},
		{changeSetState{Outcome: "done", Left: []string{"a", "b"}}, "Change set deployed, but 2 of its DNS records are not done"},
		{changeSetState{Outcome: "done"}, ""},
	} {
		if _, _, title := changeSetNote(c.st); title != c.title {
			t.Errorf("%+v: title %q, want %q", c.st, title, c.title)
		}
	}
}
