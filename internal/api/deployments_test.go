package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/deploy/deploytest"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

// depFixture is an imported fixture whose rendered base is live (0640) in
// a temp config folder, with one draft change and a scripted helper.
type depFixture struct {
	*fixture
	path string // the live file
	dir  string // its folder
	h    *deploytest.Helper
	tag  string // the draft head's ETag
	old  []byte // the live file
}

func newDepFixture(t *testing.T) *depFixture {
	t.Helper()
	f, path, tag := adoptFixture(t)
	writeExport(t, f, path, "") // head is base: the live file is the rendered base
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f.srv.cfg.DataDir = t.TempDir()
	f.srv.RegisterReservations()
	f.srv.RegisterSubnets()
	f.srv.RegisterOptionDefs()
	f.srv.RegisterKeysZones()
	f.srv.RegisterComments()
	f.srv.RegisterBatch()
	h := &deploytest.Helper{Dir: filepath.Dir(path), Live: "dhcpd.conf"}
	f.srv.RegisterDeployments(h)
	return &depFixture{fixture: f, path: path, dir: filepath.Dir(path), h: h, tag: patchDomain(t, f, tag), old: old}
}

func (d *depFixture) deploy(tag string) *httptest.ResponseRecorder {
	return d.do("POST", "/v1/deployments", d.authHdr(), "", "If-Match", tag)
}

func (d *depFixture) liveNow(t *testing.T) string {
	t.Helper()
	return readFile(t, d.path)
}

func (d *depFixture) folder(t *testing.T) []string {
	t.Helper()
	es, err := os.ReadDir(d.dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// body is the decoded problem or object of w, failing unless status is want.
func body(t *testing.T, w *httptest.ResponseRecorder, want int) map[string]any {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body.String())
	}
	return decodeObject(t, w)
}

func TestDeployApplies(t *testing.T) {
	d := newDepFixture(t)
	w := d.deploy(d.tag)
	m := body(t, w, 201)
	if m["status"] != "applied" || m["id"] == "" || w.Header().Get("Location") != "/v1/deployments/"+m["id"].(string) {
		t.Fatalf("body %v, Location %q", m, w.Header().Get("Location"))
	}
	if !strings.Contains(d.liveNow(t), "adopted.example") {
		t.Error("the live file does not hold the deployed change")
	}
	if n := draftChanges(t, d.fixture); n != 0 {
		t.Errorf("draft still has %d changes", n)
	}
	list := body(t, d.do("GET", "/v1/deployments", d.authHdr(), ""), 200)
	if l, _ := list["deployments"].([]any); len(l) != 1 {
		t.Errorf("list: %v", list)
	}
	one := body(t, d.do("GET", "/v1/deployments/"+m["id"].(string), d.authHdr(), ""), 200)
	if one["status"] != "applied" || one["backup"] == "" {
		t.Errorf("get: %v", one)
	}
	if w := d.do("GET", "/v1/deployments/nope", d.authHdr(), ""); w.Code != 404 {
		t.Errorf("unknown id: %d", w.Code)
	}
	dr := body(t, d.do("GET", "/v1/drift", d.authHdr(), ""), 200)
	if dr["drift"] != false {
		t.Errorf("drift after deploy: %v", dr)
	}
}

func TestDeployPreconditions(t *testing.T) {
	d := newDepFixture(t)
	if w := d.do("POST", "/v1/deployments", d.authHdr(), ""); w.Code != 428 {
		t.Errorf("no If-Match: %d", w.Code)
	}
	if w := d.deploy(draft.ETag("stale")); w.Code != 412 {
		t.Errorf("stale If-Match: %d", w.Code)
	}
	if len(d.h.CallList()) != 0 {
		t.Errorf("helper called: %v", d.h.CallList())
	}
}

func TestDeployEmptyDraft(t *testing.T) {
	d := newDepFixture(t)
	w := d.do("DELETE", "/v1/draft", d.authHdr(), "", "If-Match", d.tag)
	if w.Code != 200 {
		t.Fatalf("reset: %d %s", w.Code, w.Body.String())
	}
	w = d.deploy(w.Header().Get("ETag"))
	if body(t, w, 409); problemCode(t, w.Body.String()) != "empty_draft" {
		t.Errorf("body %s", w.Body.String())
	}
}

// handEdit adds a global option to the live file by hand, so it is no
// longer the rendered base.
func (d *depFixture) handEdit(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(d.path, append([]byte(d.liveNow(t)), "option domain-name \"hand.example\";\n"...), 0o640); err != nil {
		t.Fatal(err)
	}
}

func TestDeployDrift(t *testing.T) {
	d := newDepFixture(t)
	d.handEdit(t)
	before := d.liveNow(t)
	w := d.deploy(d.tag)
	m := body(t, w, 409)
	if problemCode(t, w.Body.String()) != "drift" {
		t.Fatalf("body %s", w.Body.String())
	}
	if diff, _ := m["semantic_diff"].([]any); len(diff) == 0 {
		t.Errorf("no semantic diff: %s", w.Body.String())
	}
	if d.liveNow(t) != before || len(d.h.CallList()) != 0 || len(d.folder(t)) != 1 {
		t.Errorf("the refusal changed something: calls %v, folder %v", d.h.CallList(), d.folder(t))
	}
	if rows, _ := d.srv.store.DeploymentList(context.Background()); len(rows) != 0 {
		t.Errorf("a deployment row exists: %v", rows)
	}
	// Reads keep working.
	if w := d.do("GET", "/v1/live", d.authHdr(), ""); w.Code != 200 {
		t.Errorf("GET /v1/live: %d", w.Code)
	}
}

func TestDeployDriftUnparseable(t *testing.T) {
	d := newDepFixture(t)
	if err := os.WriteFile(d.path, []byte("this is { not dhcpd"), 0o640); err != nil {
		t.Fatal(err)
	}
	w := d.deploy(d.tag)
	body(t, w, 409)
	if problemCode(t, w.Body.String()) != "drift" || !strings.Contains(w.Body.String(), "does not parse") {
		t.Errorf("body %s", w.Body.String())
	}
}

func TestDeployDhcpdTestFailed(t *testing.T) {
	d := newDepFixture(t)
	d.h.TestResp = helperproto.Response{RC: 1, Output: "/x.conf line 3: unexpected token " + fixtureSecret + "\nsecond problem\n"}
	before := d.liveNow(t)
	w := d.deploy(d.tag)
	m := body(t, w, 422)
	if problemCode(t, w.Body.String()) != "dhcpd_test_failed" {
		t.Fatalf("body %s", w.Body.String())
	}
	if p, _ := m["problems"].([]any); len(p) != 2 || strings.Contains(w.Body.String(), fixtureSecret) {
		t.Errorf("problems not two masked lines: %s", w.Body.String())
	}
	if d.liveNow(t) != before || len(d.folder(t)) != 1 {
		t.Errorf("something changed: %v", d.folder(t))
	}
	row := m["deployment"].(map[string]any)
	if row["status"] != "failed" {
		t.Errorf("row %v", row)
	}
}

func TestDeployFailureAfterInstallRestores(t *testing.T) {
	d := newDepFixture(t)
	d.h.WaitErrs = []error{errors.New("dhcpd exited")}
	w := d.deploy(d.tag)
	m := body(t, w, 502)
	if problemCode(t, w.Body.String()) != "deploy_failed" || m["deployment_status"] != "restored" || m["step"] != "wait-ready" {
		t.Fatalf("body %s", w.Body.String())
	}
	if d.liveNow(t) != string(d.old) {
		t.Error("the old file is not back")
	}
	if n := draftChanges(t, d.fixture); n == 0 {
		t.Error("the draft was emptied")
	}
}

func TestDeployRestoreFailed(t *testing.T) {
	d := newDepFixture(t)
	d.h.RestartErrs = []error{errors.New("first"), errors.New("second")}
	w := d.deploy(d.tag)
	m := body(t, w, 500)
	msg := m["errors"].([]any)[0].(map[string]any)["message"].(string)
	if problemCode(t, w.Body.String()) != "restore_failed" || !strings.Contains(msg, "step restart") || !strings.Contains(msg, "failed at step restart:") && !strings.Contains(msg, "restoring the previous file failed at step restart") {
		t.Fatalf("body %s", w.Body.String())
	}
	if m["deployment_status"] != "restore_failed" {
		t.Errorf("body %s", w.Body.String())
	}
}

// adoptFails is a store whose Adopt fails.
type adoptFails struct{ store.Store }

func (adoptFails) Adopt(context.Context, string) (store.Draft, error) {
	return store.Draft{}, errors.New("disk full")
}

func TestDeployUnrecorded(t *testing.T) {
	d := newDepFixture(t)
	d.srv.pipeline.Store = adoptFails{d.srv.pipeline.Store}
	w := d.deploy(d.tag)
	m := body(t, w, 500)
	msg := m["errors"].([]any)[0].(map[string]any)["message"].(string)
	if problemCode(t, w.Body.String()) != "deploy_unrecorded" || !strings.Contains(msg, "step adopt") || !strings.Contains(msg, "POST /v1/live/adopt") {
		t.Fatalf("body %s", w.Body.String())
	}
	if !strings.Contains(d.liveNow(t), "adopted.example") {
		t.Error("the new file is not live")
	}
}

func TestHelperUnavailable(t *testing.T) {
	d := newDepFixture(t)
	d.srv.helper = &deploy.SocketHelper{Socket: filepath.Join(t.TempDir(), "missing.sock")}
	for _, c := range []struct{ method, path string }{{"POST", "/v1/deployments"}, {"POST", "/v1/draft/validate"}} {
		w := d.do(c.method, c.path, d.authHdr(), "", "If-Match", d.tag)
		body(t, w, 503)
		if problemCode(t, w.Body.String()) != "helper_unavailable" {
			t.Errorf("%s: %s", c.path, w.Body.String())
		}
	}
	d.srv.helper = nil
	for _, p := range []string{"/v1/deployments", "/v1/draft/validate"} {
		if w := d.do("POST", p, d.authHdr(), "", "If-Match", d.tag); w.Code != 503 {
			t.Errorf("no helper, %s: %d", p, w.Code)
		}
	}
}

func TestValidate(t *testing.T) {
	d := newDepFixture(t)
	before := d.folder(t)
	live := d.liveNow(t)
	w := d.do("POST", "/v1/draft/validate", d.authHdr(), "")
	m := body(t, w, 200)
	if m["ok"] != true {
		t.Fatalf("body %s", w.Body.String())
	}
	calls := d.h.CallList()
	if len(calls) != 1 || !strings.HasPrefix(calls[0], "test .mooring-test-") {
		t.Errorf("calls %v", calls)
	}
	if !strings.Contains(string(d.h.Tested[0]), "adopted.example") {
		t.Error("the test file is not the draft head's rendering")
	}
	if d.liveNow(t) != live || !slices.Equal(d.folder(t), before) {
		t.Errorf("validate wrote the live folder: %v", d.folder(t))
	}
	d.h.TestResp = helperproto.Response{RC: 1, Output: "bad line " + fixtureSecret + "\n"}
	w = d.do("POST", "/v1/draft/validate", d.authHdr(), "")
	m = body(t, w, 200)
	if p, _ := m["problems"].([]any); m["ok"] != false || len(p) != 1 || strings.Contains(w.Body.String(), fixtureSecret) {
		t.Errorf("failing validate: %s", w.Body.String())
	}
	if !slices.Equal(d.folder(t), before) {
		t.Errorf("the test file was left: %v", d.folder(t))
	}
}

func TestDriftEndpoint(t *testing.T) {
	d := newDepFixture(t)
	m := body(t, d.do("GET", "/v1/drift", d.authHdr(), ""), 200)
	if m["drift"] != false || m["live_sha256"] != m["deployed_sha256"] || m["live_sha256"] == "" {
		t.Fatalf("clean: %v", m)
	}
	d.handEdit(t)
	w := d.do("GET", "/v1/drift", d.authHdr(), "")
	m = body(t, w, 200)
	if diff, _ := m["semantic_diff"].([]any); m["drift"] != true || len(diff) == 0 || m["live_sha256"] == m["deployed_sha256"] {
		t.Errorf("after a hand edit: %s", w.Body.String())
	}
}

// TestDeploymentRunningOnEveryWrite blocks a deployment in dhcpd -t and
// sends every kind of write: each is 409 deployment_running.
func TestDeploymentRunningOnEveryWrite(t *testing.T) {
	d := newDepFixture(t)
	started, release := make(chan struct{}, 1), make(chan struct{})
	d.h.Started, d.h.Release = started, release
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- d.deploy(d.tag) }()
	<-started
	hdr := []string{"If-Match", d.tag, "Content-Type", "application/json"}
	for _, c := range []struct{ method, path, body string }{
		{"PATCH", "/v1/global", `{"options":[{"name":"domain-name","op":"option","value":"x.example"}]}`},
		{"POST", "/v1/reservations", `{"name":"n1","mac":"02:00:00:00:00:aa","fixed_addresses":["192.168.30.32"]}`},
		{"POST", "/v1/subnets", `{"network":"192.168.35.0/24"}`},
		{"POST", "/v1/subnets/192.168.35.0_24/pools", `{"ranges":[{"low":"192.168.35.10","high":"192.168.35.20"}]}`},
		{"POST", "/v1/option-definitions", `{"name":"other-code","code":225,"format":"text"}`},
		{"POST", "/v1/keys", `{"name":"k2","algorithm":"hmac-sha256","secret":"` + fakeSecretB + `"}`},
		{"POST", "/v1/zones", `{"name":"new.example.","primary":["192.168.10.10"],"key":"rndc-key"}`},
		{"POST", "/v1/comments", `{"anchor":"key:rndc-key","position":"before","text":"# x"}`},
		{"POST", "/v1/draft/batch", `{"operations":[{"method":"PATCH","path":"/v1/global","body":{"options":[{"name":"domain-name","op":"option","value":"y.example"}]}}]}`},
		{"DELETE", "/v1/draft", ""},
		{"POST", "/v1/live/adopt", ""},
		{"POST", "/v1/import/live", ""},
		{"POST", "/v1/deployments", ""},
	} {
		w := d.do(c.method, c.path, d.authHdr(), c.body, hdr...)
		if w.Code != 409 || problemCode(t, w.Body.String()) != "deployment_running" {
			t.Errorf("%s %s: %d %s", c.method, c.path, w.Code, w.Body.String())
		}
	}
	if w := d.do("POST", "/v1/import", d.authHdr(), readFixture(t), "Content-Type", "text/plain"); w.Code != 409 || problemCode(t, w.Body.String()) != "deployment_running" {
		t.Errorf("POST /v1/import: %d %s", w.Code, w.Body.String())
	}
	// A GET still works.
	if w := d.do("GET", "/v1/draft", d.authHdr(), ""); w.Code != 200 {
		t.Errorf("GET /v1/draft: %d", w.Code)
	}
	close(release)
	if w := <-done; w.Code != 201 {
		t.Fatalf("the deployment: %d %s", w.Code, w.Body.String())
	}
}

// TestDeployOutlivesWriteTimeout: the server's write timeout is shorter
// than the deployment; the answer still arrives because the route sets its
// own deadline from the helper timeouts.
func TestDeployOutlivesWriteTimeout(t *testing.T) {
	d := newDepFixture(t)
	d.srv.cfg.HelperTimeout, d.srv.cfg.ReadySettle, d.srv.cfg.RestartWait = time.Second, time.Second, time.Second
	release := make(chan struct{})
	d.h.Release = release
	ts := httptest.NewUnstartedServer(d.srv)
	ts.Config.WriteTimeout = 300 * time.Millisecond
	ts.Start()
	defer ts.Close()
	time.AfterFunc(900*time.Millisecond, func() { close(release) })
	req, _ := http.NewRequest("POST", ts.URL+"/v1/deployments", nil)
	req.Header.Set("Authorization", d.authHdr())
	req.Header.Set("If-Match", d.tag)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("the answer never came: %v", err)
	}
	defer resp.Body.Close()
	var m map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil || resp.StatusCode != 201 || m["status"] != "applied" {
		t.Fatalf("status %d, body %v, %v", resp.StatusCode, m, err)
	}
}

// TestDeployBudgetFromTimeouts: the write deadline covers the worst case
// of the configured timeouts, and grows with them.
func TestDeployBudgetFromTimeouts(t *testing.T) {
	s := &Server{}
	base := s.deployBudget()
	s.cfg.HelperTimeout, s.cfg.RestartWait, s.cfg.TargetStop = 90*time.Second, 80*time.Second, 40*time.Second
	if got := s.deployBudget(); got <= base || got < 2*(80+90+40)*time.Second {
		t.Errorf("budget %v (default %v)", got, base)
	}
}

func TestDeploySecretSweep(t *testing.T) {
	d := newDepFixture(t)
	d.handEdit(t) // drift; the hand edit adds nothing secret, so also differ a key secret
	if err := os.WriteFile(d.path, []byte(strings.Replace(d.liveNow(t), fixtureSecret, fakeSecretA, 1)), 0o640); err != nil {
		t.Fatal(err)
	}
	var bodies []string
	get := func(method, path string) {
		w := d.do(method, path, d.authHdr(), "", "If-Match", d.tag)
		bodies = append(bodies, w.Body.String())
	}
	get("POST", "/v1/deployments") // drift
	get("GET", "/v1/drift")
	d.h.TestResp = helperproto.Response{RC: 1, Output: "x " + fixtureSecret + " y\nkey \"k\" { secret " + fixtureSecret + "; }\n"}
	get("POST", "/v1/draft/validate")
	if err := os.WriteFile(d.path, d.old, 0o640); err != nil {
		t.Fatal(err)
	}
	get("POST", "/v1/deployments") // dhcpd_test_failed
	d.h.TestResp = helperproto.Response{}
	d.h.WaitErrs = []error{errors.New("failed " + fixtureSecret)}
	get("POST", "/v1/deployments") // restored
	d.h.WaitErrs = nil
	time.Sleep(1100 * time.Millisecond) // backup names carry the second and a near-constant id prefix
	get("POST", "/v1/deployments")      // applied
	get("GET", "/v1/deployments")
	rows, _ := d.srv.store.DeploymentList(context.Background())
	for _, r := range rows {
		get("GET", "/v1/deployments/"+r.ID)
		j, _ := json.Marshal(r)
		bodies = append(bodies, string(j))
	}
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
	if len(rows) == 0 {
		t.Error("no deployments recorded")
	}
}
