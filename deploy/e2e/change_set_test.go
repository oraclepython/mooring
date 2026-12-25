package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/oraclepython/mooring/internal/durable"
	"github.com/oraclepython/mooring/internal/store"
)

// csSettleS is the settle time of this test: every deployment lasts at least
// this long after dhcpd's start, which is the window to stop the API in.
const csSettleS = 10

// csQuiet is how long a started API is watched for a deployment of its own.
const csQuiet = 20 * time.Second

// csHost is the reservation the nth change set adds.
type csHost struct{ name, mac, addr string }

func csNthHost(n int) csHost {
	return csHost{fmt.Sprintf("cs%02d", n), fmt.Sprintf("02:00:00:00:c5:%02d", n), fmt.Sprintf("172.31.250.%d", 30+n)}
}

func (h csHost) body() string {
	return fmt.Sprintf(`{"operations":[{"method":"POST","path":"/v1/reservations","body":{"name":%q,"mac":%q,"fixed_addresses":[%q],"ddns_hostname":%q}}]}`,
		h.name, h.mac, h.addr, h.name)
}

type csRow struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

type csOp struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Status     string   `json:"status"`
	Stage      string   `json:"stage"`
	Reason     string   `json:"reason"`
	Deployment string   `json:"deployment"`
	Actions    []string `json:"actions"`
	Repeated   bool     `json:"repeated"`
}

// csGet reads path, requires 200 and decodes the answer into v.
func (e *e2eEnv) csGet(step, path string, v any) {
	e.t.Helper()
	code, _, b := e.call("GET", path, "", "")
	if code != 200 {
		e.t.Fatalf("%s: GET %s = %d %s", step, path, code, e.scrub(string(b)))
	}
	if err := json.Unmarshal(b, v); err != nil {
		e.t.Fatalf("%s: GET %s: %v\n%s", step, path, err, e.scrub(string(b)))
	}
}

// csRows are the deployments, newest first.
func (e *e2eEnv) csRows(step string) []csRow {
	e.t.Helper()
	var v struct {
		Deployments []csRow `json:"deployments"`
	}
	e.csGet(step, "/v1/deployments", &v)
	return v.Deployments
}

func (e *e2eEnv) csOperation(step, id string) csOp {
	e.t.Helper()
	var op csOp
	e.csGet(step, "/v1/operations/"+id, &op)
	return op
}

// csWait waits until the operation id has status.
func (e *e2eEnv) csWait(step, id, status string) csOp {
	e.t.Helper()
	var op csOp
	for stop := time.Now().Add(90 * time.Second); time.Now().Before(stop); time.Sleep(500 * time.Millisecond) {
		if op = e.csOperation(step, id); op.Status == status {
			return op
		}
	}
	e.t.Fatalf("%s: operation not %s within 90s: %+v", step, status, op)
	return op
}

// csPost posts a change set under an idempotency key.
func (e *e2eEnv) csPost(step, tag, key, body string) (int, csOp, string) {
	e.t.Helper()
	req, err := http.NewRequest("POST", e.base+apiPath("/v1/change-sets"), strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", tag)
	req.Header.Set("Idempotency-Key", key)
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatalf("%s: POST /v1/change-sets: %v", step, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var op csOp
	_ = json.Unmarshal(b, &op)
	return resp.StatusCode, op, e.scrub(string(b))
}

func (e *e2eEnv) csDraftChanges(step string) int {
	e.t.Helper()
	var d struct {
		Changes []json.RawMessage `json:"changes"`
	}
	e.csGet(step, "/v1/draft", &d)
	return len(d.Changes)
}

// csLiveHolds reports whether the live file has a host block of name.
func (e *e2eEnv) csLiveHolds(name string) bool {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.configDir, "dhcpd.conf"))
	if err != nil {
		e.t.Fatal(err)
	}
	// The renderer may put the brace on the next line.
	return regexp.MustCompile(`(?m)^[ \t]*host\s+` + regexp.QuoteMeta(name) + `\s*\{`).Match(b)
}

// csStarts counts the starts of the dhcpd container since from.
func (e *e2eEnv) csStarts(from time.Time) int {
	e.t.Helper()
	at := func(t time.Time) string { return fmt.Sprintf("%d.%09d", t.Unix(), t.Nanosecond()) }
	out, err := docker(e.t, "events", "--since", at(from), "--until", at(time.Now()),
		"--filter", "container="+e2eDhcpd, "--filter", "event=start", "--format", "{{.Action}}")
	if err != nil {
		e.t.Fatalf("docker events: %v: %s", err, e.scrub(out))
	}
	return len(strings.Fields(out))
}

// csStartAPI starts the stopped API container and waits until it is healthy.
func (e *e2eEnv) csStartAPI(step, id string) {
	e.t.Helper()
	if out, err := docker(e.t, "start", id); err != nil {
		e.t.Fatalf("%s: docker start: %v: %s", step, err, e.scrub(out))
	}
	health := ""
	for stop := time.Now().Add(90 * time.Second); time.Now().Before(stop); time.Sleep(time.Second) {
		if health, _ = docker(e.t, "inspect", "-f", "{{.State.Health.Status}}", id); health == "healthy" {
			e.client.CloseIdleConnections()
			return
		}
	}
	logs, _ := docker(e.t, "logs", "--tail", "30", id)
	e.t.Fatalf("%s: mooring-api not healthy in 90s (%q)\n%s", step, health, e.scrub(logs))
}

// csQuietAfterStart requires that within csQuiet no deployment starts and
// finishes, dhcpd does not restart and the live file stays as it is.
func (e *e2eEnv) csQuietAfterStart(step string, rows int) {
	e.t.Helper()
	from := time.Now()
	sum, _ := e.liveState()
	time.Sleep(csQuiet)
	if got := e.csRows(step); len(got) != rows {
		e.t.Fatalf("%s: %d deployments after %s, want still %d: %+v", step, len(got), csQuiet, rows, got)
	}
	if n := e.csStarts(from); n != 0 {
		e.t.Fatalf("%s: dhcpd started %d times with no deployment asked for", step, n)
	}
	if now, _ := e.liveState(); now != sum {
		e.t.Fatalf("%s: the live file changed with no deployment asked for", step)
	}
}

// csMidDeployment posts a change set for h and returns it once its deployment
// is running and has installed the live file; the settle time is still ahead.
func (e *e2eEnv) csMidDeployment(step string, h csHost, rows int) csOp {
	e.t.Helper()
	code, op, raw := e.csPost(step, e.etag(step), "e2e-"+h.name, h.body())
	if code != 202 {
		e.t.Fatalf("%s: POST /v1/change-sets = %d %s, want 202", step, code, raw)
	}
	for stop := time.Now().Add(60 * time.Second); time.Now().Before(stop); time.Sleep(200 * time.Millisecond) {
		got := e.csRows(step)
		if len(got) == rows+1 && got[0].Status == "running" && e.csLiveHolds(h.name) {
			return op
		}
		if len(got) == rows+1 && got[0].Status != "running" {
			return op // it ended first: the caller sees it
		}
	}
	e.t.Fatalf("%s: no running deployment with %s installed within 60s", step, h.name)
	return op
}

// csLeaveStopped writes into the stopped API's database what an API killed
// between the save of a change set and its deployment leaves: a running
// operation in stage staged, started by another process, and its open DBOS
// workflow. The window is too short to hit from outside.
func (e *e2eEnv) csLeaveStopped(step string) string {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	st, err := store.Open(ctx, e.dataDir)
	if err != nil {
		e.t.Fatalf("%s: open the database: %v", step, err)
	}
	defer st.Close()
	d, err := st.Draft(ctx)
	if err != nil || d.HeadID == d.BaseID {
		e.t.Fatalf("%s: want a staged draft in the database (%v)", step, err)
	}
	ready := make(chan struct{})
	close(ready)
	runner, err := durable.Start(ctx, durable.Config{DB: st.DB(), Log: slog.New(slog.DiscardHandler),
		Abandoned: func(context.Context, store.SQLTx, string) error { return nil },
		Follow: map[string]durable.Follow{durable.KindChangeSet: {Ready: ready,
			// Never ends here: the workflow stays open for the API.
			Wait:  func(c context.Context, _ string) error { <-c.Done(); return context.Cause(c) },
			Close: func(context.Context, store.SQLTx, string) error { return nil },
		}}})
	if err != nil {
		e.t.Fatalf("%s: durable start: %v", step, err)
	}
	result, err := json.Marshal(map[string]any{"stage": "staged", "start": "e2e-killed-process",
		"actor": "e2e", "via": "api", "base": d.BaseID, "revision": d.HeadID, "answer": map[string]any{}})
	if err != nil {
		e.t.Fatal(err)
	}
	op := store.Operation{ID: uuid.NewV7().String(), Kind: store.OperationChangeSet, Status: store.OperationRunning,
		Subject: d.HeadID, Result: result, CreatedAt: time.Now().UTC()}
	err = runner.Begin(durable.KindChangeSet, op.ID, func(ctx context.Context, tx store.SQLTx) error {
		_, err := st.CommitOperationIn(ctx, tx, op.CreatedAt, d.HeadID, store.Revision{}, nil, op)
		return err
	})
	if err != nil {
		e.t.Fatalf("%s: save the operation: %v", step, err)
	}
	if err := runner.Stop(10 * time.Second); err != nil {
		e.t.Fatalf("%s: durable stop: %v", step, err)
	}
	return op.ID
}

// TestChangeSetEndToEnd runs change sets against a real dhcpd, API and
// helper: one that is done, one refused on a staged draft, the API killed and
// stopped during the deployment, and one left staged by a dead process. A
// started API never deploys by itself. It never touches ns10.
func TestChangeSetEndToEnd(t *testing.T) {
	e, fake := startDNSE2E(t, "MOORING_DNS_WRITES=on", "MOORING_TARGET_STOP_S=2",
		"MOORING_E2E_SETTLE_S="+strconv.Itoa(csSettleS))
	apiID := e.containerID("mooring-api")
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("setup: POST /v1/import/live = %d %s", code, e.scrub(string(b)))
	}

	// 1. Done.
	const s1 = "step 1"
	h := csNthHost(1)
	rows := len(e.csRows(s1))
	tag := e.etag(s1)
	began := time.Now()
	code, op, raw := e.csPost(s1, tag, "e2e-done", h.body())
	if code != 202 || op.ID == "" {
		t.Fatalf("%s: POST /v1/change-sets = %d %s, want 202", s1, code, raw)
	}
	done := e.csWait(s1, op.ID, "done")
	got := e.csRows(s1)
	if len(got) != rows+1 || got[0].Status != "applied" || got[0].ID != done.Deployment {
		t.Fatalf("%s: deployments %+v, want %d with %s applied newest", s1, got, rows+1, done.Deployment)
	}
	rows++
	if !e.csLiveHolds(h.name) {
		t.Fatalf("%s: the live file does not hold host %s", s1, h.name)
	}
	if n := e.csStarts(began); n != 1 {
		t.Errorf("%s: dhcpd started %d times, want once", s1, n)
	}
	if n := e.csDraftChanges(s1); n != 0 {
		t.Errorf("%s: the draft has %d changes, want none", s1, n)
	}
	var list struct {
		Operations []csOp `json:"operations"`
	}
	e.csGet(s1, "/v1/operations", &list)
	listed := false
	for _, o := range list.Operations {
		listed = listed || o.ID == op.ID && o.Kind == "change-set" && o.Status == "done"
	}
	if !listed {
		t.Errorf("%s: GET /v1/operations does not list the done change set: %+v", s1, list.Operations)
	}
	a := h.name + ".ddns.e2e.test."
	waitFor(t, s1+": the host's A record", func() bool {
		for _, r := range fake.Records(e2eFwdZone) {
			if r.Name == a && r.Type == "A" && r.Value == h.addr {
				return true
			}
		}
		return false
	})
	code, again, raw := e.csPost(s1, tag, "e2e-done", h.body())
	if code != 200 || !again.Repeated || again.ID != op.ID {
		t.Fatalf("%s: repeated POST = %d %s, want 200 repeated of %s", s1, code, raw, op.ID)
	}
	if n := len(e.csRows(s1)); n != rows {
		t.Fatalf("%s: %d deployments after the repeat, want %d", s1, n, rows)
	}

	// 2. A draft that is not empty.
	const s2 = "step 2"
	e.addReservation(s2, "cs-staged", "02:00:00:00:c5:99", "172.31.250.99")
	code, _, raw = e.csPost(s2, e.etag(s2), "e2e-not-empty", csNthHost(2).body())
	if code != 409 || !strings.Contains(raw, `"draft_not_empty"`) {
		t.Fatalf("%s: POST /v1/change-sets = %d %s, want 409 draft_not_empty", s2, code, raw)
	}
	if n := len(e.csRows(s2)); n != rows || e.csLiveHolds("cs-staged") {
		t.Fatalf("%s: %d deployments, want %d and nothing installed", s2, n, rows)
	}
	if code, _, b := e.call("DELETE", "/v1/draft", e.etag(s2), ""); code != 200 {
		t.Fatalf("%s: reset = %d %s", s2, code, e.scrub(string(b)))
	}

	// 3. Killed during the deployment.
	const s3 = "step 3"
	counted := false
	for try := 1; try <= 3 && !counted; try++ {
		h = csNthHost(2 + try)
		op = e.csMidDeployment(s3, h, rows)
		if out, err := docker(t, "kill", "--signal", "KILL", apiID); err != nil {
			t.Fatalf("%s: docker kill: %v: %s", s3, err, e.scrub(out))
		}
		e.csStartAPI(s3, apiID)
		got = e.csRows(s3)
		if len(got) != rows+1 {
			t.Fatalf("%s: %d deployments after the start, want %d: %+v", s3, len(got), rows+1, got)
		}
		rows++
		switch got[0].Status {
		case "interrupted":
			counted = true
		case "applied": // it ended before the kill: this run does not count
			e.csWait(s3, op.ID, "done")
			t.Logf("%s: try %d: the deployment ended before the kill", s3, try)
		default:
			t.Fatalf("%s: deployment %s after the start, want interrupted", s3, got[0].Status)
		}
	}
	if !counted {
		t.Fatalf("%s: the deployment ended before the kill 3 times", s3)
	}
	left := e.csWait(s3, op.ID, "needs_attention")
	if left.Reason != "interrupted" || fmt.Sprint(left.Actions) != "[acknowledge]" {
		t.Fatalf("%s: operation %+v, want reason interrupted and the answer acknowledge", s3, left)
	}
	e.csQuietAfterStart(s3, rows)
	code, _, b := e.call("POST", "/v1/operations/"+op.ID+"/resolve", "", `{"action":"acknowledge"}`)
	var closed csOp
	if code != 200 || json.Unmarshal(b, &closed) != nil || closed.Status != "done" || closed.Reason != "acknowledged" {
		// done: the file was installed before the kill, so the change is live.
		t.Fatalf("%s: acknowledge = %d %s, want 200 done acknowledged", s3, code, e.scrub(string(b)))
	}
	if n := e.csDraftChanges(s3); n == 0 {
		t.Fatalf("%s: the draft no longer holds the change", s3)
	}
	// The file was installed before the kill: a person adopts it.
	e.adopt(s3, true)

	// 4. Stopped politely during the deployment (#266).
	const s4 = "step 4"
	h = csNthHost(6)
	began = time.Now()
	op = e.csMidDeployment(s4, h, rows)
	if first := e.csRows(s4)[0]; first.Status != "running" {
		t.Fatalf("%s: the deployment is %s before the stop, want running", s4, first.Status)
	}
	if out, err := docker(t, "stop", apiID); err != nil {
		t.Fatalf("%s: docker stop: %v: %s", s4, err, e.scrub(out))
	}
	if out, _ := docker(t, "inspect", "-f", "{{.State.ExitCode}}", apiID); out != "0" {
		t.Errorf("%s: mooring-api exited %s, want 0", s4, out)
	}
	e.csStartAPI(s4, apiID)
	done = e.csWait(s4, op.ID, "done")
	got = e.csRows(s4)
	if len(got) != rows+1 || got[0].Status != "applied" || got[0].ID != done.Deployment {
		t.Fatalf("%s: deployments %+v, want %d with %s applied newest", s4, got, rows+1, done.Deployment)
	}
	rows++
	if n := e.csStarts(began); n != 1 {
		t.Errorf("%s: dhcpd started %d times, want once", s4, n)
	}
	if n := e.csDraftChanges(s4); n != 0 {
		t.Errorf("%s: the draft has %d changes, want none", s4, n)
	}

	// 5. Staged but not deployed.
	const s5 = "step 5"
	h = csNthHost(7)
	e.addReservation(s5, h.name, h.mac, h.addr)
	if out, err := docker(t, "stop", apiID); err != nil {
		t.Fatalf("%s: docker stop: %v: %s", s5, err, e.scrub(out))
	}
	id := e.csLeaveStopped(s5)
	e.csStartAPI(s5, apiID)
	left = e.csWait(s5, id, "needs_attention")
	if left.Reason != "not_deployed" || fmt.Sprint(left.Actions) != "[deploy discard]" {
		t.Fatalf("%s: operation %+v, want reason not_deployed and the answers deploy and discard", s5, left)
	}
	e.csQuietAfterStart(s5, rows)
	if e.csLiveHolds(h.name) {
		t.Fatalf("%s: the live file holds the host that was not deployed", s5)
	}
	began = time.Now()
	if code, _, b := e.call("POST", "/v1/operations/"+id+"/resolve", "", `{"action":"deploy"}`); code/100 != 2 {
		t.Fatalf("%s: resolve deploy = %d %s", s5, code, e.scrub(string(b)))
	}
	done = e.csWait(s5, id, "done")
	got = e.csRows(s5)
	if len(got) != rows+1 || got[0].Status != "applied" || got[0].ID != done.Deployment {
		t.Fatalf("%s: deployments %+v, want %d with %s applied newest", s5, got, rows+1, done.Deployment)
	}
	if n := e.csStarts(began); n != 1 || !e.csLiveHolds(h.name) {
		t.Errorf("%s: dhcpd started %d times (want once), live holds %s: %v", s5, n, h.name, e.csLiveHolds(h.name))
	}

	// 6. No secrets in the logs.
	so, se, err := e.compose("logs", "--no-color")
	if err != nil {
		t.Fatalf("step 6: compose logs: %v", err)
	}
	if logs := so + se; strings.Contains(logs, e.token) || strings.Contains(logs, e2eSecret) {
		t.Errorf("step 6: logs contain the token (%v) or the TSIG secret (%v)",
			strings.Contains(logs, e.token), strings.Contains(logs, e2eSecret))
	}
}
