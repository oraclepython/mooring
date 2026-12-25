package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
)

// setLive replaces the live file with s.
func (d *depFixture) setLive(t *testing.T, s string) {
	t.Helper()
	if err := os.WriteFile(d.path, []byte(s), 0o640); err != nil {
		t.Fatal(err)
	}
}

func (d *depFixture) drift(t *testing.T) map[string]any {
	t.Helper()
	return body(t, d.do("GET", "/v1/drift", d.authHdr(), ""), 200)
}

func (d *depFixture) reconcile(tag string) *httptest.ResponseRecorder {
	return d.do("POST", "/v1/reconcile", d.authHdr(), "", "If-Match", tag)
}

// emptyDraft resets the fixture's one draft change and returns the head ETag.
func (d *depFixture) emptyDraft(t *testing.T) string {
	t.Helper()
	w := d.do("DELETE", "/v1/draft", d.authHdr(), "", "If-Match", d.tag)
	if w.Code != 200 {
		t.Fatalf("reset: %d %s", w.Code, w.Body.String())
	}
	return w.Header().Get("ETag")
}

// TestDriftLayoutOnlyIsNotDrift: a re-indented live file is not drift, and
// a deployment goes ahead over it.
func TestDriftLayoutOnlyIsNotDrift(t *testing.T) {
	d := newDepFixture(t)
	re := strings.ReplaceAll(d.liveNow(t), "\n\t", "\n    ")
	if re == d.liveNow(t) {
		t.Fatal("the fixture has no tab indentation")
	}
	d.setLive(t, re)
	if m := d.drift(t); m["drift"] != false || m["rendered_equal"] != false {
		t.Fatalf("drift of a re-indented file: %v", m)
	}
	if m := body(t, d.deploy(d.tag), 201); m["status"] != "applied" {
		t.Fatalf("deploy: %v", m)
	}
}

// TestDriftCommentChangeIsDrift: comments are content.
func TestDriftCommentChangeIsDrift(t *testing.T) {
	d := newDepFixture(t)
	live := d.liveNow(t)
	if !strings.Contains(live, "# comment 1") {
		t.Fatal("the fixture has no comment 1")
	}
	d.setLive(t, strings.Replace(live, "# comment 1", "# comment one", 1))
	if m := d.drift(t); m["drift"] != true {
		t.Fatalf("drift: %v", m)
	}
	w := d.deploy(d.tag)
	if body(t, w, 409); problemCode(t, w.Body.String()) != "drift" {
		t.Fatalf("deploy: %s", w.Body.String())
	}
}

// TestDriftSecretChangeIsDrift: a different TSIG secret is never "equal",
// and no answer shows either secret.
func TestDriftSecretChangeIsDrift(t *testing.T) {
	d := newDepFixture(t)
	d.setLive(t, strings.Replace(d.liveNow(t), fixtureSecret, fakeSecretA, 1))
	w := d.do("GET", "/v1/drift", d.authHdr(), "")
	if m := body(t, w, 200); m["drift"] != true {
		t.Fatalf("drift: %v", m)
	}
	dw := d.deploy(d.tag)
	if body(t, dw, 409); problemCode(t, dw.Body.String()) != "drift" {
		t.Fatalf("deploy: %s", dw.Body.String())
	}
	for _, b := range []string{w.Body.String(), dw.Body.String()} {
		if strings.Contains(b, fixtureSecret) || strings.Contains(b, fakeSecretA) {
			t.Errorf("a secret in %s", b)
		}
	}
}

const reconHost = "host recon1 {\n\thardware ethernet 02:00:00:00:00:bb;\n\tfixed-address 192.168.30.200;\n}\n"

// TestReconcileRecordsRevision: a hand edit that adds a host is recorded as
// a revision with cause reconcile on top of the base, which it becomes;
// nothing is deployed.
func TestReconcileRecordsRevision(t *testing.T) {
	d := newDepFixture(t)
	tag := d.emptyDraft(t)
	d.setLive(t, d.liveNow(t)+reconHost)
	live := d.liveNow(t)
	old, _ := d.srv.store.Draft(context.Background())
	w := d.reconcile(tag)
	m := body(t, w, 201)
	if m["changed"] != true {
		t.Fatalf("body %v", m)
	}
	revs := d.revisions(t)
	if revs[0].Cause != store.CauseReconcile || revs[0].ParentID != old.BaseID {
		t.Fatalf("revision %+v, base was %s", revs[0], old.BaseID)
	}
	dr, _ := d.srv.store.Draft(context.Background())
	if dr.BaseID != revs[0].ID || dr.HeadID != revs[0].ID || draftChanges(t, d.fixture) != 0 ||
		w.Header().Get("ETag") != etag(revs[0].ID) {
		t.Fatalf("draft %+v, ETag %s", dr, w.Header().Get("ETag"))
	}
	if dm := d.drift(t); dm["drift"] != false {
		t.Errorf("drift after reconcile: %v", dm)
	}
	if d.liveNow(t) != live || len(d.h.CallList()) != 0 || len(d.folder(t)) != 1 {
		t.Errorf("reconcile touched the live file or the helper: %v %v", d.h.CallList(), d.folder(t))
	}
	if !strings.Contains(w.Body.String(), "recon1") {
		t.Errorf("the new base does not show the host: %s", w.Body.String())
	}
	if rows, _ := d.srv.store.DeploymentList(context.Background()); len(rows) != 0 {
		t.Errorf("a deployment was recorded: %v", rows)
	}
	// Further work deploys over the reconciled base.
	if _, _ = d.deployChange(t, w.Header().Get("ETag"), "after.example"); !strings.Contains(d.liveNow(t), "recon1") {
		t.Error("the reconciled host was lost by the next deployment")
	}
}

// TestReconcileNoDrift: nothing to record is 200 changed false.
func TestReconcileNoDrift(t *testing.T) {
	d := newDepFixture(t)
	tag := d.emptyDraft(t)
	n := len(d.revisions(t))
	w := d.reconcile(tag)
	m := body(t, w, 200)
	if m["changed"] != false || w.Header().Get("ETag") != tag {
		t.Fatalf("body %v, ETag %s", m, w.Header().Get("ETag"))
	}
	if p, ok := m["problems"].([]any); !ok || len(p) != 0 {
		t.Fatalf("problems %#v", m["problems"])
	}
	if len(d.revisions(t)) != n {
		t.Error("a revision was recorded")
	}
}

// TestReconcileNeedsEmptyDraft: pending changes are 409 draft_not_empty;
// the preconditions are 428 and 412.
func TestReconcileNeedsEmptyDraft(t *testing.T) {
	d := newDepFixture(t)
	d.handEdit(t)
	n := len(d.revisions(t))
	w := d.reconcile(d.tag)
	// The draft is replayable now (leg 14a): the hand edit hits the global
	// scope the draft's change targets, so it is an overlap, not draft_not_empty.
	if body(t, w, 409); problemCode(t, w.Body.String()) != "drift_overlap" {
		t.Fatalf("body %s", w.Body.String())
	}
	if w := d.do("POST", "/v1/reconcile", d.authHdr(), ""); w.Code != 428 {
		t.Errorf("no If-Match: %d", w.Code)
	}
	if w := d.reconcile(draft.ETag("stale")); w.Code != 412 {
		t.Errorf("stale: %d", w.Code)
	}
	if len(d.revisions(t)) != n || draftChanges(t, d.fixture) != 1 {
		t.Error("the refusal changed something")
	}
}

// TestReconcileRefusesBadFile: a live file that does not import, or that
// adds an L3 error, is 422 and changes nothing.
func TestReconcileRefusesBadFile(t *testing.T) {
	d := newDepFixture(t)
	tag := d.emptyDraft(t)
	good := d.liveNow(t)
	n := len(d.revisions(t))
	check := func(name, live, code string) {
		t.Helper()
		d.setLive(t, live)
		w := d.reconcile(tag)
		body(t, w, 422)
		if code != "" && problemCode(t, w.Body.String()) != code {
			t.Errorf("%s: %s", name, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "S-host-outside") && code == "" {
			t.Errorf("%s: no finding named: %s", name, w.Body.String())
		}
		if strings.Contains(w.Body.String(), fixtureSecret) {
			t.Errorf("%s: secret in %s", name, w.Body.String())
		}
		dr, _ := d.srv.store.Draft(context.Background())
		if len(d.revisions(t)) != n || etag(dr.HeadID) != tag {
			t.Errorf("%s: the refusal changed something", name)
		}
	}
	check("unparseable", "this is { not dhcpd", "live_unparseable")
	check("new L3 error", good+"host outside1 {\n\thardware ethernet 02:00:00:00:00:cc;\n\tfixed-address 10.99.99.99;\n}\n", "")
}

// TestReconcileWhileDeploying: 409 deployment_running.
func TestReconcileWhileDeploying(t *testing.T) {
	d := newDepFixture(t)
	started, release := make(chan struct{}, 1), make(chan struct{})
	d.h.Started, d.h.Release = started, release
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- d.deploy(d.tag) }()
	<-started
	w := d.reconcile(d.tag)
	if w.Code != 409 || problemCode(t, w.Body.String()) != "deployment_running" {
		t.Errorf("reconcile: %d %s", w.Code, w.Body.String())
	}
	close(release)
	if w := <-done; w.Code != 201 {
		t.Fatalf("the deployment: %d %s", w.Code, w.Body.String())
	}
}

// TestReconcileAfterRestoreUnrecorded: a restore whose rollback revision
// was not recorded leaves the restored file live and drift; reconcile
// records it and ends the drift.
func TestReconcileAfterRestoreUnrecorded(t *testing.T) {
	d := newDepFixture(t)
	id1, tag1 := d.deployChange(t, d.tag, "first.example")
	first := d.liveNow(t)
	_, tag2 := d.deployChange(t, tag1, "second.example")
	st := d.srv.pipeline.Store
	d.srv.pipeline.Store = rollbackFails{st}
	if w := d.restore(id1, tag2); w.Code != 500 {
		t.Fatalf("restore: %d %s", w.Code, w.Body.String())
	}
	d.srv.pipeline.Store = st
	if d.liveNow(t) != first || d.drift(t)["drift"] != true {
		t.Fatal("the unrecorded restore is not drift")
	}
	old, _ := d.srv.store.Draft(context.Background())
	// The restore waits for an answer; writes are refused until then.
	if err := d.srv.pipeline.Acknowledge(context.Background(), d.srv.pipeline.Unresolved()); err != nil {
		t.Fatal(err)
	}
	w := d.reconcile(tag2)
	body(t, w, 201)
	revs := d.revisions(t)
	if revs[0].Cause != store.CauseReconcile || revs[0].ParentID != old.BaseID {
		t.Fatalf("revision %+v", revs[0])
	}
	if d.drift(t)["drift"] != false || !strings.Contains(w.Body.String(), "first.example") {
		t.Errorf("after reconcile: %s", w.Body.String())
	}
}

// TestReconcileSecretSweep: reconciling a live file with a new TSIG secret
// records the secret (the stored model keeps it) but no answer, audit row
// or log line shows the old or the new one; a masked secret is refused.
func TestReconcileSecretSweep(t *testing.T) {
	d := newDepFixture(t)
	tag := d.emptyDraft(t)
	good := d.liveNow(t)
	var bodies []string
	add := func(w *httptest.ResponseRecorder) { bodies = append(bodies, w.Body.String()) }
	d.setLive(t, strings.Replace(good, fixtureSecret, "\"********\"", 1))
	w := d.reconcile(tag)
	add(w)
	if w.Code != 422 {
		t.Errorf("masked secret: %d %s", w.Code, w.Body.String())
	}
	d.setLive(t, strings.Replace(good, fixtureSecret, fakeSecretA, 1)+reconHost)
	add(d.do("GET", "/v1/drift", d.authHdr(), ""))
	w = d.reconcile(tag)
	add(w)
	m := body(t, w, 201)
	if !strings.Contains(w.Body.String(), "secret-changed") {
		t.Errorf("the secret change is not shown: %v", m)
	}
	add(d.do("GET", "/v1/drift", d.authHdr(), ""))
	add(d.do("GET", "/v1/revisions/"+m["head"].(string), d.authHdr(), ""))
	add(d.do("GET", "/v1/draft", d.authHdr(), ""))
	add(d.reconcile(w.Header().Get("ETag"))) // no drift
	for _, e := range d.audit.entries {
		j, _ := json.Marshal(e)
		bodies = append(bodies, string(j))
	}
	bodies = append(bodies, d.logs.String())
	for i, b := range bodies {
		if strings.Contains(b, fixtureSecret) || strings.Contains(b, fakeSecretA) {
			t.Errorf("output %d holds a secret: %s", i, b)
		}
	}
	rev, err := d.srv.store.Revision(context.Background(), m["head"].(string))
	if err != nil || !strings.Contains(string(rev.Model), fakeSecretA) {
		t.Errorf("the stored revision lost the live file's secret: %v", err)
	}
}

// TestDriftParsesLiveOnce: GET /v1/drift of a drifted file imports it
// once, for both the drift rule and the diff.
func TestDriftParsesLiveOnce(t *testing.T) {
	d := newDepFixture(t)
	d.setLive(t, d.liveNow(t)+reconHost)
	defer func(f func(string) (*model.Model, *model.ImportReport, error)) { liveFromFile = f }(liveFromFile)
	parses := 0
	orig := liveFromFile
	liveFromFile = func(s string) (*model.Model, *model.ImportReport, error) { parses++; return orig(s) }
	if m := d.drift(t); m["drift"] != true {
		t.Fatalf("drift: %v", m)
	}
	if parses != 1 {
		t.Fatalf("the live file was imported %d times, want once", parses)
	}
}

func TestReconcileRebasesDraft(t *testing.T) {
	d := newDepFixture(t)
	d.setLive(t, d.liveNow(t)+"subnet 10.77.0.0 netmask 255.255.255.0 { }\n")
	w := d.reconcile(d.tag)
	m := body(t, w, 201)
	if m["changed"] != true {
		t.Fatalf("body %s", w.Body.String())
	}
	if draftChanges(t, d.fixture) != 1 {
		t.Fatal("the draft's change was not kept")
	}
	head := d.do("GET", "/v1/export", d.authHdr(), "").Body.String()
	if !strings.Contains(head, "10.77.0.0") || !strings.Contains(head, "adopted.example") {
		t.Fatalf("head lacks the hand edit or the change: %s", head)
	}
}

func TestReconcileOverlapRefused(t *testing.T) {
	d := newDepFixture(t)
	d.handEdit(t)
	n := len(d.revisions(t))
	w := d.reconcile(d.tag)
	paths, _ := problemOf(t, w.Body.Bytes())
	if w.Code != 409 || problemCode(t, w.Body.String()) != "drift_overlap" || len(paths) != 1 || paths[0] != "draft[0]" {
		t.Fatalf("%d %v %s", w.Code, paths, w.Body.String())
	}
	if len(d.revisions(t)) != n || draftChanges(t, d.fixture) != 1 {
		t.Error("the refusal changed something")
	}
	if w := d.do("GET", "/v1/draft", d.authHdr(), ""); w.Header().Get("ETag") != d.tag {
		t.Error("the head moved")
	}
}

func TestReconcileNotReplayable(t *testing.T) {
	d := newDepFixture(t)
	d.handEdit(t)
	d.srv.store = legacyOps{d.srv.store}
	w := d.reconcile(d.tag)
	if w.Code != 409 || problemCode(t, w.Body.String()) != "draft_not_replayable" ||
		!strings.Contains(w.Body.String(), "deploy or discard the draft before a reconcile, so no work is lost") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestReconcileUnplannableStoredOp(t *testing.T) {
	d := newDepFixture(t)
	d.handEdit(t)
	d.srv.store = badStoredOp{d.srv.store}
	w := d.reconcile(d.tag)
	if w.Code != 409 || problemCode(t, w.Body.String()) != "draft_not_replayable" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
