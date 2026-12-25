package api

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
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
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
)

const answerSecret = "Q0hBTkdFU0VUU0VDUkVUMTIzNA=="

// askedFx is a deployment fixture whose deployment broke off in the restart:
// the new file is in place, dhcpd does not load it, and it asks. waits answer
// the looks and restarts after that one.
type askedFx struct {
	*depFixture
	id     string
	events *opEvents
}

func newAsked(t *testing.T, waits ...error) *askedFx {
	t.Helper()
	d := newDepFixture(t)
	ev := collectEvents(t, d)
	d.h.WaitErrs = append([]error{errors.New("never ready")}, waits...)
	d.srv.helper = panicRestart{Helper: d.h, once: new(sync.Once)}
	id, _ := body(t, d.deployAsync(d.tag), 202)["id"].(string)
	ev.until(t)
	opWait(t, "the deployment asks", func() bool { return d.srv.pipeline.Unresolved() == id && !d.srv.pipeline.Deploying() })
	return &askedFx{depFixture: d, id: id, events: ev}
}

func (d *depFixture) answer(id, action string) *httptest.ResponseRecorder {
	return d.do("POST", "/v1/operations/"+id+"/resolve", d.authHdr(), `{"action":"`+action+`"}`)
}

// detail is GET /v1/operations/{id}, held against the spec.
func (d *depFixture) detail(t *testing.T, id string) map[string]any {
	t.Helper()
	w := d.do("GET", "/v1/operations/"+id, d.authHdr(), "")
	m := body(t, w, 200)
	matchesSpec(t, w, "/v1/operations/{id}", "get")
	noSecret(t, w)
	return m
}

func (d *depFixture) deployment(t *testing.T, id string) map[string]any {
	t.Helper()
	w := d.do("GET", "/v1/deployments/"+id, d.authHdr(), "")
	m := body(t, w, 200)
	matchesSpec(t, w, "/v1/deployments/{id}", "get")
	noSecret(t, w)
	return m
}

func noSecret(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if strings.Contains(w.Body.String(), answerSecret) {
		t.Errorf("an answer holds the secret: %s", w.Body.String())
	}
}

// restate rewrites the stored state of the operation id.
func (d *depFixture) restate(t *testing.T, id string, change func(*draft.DeployState)) {
	t.Helper()
	ctx := t.Context()
	op, err := d.srv.store.OperationGet(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	st, err := draft.StateOfDeployment(op)
	if err != nil {
		t.Fatal(err)
	}
	change(&st)
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	d.setResult(t, id, b)
}

func (d *depFixture) setResult(t *testing.T, id string, result []byte) {
	t.Helper()
	ctx := t.Context()
	op, err := d.srv.store.OperationGet(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := d.srv.store.OperationUpdate(ctx, store.OperationUpdate{ID: id, From: []string{op.Status},
		Status: op.Status, Result: result, FinishedAt: op.FinishedAt}); err != nil || !ok {
		t.Fatal(ok, err)
	}
}

func words(v any) []string {
	out := []string{}
	list, _ := v.([]any)
	for _, e := range list {
		s, _ := e.(string)
		out = append(out, s)
	}
	return out
}

// ended waits for the deploy-result of an answer and the operation events up
// to it and after it, until one says status.
func (o *opEvents) answered(t *testing.T, status string) (steps []string, result map[string]any) {
	t.Helper()
	var said bool
	for timeout := time.After(5 * time.Second); result == nil || !said; {
		select {
		case e := <-o.ch:
			b, _ := json.Marshal(e.Data)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			switch e.Name {
			case "deploy-step":
				steps = append(steps, m["step"].(string)+" "+m["state"].(string))
			case "deploy-result":
				result = m
			case "operation":
				said = said || m["kind"] == store.OperationDeployment && m["status"] == status
			}
		case <-timeout:
			t.Fatalf("result %v, event %v; steps %v", result, said, steps)
		}
	}
	return steps, result
}

func (o *opEvents) drain() {
	for {
		select {
		case <-o.ch:
		case <-time.After(50 * time.Millisecond):
			return
		}
	}
}

func TestDeploymentOperationsList(t *testing.T) {
	a := newAsked(t)
	first := a.draftNow(t).BaseID
	restored := uuid.NewV7().String()
	st, err := json.Marshal(draft.DeployState{Mode: "restore", What: "preserved copy p1 (good one)", Reason: draft.ReasonOtherFile})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Hour).UTC()
	if err := a.srv.store.DeploymentBegin(t.Context(), store.Deployment{ID: restored, RevisionID: first,
		Status: store.DeploymentFailed, RenderedSHA256: "aa", Started: now},
		store.Operation{ID: restored, Kind: store.OperationDeployment, Status: store.OperationRunning, Result: st, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"", "?kind=deployment"} {
		w := a.do("GET", "/v1/operations"+q, a.authHdr(), "")
		m := body(t, w, 200)
		matchesSpec(t, w, "/v1/operations", "get")
		var items []map[string]any
		for _, e := range m["operations"].([]any) {
			items = append(items, e.(map[string]any))
		}
		if got := column(items, "id"); !slices.Equal(got, []string{a.id, restored}) {
			t.Fatalf("%q: %v", q, got)
		}
		if got := column(items, "title"); !slices.Equal(got, []string{"Deployment", "Restore of preserved copy p1 (good one)"}) {
			t.Errorf("titles %q", got)
		}
		if got := column(items, "reason"); !slices.Equal(got, []string{"not_loaded", "other_file"}) {
			t.Errorf("reasons %q", got)
		}
		if got := column(items, "stage"); !slices.Equal(got, []string{"", ""}) {
			t.Errorf("stages %q", got)
		}
	}
	w := a.do("GET", "/v1/operations?kind=restart", a.authHdr(), "")
	if w.Code != 422 || !strings.Contains(w.Body.String(), "kind must be batch, dns-records, change-set or deployment") {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func TestDeploymentDetailAsking(t *testing.T) {
	a := newAsked(t)
	row, err := a.srv.store.DeploymentGet(t.Context(), a.id)
	if err != nil {
		t.Fatal(err)
	}
	m := a.detail(t, a.id)
	for k, want := range map[string]any{"id": a.id, "kind": "deployment", "status": "needs_attention", "stage": "",
		"title": "Deployment", "mode": "deploy", "deployment": a.id, "deployment_status": "interrupted",
		"revision": row.RevisionID, "reason": "not_loaded"} {
		if m[k] != want {
			t.Errorf("%s = %v, want %v", k, m[k], want)
		}
	}
	if m["backup"] == nil || m["backup"] == "" || m["answering"] != nil || m["finished"] != nil {
		t.Errorf("detail %v", m)
	}
	steps, _ := m["steps"].([]any)
	if len(steps) == 0 || steps[0].(map[string]any)["step"] != "test" || steps[0].(map[string]any)["at"] == nil {
		t.Errorf("steps %v", m["steps"])
	}
	for reason, want := range map[string][]string{
		draft.ReasonNotLoaded:   {"finish", "put_back", "acknowledge"},
		draft.ReasonHelper:      {"finish", "put_back", "acknowledge"},
		draft.ReasonNotRecorded: {"finish", "put_back", "acknowledge"},
		draft.ReasonOtherFile:   {"put_back", "acknowledge"},
		draft.ReasonUnreadable:  {"put_back", "acknowledge"},
	} {
		a.restate(t, a.id, func(st *draft.DeployState) {
			st.Reason, st.Actor, st.Via = reason, "dan", "session"
			st.Problems = []string{`key "k" { secret "` + answerSecret + `"; };`}
		})
		m := a.detail(t, a.id)
		if got := words(m["actions"]); m["reason"] != reason || !slices.Equal(got, want) {
			t.Errorf("%s: %v %v", reason, m["reason"], got)
		}
		if m["actor"] != "dan" || m["via"] != "session" || len(words(m["problems"])) != 1 {
			t.Errorf("%s: %v", reason, m)
		}
	}
	a.restate(t, a.id, func(st *draft.DeployState) { st.Backup, st.Reason = "", draft.ReasonOtherFile })
	if got := words(a.detail(t, a.id)["actions"]); !slices.Equal(got, []string{"acknowledge"}) {
		t.Errorf("no backup: %v", got)
	}
	w := a.do("GET", "/v1/operations", a.authHdr(), "")
	body(t, w, 200)
	noSecret(t, w)
	dep := a.deployment(t, a.id)
	if dep["operation"] != a.id || dep["steps"] == nil {
		t.Errorf("deployment %v", dep)
	}
}

func TestDeploymentDetailDegraded(t *testing.T) {
	a := newAsked(t)
	a.setResult(t, a.id, []byte(`[]`))
	m := a.detail(t, a.id)
	if m["title"] != "Deployment" || m["mode"] != nil || m["deployment_status"] != "interrupted" ||
		len(words(m["actions"])) != 0 || m["steps"] == nil {
		t.Errorf("undecodable: %v", m)
	}
	if dep := a.deployment(t, a.id); dep["steps"] != nil && len(a.srv.ops.list) == 0 {
		t.Errorf("steps of an undecodable state: %v", dep)
	}
	if err := a.srv.store.DeploymentDelete(t.Context(), a.id); err != nil {
		t.Fatal(err)
	}
	m = a.detail(t, a.id)
	if m["deployment"] != a.id || m["deployment_status"] != nil || m["revision"] != nil {
		t.Errorf("no row: %v", m)
	}
}

func TestDeploymentAnswerFinish(t *testing.T) {
	a := newAsked(t)
	a.events.drain()
	w := a.answer(a.id, "finish")
	body(t, w, 202)
	matchesSpec(t, w, "/v1/operations/{id}/resolve", "post")
	if w.Header().Get("Location") != "/v1/operations/"+a.id {
		t.Errorf("location %v", w.Header())
	}
	steps, res := a.events.answered(t, "done")
	// finish looks first: dhcpd loads the file now, so it only records it.
	if slices.Contains(steps, "test start") {
		t.Errorf("earlier steps published again: %v", steps)
	}
	if res["id"] != a.id || res["status"] != "applied" || res["http_status"] != float64(201) {
		t.Errorf("result %v", res)
	}
	m := a.detail(t, a.id)
	if m["status"] != "done" || m["deployment_status"] != "applied" || len(words(m["actions"])) != 0 || m["answering"] != nil {
		t.Errorf("detail %v", m)
	}
	dep := a.deployment(t, a.id)
	if dep["operation"] != nil || dep["result"].(map[string]any)["http_status"] != float64(201) {
		t.Errorf("deployment %v", dep)
	}
	if w := a.answer(a.id, "finish"); w.Code != 409 || problemCode(t, w.Body.String()) != "operation_not_open" {
		t.Errorf("answered twice: %d %s", w.Code, w.Body.String())
	}
}

// TestDeploymentAnswerRunning: while the answer runs it is shown, a second
// answer is refused, and the question that stays is told at the end.
func TestDeploymentAnswerRunning(t *testing.T) {
	never := errors.New(`never ready: secret "` + answerSecret + `";`)
	a := newAsked(t, never, never, never)
	before := len(a.detail(t, a.id)["steps"].([]any))
	a.events.drain()
	started, gate := make(chan struct{}, 4), make(chan struct{})
	a.h.RestartStarted, a.h.RestartRelease = started, gate
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	m := body(t, a.answer(a.id, "finish"), 202)
	if m["answering"] != "finish" || m["status"] != "needs_attention" {
		t.Errorf("202: %v", m)
	}
	<-started
	if got := a.detail(t, a.id)["answering"]; got != "finish" {
		t.Errorf("answering %v", got)
	}
	if dep := a.deployment(t, a.id); dep["operation"] != a.id || len(dep["steps"].([]any)) <= before {
		t.Errorf("deployment while answering: %v", dep)
	}
	for _, action := range []string{"finish", "put_back", "acknowledge"} {
		if w := a.answer(a.id, action); w.Code != 409 || problemCode(t, w.Body.String()) != "deployment_running" {
			t.Errorf("%s during an answer: %d %s", action, w.Code, w.Body.String())
		}
	}
	release()
	_, res := a.events.answered(t, "needs_attention")
	b, _ := json.Marshal(res["body"])
	if res["http_status"] != float64(409) || !strings.Contains(string(b), "deployment_unresolved") ||
		strings.Contains(string(b), answerSecret) {
		t.Errorf("result %v %s", res, b)
	}
	m = a.detail(t, a.id)
	if m["answering"] != nil || m["status"] != "needs_attention" || len(words(m["actions"])) == 0 {
		t.Errorf("after: %v", m)
	}
}

func TestDeploymentAnswerPutBack(t *testing.T) {
	for _, reason := range []string{"not_loaded", "other_file"} {
		t.Run(reason, func(t *testing.T) {
			var still []error
			if reason == "not_loaded" { // put_back looks first
				still = []error{errors.New("never ready")}
			}
			a := newAsked(t, still...)
			if reason == "other_file" {
				writeText(t, a.path, "default-lease-time 60;\n")
				d, err := a.srv.deployer()
				if err != nil {
					t.Fatal(err)
				}
				if err := a.srv.pipeline.Relook(t.Context(), d); err != nil {
					t.Fatal(err)
				}
				if w := a.answer(a.id, "finish"); w.Code != 409 || problemCode(t, w.Body.String()) != "action_not_possible" {
					t.Errorf("finish: %d %s", w.Code, w.Body.String())
				}
			}
			a.events.drain()
			body(t, a.answer(a.id, "put_back"), 202)
			_, res := a.events.answered(t, "failed")
			got, _ := res["body"].(map[string]any)
			if res["status"] != "restored" || res["http_status"] != float64(200) || got["id"] != a.id || got["status"] != "restored" {
				t.Errorf("result %v", res)
			}
			m := a.detail(t, a.id)
			if m["status"] != "failed" || m["deployment_status"] != "restored" || a.liveNow(t) != string(a.old) {
				t.Errorf("detail %v", m)
			}
		})
	}
}

func TestDeploymentAnswerAcknowledge(t *testing.T) {
	a := newAsked(t)
	a.events.drain()
	a.srv.helper = nil
	for _, action := range []string{"finish", "put_back"} {
		if w := a.answer(a.id, action); w.Code != 503 || problemCode(t, w.Body.String()) != "helper_unavailable" {
			t.Errorf("%s without a helper: %d %s", action, w.Code, w.Body.String())
		}
	}
	w := a.answer(a.id, "acknowledge")
	m := body(t, w, 200)
	matchesSpec(t, w, "/v1/operations/{id}/resolve", "post")
	if m["status"] != "cancelled" || m["deployment_status"] != "interrupted" || len(words(m["actions"])) != 0 {
		t.Errorf("%v", m)
	}
	if a.srv.pipeline.Unresolved() != "" {
		t.Error("still unresolved")
	}
	if a.deployment(t, a.id)["operation"] != nil {
		t.Error("a closed operation is named")
	}
}

func TestDeploymentAnswerRefusals(t *testing.T) {
	a := newAsked(t)
	for _, action := range []string{"deploy", "discard"} {
		if w := a.answer(a.id, action); w.Code != 409 || problemCode(t, w.Body.String()) != "action_not_possible" {
			t.Errorf("%s: %d %s", action, w.Code, w.Body.String())
		}
	}
	for body, want := range map[string]string{
		`{"action":"redo"}`: "action must be deploy, discard, acknowledge, finish or put_back",
		`{"nope":1}`:        `the body must be {\"action\": \"deploy\", \"discard\", \"acknowledge\", \"finish\" or \"put_back\"}`,
	} {
		w := a.do("POST", "/v1/operations/"+a.id+"/resolve", a.authHdr(), body)
		if w.Code != 422 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	// An answer that does not fit is refused as such, helper or not.
	helper := a.srv.helper
	a.srv.helper = nil
	a.restate(t, a.id, func(st *draft.DeployState) { st.Reason = draft.ReasonOtherFile })
	if w := a.answer(a.id, "finish"); w.Code != 409 || problemCode(t, w.Body.String()) != "action_not_possible" {
		t.Errorf("finish of another file without a helper: %d %s", w.Code, w.Body.String())
	}
	a.restate(t, a.id, func(st *draft.DeployState) { st.Reason = draft.ReasonNotLoaded })
	a.srv.helper = helper
	// Something else runs: dhcpd is restarted by hand.
	started, gate := make(chan struct{}, 1), make(chan struct{})
	a.h.RestartStarted, a.h.RestartRelease = started, gate
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.do("POST", "/v1/dhcpd/restart", a.authHdr(), "")
	}()
	<-started
	for _, action := range []string{"finish", "acknowledge"} {
		if w := a.answer(a.id, action); w.Code != 409 || problemCode(t, w.Body.String()) != "deployment_running" {
			t.Errorf("%s while a restart runs: %d %s", action, w.Code, w.Body.String())
		}
	}
	close(gate)
	<-done
}

// TestDeploymentAnswerOvertaken: a question that newer work closes at the
// answer is no longer open.
func TestDeploymentAnswerOvertaken(t *testing.T) {
	for _, action := range []string{"finish", "acknowledge"} {
		t.Run(action, func(t *testing.T) {
			a := newAsked(t)
			a.restate(t, a.id, func(st *draft.DeployState) { st.Base = uuid.NewV7().String() })
			if w := a.answer(a.id, action); w.Code != 409 || problemCode(t, w.Body.String()) != "operation_not_open" {
				t.Errorf("%d %s", w.Code, w.Body.String())
			}
			if m := a.detail(t, a.id); m["status"] != "cancelled" {
				t.Errorf("%v", m)
			}
		})
	}
}

func TestDeploymentStepsAfterRestart(t *testing.T) {
	f := newEndFx(t)
	id, _ := f.deployChange(t, f.tag, "steps.example")
	f.restart(t)
	f.open()
	dep := f.deployment(t, id)
	steps, _ := dep["steps"].([]any)
	if len(steps) == 0 || steps[len(steps)-1].(map[string]any)["step"] != deploy.StepRecord || dep["result"] != nil || dep["operation"] != nil {
		t.Errorf("%v", dep)
	}
	m := f.detail(t, id)
	if m["status"] != "done" || m["mode"] != "deploy" || m["finished"] == nil {
		t.Errorf("%v", m)
	}
}

// keysOf are the member names of a JSON object, in the order written.
func keysOf(t *testing.T, raw []byte) []string {
	t.Helper()
	dec := jsontext.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.ReadToken(); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for dec.PeekKind() != '}' {
		k, err := dec.ReadToken()
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k.String())
		if err := dec.SkipValue(); err != nil {
			t.Fatal(err)
		}
	}
	return keys
}

// TestDeploymentAnswersGolden: the answers of a deployment and of a restore,
// waiting or not, have these members and no more.
func TestDeploymentAnswersGolden(t *testing.T) {
	ended := []string{"id", "revision_id", "status", "rendered_sha256", "backup", "problems", "started", "finished"}
	accepted := []string{"id", "revision_id", "status", "rendered_sha256", "problems", "started"}
	check := func(name string, w *httptest.ResponseRecorder, code int, want []string) {
		t.Helper()
		if w.Code != code {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
		if got := keysOf(t, w.Body.Bytes()); !slices.Equal(got, want) {
			t.Errorf("%s: %q", name, got)
		}
	}
	d := newDepFixture(t)
	first := d.draftNow(t).BaseID
	w := d.deploy(d.tag)
	check("deploy", w, 201, ended)
	tag := w.Header().Get("ETag")
	w = d.restore(first, tag)
	check("restore", w, 201, ended)
	ev := collectEvents(t, d)
	_, tag2 := d.deployChange(t, w.Header().Get("ETag"), "golden.example")
	check("async restore", d.do("POST", "/v1/deployments/"+first+"/restore", d.authHdr(), "", "If-Match", tag2,
		"Prefer", "respond-async"), 202, accepted)
	_, res := ev.until(t)
	b, _ := json.Marshal(res["body"])
	if got := keysOf(t, b); !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(ended))) {
		t.Errorf("async result: %q", got)
	}
}

// TestUnresolvedDocumented: every route that documents deployment_running
// documents deployment_unresolved too, but for those an open question does not
// hold.
func TestUnresolvedDocumented(t *testing.T) {
	raw, err := os.ReadFile("openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]jsontext.Value `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	free := []string{"post /v1/preserved", "delete /v1/preserved/{id}", "post /v1/deployments/cleanup",
		"post /v1/draft/validate", "get /v1/ddns", "post /v1/dhcpd/restart"}
	for path, methods := range doc.Paths {
		for method, raw := range methods {
			var op struct {
				Responses map[string]struct {
					Description string `json:"description"`
				} `json:"responses"`
			}
			if method == "parameters" {
				continue
			}
			if err := json.Unmarshal(raw, &op); err != nil {
				t.Fatal(method, path, err)
			}
			d := op.Responses["409"].Description
			if !strings.Contains(d, "deployment_running") {
				continue
			}
			if got, want := strings.Contains(d, "deployment_unresolved"), !slices.Contains(free, method+" "+path); got != want {
				t.Errorf("%s %s: deployment_unresolved documented %v, want %v", method, path, got, want)
			}
		}
	}
}
