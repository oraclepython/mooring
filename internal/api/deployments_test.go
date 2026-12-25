package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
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

// TestDeployEmptyDraftTitle: the title is words; the code is in errors[0].
func TestDeployEmptyDraftTitle(t *testing.T) {
	d := newDepFixture(t)
	w := d.do("DELETE", "/v1/draft", d.authHdr(), "", "If-Match", d.tag)
	w = d.deploy(w.Header().Get("ETag"))
	var p struct {
		Title  string `json:"title"`
		Errors []struct {
			Code string `json:"code"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || len(p.Errors) == 0 {
		t.Fatalf("body %s: %v", w.Body.String(), err)
	}
	if p.Title != "The draft has no changes to deploy" || p.Errors[0].Code != "empty_draft" {
		t.Errorf("title %q code %q", p.Title, p.Errors[0].Code)
	}
}

// TestDeployProblemTitles: every code given to newDeployProblem has a title
// and every title is used.
func TestDeployProblemTitles(t *testing.T) {
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if id, ok := c.Fun.(*ast.Ident); !ok || id.Name != "newDeployProblem" || len(c.Args) < 2 {
				return true
			}
			switch a := c.Args[1].(type) {
			case *ast.BasicLit:
				v, _ := strconv.Unquote(a.Value)
				used[v] = true
			case *ast.SelectorExpr:
				if a.Sel.Name == "CodeDrift" {
					used[draft.CodeDrift] = true
					break
				}
				t.Errorf("%s: code is not a literal", fset.Position(c.Pos()))
			default:
				t.Errorf("%s: code is not a literal", fset.Position(c.Pos()))
			}
			return true
		})
	}
	for code := range used {
		if deployTitles[code] == "" {
			t.Errorf("no title for code %q", code)
		}
	}
	for code := range deployTitles {
		if !used[code] {
			t.Errorf("title for unused code %q", code)
		}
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

// adoptFails is a store whose Adopt and AdoptDeployment fail.
type adoptFails struct{ store.Store }

func (adoptFails) Adopt(context.Context, string) (store.Draft, error) {
	return store.Draft{}, errors.New("disk full")
}

func (adoptFails) AdoptDeployment(context.Context, string, store.Deployment) (store.Draft, error) {
	return store.Draft{}, errors.New("disk full")
}

func (s adoptFails) DeploymentFinish(ctx context.Context, e store.DeploymentEnd) (store.Draft, *store.Notification, error) {
	if e.Adopt {
		return store.Draft{}, nil, errors.New("disk full")
	}
	return s.Store.DeploymentFinish(ctx, e)
}

func TestDeployUnrecorded(t *testing.T) {
	d := newDepFixture(t)
	d.srv.pipeline.Store = adoptFails{d.srv.pipeline.Store}
	w := d.deploy(d.tag)
	m := body(t, w, 500)
	msg := m["errors"].([]any)[0].(map[string]any)["message"].(string)
	if problemCode(t, w.Body.String()) != "deploy_unrecorded" || !strings.Contains(msg, "step adopt") || !strings.Contains(msg, "Operations > Activity") {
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
		{"POST", "/v1/subnets", `{"id":"` + sn35 + `","network":"192.168.35.0/24"}`},
		{"POST", "/v1/pools", `{"subnet":"` + sn35 + `","ranges":[{"low":"192.168.35.10","high":"192.168.35.20"}]}`},
		{"POST", "/v1/option-definitions", `{"name":"other-code","code":225,"format":"text"}`},
		{"POST", "/v1/keys", `{"name":"k2","algorithm":"hmac-sha256","secret":"` + fakeSecretB + `"}`},
		{"POST", "/v1/zones", `{"name":"new.example.","primary":["192.168.10.10"],"key":"{key:rndc-key}"}`},
		{"POST", "/v1/comments", `{"anchor":"{key:rndc-key}","position":"before","text":"# x"}`},
		{"POST", "/v1/draft/batch", `{"operations":[{"method":"PATCH","path":"/v1/global","body":{"options":[{"name":"domain-name","op":"option","value":"y.example"}]}}]}`},
		{"DELETE", "/v1/draft", ""},
		{"POST", "/v1/live/adopt", ""},
		{"POST", "/v1/import/live", ""},
		{"POST", "/v1/deployments", ""},
	} {
		w := d.do(c.method, c.path, d.authHdr(), d.at(t, c.body), hdr...)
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
	d.srv.cfg.EnvSet = map[string]bool{"MOORING_RESTART_WAIT_S": true}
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
	s.cfg.EnvSet = map[string]bool{"MOORING_RESTART_WAIT_S": true}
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
	get("POST", "/v1/deployments") // applied
	// Restores: drift, a failed one (restored) and a good one.
	rows0, _ := d.srv.store.DeploymentList(context.Background())
	dr0, _ := d.srv.store.Draft(context.Background())
	restore := func() { bodies = append(bodies, d.restore(rows0[0].ID, draft.ETag(dr0.HeadID)).Body.String()) }
	applied := d.liveNow(t)
	if err := os.WriteFile(d.path, []byte(strings.Replace(applied, fixtureSecret, fakeSecretA, 1)), 0o640); err != nil {
		t.Fatal(err)
	}
	restore() // drift
	if err := os.WriteFile(d.path, []byte(applied), 0o640); err != nil {
		t.Fatal(err)
	}
	d.h.TestResp = helperproto.Response{RC: 1, Output: "x " + fixtureSecret + "\n"}
	restore() // dhcpd_test_failed
	d.h.TestResp = helperproto.Response{}
	d.h.WaitErrs = []error{errors.New("failed " + fixtureSecret)}
	restore() // restored
	d.h.WaitErrs = nil
	restore() // applied
	// DDNS failure lines quoting a key's secret, with and without the
	// keyword.
	d.h.DDNSLines = []helperproto.LogLine{
		{Time: time.Now().UTC().Format(time.RFC3339Nano), Line: "Unable to add forward map from a. to 10.0.0.1: " + fixtureSecret},
		{Time: time.Now().UTC().Format(time.RFC3339Nano), Line: `Forward map from a. to 10.0.0.1 FAILED: key "k" { secret "` + fakeSecretA + `"; }`},
	}
	get("GET", "/v1/ddns")
	get("GET", "/v1/ddns?since="+url.QueryEscape(time.Now().Add(-time.Hour).Format(time.RFC3339)))
	if n := strings.Count(bodies[len(bodies)-1], "[REDACTED]"); n != 2 {
		t.Errorf("ddns lines not both masked (%d): %s", n, bodies[len(bodies)-1])
	}
	get("GET", "/v1/deployments")
	rows, _ := d.srv.store.DeploymentList(context.Background())
	for _, r := range rows {
		get("GET", "/v1/deployments/"+r.ID)
		get("GET", "/v1/deployments/"+r.ID+"?ddns=1")
		get("GET", "/v1/deployments/"+r.ID+"/file")
		get("GET", "/v1/deployments/"+r.ID+"/diff")
		get("GET", "/v1/deployments/"+r.ID+"/diff?against=live")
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

// deployChange patches the global domain-name to v on top of tag and
// deploys it; it returns the deployment's id and the new head ETag.
func (d *depFixture) deployChange(t *testing.T, tag, v string) (string, string) {
	t.Helper()
	w := d.do("PATCH", "/v1/global", d.authHdr(), `{"options":[{"name":"domain-name","op":"option","value":"`+v+`"}]}`,
		"If-Match", tag, "Content-Type", "application/json")
	if w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	w = d.deploy(w.Header().Get("ETag"))
	m := body(t, w, 201)
	return m["id"].(string), w.Header().Get("ETag")
}

func (d *depFixture) restore(id, tag string) *httptest.ResponseRecorder {
	return d.do("POST", "/v1/deployments/"+id+"/restore", d.authHdr(), "", "If-Match", tag)
}

func (d *depFixture) revisions(t *testing.T) []store.Revision {
	t.Helper()
	rs, err := d.srv.store.Revisions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// TestRestoreReturnsToRevision: after two deployments, restoring the first
// puts its rendering live, as a new deployment and a new revision with
// cause rollback whose parent is the deployed revision; history stays.
func TestRestoreReturnsToRevision(t *testing.T) {
	d := newDepFixture(t)
	id1, tag1 := d.deployChange(t, d.tag, "first.example")
	first := d.liveNow(t)
	_, tag2 := d.deployChange(t, tag1, "second.example")
	if !strings.Contains(d.liveNow(t), "second.example") {
		t.Fatal("second deployment not live")
	}
	nRev := len(d.revisions(t))
	w := d.restore(id1, tag2)
	m := body(t, w, 201)
	if m["status"] != "applied" || m["id"] == id1 || m["backup"] == "" {
		t.Fatalf("body %v", m)
	}
	if d.liveNow(t) != first {
		t.Fatal("live is not the first deployment's rendering")
	}
	revs := d.revisions(t) // newest first
	if len(revs) != nRev+1 || revs[0].Cause != store.CauseRollback || revs[0].ParentID != revs[1].ID {
		t.Fatalf("revisions %+v", revs)
	}
	if w.Header().Get("ETag") != etag(revs[0].ID) || w.Header().Get("Location") != "/v1/deployments/"+m["id"].(string) {
		t.Errorf("headers %v", w.Header())
	}
	dr, _ := d.srv.store.Draft(context.Background())
	if dr.BaseID != revs[0].ID || dr.HeadID != revs[0].ID || draftChanges(t, d.fixture) != 0 {
		t.Errorf("draft %+v", dr)
	}
	if dp := body(t, d.do("GET", "/v1/drift", d.authHdr(), ""), 200); dp["drift"] != false {
		t.Errorf("drift after restore: %v", dp)
	}
	if l := body(t, d.do("GET", "/v1/deployments", d.authHdr(), ""), 200)["deployments"].([]any); len(l) != 3 {
		t.Errorf("deployments %d", len(l))
	}
}

// TestRestoreNeedsEmptyDraft: a draft with changes refuses, nothing runs.
func TestRestoreNeedsEmptyDraft(t *testing.T) {
	d := newDepFixture(t)
	id1, tag1 := d.deployChange(t, d.tag, "first.example")
	tag2 := patchDomainTo(t, d, tag1, "pending.example")
	calls, before := len(d.h.CallList()), d.liveNow(t)
	w := d.restore(id1, tag2)
	body(t, w, 409)
	if problemCode(t, w.Body.String()) != "draft_not_empty" {
		t.Fatalf("body %s", w.Body.String())
	}
	if len(d.h.CallList()) != calls || d.liveNow(t) != before || draftChanges(t, d.fixture) != 1 {
		t.Error("the refusal changed something")
	}
}

func patchDomainTo(t *testing.T, d *depFixture, tag, v string) string {
	t.Helper()
	w := d.do("PATCH", "/v1/global", d.authHdr(), `{"options":[{"name":"domain-name","op":"option","value":"`+v+`"}]}`,
		"If-Match", tag, "Content-Type", "application/json")
	if w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	return w.Header().Get("ETag")
}

// TestRestoreRefusesDrift: a hand-edited live file is never overwritten.
func TestRestoreRefusesDrift(t *testing.T) {
	d := newDepFixture(t)
	id1, tag1 := d.deployChange(t, d.tag, "first.example")
	_, tag2 := d.deployChange(t, tag1, "second.example")
	d.handEdit(t)
	before, folder, nRev := d.liveNow(t), d.folder(t), len(d.revisions(t))
	rows, _ := d.srv.store.DeploymentList(context.Background())
	calls := len(d.h.CallList())
	w := d.restore(id1, tag2)
	body(t, w, 409)
	if problemCode(t, w.Body.String()) != "drift" {
		t.Fatalf("body %s", w.Body.String())
	}
	after, _ := d.srv.store.DeploymentList(context.Background())
	if d.liveNow(t) != before || !slices.Equal(d.folder(t), folder) || len(d.h.CallList()) != calls ||
		len(after) != len(rows) || len(d.revisions(t)) != nRev {
		t.Error("the drift refusal wrote something")
	}
}

// TestRestoreImportRevision: the import counts as a deployment; it is
// addressed by its revision id. Other revisions and unknown ids are 404.
func TestRestoreImportRevision(t *testing.T) {
	d := newDepFixture(t)
	_, tag1 := d.deployChange(t, d.tag, "first.example")
	revs := d.revisions(t)
	imp := revs[len(revs)-1]
	if imp.Cause != store.CauseImport {
		t.Fatalf("oldest revision %+v", imp)
	}
	if string(d.old) == d.liveNow(t) {
		t.Fatal("deployment did not change the live file")
	}
	if w := d.restore(revs[1].ID, tag1); w.Code != 404 { // a draft revision is not a deployment
		t.Fatalf("draft revision: %d %s", w.Code, w.Body.String())
	}
	if w := d.restore("nope", tag1); w.Code != 404 {
		t.Fatalf("unknown id: %d", w.Code)
	}
	m := body(t, d.restore(imp.ID, tag1), 201)
	if m["status"] != "applied" || d.liveNow(t) != string(d.old) {
		t.Fatalf("body %v, live changed: %v", m, d.liveNow(t) != string(d.old))
	}
}

// TestRestoreOnlyAppliedDeployments: a deployment that did not install
// (here a failed one) cannot be restored, and a restore needs If-Match.
func TestRestoreOnlyAppliedDeployments(t *testing.T) {
	d := newDepFixture(t)
	d.h.TestResp = helperproto.Response{RC: 1, Output: "bad\n"}
	body(t, d.deploy(d.tag), 422)
	rows, _ := d.srv.store.DeploymentList(context.Background())
	if len(rows) != 1 || rows[0].Status != store.DeploymentFailed {
		t.Fatalf("rows %+v", rows)
	}
	d.h.TestResp = helperproto.Response{}
	w := d.do("DELETE", "/v1/draft", d.authHdr(), "", "If-Match", d.tag)
	if w.Code != 200 {
		t.Fatalf("reset: %d", w.Code)
	}
	if w := d.restore(rows[0].ID, w.Header().Get("ETag")); w.Code != 409 || problemCode(t, w.Body.String()) != "not_restorable" {
		t.Errorf("failed deployment: %d %s", w.Code, w.Body.String())
	}
	if w := d.do("POST", "/v1/deployments/x/restore", d.authHdr(), ""); w.Code != 428 {
		t.Errorf("no If-Match: %d", w.Code)
	}
}

// TestValidateHelperFailureHasNoDeploymentStatus: a helper failure in
// validate is 502 deploy_failed at step test, and names no deployment
// status (validate records no deployment).
func TestValidateHelperFailureHasNoDeploymentStatus(t *testing.T) {
	d := newDepFixture(t)
	d.h.TestErr = errors.New("exec failed")
	w := d.do("POST", "/v1/draft/validate", d.authHdr(), "")
	m := body(t, w, 502)
	if problemCode(t, w.Body.String()) != "deploy_failed" || m["step"] != "test" {
		t.Fatalf("body %s", w.Body.String())
	}
	if _, ok := m["deployment_status"]; ok {
		t.Errorf("validate names a deployment status: %s", w.Body.String())
	}
}

// TestDeployDeadlineAfterRefusals: the write deadline is extended only once
// the cheap refusals (If-Match, no helper) have passed.
func TestDeployDeadlineAfterRefusals(t *testing.T) {
	d := newDepFixture(t)
	var logs strings.Builder
	d.srv.log = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	const extended = "write deadline not extended" // a ResponseRecorder cannot take a deadline
	for _, p := range []string{"/v1/deployments", "/v1/deployments/x/restore"} {
		logs.Reset()
		if w := d.do("POST", p, d.authHdr(), ""); w.Code != 428 || strings.Contains(logs.String(), extended) {
			t.Errorf("%s without If-Match: %d, deadline touched: %v", p, w.Code, strings.Contains(logs.String(), extended))
		}
	}
	h := d.srv.helper
	d.srv.helper = nil
	logs.Reset()
	if w := d.deploy(d.tag); w.Code != 503 || strings.Contains(logs.String(), extended) {
		t.Errorf("no helper: %d, deadline touched: %v", w.Code, strings.Contains(logs.String(), extended))
	}
	d.srv.helper = h
	logs.Reset()
	if w := d.deploy(d.tag); w.Code != 201 || !strings.Contains(logs.String(), extended) {
		t.Errorf("deploy: %d, deadline tried: %v", w.Code, strings.Contains(logs.String(), extended))
	}
}

// rollbackFails is a store whose Rollback and RollbackDeployment fail.
type rollbackFails struct{ store.Store }

func (rollbackFails) Rollback(context.Context, string, store.Revision) (store.Revision, error) {
	return store.Revision{}, errors.New("disk full")
}

func (rollbackFails) RollbackDeployment(context.Context, string, store.Revision, store.Deployment) (store.Revision, error) {
	return store.Revision{}, errors.New("disk full")
}

func (s rollbackFails) DeploymentFinish(ctx context.Context, e store.DeploymentEnd) (store.Draft, *store.Notification, error) {
	if e.Rollback != nil {
		return store.Draft{}, nil, errors.New("disk full")
	}
	return s.Store.DeploymentFinish(ctx, e)
}

// TestRestoreUnrecorded: a restore whose rollback revision cannot be
// recorded is deploy_unrecorded at step rollback, and does not send the
// operator to /v1/live/adopt, which cannot fix it.
func TestRestoreUnrecorded(t *testing.T) {
	d := newDepFixture(t)
	id1, tag1 := d.deployChange(t, d.tag, "first.example")
	first := d.liveNow(t)
	_, tag2 := d.deployChange(t, tag1, "second.example")
	d.srv.pipeline.Store = rollbackFails{d.srv.pipeline.Store}
	w := d.restore(id1, tag2)
	m := body(t, w, 500)
	msg := m["errors"].([]any)[0].(map[string]any)["message"].(string)
	if problemCode(t, w.Body.String()) != "deploy_unrecorded" || m["step"] != "rollback" ||
		strings.Contains(msg, "/v1/live/adopt") || !strings.Contains(msg, "recording the rollback revision failed") {
		t.Fatalf("body %s", w.Body.String())
	}
	if d.liveNow(t) != first {
		t.Error("the restored file is not live")
	}
}

// TestRestoreAlreadyCurrent: restoring the revision that is the base
// installs nothing and records nothing.
func TestRestoreAlreadyCurrent(t *testing.T) {
	d := newDepFixture(t)
	id1, tag1 := d.deployChange(t, d.tag, "first.example")
	calls, nRev, before := len(d.h.CallList()), len(d.revisions(t)), d.folder(t)
	w := d.restore(id1, tag1)
	body(t, w, 409)
	if problemCode(t, w.Body.String()) != "already_current" {
		t.Fatalf("body %s", w.Body.String())
	}
	if len(d.h.CallList()) != calls || len(d.revisions(t)) != nRev || !slices.Equal(d.folder(t), before) {
		t.Error("the refusal changed something")
	}
}

// TestValidateFailureWording: validate never speaks of a deployment.
func TestValidateFailureWording(t *testing.T) {
	d := newDepFixture(t)
	d.h.TestErr = errors.New("exec failed")
	w := d.do("POST", "/v1/draft/validate", d.authHdr(), "")
	body(t, w, 502)
	msg := w.Body.String()
	if !strings.Contains(msg, "validate could not run dhcpd -t") || strings.Contains(msg, "deployment failed") {
		t.Fatalf("body %s", msg)
	}
}

// TestRestoreSameBytesAlreadyCurrent: restoring a revision whose rendering
// is the base's, byte for byte, is already_current too: no needless
// restart.
func TestRestoreSameBytesAlreadyCurrent(t *testing.T) {
	d := newDepFixture(t)
	id1, tag1 := d.deployChange(t, d.tag, "first.example")
	_, tag2 := d.deployChange(t, tag1, "second.example")
	_, tag3 := d.deployChange(t, tag2, "first.example")
	calls, nRev, before := len(d.h.CallList()), len(d.revisions(t)), d.folder(t)
	w := d.restore(id1, tag3)
	body(t, w, 409)
	if problemCode(t, w.Body.String()) != "already_current" {
		t.Fatalf("body %s", w.Body.String())
	}
	if len(d.h.CallList()) != calls || len(d.revisions(t)) != nRev || !slices.Equal(d.folder(t), before) {
		t.Error("the refusal changed something")
	}
}

// TestValidateRefusedWhileDeploying: validate would queue behind the
// deployment's restart on the one-at-a-time helper, so it is 409
// deployment_running.
func TestValidateRefusedWhileDeploying(t *testing.T) {
	d := newDepFixture(t)
	started, release := make(chan struct{}, 1), make(chan struct{})
	d.h.Started, d.h.Release = started, release
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- d.deploy(d.tag) }()
	<-started
	got := make(chan *httptest.ResponseRecorder, 1)
	go func() { got <- d.do("POST", "/v1/draft/validate", d.authHdr(), "") }()
	select {
	case w := <-got:
		if w.Code != 409 || problemCode(t, w.Body.String()) != "deployment_running" {
			t.Errorf("validate: %d %s", w.Code, w.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Error("validate queued behind the deployment instead of being refused")
	}
	close(release)
	<-done
}

// TestDeploySurvivesClientDisconnect: the client goes away (its request
// context is cancelled) while the restart runs; the deployment still
// completes and its row ends applied.
func TestDeploySurvivesClientDisconnect(t *testing.T) {
	d := newDepFixture(t)
	started, release := make(chan struct{}, 1), make(chan struct{})
	d.h.RestartStarted, d.h.RestartRelease = started, release
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, "POST", "/v1/deployments", nil)
	req.Header.Set("Authorization", d.authHdr())
	req.Header.Set("If-Match", d.tag)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		d.srv.ServeHTTP(w, req)
		done <- w
	}()
	<-started
	cancel() // the client disconnects mid-restart
	close(release)
	if w := <-done; w.Code != 201 {
		t.Fatalf("deploy: %d %s", w.Code, w.Body.String())
	}
	list, err := d.srv.store.DeploymentList(context.Background())
	if err != nil || len(list) != 1 || list[0].Status != store.DeploymentApplied {
		t.Fatalf("deployments = %+v, %v; want one applied", list, err)
	}
	if !strings.Contains(d.liveNow(t), "adopted.example") {
		t.Error("the deployed change is not live")
	}
}

// draftFailsAfterRollback is a store whose Draft fails once a
// RollbackDeployment has succeeded.
type draftFailsAfterRollback struct {
	store.Store
	rolled *atomic.Bool
}

func (s draftFailsAfterRollback) RollbackDeployment(ctx context.Context, head string, rev store.Revision, d store.Deployment) (store.Revision, error) {
	r, err := s.Store.RollbackDeployment(ctx, head, rev, d)
	if err == nil {
		s.rolled.Store(true)
	}
	return r, err
}

func (s draftFailsAfterRollback) DeploymentFinish(ctx context.Context, e store.DeploymentEnd) (store.Draft, *store.Notification, error) {
	d, n, err := s.Store.DeploymentFinish(ctx, e)
	if err == nil && e.Rollback != nil {
		s.rolled.Store(true)
	}
	return d, n, err
}

func (s draftFailsAfterRollback) Draft(ctx context.Context) (store.Draft, error) {
	if s.rolled.Load() {
		return store.Draft{}, store.ErrNotFound // the worst answer: it would read as 404
	}
	return s.Store.Draft(ctx)
}

// TestRestoreRecordedDraftUnread: the rollback revision is recorded but
// the draft cannot be read back. That is neither "not recorded" (M2) nor a
// bare store error (M5): the problem says the restore was applied and
// recorded, and where the new ETag is.
func TestRestoreRecordedDraftUnread(t *testing.T) {
	d := newDepFixture(t)
	id1, tag1 := d.deployChange(t, d.tag, "first.example")
	first := d.liveNow(t)
	_, tag2 := d.deployChange(t, tag1, "second.example")
	wrapped := draftFailsAfterRollback{d.srv.pipeline.Store, new(atomic.Bool)}
	d.srv.pipeline.Store, d.srv.store = wrapped, wrapped
	w := d.restore(id1, tag2)
	m := body(t, w, 500)
	msg := m["errors"].([]any)[0].(map[string]any)["message"].(string)
	if problemCode(t, w.Body.String()) != "draft_unreadable" || m["deployment_status"] != "applied" ||
		!strings.Contains(msg, "applied and recorded") || !strings.Contains(msg, "GET /v1/draft") || strings.Contains(msg, "failed; ") {
		t.Fatalf("body %s", w.Body.String())
	}
	list, err := wrapped.Store.DeploymentList(context.Background())
	if err != nil || list[0].Status != store.DeploymentApplied || len(list[0].Problems) != 0 {
		t.Fatalf("restore row = %+v, %v; want applied without problems", list[0], err)
	}
	if d.liveNow(t) != first {
		t.Error("the restored file is not live")
	}
}

// updateFails is a store that cannot write a deployment row: DeploymentUpdate
// and both calls that save the row with the base fail.
type updateFails struct{ store.Store }

func (updateFails) DeploymentUpdate(context.Context, store.Deployment) error {
	return errors.New("disk full")
}

func (updateFails) AdoptDeployment(context.Context, string, store.Deployment) (store.Draft, error) {
	return store.Draft{}, errors.New("disk full")
}

func (updateFails) RollbackDeployment(context.Context, string, store.Revision, store.Deployment) (store.Revision, error) {
	return store.Revision{}, errors.New("disk full")
}

func (updateFails) DeploymentFinish(context.Context, store.DeploymentEnd) (store.Draft, *store.Notification, error) {
	return store.Draft{}, nil, errors.New("disk full")
}

// TestDeployRowNotUpdated: the deployment succeeds but its row cannot be
// updated (M5): deploy_unrecorded at step adopt, saying dhcpd serves the
// new file, with a problem line saying the row stays running until the next
// start marks it interrupted; not a bare store error.
func TestDeployRowNotUpdated(t *testing.T) {
	d := newDepFixture(t)
	d.srv.pipeline.Store = updateFails{d.srv.pipeline.Store}
	w := d.deploy(d.tag)
	m := body(t, w, 500)
	if problemCode(t, w.Body.String()) != "deploy_unrecorded" {
		t.Fatalf("body %s", w.Body.String())
	}
	msg := m["errors"].([]any)[0].(map[string]any)["message"].(string)
	if m["step"] != "adopt" || m["deployment_status"] != "applied" ||
		!strings.Contains(msg, "dhcpd serves the new file") || !strings.Contains(w.Body.String(), "the deployment row could not be updated") {
		t.Fatalf("body %s", w.Body.String())
	}
	if !strings.Contains(d.liveNow(t), "adopted.example") {
		t.Error("the new file is not live")
	}
}

// TestRestoreRowNotUpdated: a restore that succeeds but whose row cannot be
// updated answers deploy_unrecorded at step rollback (the restore is live),
// with the row's problem line, never a bare store error.
func TestRestoreRowNotUpdated(t *testing.T) {
	d := newDepFixture(t)
	id1, tag1 := d.deployChange(t, d.tag, "first.example")
	first := d.liveNow(t)
	_, tag2 := d.deployChange(t, tag1, "second.example")
	d.srv.pipeline.Store = updateFails{d.srv.pipeline.Store}
	w := d.restore(id1, tag2)
	m := body(t, w, 500)
	msg := m["errors"].([]any)[0].(map[string]any)["message"].(string)
	if problemCode(t, w.Body.String()) != "deploy_unrecorded" || m["step"] != "rollback" ||
		m["deployment_status"] != "applied" || !strings.Contains(msg, "dhcpd serves the restored revision") ||
		!strings.Contains(w.Body.String(), "the deployment row could not be updated") {
		t.Fatalf("body %s", w.Body.String())
	}
	if d.liveNow(t) != first {
		t.Error("the restored file is not live")
	}
}

// TestFailedDeployRowNotUpdated: a failed deployment whose row cannot be
// updated keeps its own answer (code, status, step) and adds a problem line
// saying the row stays running; never a bare 500.
func TestFailedDeployRowNotUpdated(t *testing.T) {
	for _, tc := range []struct {
		name, code, status string
		http               int
		set                func(*depFixture)
	}{
		{"dhcpd test fails", "dhcpd_test_failed", "failed", 422, func(d *depFixture) {
			d.h.TestResp = helperproto.Response{RC: 1, Output: "/x.conf line 3: unexpected token\n"}
		}},
		{"restored after wait-ready", "deploy_failed", "restored", 502, func(d *depFixture) {
			d.h.WaitErrs = []error{errors.New("dhcpd exited")}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDepFixture(t)
			tc.set(d)
			d.srv.pipeline.Store = updateFails{d.srv.pipeline.Store}
			w := d.deploy(d.tag)
			m := body(t, w, tc.http)
			if problemCode(t, w.Body.String()) != tc.code || m["deployment_status"] != tc.status {
				t.Fatalf("body %s", w.Body.String())
			}
			if !strings.Contains(w.Body.String(), "the deployment row could not be updated") {
				t.Errorf("no row problem line: %s", w.Body.String())
			}
			if d.liveNow(t) != string(d.old) {
				t.Error("the old file is not live")
			}
		})
	}
}

// profileOnlyDeploy applies a profile-only edit through the pipeline (the
// API has no profile route in these tests) and deploys it: a record-only
// deployment. It returns the deployment's body and the new ETag.
func (d *depFixture) profileOnlyDeploy(t *testing.T, tag, key string) (map[string]any, string) {
	t.Helper()
	r, err := d.srv.pipeline.Apply(context.Background(), tag,
		draft.ChangeDesc{Method: "PUT", Path: "/v1/test", Summary: "profile " + key},
		func(m *model.Model) error {
			if m.Profiles == nil {
				m.Profiles = map[string]json.RawMessage{}
			}
			m.Profiles[key] = json.RawMessage(`{"k":1}`)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	w := d.deploy(r.ETag)
	return body(t, w, 201), w.Header().Get("ETag")
}

func TestRestoreRecordOnly(t *testing.T) {
	d := newDepFixture(t)
	id1, tag1 := d.deployChange(t, d.tag, "first.example")
	b, tag2 := d.profileOnlyDeploy(t, tag1, "x")
	if b["record_only"] != true {
		t.Fatalf("profile-only deploy: %v", b)
	}
	calls, live := len(d.h.CallList()), d.liveNow(t)
	w := d.restore(id1, tag2)
	m := body(t, w, 201)
	if m["record_only"] != true || m["status"] != "applied" {
		t.Fatalf("restore: %v", m)
	}
	if len(d.h.CallList()) != calls || d.liveNow(t) != live {
		t.Error("a record-only restore touched dhcpd or the file")
	}
	got := body(t, d.do("GET", "/v1/deployments/"+m["id"].(string), d.authHdr(), ""), 200)
	if got["record_only"] != true {
		t.Fatalf("GET: %v", got)
	}
	dr, err := d.srv.store.Draft(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	mod, _, err := d.srv.pipeline.Revision(context.Background(), dr.BaseID)
	if err != nil {
		t.Fatal(err)
	}
	if len(mod.Profiles) != 0 {
		t.Fatalf("new base has profiles %v", mod.Profiles)
	}
}

// TestRestoreAlreadyCurrentSameProfiles: same rendering and same profiles
// stays already_current (TestRestoreSameBytesAlreadyCurrent).
func TestRestoreAlreadyCurrentSameProfiles(t *testing.T) {
	d := newDepFixture(t)
	id1, tag1 := d.deployChange(t, d.tag, "first.example")
	_, tag2 := d.deployChange(t, tag1, "second.example")
	_, tag3 := d.deployChange(t, tag2, "first.example")
	if w := d.restore(id1, tag3); w.Code != 409 || problemCode(t, w.Body.String()) != "already_current" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestDDNSWindowSkipsRecordOnly(t *testing.T) {
	d := newDepFixture(t)
	id1, tag1 := d.deployChange(t, d.tag, "first.example")
	r1, _ := d.srv.store.DeploymentGet(context.Background(), id1)
	b, _ := d.profileOnlyDeploy(t, tag1, "x")
	v, _ := d.ddns(t, "", 200)
	if !v.Since.Equal(r1.Started) {
		t.Errorf("since %v, want the normal deployment's start %v", v.Since, r1.Started)
	}
	if got := d.deploymentDDNS(t, id1); got["ddns_failures"] == nil {
		t.Errorf("the normal deployment was superseded by a record-only one: %v", got)
	}
	n := len(d.h.DDNSCalls())
	got := d.deploymentDDNS(t, b["id"].(string))
	if got["ddns_failures"] != nil || got["ddns_failures_unavailable"] != "not counted: record-only (dhcpd was not restarted)" {
		t.Errorf("record-only: %v", got)
	}
	if len(d.h.DDNSCalls()) != n {
		t.Error("helper called for a record-only deployment")
	}
}

// v1 turns the whole history into what a pre-leg-9a database holds (row and
// model JSON at version 1) and gives the server a fresh pipeline, as after
// a restart.
func (d *depFixture) v1(t *testing.T) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(d.fixture.dir, "mooring.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE revisions SET model_version = 1, model = replace(model, '"model_version":3', '"model_version":1')`); err != nil {
		t.Fatal(err)
	}
	d.srv.pipeline = &draft.Pipeline{Store: d.srv.store}
}

// TestDeployOnV1Base: a normal change deployed on a version-1 base is applied.
func TestDeployOnV1Base(t *testing.T) {
	d := newDepFixture(t)
	d.v1(t)
	body(t, d.deploy(d.tag), 201)
}

// TestRevisionsListV1: the revision list shows version-1 rows.
func TestRevisionsListV1(t *testing.T) {
	d := newDepFixture(t)
	d.v1(t)
	w := d.do("GET", "/v1/revisions", d.authHdr(), "")
	if w.Code != 200 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Revisions []struct {
			ModelVersion int `json:"model_version"`
		} `json:"revisions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Revisions) == 0 {
		t.Fatalf("body %s: %v", w.Body.String(), err)
	}
	for _, r := range out.Revisions {
		if r.ModelVersion != 1 {
			t.Fatalf("revision %+v, want model_version 1", r)
		}
	}
}

// TestRestoreV1Import: restoring a version-1 import revision over HTTP
// installs it and records the rollback.
func TestRestoreV1Import(t *testing.T) {
	d := newDepFixture(t)
	d.v1(t)
	_, tag1 := d.deployChange(t, d.tag, "first.example")
	revs := d.revisions(t)
	imp := revs[len(revs)-1]
	if imp.Cause != store.CauseImport || imp.ModelVersion != 1 {
		t.Fatalf("oldest revision %+v", imp)
	}
	m := body(t, d.restore(imp.ID, tag1), 201)
	if m["status"] != "applied" || d.liveNow(t) != string(d.old) {
		t.Fatalf("body %v", m)
	}
	rb := d.revisions(t)[0]
	if rb.Cause != store.CauseRollback || rb.ModelVersion != model.ModelVersion || rb.RenderedSHA256 != imp.RenderedSHA256 {
		t.Fatalf("rollback revision %+v", rb)
	}
}
