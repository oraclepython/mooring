package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

func newPreservedFixture(t *testing.T) *depFixture {
	t.Helper()
	d := newDepFixture(t)
	d.srv.RegisterPreserved()
	return d
}

func (d *depFixture) keep(note string) *httptest.ResponseRecorder {
	b, _ := json.Marshal(map[string]string{"note": note})
	return d.do("POST", "/v1/preserved", d.authHdr(), string(b), "Content-Type", "application/json")
}

func (d *depFixture) preservedDir(elem ...string) string {
	return filepath.Join(append([]string{d.srv.cfg.DataDir, "preserved"}, elem...)...)
}

func (d *depFixture) restoreKept(id, tag string, hdr ...string) *httptest.ResponseRecorder {
	return d.do("POST", "/v1/preserved/"+id+"/restore", d.authHdr(), "", append([]string{"If-Match", tag}, hdr...)...)
}

// nothingKept fails unless there is neither a folder nor a row.
func (d *depFixture) nothingKept(t *testing.T) {
	t.Helper()
	es, err := os.ReadDir(d.preservedDir())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if len(es) != 0 {
		t.Errorf("folders left: %v", es)
	}
	if _, n, err := d.srv.store.PreservedPage(t.Context(), 0, 0); err != nil || n != 0 {
		t.Errorf("%d rows left, %v", n, err)
	}
}

// refused fails unless w is the problem status with code.
func refused(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status || problemCode(t, w.Body.String()) != code {
		t.Errorf("answer %d %s, want %d %s", w.Code, w.Body.String(), status, code)
	}
}

func (d *depFixture) draftNow(t *testing.T) store.Draft {
	t.Helper()
	dr, err := d.srv.store.Draft(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return dr
}

func TestPreservedCreate(t *testing.T) {
	d := newPreservedFixture(t)
	id, _ := d.deployChange(t, d.tag, "first.example")
	live := d.liveNow(t)
	leases := "lease 192.0.2.9 {\n}\n"
	if err := os.WriteFile(filepath.Join(d.dir, "dhcpd.leases"), []byte(leases), 0o600); err != nil {
		t.Fatal(err)
	}
	w := d.keep("  before the move  ")
	m := body(t, w, 201)
	kept, _ := m["id"].(string)
	if kept == "" || w.Header().Get("Location") != "/v1/preserved/"+kept {
		t.Fatalf("body %v, Location %q", m, w.Header().Get("Location"))
	}
	if m["note"] != "before the move" || m["deployment_id"] != id || m["revision_id"] != d.draftNow(t).BaseID ||
		m["intact"] != true || m["current"] != true || m["leases_absent"] != false || m["size"].(float64) <= 0 ||
		m["rendered_sha256"] == "" || m["created"] == "" {
		t.Errorf("view: %v", m)
	}
	if _, ok := m["damage"]; ok {
		t.Errorf("damage on an intact copy: %v", m)
	}
	if got := readFile(t, d.preservedDir(kept, "dhcpd.conf")); got != live {
		t.Error("the copy's dhcpd.conf is not the live file")
	}
	if got := readFile(t, d.preservedDir(kept, "dhcpd.leases")); got != leases {
		t.Error("the copy's leases are not the live ones")
	}
	rev, err := d.srv.store.Revision(t.Context(), d.draftNow(t).BaseID)
	if err != nil {
		t.Fatal(err)
	}
	if readFile(t, d.preservedDir(kept, "model.json")) != string(rev.Model) {
		t.Error("model.json is not the base revision's")
	}
	var dep map[string]any
	if err := json.Unmarshal([]byte(readFile(t, d.preservedDir(kept, "deployment.json"))), &dep); err != nil || dep["id"] != id || dep["status"] != "applied" {
		t.Errorf("deployment.json: %v %v", dep, err)
	}
	if _, err := os.Stat(d.preservedDir(kept, "mooring.db")); err != nil {
		t.Error(err)
	}
	if d.liveNow(t) != live {
		t.Error("the live file changed")
	}
	got := body(t, d.do("GET", "/v1/preserved/"+kept, d.authHdr(), ""), 200)
	if got["id"] != kept || got["intact"] != true {
		t.Errorf("get: %v", got)
	}
}

// TestPreservedCreateWithoutDeployment: an import alone and a reconcile
// leave a state no deployment installed; a pending draft is not copied.
func TestPreservedCreateWithoutDeployment(t *testing.T) {
	d := newPreservedFixture(t)
	check := func(when string) {
		t.Helper()
		m := body(t, d.keep(when), 201)
		if _, ok := m["deployment_id"]; ok {
			t.Errorf("%s: %v", when, m)
		}
		id := m["id"].(string)
		if _, err := os.Stat(d.preservedDir(id, "deployment.json")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: deployment.json: %v", when, err)
		}
		if m["leases_absent"] != true || m["revision_id"] != d.draftNow(t).BaseID {
			t.Errorf("%s: %v", when, m)
		}
		if strings.Contains(readFile(t, d.preservedDir(id, "model.json")), "adopted.example") {
			t.Errorf("%s: the pending draft was copied", when)
		}
	}
	check("import only") // the fixture's draft holds a pending change
	w := d.do("DELETE", "/v1/draft", d.authHdr(), "", "If-Match", d.tag)
	d.handEdit(t)
	if w = d.reconcile(w.Header().Get("ETag")); w.Code >= 300 {
		t.Fatalf("reconcile: %d %s", w.Code, w.Body.String())
	}
	check("after a reconcile")
	// An applied deployment of another state is not this state's.
	d.deployChange(t, w.Header().Get("ETag"), "first.example")
	if err := os.WriteFile(d.path, []byte(strings.Replace(d.liveNow(t), "first.example", "other.example", 1)), 0o640); err != nil {
		t.Fatal(err)
	}
	if w = d.reconcile(draft.ETag(d.draftNow(t).HeadID)); w.Code >= 300 {
		t.Fatalf("reconcile: %d %s", w.Code, w.Body.String())
	}
	check("reconciled after a deployment")
}

func TestPreservedCreateRefusals(t *testing.T) {
	d := newPreservedFixture(t)
	for _, c := range []struct{ name, body, code string }{
		{"no note", `{}`, "invalid_value"},
		{"empty", `{"note":""}`, "invalid_value"},
		{"blank", `{"note":"   "}`, "invalid_value"},
		{"long", `{"note":"` + strings.Repeat("é", 201) + `"}`, "invalid_value"},
		{"control", `{"note":"a\nb"}`, "invalid_value"},
		{"tab", `{"note":"a\tb"}`, "invalid_value"},
		{"newline at the end", `{"note":"a\n"}`, "invalid_value"},
		{"unknown field", `{"note":"a","x":1}`, "invalid_body"},
		{"not JSON", `note`, "invalid_body"},
	} {
		w := d.do("POST", "/v1/preserved", d.authHdr(), c.body)
		if w.Code != 400 || problemCode(t, w.Body.String()) != c.code {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body.String())
		}
	}
	d.nothingKept(t)
	if w := d.keep(strings.Repeat("é", 200)); w.Code != 201 {
		t.Errorf("200 runes: %d %s", w.Code, w.Body.String())
	}

	d = newPreservedFixture(t)
	d.handEdit(t)
	refused(t, d.keep("a"), 409, "drift")
	if err := os.WriteFile(d.path, []byte("this is { not dhcpd"), 0o640); err != nil {
		t.Fatal(err)
	}
	refused(t, d.keep("a"), 409, "drift")
	if err := os.Remove(d.path); err != nil {
		t.Fatal(err)
	}
	refused(t, d.keep("a"), 503, "live_unreadable")
	d.srv.cfg.LiveFile = ""
	refused(t, d.keep("a"), 404, "no_live_file")
	d.nothingKept(t)

	f, _ := liveFixture(t, readFixture(t))
	f.srv.cfg.DataDir = t.TempDir()
	f.srv.RegisterPreserved()
	empty := &depFixture{fixture: f}
	refused(t, empty.keep("a"), 409, "not_imported")
	empty.nothingKept(t)
}

type noSnapshot struct{ store.Store }

func (s noSnapshot) SnapshotTo(context.Context, string) error { return errors.New("disk full") }

type noPreservedRow struct{ store.Store }

func (noPreservedRow) PreservedAdd(context.Context, store.Preserved) error {
	return errors.New("row refused")
}

func TestPreservedCreateFails(t *testing.T) {
	d := newPreservedFixture(t)
	real := d.srv.store
	d.srv.store = noSnapshot{real}
	w := d.keep("a")
	refused(t, w, 500, "preserve_failed")
	if strings.Contains(w.Body.String(), "disk full") || !strings.Contains(w.Body.String(), "nothing was kept") {
		t.Errorf("body: %s", w.Body.String())
	}
	if !strings.Contains(d.logs.String(), "disk full") {
		t.Error("the reason is not logged")
	}
	d.nothingKept(t)
	d.srv.store = noPreservedRow{real}
	if w := d.keep("a"); w.Code != 500 {
		t.Errorf("row failure: %d %s", w.Code, w.Body.String())
	}
	d.nothingKept(t)
}

type heldSnapshot struct {
	store.Store
	started, release chan struct{}
	held             *atomic.Bool // only the first snapshot waits
}

func (s heldSnapshot) SnapshotTo(ctx context.Context, path string) error {
	if s.held.CompareAndSwap(false, true) {
		s.started <- struct{}{}
		<-s.release
	}
	return s.Store.SnapshotTo(ctx, path)
}

// TestPreservedCreateIsExclusive: while a copy is being made a second one, a
// delete and a deployment are refused.
func TestPreservedCreateIsExclusive(t *testing.T) {
	d := newPreservedFixture(t)
	held := heldSnapshot{d.srv.store, make(chan struct{}, 1), make(chan struct{}), new(atomic.Bool)}
	d.srv.store = held
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- d.keep("first") }()
	select {
	case <-held.started:
	case w := <-done:
		t.Fatalf("no snapshot: %d %s", w.Code, w.Body.String())
	}
	w := d.keep("second")
	refused(t, w, 409, "deployment_running")
	if !strings.Contains(w.Body.String(), "a deployment, restore, restart or another preserved copy is running; try again when it has ended") {
		t.Errorf("message: %s", w.Body.String())
	}
	refused(t, d.do("DELETE", "/v1/preserved/x", d.authHdr(), ""), 409, "deployment_running")
	refused(t, d.deploy(d.tag), 409, "deployment_running")
	close(held.release)
	if w := <-done; w.Code != 201 {
		t.Fatalf("first: %d %s", w.Code, w.Body.String())
	}
}

// TestPreservedCreateOutlivesWriteTimeout: a slow copy still answers.
func TestPreservedCreateOutlivesWriteTimeout(t *testing.T) {
	d := newPreservedFixture(t)
	held := heldSnapshot{d.srv.store, make(chan struct{}, 1), make(chan struct{}), new(atomic.Bool)}
	d.srv.store = held
	ts := httptest.NewUnstartedServer(d.srv)
	ts.Config.WriteTimeout = 300 * time.Millisecond
	ts.Start()
	defer ts.Close()
	time.AfterFunc(900*time.Millisecond, func() { close(held.release) })
	req, _ := http.NewRequest("POST", ts.URL+"/v1/preserved", strings.NewReader(`{"note":"slow"}`))
	req.Header.Set("Authorization", d.authHdr())
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("the answer never came: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestPreservedList(t *testing.T) {
	d := newPreservedFixture(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	d.srv.nowFn = func() time.Time { now = now.Add(time.Hour); return now }
	first := body(t, d.keep("one"), 201)["id"]
	d.deployChange(t, d.tag, "first.example")
	second := body(t, d.keep("two"), 201)["id"]
	m := body(t, d.do("GET", "/v1/preserved", d.authHdr(), ""), 200)
	l, _ := m["preserved"].([]any)
	if len(l) != 2 {
		t.Fatalf("list: %v", m)
	}
	a, b := l[0].(map[string]any), l[1].(map[string]any)
	if a["id"] != second || a["current"] != true || b["id"] != first || b["current"] != false {
		t.Errorf("list: %v", m)
	}
	if p := m["page"].(map[string]any); p["total"] != 2.0 || p["limit"] != nil {
		t.Errorf("page: %v", p)
	}
	m = body(t, d.do("GET", "/v1/preserved?limit=1&offset=1", d.authHdr(), ""), 200)
	l, _ = m["preserved"].([]any)
	if p := m["page"].(map[string]any); len(l) != 1 || l[0].(map[string]any)["id"] != first || p["total"] != 2.0 || p["offset"] != 1.0 || p["limit"] != 1.0 {
		t.Errorf("window: %v", m)
	}
	if w := d.do("GET", "/v1/preserved?limit=0", d.authHdr(), ""); w.Code != 400 {
		t.Errorf("limit 0: %d", w.Code)
	}
	refused(t, d.do("GET", "/v1/preserved/nope", d.authHdr(), ""), 404, "not_found")
}

func TestPreservedDelete(t *testing.T) {
	d := newPreservedFixture(t)
	id := body(t, d.keep("a"), 201)["id"].(string)
	other := body(t, d.keep("b"), 201)["id"].(string)
	for _, bad := range []string{"..%2f..", "%2e%2e%2f" + other, "nope"} {
		refused(t, d.do("DELETE", "/v1/preserved/"+bad, d.authHdr(), ""), 404, "not_found")
	}
	if w := d.do("DELETE", "/v1/preserved/"+id, d.authHdr(), ""); w.Code != 204 {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(d.preservedDir(id)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("folder: %v", err)
	}
	refused(t, d.do("DELETE", "/v1/preserved/"+id, d.authHdr(), ""), 404, "not_found")
	if _, err := os.Stat(d.preservedDir(other, "dhcpd.conf")); err != nil {
		t.Error(err)
	}
	// A folder that cannot be removed keeps the row.
	if err := os.RemoveAll(d.preservedDir(other)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.preservedDir(other), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	refused(t, d.do("DELETE", "/v1/preserved/"+other, d.authHdr(), ""), 500, "preserve_failed")
	if _, err := d.srv.store.PreservedGet(t.Context(), other); err != nil {
		t.Errorf("row: %v", err)
	}
}

func TestPreservedRestore(t *testing.T) {
	d := newPreservedFixture(t)
	_, tag1 := d.deployChange(t, d.tag, "first.example")
	first := d.liveNow(t)
	kept := body(t, d.keep("good one"), 201)["id"].(string)
	refused(t, d.restoreKept(kept, tag1), 409, "already_current")
	_, tag2 := d.deployChange(t, tag1, "second.example")
	second := d.liveNow(t)
	refused(t, d.restoreKept("nope", tag2), 404, "not_found")
	if w := d.restoreKept(kept, draft.ETag("stale")); w.Code != 412 {
		t.Errorf("stale: %d", w.Code)
	}
	if w := d.do("POST", "/v1/preserved/"+kept+"/restore", d.authHdr(), ""); w.Code != 428 {
		t.Errorf("no If-Match: %d", w.Code)
	}
	if d.liveNow(t) != second {
		t.Fatal("a refusal changed the live file")
	}
	// The deployment rows are gone, as a retention rule leaves them.
	db, err := sql.Open("sqlite", "file:"+filepath.Join(d.fixture.dir, "mooring.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`DELETE FROM deployments`); err != nil {
		t.Fatal(err)
	}
	w := d.restoreKept(kept, tag2)
	m := body(t, w, 201)
	if m["status"] != "applied" || d.liveNow(t) != first || w.Header().Get("ETag") != draft.ETag(d.draftNow(t).HeadID) {
		t.Errorf("restore: %v", m)
	}
	rev, err := d.srv.store.Revision(t.Context(), d.draftNow(t).HeadID)
	if err != nil {
		t.Fatal(err)
	}
	if want := "restore of preserved copy " + kept + " (good one)"; rev.Summary != want {
		t.Errorf("summary %q, want %q", rev.Summary, want)
	}
}

func TestPreservedRestoreAsync(t *testing.T) {
	d := newPreservedFixture(t)
	_, tag1 := d.deployChange(t, d.tag, "first.example")
	first := d.liveNow(t)
	kept := body(t, d.keep("a"), 201)["id"].(string)
	_, tag2 := d.deployChange(t, tag1, "second.example")
	ev := collectEvents(t, d)
	w := d.restoreKept(kept, tag2, "Prefer", "respond-async")
	m := body(t, w, 202)
	if w.Header().Get("Preference-Applied") != "respond-async" || w.Header().Get("Location") != "/v1/deployments/"+m["id"].(string) {
		t.Fatalf("headers %v", w.Header())
	}
	ev.until(t)
	if d.liveNow(t) != first {
		t.Error("not restored")
	}
}

func TestPreservedDamaged(t *testing.T) {
	d := newPreservedFixture(t)
	_, tag1 := d.deployChange(t, d.tag, "first.example")
	first := d.liveNow(t)
	kept := body(t, d.keep("a"), 201)["id"].(string)
	_, tag2 := d.deployChange(t, tag1, "second.example")
	if err := os.WriteFile(d.preservedDir(kept, "dhcpd.conf"), []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := body(t, d.do("GET", "/v1/preserved/"+kept, d.authHdr(), ""), 200)
	damage, _ := m["damage"].(string)
	if m["intact"] != false || !strings.HasPrefix(damage, "dhcpd.conf: ") {
		t.Errorf("view: %v", m)
	}
	if err := os.Remove(d.preservedDir(kept, "manifest.json")); err != nil {
		t.Fatal(err)
	}
	m = body(t, d.do("GET", "/v1/preserved/"+kept, d.authHdr(), ""), 200)
	if m["intact"] != false || m["leases_absent"] != false {
		t.Errorf("no manifest: %v", m)
	}
	if w := d.restoreKept(kept, tag2); w.Code != 201 || d.liveNow(t) != first {
		t.Errorf("restore: %d %s", w.Code, w.Body.String())
	}
}

// TestPreservedSecretSweep: no answer, log line or audit row of any route
// holds a key secret, though the copies do.
func TestPreservedSecretSweep(t *testing.T) {
	d := newPreservedFixture(t)
	var bodies []string
	do := func(method, path, reqBody string, hdr ...string) *httptest.ResponseRecorder {
		w := d.do(method, path, d.authHdr(), reqBody, hdr...)
		bodies = append(bodies, w.Body.String())
		return w
	}
	_, tag1 := d.deployChange(t, d.tag, "first.example")
	w := do("POST", "/v1/preserved", `{"note":"a"}`)
	kept := body(t, w, 201)["id"].(string)
	if !strings.Contains(readFile(t, d.preservedDir(kept, "dhcpd.conf")), fixtureSecret) {
		t.Fatal("the fixture's copy holds no secret: the sweep proves nothing")
	}
	_, tag2 := d.deployChange(t, tag1, "second.example")
	applied := d.liveNow(t)
	if err := os.WriteFile(d.path, []byte(strings.Replace(applied, fixtureSecret, fakeSecretA, 1)), 0o640); err != nil {
		t.Fatal(err)
	}
	do("POST", "/v1/preserved", `{"note":"drift"}`)
	if err := os.WriteFile(d.path, []byte(`key "k" { secret `+fixtureSecret+` `), 0o640); err != nil {
		t.Fatal(err)
	}
	do("POST", "/v1/preserved", `{"note":"unparseable"}`)
	if err := os.WriteFile(d.path, []byte(applied), 0o640); err != nil {
		t.Fatal(err)
	}
	do("GET", "/v1/preserved", "")
	do("GET", "/v1/preserved/"+kept, "")
	d.h.TestResp = helperproto.Response{RC: 1, Output: "x " + fixtureSecret + "\n"}
	do("POST", "/v1/preserved/"+kept+"/restore", "", "If-Match", tag2)
	d.h.TestResp = helperproto.Response{}
	do("POST", "/v1/preserved/"+kept+"/restore", "", "If-Match", tag2)
	do("DELETE", "/v1/preserved/"+kept, "")
	for _, e := range d.audit.entries {
		j, _ := json.Marshal(e)
		bodies = append(bodies, string(j))
	}
	bodies = append(bodies, d.logs.String())
	if i := slices.IndexFunc(bodies, func(b string) bool {
		return strings.Contains(b, fixtureSecret) || strings.Contains(b, fakeSecretA)
	}); i >= 0 {
		t.Errorf("output %d holds a secret", i)
	}
}

// TestPreservedStartCleans: what an interrupted copy left is removed at
// start; a folder that cannot be cleaned is one log line.
func TestPreservedStartCleans(t *testing.T) {
	d := newDepFixture(t)
	left := d.preservedDir(".tmp-x")
	if err := os.MkdirAll(left, 0o700); err != nil {
		t.Fatal(err)
	}
	d.srv.RegisterPreserved()
	if _, err := os.Stat(left); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("leftover: %v", err)
	}

	d = newDepFixture(t)
	if err := os.WriteFile(d.preservedDir(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	d.srv.RegisterPreserved()
	if n := strings.Count(d.logs.String(), `"level":"ERROR"`); n != 1 {
		t.Errorf("%d error lines: %s", n, d.logs.String())
	}
	if w := d.do("GET", "/v1/preserved", d.authHdr(), ""); w.Code != 200 {
		t.Errorf("list: %d", w.Code)
	}
}

// TestPreservedNoteSpaces: every run of white space is one space, so the note
// can be typed again to confirm a delete.
func TestPreservedNoteSpaces(t *testing.T) {
	d := newPreservedFixture(t)
	if got := body(t, d.keep(" before  the\u00a0 VLAN "), 201)["note"]; got != "before the VLAN" {
		t.Errorf("note %q", got)
	}
}

func TestPreservedChangedManifest(t *testing.T) {
	d := newPreservedFixture(t)
	id := body(t, d.keep("as written"), 201)["id"].(string)
	path := d.preservedDir(id, "manifest.json")
	if err := os.WriteFile(path, []byte(strings.Replace(readFile(t, path), "as written", "as changed", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	m := body(t, d.do("GET", "/v1/preserved/"+id, d.authHdr(), ""), 200)
	if m["intact"] != false || m["damage"] != "manifest.json: content changed" {
		t.Errorf("view: %v", m)
	}
}

// logged counts the log lines of level with msg.
func (d *depFixture) logged(level, msg string) int {
	n := 0
	for line := range strings.Lines(d.logs.String()) {
		if strings.Contains(line, `"level":"`+level+`"`) && strings.Contains(line, `"msg":"`+msg+`"`) {
			n++
		}
	}
	return n
}

// TestPreservedFoundOnDisk: a copy on disk without a record (the database was
// put back from before it, or a crash came between the two) gets one at start.
func TestPreservedFoundOnDisk(t *testing.T) {
	const added, unread = "preserved copy found on disk, record added", "preserved copy on disk not read"
	d := newDepFixture(t)
	keep := func(note string) store.Preserved {
		t.Helper()
		p, err := d.srv.preserveDeployed(t.Context(), note)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	_, tag1 := d.deployChange(t, d.tag, "first.example")
	first := d.liveNow(t)
	lost, damaged, unreadable, known := keep("lost"), keep("damaged"), keep("unreadable"), keep("known")
	_, tag2 := d.deployChange(t, tag1, "second.example")
	for _, p := range []store.Preserved{lost, damaged, unreadable} {
		if err := d.srv.store.PreservedDelete(t.Context(), p.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(d.preservedDir(damaged.ID, "dhcpd.conf"), []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.preservedDir(unreadable.ID, "manifest.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.srv.RegisterPreserved()

	if n := d.logged("INFO", added); n != 2 {
		t.Errorf("%d info lines: %s", n, d.logs.String())
	}
	if n := d.logged("WARN", unread); n != 1 {
		t.Errorf("%d warn lines: %s", n, d.logs.String())
	}
	if _, err := os.Stat(d.preservedDir(unreadable.ID, "dhcpd.conf")); err != nil {
		t.Errorf("the unreadable copy: %v", err)
	}
	m := body(t, d.do("GET", "/v1/preserved", d.authHdr(), ""), 200)
	if m["page"].(map[string]any)["total"] != 3.0 {
		t.Fatalf("list: %v", m)
	}
	refused(t, d.do("GET", "/v1/preserved/"+unreadable.ID, d.authHdr(), ""), 404, "not_found")
	got, err := d.srv.store.PreservedGet(t.Context(), lost.ID)
	if err != nil || got != lost {
		t.Errorf("record %+v, want %+v (%v)", got, lost, err)
	}
	if got, err := d.srv.store.PreservedGet(t.Context(), known.ID); err != nil || got != known {
		t.Errorf("the existing record %+v, want %+v (%v)", got, known, err)
	}
	v := body(t, d.do("GET", "/v1/preserved/"+damaged.ID, d.authHdr(), ""), 200)
	if damage, _ := v["damage"].(string); v["intact"] != false || !strings.HasPrefix(damage, "dhcpd.conf: ") {
		t.Errorf("damaged: %v", v)
	}
	v = body(t, d.do("GET", "/v1/preserved/"+lost.ID, d.authHdr(), ""), 200)
	if v["intact"] != true || v["current"] != false || v["note"] != "lost" || v["deployment_id"] != lost.DeploymentID || lost.DeploymentID == "" {
		t.Errorf("found: %v", v)
	}
	if w := d.restoreKept(lost.ID, tag2); w.Code != 201 || d.liveNow(t) != first {
		t.Fatalf("restore: %d %s", w.Code, w.Body.String())
	}
	v = body(t, d.do("GET", "/v1/preserved/"+lost.ID, d.authHdr(), ""), 200)
	if v["current"] != true {
		t.Errorf("after the restore: %v", v)
	}
	if w := d.do("DELETE", "/v1/preserved/"+lost.ID, d.authHdr(), ""); w.Code != 204 {
		t.Errorf("delete: %d %s", w.Code, w.Body.String())
	}
}

// TestPreservedRestoreWithoutRevision: an older database does not hold the
// revision of a copy found on disk.
func TestPreservedRestoreWithoutRevision(t *testing.T) {
	d := newPreservedFixture(t)
	_, tag := d.deployChange(t, d.tag, "first.example")
	id := body(t, d.keep("a"), 201)["id"].(string)
	p, err := d.srv.store.PreservedGet(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.srv.store.PreservedDelete(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	p.RevisionID = "gone"
	if err := d.srv.store.PreservedAdd(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	live, before := d.liveNow(t), d.draftNow(t)
	w := d.restoreKept(id, tag)
	refused(t, w, 409, "not_restorable")
	if !strings.Contains(w.Body.String(), "this copy's revision is not in Mooring's database; use step C of its RESTORE.txt") {
		t.Errorf("message: %s", w.Body.String())
	}
	if d.liveNow(t) != live || d.draftNow(t).HeadID != before.HeadID {
		t.Error("something changed")
	}
}
