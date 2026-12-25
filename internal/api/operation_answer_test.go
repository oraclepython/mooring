package api

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/dnsrec"
	"github.com/oraclepython/mooring/internal/durable"
	"github.com/oraclepython/mooring/internal/store"
)

// stoppedCS is a fixture with a change set that needs attention: Mooring
// stopped before its deployment.
func stoppedCS(t *testing.T) (*csFx, string) {
	t.Helper()
	f := newCSFx(t)
	f.restart(t) // the run never starts
	id := f.begin(t, csOps)
	f.restart(t)
	f.open()
	f.ended(t, id)
	return f, id
}

// interruptedCS is one whose deployment was interrupted.
func interruptedCS(t *testing.T) (*csFx, string) {
	t.Helper()
	f := newCSFx(t)
	id, _ := f.stopWhileDeploying(t)
	f.dropDeploymentOps(t)
	if _, err := deploy.MarkInterrupted(context.Background(), f.st, f.srv.log); err != nil {
		t.Fatal(err)
	}
	f.restart(t)
	f.open()
	f.ended(t, id)
	return f, id
}

func (f *csFx) resolve(id, action string, hdr ...string) *httptest.ResponseRecorder {
	return f.do("POST", "/v1/operations/"+id+"/resolve", f.authHdr(), `{"action":"`+action+`"}`, hdr...)
}

// matchesSpec checks an answer against the schema the spec gives for it.
func matchesSpec(t *testing.T, w *httptest.ResponseRecorder, pattern, method string) {
	t.Helper()
	doc := answerDoc(t)
	schema := opSchema(doc, pattern, method, strconv.Itoa(w.Code))
	if schema == nil {
		t.Fatalf("no schema for %s %s %d", method, pattern, w.Code)
	}
	for _, msg := range checkSchema(doc, schema, decodeNumbers(t, w.Body.String()), pattern) {
		t.Errorf("%s %s: %s", method, pattern, msg)
	}
}

// addOperation stores a crafted operation row.
func (f *csFx) addOperation(t *testing.T, kind, status, result, subject string, age time.Duration) string {
	t.Helper()
	op := store.Operation{ID: uuid.NewV7().String(), Kind: kind, Status: status, Subject: subject,
		Key: "secretkey-" + uuid.NewV4().String(), BodySHA256: "bodyhash-1", CreatedAt: time.Now().Add(-age).UTC()}
	if result != "" {
		op.Result = []byte(result)
	}
	if _, err := f.st.CommitOperation(context.Background(), time.Time{}, f.draftNow(t).HeadID, store.Revision{}, nil, op); err != nil {
		t.Fatal(err)
	}
	return op.ID
}

// listed is GET /v1/operations: its items and its page.
func (f *csFx) listed(t *testing.T, query string) (items []map[string]any, page map[string]any, raw string) {
	t.Helper()
	w := f.do("GET", "/v1/operations"+query, f.authHdr(), "")
	m := body(t, w, 200)
	matchesSpec(t, w, "/v1/operations", "get")
	list, ok := m["operations"].([]any)
	if !ok {
		t.Fatalf("no operations: %s", w.Body.String())
	}
	for _, e := range list {
		items = append(items, e.(map[string]any))
	}
	page, _ = m["page"].(map[string]any)
	return items, page, w.Body.String()
}

func column(items []map[string]any, k string) []string {
	out := []string{}
	for _, m := range items {
		v, _ := m[k].(string)
		out = append(out, v)
	}
	return out
}

func TestOperationsList(t *testing.T) {
	const secret = "Q0hBTkdFU0VUU0VDUkVUMTIzNA=="
	f := newCSFx(t)
	if items, page, raw := f.listed(t, ""); len(items) != 0 || page["total"] != float64(0) || !strings.Contains(raw, `"operations":[]`) {
		t.Fatalf("empty: %s", raw)
	}
	batch := f.addOperation(t, "batch", "done", `{"results":[{},{}]}`, "", 5*time.Hour)
	bare := f.addOperation(t, "batch", "cancelled", "", "", 4*time.Hour)
	dns := f.addOperation(t, "dns-records", "running", `{"action":"remove","host":"h1","jobs":["job-xyz"]}`, "host=1", 3*time.Hour)
	dnsBare := f.addOperation(t, "dns-records", "done", `{}`, "host=2", 2*time.Hour)
	restore := f.addOperation(t, "dns-records", "done", `{"action":"restore","host":"h2"}`, "host=3", time.Hour)
	csBare := f.addOperation(t, "change-set", "failed", `[]`, "", 30*time.Minute)
	cs := body(t, f.post(f.tag, `[{"method":"POST","path":"/v1/keys","body":{"name":"cs-key","algorithm":"hmac-sha256","secret":"`+secret+`"}}]`,
		"Idempotency-Key", "K-idem-77"), 202)["id"].(string)
	op, st := f.ended(t, cs)

	items, page, raw := f.listed(t, "")
	if got, want := column(items, "id"), []string{st.Deployment, cs, csBare, restore, dnsBare, dns, bare, batch}; !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
	if got, want := column(items, "title"), []string{"Deployment", "Change set of 1 step", "Change set", "Restore the DNS records of h2",
		"DNS records", "Remove the DNS records of h1", "Batch", "Batch of 2 steps"}; !slices.Equal(got, want) {
		t.Errorf("titles %q, want %q", got, want)
	}
	if got, want := column(items, "stage"), []string{"", "dns", "", "", "", "", "", ""}; !slices.Equal(got, want) {
		t.Errorf("stages %q", got)
	}
	if page["total"] != float64(8) || page["limit"] != nil || page["offset"] != float64(0) {
		t.Errorf("page %v", page)
	}
	first := items[1]
	if first["kind"] != "change-set" || first["status"] != "done" || first["created"] == nil || first["finished"] == nil || first["answer"] != nil {
		t.Errorf("item %v", first)
	}
	for _, leak := range []string{secret, "K-idem-77", "secretkey-", "bodyhash-1", op.BodySHA256, "job-xyz"} {
		if strings.Contains(raw, leak) {
			t.Errorf("the list holds %q", leak)
		}
	}

	items, page, _ = f.listed(t, "?kind=dns-records")
	if got := column(items, "id"); !slices.Equal(got, []string{restore, dnsBare, dns}) || page["total"] != float64(3) {
		t.Errorf("kind: %v %v", got, page)
	}
	items, _, _ = f.listed(t, "?kind=batch&status=cancelled")
	if got := column(items, "id"); !slices.Equal(got, []string{bare}) {
		t.Errorf("status: %v", got)
	}
	items, page, _ = f.listed(t, "?limit=2&offset=2")
	if got := column(items, "id"); !slices.Equal(got, []string{csBare, restore}) || page["total"] != float64(8) || page["limit"] != float64(2) || page["offset"] != float64(2) {
		t.Errorf("paged: %v %v", got, page)
	}
	for _, status := range []string{"running", "done", "failed", "cancelled", "needs_attention"} {
		f.listed(t, "?status="+status)
	}
	for query, want := range map[string]struct {
		status     int
		path, code string
	}{
		"?kind=restart": {422, "kind", "invalid_value"},
		"?kind=":        {422, "kind", "invalid_value"},
		"?status=open":  {422, "status", "invalid_value"},
		"?limit=0":      {400, "limit", "invalid_range"},
		"?limit=501":    {400, "limit", "invalid_range"},
		"?offset=-1":    {400, "offset", "invalid_range"},
	} {
		w := f.do("GET", "/v1/operations"+query, f.authHdr(), "")
		if w.Code != want.status || problemCode(t, w.Body.String()) != want.code || !strings.Contains(w.Body.String(), `"`+want.path+`"`) {
			t.Errorf("%s: %d %s", query, w.Code, w.Body.String())
		}
	}
}

func TestOperationGet(t *testing.T) {
	const secret = "Q0hBTkdFU0VUU0VDUkVUMTIzNA=="
	f := newCSFx(t)
	get := func(t *testing.T, id string) (map[string]any, string) {
		t.Helper()
		w := f.do("GET", "/v1/operations/"+id, f.authHdr(), "")
		m := body(t, w, 200)
		matchesSpec(t, w, "/v1/operations/{id}", "get")
		return m, w.Body.String()
	}
	t.Run("batch", func(t *testing.T) {
		body(t, f.keyed(f.tag, `[{"method":"POST","path":"/v1/keys","body":{"name":"b-key","algorithm":"hmac-sha256","secret":"`+secret+`"}}]`, "K-idem-78"), 200)
		items, _, _ := f.listed(t, "?kind=batch")
		m, raw := get(t, items[0]["id"].(string))
		answer, _ := m["answer"].(map[string]any)
		if results, _ := answer["results"].([]any); m["kind"] != "batch" || m["title"] != "Batch of 1 step" || len(results) != 1 {
			t.Errorf("view %v", m)
		}
		if strings.Contains(raw, secret) || strings.Contains(raw, "K-idem-78") {
			t.Errorf("leak: %s", raw)
		}
		w := f.do("DELETE", "/v1/draft", f.authHdr(), "", "If-Match", f.etagNow(t))
		body(t, w, 200)
		f.tag = w.Header().Get("ETag")
	})
	t.Run("dns records", func(t *testing.T) {
		j, err := f.st.DNSJobEnqueue(context.Background(), store.DNSJob{Kind: dnsrec.JobSweep, Target: "wired.example.", NotBefore: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		id := f.addOperation(t, "dns-records", "running", `{"action":"remove","host":"h1","jobs":["`+j.ID+`","gone"],"left":["a A"]}`, "host=1", 0)
		m, raw := get(t, id)
		host, _ := m["host"].(map[string]any)
		dns, _ := m["dns"].(map[string]any)
		zones, _ := json.Marshal(dns["zones"])
		left, _ := json.Marshal(dns["left"])
		if m["action"] != "remove" || host["id"] != "host=1" || host["name"] != "h1" || m["title"] != "Remove the DNS records of h1" ||
			dns["waiting"] != float64(1) || string(zones) != `["wired.example."]` || string(left) != `["a A"]` {
			t.Errorf("view %v", m)
		}
		if strings.Contains(raw, j.ID) || strings.Contains(raw, "secretkey-") || strings.Contains(raw, "bodyhash-1") {
			t.Errorf("leak: %s", raw)
		}
	})
	t.Run("change set", func(t *testing.T) {
		id := f.begin(t, csOps)
		f.ended(t, id)
		m, raw := get(t, id)
		actions, ok := m["actions"].([]any)
		if m["kind"] != "change-set" || m["title"] != "Change set of 1 step" || m["stage"] != "dns" || !ok || len(actions) != 0 || m["revision"] == "" || m["answer"] == nil {
			t.Errorf("view %v", m)
		}
		if strings.Contains(raw, `"jobs"`) || strings.Contains(raw, `"start"`) || strings.Contains(raw, `"attempt"`) {
			t.Errorf("internal fields: %s", raw)
		}
	})
	t.Run("unknown", func(t *testing.T) {
		w := f.do("GET", "/v1/operations/"+uuid.NewV7().String(), f.authHdr(), "")
		body(t, w, 404)
		if problemCode(t, w.Body.String()) != "not_found" {
			t.Errorf("%s", w.Body.String())
		}
	})
	t.Run("actions", func(t *testing.T) {
		for reason, want := range map[string]string{"not_deployed": `["deploy","discard"]`, "interrupted": `["acknowledge"]`} {
			id := f.addOperation(t, "change-set", "needs_attention", `{"stage":"staged","reason":"`+reason+`"}`, "", 0)
			// A crafted row holds no answer, so it is not held to the schema.
			m := body(t, f.do("GET", "/v1/operations/"+id, f.authHdr(), ""), 200)
			if got, _ := json.Marshal(m["actions"]); string(got) != want {
				t.Errorf("%s: %s", reason, got)
			}
		}
	})
}

// answeredBy is a second full token: its id and its Authorization header.
func (f *csFx) otherToken(t *testing.T) (id, auth string) {
	t.Helper()
	id, plain, err := f.srv.store.TokenCreateScoped(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	return id, "Bearer " + plain
}

func TestResolveDeploy(t *testing.T) {
	f, id := stoppedCS(t)
	other, auth := f.otherToken(t)
	w := f.do("POST", "/v1/operations/"+id+"/resolve", auth, `{"action":"deploy"}`)
	m := body(t, w, 202)
	matchesSpec(t, w, "/v1/operations/{id}/resolve", "post")
	if w.Header().Get("Location") != "/v1/operations/"+id || m["id"] != id || m["actor"] != other || m["reason"] != nil {
		t.Errorf("view %v %v", m, w.Header())
	}
	got := operationEvents(t, f.events, "done")
	if !slices.Contains(got, "change-set/running/staged") {
		t.Errorf("events %v", got)
	}
	op, st := f.ended(t, id)
	ds := f.deployments(t)
	if op.Status != store.OperationDone || st.Actor != other || st.Via != "bearer" || st.Attempt != 2 ||
		len(ds) != 1 || st.Deployment != ds[0].ID || ds[0].Status != store.DeploymentApplied {
		t.Fatalf("operation %+v state %+v deployments %+v", op, st, ds)
	}
}

func TestResolveDeployStoppedAgain(t *testing.T) {
	f, id := stoppedCS(t)
	f.restart(t) // the answered run never starts
	body(t, f.resolve(id, "deploy"), 202)
	f.restart(t)
	f.open()
	op, st := f.ended(t, id)
	if calls := f.h.CallList(); len(calls) != 0 {
		t.Fatalf("Mooring deployed because it came back up: %v", calls)
	}
	if op.Status != store.OperationNeedsAttention || st.Reason != "not_deployed" || st.Attempt != 2 || len(f.deployments(t)) != 0 {
		t.Fatalf("operation %+v state %+v", op, st)
	}
	body(t, f.resolve(id, "deploy"), 202)
	op, st = f.ended(t, id)
	if op.Status != store.OperationDone || st.Attempt != 3 || len(f.deployments(t)) != 1 {
		t.Fatalf("operation %+v state %+v", op, st)
	}
}

// failingAgain saves nothing the next time an operation is taken up again.
type failingAgain struct {
	Transitions
	failed bool
}

func (a *failingAgain) Again(kind, id string, n int, save durable.Save) error {
	if a.failed {
		return a.Transitions.Again(kind, id, n, save)
	}
	a.failed = true
	return a.Transitions.Again(kind, id, n, func(ctx context.Context, tx store.SQLTx) error {
		if err := save(ctx, tx); err != nil {
			return err
		}
		return errors.New("save failed")
	})
}

func TestResolveDeploySaveFails(t *testing.T) {
	f, id := stoppedCS(t)
	f.srv.dnsOps.transitions = &failingAgain{Transitions: f.srv.dnsOps.transitions}
	body(t, f.resolve(id, "deploy"), 500)
	op, st := f.op(t, id)
	if op.Status != store.OperationNeedsAttention || st.Attempt != 2 || st.Reason != "not_deployed" || len(f.h.CallList()) != 0 {
		t.Fatalf("operation %+v state %+v", op, st)
	}
	body(t, f.resolve(id, "deploy"), 202)
	op, st = f.ended(t, id)
	if op.Status != store.OperationDone || st.Attempt != 3 || len(f.deployments(t)) != 1 {
		t.Fatalf("operation %+v state %+v", op, st)
	}
}

func TestResolveDiscard(t *testing.T) {
	f, id := stoppedCS(t)
	_, before := f.op(t, id)
	notesBefore := len(notes(t, f.st, "change-set-attention"))
	m := body(t, f.resolve(id, "discard"), 200)
	if m["status"] != "cancelled" || m["reason"] != "discarded" || m["finished"] == nil {
		t.Errorf("view %v", m)
	}
	if d := f.draftNow(t); d.HeadID != before.Base || d.BaseID != before.Base {
		t.Errorf("draft %+v", d)
	}
	if got := operationEvents(t, f.events, "cancelled"); len(got) == 0 {
		t.Error("no event")
	}
	// The draft's signal does not rename the reason.
	if err := f.srv.settleChangeSets(context.Background()); err != nil {
		t.Fatal(err)
	}
	op, st := f.op(t, id)
	if op.Status != store.OperationCancelled || st.Reason != "discarded" || st.Outcome != "cancelled" || op.FinishedAt == nil || len(f.h.CallList()) != 0 {
		t.Errorf("operation %+v state %+v", op, st)
	}
	if n := notes(t, f.st, "change-set-attention"); len(n) != notesBefore || n[0].ReadAt != nil {
		t.Errorf("notifications %+v", n)
	}
}

func TestResolveAcknowledge(t *testing.T) {
	for _, applied := range []bool{true, false} {
		f, id := interruptedCS(t)
		if applied {
			if _, err := f.st.Adopt(context.Background(), f.draftNow(t).HeadID); err != nil {
				t.Fatal(err)
			}
		} else {
			f.writeLive(t, string(f.old)) // the live file does not hold it either
		}
		before, calls := f.draftNow(t), len(f.h.CallList())
		m := body(t, f.resolve(id, "acknowledge"), 200)
		want := map[bool]string{true: "done", false: "cancelled"}[applied]
		if m["status"] != want || m["reason"] != "acknowledged" || m["finished"] == nil {
			t.Errorf("applied %v: view %v", applied, m)
		}
		if d := f.draftNow(t); d.HeadID != before.HeadID || d.BaseID != before.BaseID || len(f.h.CallList()) != calls {
			t.Errorf("the draft or the host was touched")
		}
	}
}

func TestResolveRefusals(t *testing.T) {
	f, id := stoppedCS(t)
	refused := func(t *testing.T, id, sent string, status int, code, msg string, hdr ...string) {
		t.Helper()
		opBefore, errBefore := f.st.OperationGet(context.Background(), id)
		before := f.draftNow(t)
		auth := f.authHdr()
		if len(hdr) > 0 {
			auth = ""
		}
		w := f.do("POST", "/v1/operations/"+id+"/resolve", auth, sent, hdr...)
		if w.Code != status || problemCode(t, w.Body.String()) != code || !strings.Contains(w.Body.String(), msg) {
			t.Errorf("%s: %d %s, want %d %s %q", sent, w.Code, w.Body.String(), status, code, msg)
		}
		op, err := f.st.OperationGet(context.Background(), id)
		if (err == nil) != (errBefore == nil) || op.Status != opBefore.Status || string(op.Result) != string(opBefore.Result) {
			t.Errorf("%s: the operation changed: %s → %s", sent, opBefore.Result, op.Result)
		}
		if d := f.draftNow(t); d.HeadID != before.HeadID || d.BaseID != before.BaseID {
			t.Errorf("%s: the draft moved", sent)
		}
		if calls := f.h.CallList(); len(calls) != 0 {
			t.Errorf("%s: helper %v", sent, calls)
		}
	}
	const deployIt = `{"action":"deploy"}`
	refused(t, id, `{"action":"acknowledge"}`, 409, "action_not_possible", "")
	refused(t, id, `{"action":"retry"}`, 422, "invalid_value", `"action"`)
	refused(t, id, `{}`, 422, "invalid_value", `"action"`)
	refused(t, id, `{"action":"deploy","force":true}`, 422, "invalid_body", "")
	refused(t, id, `deploy`, 400, "invalid_body", "")
	refused(t, uuid.NewV7().String(), deployIt, 404, "not_found", "")
	batch := f.addOperation(t, "batch", "done", `{}`, "", 0)
	refused(t, batch, deployIt, 409, "operation_not_open", "the operation is not waiting for an answer")
	dns := f.addOperation(t, "dns-records", "needs_attention", `{}`, "host=1", 0)
	refused(t, dns, deployIt, 409, "operation_not_open", "")
	done := f.addOperation(t, "change-set", "done", `{"reason":"not_deployed"}`, "", 0)
	refused(t, done, deployIt, 409, "operation_not_open", "")

	cookie := func() string { f.srv.RegisterSession(); c, _ := login(t, f.fixture); return c }()
	refused(t, id, deployIt, 403, "csrf", "", "Cookie", cookie)

	tr := f.srv.dnsOps.transitions
	f.srv.dnsOps.transitions = nil
	refused(t, id, deployIt, 503, "operations_unavailable", "")
	f.srv.dnsOps.transitions = tr
	f.srv.deployerErr = errNoHelper
	refused(t, id, deployIt, 503, "helper_unavailable", "")
	f.srv.deployerErr = nil
	f.srv.pipeline.SetDeployingForTest(true)
	refused(t, id, deployIt, 409, "deployment_running", "")
	refused(t, id, `{"action":"discard"}`, 409, "deployment_running", "")
	f.srv.pipeline.SetDeployingForTest(false)

	patchDomain(t, f.fixture, f.etagNow(t))
	for _, a := range []string{"deploy", "discard"} {
		refused(t, id, `{"action":"`+a+`"}`, 409, "draft_changed", "the draft was changed since; deploy or reset it on the draft page")
	}
	// An interrupted one only takes acknowledge.
	g, other := interruptedCS(t)
	for _, a := range []string{"deploy", "discard"} {
		w := g.resolve(other, a)
		if w.Code != 409 || problemCode(t, w.Body.String()) != "action_not_possible" {
			t.Errorf("%s: %d %s", a, w.Code, w.Body.String())
		}
	}
}

// slowAgain lets a second answer arrive while the first one saves.
type slowAgain struct{ Transitions }

func (a slowAgain) Again(kind, id string, n int, save durable.Save) error {
	time.Sleep(300 * time.Millisecond)
	return a.Transitions.Again(kind, id, n, save)
}

func TestResolveTwice(t *testing.T) {
	f, id := stoppedCS(t)
	f.srv.dnsOps.transitions = slowAgain{f.srv.dnsOps.transitions}
	var wg sync.WaitGroup
	codes := make([]int, 2)
	start := make(chan struct{})
	for i := range codes {
		wg.Go(func() {
			<-start
			codes[i] = f.resolve(id, "deploy").Code
		})
	}
	close(start)
	wg.Wait()
	slices.Sort(codes)
	if !slices.Equal(codes, []int{202, 409}) {
		t.Fatalf("codes %v", codes)
	}
	op, st := f.ended(t, id)
	if op.Status != store.OperationDone || st.Attempt != 2 || len(f.deployments(t)) != 1 {
		t.Errorf("operation %+v state %+v deployments %+v", op, st, f.deployments(t))
	}
}

// settling runs RunChangeSets until the test ends.
func (f *csFx) settling(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	srv := f.srv
	go func() { srv.RunChangeSets(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

// closedAs waits until the change set was closed by itself.
func (f *csFx) closedAs(t *testing.T, id, status, reason, deployment string) {
	t.Helper()
	opWait(t, "the change set is closed", func() bool {
		op, _ := f.op(t, id)
		return op.Status != store.OperationNeedsAttention && op.Status != store.OperationRunning
	})
	op, st := f.op(t, id)
	if op.Status != status || st.Reason != reason || st.Outcome != status || st.Deployment != deployment || op.FinishedAt == nil {
		t.Errorf("operation %+v state %+v, want %s %s %q", op, st, status, reason, deployment)
	}
	f.wantNote(t, id, "change-set-attention", "error", "A change set")
}

func TestSettle(t *testing.T) {
	deployByHand := func(t *testing.T, f *csFx) string {
		t.Helper()
		return body(t, f.deploy(f.etagNow(t)), 201)["id"].(string)
	}
	discard := func(t *testing.T, f *csFx) {
		t.Helper()
		if _, err := f.srv.pipeline.Reset(context.Background(), f.etagNow(t)); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("deployed by hand", func(t *testing.T) {
		f, id := stoppedCS(t)
		f.settling(t)
		dep := deployByHand(t, f)
		f.closedAs(t, id, "done", "deployed_otherwise", dep)
		got := operationEvents(t, f.events, "done")
		if got[len(got)-1] != "change-set/done/staged" {
			t.Errorf("events %v", got)
		}
	})
	t.Run("edited and deployed", func(t *testing.T) {
		f, id := stoppedCS(t)
		patchDomain(t, f.fixture, f.etagNow(t))
		dep := deployByHand(t, f)
		if err := f.srv.settleChangeSets(context.Background()); err != nil {
			t.Fatal(err)
		}
		f.closedAs(t, id, "done", "deployed_otherwise", dep)
	})
	t.Run("discarded", func(t *testing.T) {
		f, id := stoppedCS(t)
		f.settling(t)
		discard(t, f)
		f.closedAs(t, id, "cancelled", "discarded_otherwise", "")
	})
	t.Run("edited and still open", func(t *testing.T) {
		f, id := stoppedCS(t)
		patchDomain(t, f.fixture, f.etagNow(t))
		if err := f.srv.settleChangeSets(context.Background()); err != nil {
			t.Fatal(err)
		}
		op, st := f.op(t, id)
		if op.Status != store.OperationNeedsAttention || st.Reason != "not_deployed" || op.FinishedAt != nil {
			t.Errorf("operation %+v state %+v", op, st)
		}
	})
	t.Run("restored to an earlier deployment", func(t *testing.T) {
		f := newCSFx(t)
		first := body(t, f.deploy(patchDomainTo(t, f.depFixture, f.tag, "first.example")), 201)["id"].(string)
		body(t, f.deploy(patchDomainTo(t, f.depFixture, f.etagNow(t), "second.example")), 201)
		f.restart(t)
		f.tag = f.etagNow(t)
		id := f.begin(t, csOps)
		f.restart(t)
		f.open()
		f.ended(t, id)
		discard(t, f)
		body(t, f.restore(first, f.etagNow(t)), 201)
		f.settling(t)
		f.closedAs(t, id, "cancelled", "discarded_otherwise", "")
	})
	t.Run("at a start", func(t *testing.T) {
		f, id := stoppedCS(t)
		dep := deployByHand(t, f)
		f.restart(t)
		f.settling(t)
		f.closedAs(t, id, "done", "deployed_otherwise", dep)
	})
	t.Run("discarded before the question was stored", func(t *testing.T) {
		f := newCSFx(t)
		f.restart(t)
		id := f.begin(t, csOps)
		f.restart(t)
		f.settling(t) // still running: nothing to close
		discard(t, f)
		f.open()
		f.closedAs(t, id, "cancelled", "discarded_otherwise", "")
	})
}
