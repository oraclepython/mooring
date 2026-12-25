package e2e

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/draft"
)

// Deployments and restores with a real dhcpd, a real helper and an API that is
// killed or stopped. Each point is reached by watching real state (the stored
// steps, the live file) or by pausing a container, and is proven from the
// database while the API is down; a run that missed its point does not count.
// The tests never touch ns10.

const (
	// drSettleS is the settle time: a deployment waits at least this long
	// for dhcpd, which is the window to stop the API in.
	drSettleS = 10
	drTries   = 3
)

// drStack is one running stack with an imported configuration.
type drStack struct {
	*e2eEnv
	apiID    string
	helperID string
}

// drStart starts the change set test's configuration: its hosts raise no
// DDNS finding.
func drStart(t *testing.T) drStack {
	t.Helper()
	needDocker(t)
	e, _ := startDNSE2E(t, drEnv()...)
	return drReady(e)
}

func drEnv() []string {
	return []string{"MOORING_TARGET_STOP_S=2", "MOORING_E2E_SETTLE_S=" + strconv.Itoa(drSettleS)}
}

// drStartPlain starts the fixture without hosts in the interface's subnet, so
// that subnet can be deleted.
func drStartPlain(t *testing.T) drStack {
	t.Helper()
	needDocker(t)
	m, _, err := model.FromFile(string(e2eFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	e, _, _, _ := startE2E(t, rendered, e2eDeployMode, drEnv()...)
	return drReady(e)
}

// drReady waits for the helper and imports the live file.
func drReady(e *e2eEnv) drStack {
	t := e.t
	t.Helper()
	apiID, helperID := e.containerID("mooring-api"), e.containerID("mooring-helper")
	// A paused helper would hold up the teardown.
	t.Cleanup(func() { _, _ = docker(t, "unpause", helperID) })
	s := drStack{e2eEnv: e, apiID: apiID, helperID: helperID}
	s.until("setup", "the helper is healthy", func() bool {
		health, _ := docker(t, "inspect", "-f", "{{.State.Health.Status}}", helperID)
		return health == "healthy"
	})
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("setup: POST /v1/import/live = %d %s", code, e.scrub(string(b)))
	}
	return s
}

// until waits up to two and a half minutes for cond.
func (s drStack) until(step, what string, cond func() bool) {
	s.t.Helper()
	for stop := time.Now().Add(150 * time.Second); time.Now().Before(stop); time.Sleep(100 * time.Millisecond) {
		if cond() {
			return
		}
	}
	logs, _ := docker(s.t, "logs", "--tail", "30", s.apiID)
	s.t.Fatalf("%s: not within 150s: %s\n%s", step, what, s.scrub(logs))
}

// drOp is a deployment's operation as it is read.
type drOp struct {
	Status  string   `json:"status"`
	Reason  string   `json:"reason"`
	Actions []string `json:"actions"`
	Steps   []drStep `json:"steps"`
}

type drStep struct {
	Step  string `json:"step"`
	State string `json:"state"`
}

func (s drStack) op(step, id string) drOp {
	s.t.Helper()
	var op drOp
	s.csGet(step, "/v1/operations/"+id, &op)
	return op
}

// waitOp waits until the operation id has status.
func (s drStack) waitOp(step, id, status string) drOp {
	s.t.Helper()
	var op drOp
	s.until(step, "operation "+id+" "+status, func() bool {
		op = s.op(step, id)
		return op.Status == status
	})
	return op
}

// waitStep waits until the running deployment id has stored step and state.
func (s drStack) waitStep(step, id, name, state string) {
	s.t.Helper()
	s.until(step, "step "+name+" "+state, func() bool {
		op := s.op(step, id)
		if op.Status != "running" {
			s.t.Fatalf("%s: operation %+v ended before step %s %s", step, op, name, state)
		}
		return slices.Contains(op.Steps, drStep{name, state})
	})
}

// drView is what of the draft, the rows and the notifications a point compares.
type drView struct {
	rows      int
	base      string
	changes   int
	live      string
	attention int
}

func (s drStack) view(step string) drView {
	s.t.Helper()
	var d struct {
		Base    string            `json:"base"`
		Changes []json.RawMessage `json:"changes"`
	}
	s.csGet(step, "/v1/draft", &d)
	var n struct {
		Items []struct {
			Type string `json:"type"`
		} `json:"items"`
	}
	s.csGet(step, "/v1/notifications?type=deployment-attention", &n)
	sum, _ := s.liveState()
	return drView{rows: len(s.csRows(step)), base: d.Base, changes: len(d.Changes), live: sum, attention: len(n.Items)}
}

type drRow struct {
	Status     string   `json:"status"`
	RevisionID string   `json:"revision_id"`
	Problems   []string `json:"problems"`
}

// drEnd is what must hold of the deployment id against the view before it.
type drEnd struct {
	row     string // the row's status
	op      string // the operation's status
	reason  string
	live    string // the live file's SHA-256
	applied bool   // the draft's base is the row's revision and nothing is left
	restore bool   // applied by a restore: the base is a new rollback revision
	history int    // entries of this deployment
	asked   int    // new notifications
	starts  int    // dhcpd starts since since
}

// check waits for the operation's status and then requires everything of want.
func (s drStack) check(step, id string, before drView, since time.Time, want drEnd) drRow {
	s.t.Helper()
	op := s.waitOp(step, id, want.op)
	if op.Reason != want.reason {
		s.t.Errorf("%s: operation reason %q, want %q", step, op.Reason, want.reason)
	}
	rows := s.csRows(step)
	if len(rows) != before.rows+1 || rows[0].ID != id || rows[0].Status != want.row {
		s.t.Fatalf("%s: deployments %+v, want %d with %s %s newest", step, rows, before.rows+1, id, want.row)
	}
	var row drRow
	s.csGet(step, "/v1/deployments/"+id, &row)
	now := s.view(step)
	if now.live != want.live {
		s.t.Errorf("%s: the live file is not the wanted one", step)
	}
	if want.applied {
		baseOK := now.base == row.RevisionID
		if want.restore {
			baseOK = now.base != before.base && now.base != row.RevisionID
		}
		if !baseOK || now.changes != 0 {
			s.t.Errorf("%s: draft base %s with %d changes, row revision %s, base before %s", step, now.base, now.changes, row.RevisionID, before.base)
		}
	} else if now.base != before.base || now.changes != before.changes || before.changes == 0 {
		s.t.Errorf("%s: draft base %s with %d changes, want it kept: base %s with %d", step, now.base, now.changes, before.base, before.changes)
	}
	var h struct {
		Items []struct {
			Deployment string `json:"deployment_id"`
		} `json:"items"`
	}
	s.csGet(step, "/v1/history?deployment="+id, &h)
	if len(h.Items) != want.history {
		s.t.Errorf("%s: %d history entries of the deployment, want %d", step, len(h.Items), want.history)
	}
	if n := now.attention - before.attention; n != want.asked {
		s.t.Errorf("%s: %d deployment-attention notifications, want %d", step, n, want.asked)
	}
	if n := s.csStarts(since); n != want.starts {
		s.t.Errorf("%s: dhcpd started %d times, want %d", step, n, want.starts)
	}
	// dhcpd serves the live file, unless the question says it does not.
	if want.op != "needs_attention" {
		s.waitDhcpd(step, "loaded")
	}
	if s.t.Failed() {
		logs, _ := docker(s.t, "logs", "--tail", "30", s.apiID)
		s.t.Fatalf("%s: failed; row %+v\n%s", step, row, s.scrub(logs))
	}
	return row
}

// post asks for a deployment or a restore without waiting for it and returns
// the new deployment's id.
func (s drStack) post(step, path string, before drView) string {
	s.t.Helper()
	req, err := http.NewRequest("POST", s.base+apiPath(path), nil)
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("If-Match", s.etag(step))
	req.Header.Set("Prefer", "respond-async")
	resp, err := s.client.Do(req)
	if err != nil {
		s.t.Fatalf("%s: POST %s: %v", step, path, err)
	}
	resp.Body.Close()
	if resp.StatusCode != 202 {
		s.t.Fatalf("%s: POST %s = %d, want 202", step, path, resp.StatusCode)
	}
	id := ""
	s.until(step, "a new deployment", func() bool {
		rows := s.csRows(step)
		if len(rows) != before.rows+1 {
			return false
		}
		id = rows[0].ID
		return true
	})
	return id
}

// stage adds the nth host to the draft and returns the view before its
// deployment.
func (s drStack) stage(step string, n int) drView {
	s.t.Helper()
	h := csNthHost(n)
	s.addReservation(step, h.name, h.mac, h.addr)
	return s.view(step)
}

// reset discards the draft's changes.
func (s drStack) reset(step string) {
	s.t.Helper()
	if code, _, b := s.call("DELETE", "/v1/draft", s.etag(step), ""); code != 200 {
		s.t.Fatalf("%s: reset = %d %s", step, code, s.scrub(string(b)))
	}
}

// kill stops the API at once and returns when it did.
func (s drStack) kill(step string) time.Time {
	s.t.Helper()
	at := time.Now()
	if out, err := docker(s.t, "kill", "--signal", "KILL", s.apiID); err != nil {
		s.t.Fatalf("%s: docker kill: %v: %s", step, err, s.scrub(out))
	}
	return at
}

// stored is the deployment id as the database holds it; only while the API is
// down.
func (s drStack) stored(step, id string) (string, draft.DeployState) {
	s.t.Helper()
	db := s.openDB(step)
	defer db.Close()
	var status string
	var result []byte
	if err := db.QueryRowContext(s.t.Context(), "SELECT status, result FROM operations WHERE id = ?", id).Scan(&status, &result); err != nil {
		s.t.Fatalf("%s: read the operation %s: %v", step, id, err)
	}
	var st draft.DeployState
	if err := json.Unmarshal(result, &st); err != nil {
		s.t.Fatalf("%s: decode the operation %s: %v", step, id, err)
	}
	return status, st
}

func (s drStack) openDB(step string) *sql.DB {
	s.t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(s.dataDir, "mooring.db")+"?_pragma=busy_timeout(5000)&_txlock=immediate")
	if err != nil {
		s.t.Fatalf("%s: open the database: %v", step, err)
	}
	return db
}

func drStepped(st draft.DeployState, name, state string) bool {
	return slices.ContainsFunc(st.Steps, func(v draft.DeployStep) bool { return v.Step == name && v.State == state })
}

// answer sends action for the deployment id, requires 202 and returns when it
// was sent.
func (s drStack) answer(step, id, action string) time.Time {
	s.t.Helper()
	at := time.Now()
	if code, _, b := s.call("POST", "/v1/operations/"+id+"/resolve", "", `{"action":"`+action+`"}`); code != 202 {
		s.t.Fatalf("%s: resolve %s = %d %s, want 202", step, action, code, s.scrub(string(b)))
	}
	return at
}

// killWaiting kills the API while the deployment id waits for dhcpd, starts it
// and reports whether the kill hit that point; since is the kill.
func (s drStack) killWaiting(step, id string) (since time.Time, live string, hit bool) {
	s.t.Helper()
	s.waitStep(step, id, "wait-ready", "start")
	since = s.kill(step)
	status, st := s.stored(step, id)
	live, _ = s.liveState()
	hit = status == "running" && st.Mark == "install" && !drStepped(st, "wait-ready", "ok")
	s.csStartAPI(step, s.apiID)
	if !hit {
		s.t.Logf("%s: the deployment was not waiting for dhcpd any more: %s", step, status)
		s.waitOp(step, id, "done")
	}
	return since, live, hit
}

// TestDeploymentRestartEndToEnd: the API killed before the live file is
// replaced, and killed or stopped while the deployment, the restore or the
// change set's deployment waits for dhcpd.
func TestDeploymentRestartEndToEnd(t *testing.T) {
	s := drStart(t)

	// 1. Killed before the rename. The paused helper holds the deployment at
	// its first step, dhcpd -t.
	const s1 = "point 1"
	before := s.stage(s1, 1)
	if out, err := docker(t, "pause", s.helperID); err != nil {
		t.Fatalf("%s: docker pause: %v: %s", s1, err, s.scrub(out))
	}
	id := s.post(s1, "/v1/deployments", before)
	s.waitStep(s1, id, "test", "start")
	since := s.kill(s1)
	if out, err := docker(t, "unpause", s.helperID); err != nil {
		t.Fatalf("%s: docker unpause: %v: %s", s1, err, s.scrub(out))
	}
	if status, st := s.stored(s1, id); status != "running" || st.Mark != "" {
		t.Fatalf("%s: stored %s with mark %q, want running and none", s1, status, st.Mark)
	}
	s.csStartAPI(s1, s.apiID)
	row := s.check(s1, id, before, since, drEnd{row: "failed", op: "failed", live: before.live})
	s.noLeftovers(s1) // the start removed the killed run's test file
	if !strings.Contains(strings.Join(row.Problems, "\n"), "nothing was installed") {
		t.Errorf("%s: problems %q, want that nothing was installed", s1, row.Problems)
	}
	s.reset(s1)

	// 3. Killed while waiting for dhcpd: a deployment.
	const s3 = "point 3 deployment"
	first, hit := "", false
	for try := 1; try <= drTries && !hit; try++ {
		before = s.stage(s3, 1+try)
		posted := time.Now()
		first = s.post(s3, "/v1/deployments", before)
		var live string
		since, live, hit = s.killWaiting(s3, first)
		if !hit {
			continue
		}
		if live == before.live {
			t.Fatalf("%s: the live file was not replaced", s3)
		}
		row = s.check(s3, first, before, since, drEnd{row: "applied", op: "done", live: live, applied: true, history: 1})
		if n := s.csStarts(posted); n != 1 {
			t.Errorf("%s: dhcpd started %d times in all, want once", s3, n)
		}
		if !strings.Contains(strings.Join(row.Problems, "\n"), "finished after a restart") {
			t.Errorf("%s: problems %q, want that it was finished after a restart", s3, row.Problems)
		}
	}
	if !hit {
		t.Fatalf("%s: missed %d times", s3, drTries)
	}
	firstLive, _ := s.liveState()

	// 3. The same for a restore of that deployment, after one more.
	const s3r = "point 3 restore"
	s.addReservation(s3r, csNthHost(10).name, csNthHost(10).mac, csNthHost(10).addr)
	s.deploy(s3r, "/v1/deployments")
	hit = false
	for try := 1; try <= drTries && !hit; try++ {
		if try > 1 { // the restore before this one took effect: go back
			s.addReservation(s3r, csNthHost(10+try).name, csNthHost(10+try).mac, csNthHost(10+try).addr)
			s.deploy(s3r, "/v1/deployments")
		}
		before = s.view(s3r)
		posted := time.Now()
		id = s.post(s3r, "/v1/deployments/"+first+"/restore", before)
		var live string
		since, live, hit = s.killWaiting(s3r, id)
		if !hit {
			continue
		}
		if live != firstLive {
			t.Fatalf("%s: the live file is not the first deployment's", s3r)
		}
		s.check(s3r, id, before, since, drEnd{row: "applied", op: "done", live: live, applied: true, restore: true, history: 1})
		if n := s.csStarts(posted); n != 1 {
			t.Errorf("%s: dhcpd started %d times in all, want once", s3r, n)
		}
	}
	if !hit {
		t.Fatalf("%s: missed %d times", s3r, drTries)
	}

	// 3. The same for a change set.
	const s3c = "point 3 change set"
	hit = false
	for try := 1; try <= drTries && !hit; try++ {
		before = s.view(s3c)
		posted := time.Now()
		op := s.csMidDeployment(s3c, csNthHost(19+try), before.rows)
		id = s.csRows(s3c)[0].ID
		var live string
		since, live, hit = s.killWaiting(s3c, id)
		done := s.csWait(s3c, op.ID, "done")
		if !hit {
			continue
		}
		if done.Deployment != id {
			t.Errorf("%s: the change set names deployment %s, want %s", s3c, done.Deployment, id)
		}
		s.check(s3c, id, before, since, drEnd{row: "applied", op: "done", live: live, applied: true, history: 1})
		if n := s.csStarts(posted); n != 1 {
			t.Errorf("%s: dhcpd started %d times in all, want once", s3c, n)
		}
	}
	if !hit {
		t.Fatalf("%s: missed %d times", s3c, drTries)
	}
}

// TestDeploymentStopEndToEnd: SIGTERM while the deployment waits for dhcpd.
func TestDeploymentStopEndToEnd(t *testing.T) {
	s := drStart(t)
	const s5 = "point 5"
	before := s.stage(s5, 1)
	since := time.Now()
	id := s.post(s5, "/v1/deployments", before)
	s.waitStep(s5, id, "wait-ready", "start")
	if status := s.op(s5, id).Status; status != "running" {
		t.Fatalf("%s: the deployment is %s before the stop, want running", s5, status)
	}
	if out, err := docker(t, "stop", s.apiID); err != nil {
		t.Fatalf("%s: docker stop: %v: %s", s5, err, s.scrub(out))
	}
	if out, _ := docker(t, "inspect", "-f", "{{.State.ExitCode}}", s.apiID); out != "0" {
		t.Errorf("%s: mooring-api exited %s, want 0", s5, out)
	}
	// The stop waited for the deployment: it ended before the process did.
	if status, st := s.stored(s5, id); status != "done" || !drStepped(st, "wait-ready", "ok") {
		t.Errorf("%s: stored %s after the stop, want done", s5, status)
	}
	live, _ := s.liveState()
	s.csStartAPI(s5, s.apiID)
	if live == before.live {
		t.Fatalf("%s: the live file was not replaced", s5)
	}
	s.check(s5, id, before, since, drEnd{row: "applied", op: "done", live: live, applied: true, history: 1, starts: 1})
}

// lockAfterRename waits for the live file to be replaced and then holds the
// database's write lock, so the deployment cannot get past its next stored
// step, which comes before the restart. release gives the lock up.
func (s drStack) lockAfterRename(step string) (arm func() (release func())) {
	s.t.Helper()
	p := filepath.Join(s.configDir, "dhcpd.conf")
	was, err := os.Stat(p)
	if err != nil {
		s.t.Fatal(err)
	}
	db := s.openDB(step)
	if err := db.PingContext(s.t.Context()); err != nil {
		s.t.Fatalf("%s: open the database: %v", step, err)
	}
	return func() func() {
		s.t.Helper()
		for stop := time.Now().Add(90 * time.Second); ; time.Sleep(100 * time.Microsecond) {
			now, err := os.Stat(p)
			if err == nil && !os.SameFile(was, now) {
				break
			}
			if time.Now().After(stop) {
				s.t.Fatalf("%s: the live file was not replaced within 90s", step)
			}
		}
		// Not t.Context: it must not end the transaction early.
		tx, err := db.BeginTx(context.Background(), nil)
		if err != nil {
			s.t.Fatalf("%s: lock the database: %v", step, err)
		}
		return func() {
			_ = tx.Rollback()
			_ = db.Close()
		}
	}
}

// killNotLoaded leaves a deployment whose API died between the rename and the
// restart, with the API started again and the question asked. It tries hosts
// from n on until a kill hits that point.
func (s drStack) killNotLoaded(step string, n int) (id string, before drView, live string, since time.Time) {
	s.t.Helper()
	for try := range drTries {
		before = s.stage(step, n+try)
		locked := s.lockAfterRename(step)
		posted := time.Now()
		id = s.post(step, "/v1/deployments", before)
		release := locked()
		since = s.kill(step)
		release()
		status, st := s.stored(step, id)
		hit := status == "running" && st.Mark == "install" && !drStepped(st, "restart", "start") && s.csStarts(posted) == 0
		live, _ = s.liveState()
		s.csStartAPI(step, s.apiID)
		if hit {
			if live == before.live {
				s.t.Fatalf("%s: the live file was not replaced", step)
			}
			s.check(step, id, before, since, drEnd{row: "interrupted", op: "needs_attention", reason: "not_loaded",
				live: live, asked: 1})
			return id, before, live, since
		}
		s.t.Logf("%s: try %d missed: %s, steps %+v", step, try+1, status, st.Steps)
		s.until(step, "the missed deployment's end", func() bool { return s.op(step, id).Status != "running" })
		if s.op(step, id).Status == "needs_attention" {
			s.answer(step, id, "finish")
			s.waitOp(step, id, "done")
		}
		s.reset(step)
	}
	s.t.Fatalf("%s: missed %d times", step, drTries)
	return "", drView{}, "", time.Time{}
}

// TestDeploymentNotLoadedEndToEnd: the API killed between the rename and the
// restart; the question is answered with finish.
func TestDeploymentNotLoadedEndToEnd(t *testing.T) {
	s := drStart(t)

	// 2a. Finish. While the question is open, writes are refused.
	const s2a = "point 2a"
	id, before, live, _ := s.killNotLoaded(s2a, 1)
	if got := s.op(s2a, id).Actions; !slices.Equal(got, []string{"finish", "put_back", "acknowledge"}) {
		t.Errorf("%s: actions %v", s2a, got)
	}
	for _, w := range []struct{ path, body string }{
		{"/v1/reservations", `{"name":"refused","mac":"02:00:00:00:c5:98","fixed_addresses":["172.31.250.98"]}`},
		{"/v1/deployments", ""},
	} {
		code, _, b := s.call("POST", w.path, s.etag(s2a), w.body)
		if code != 409 || !strings.Contains(string(b), `"deployment_unresolved"`) || !strings.Contains(string(b), id) {
			t.Errorf("%s: POST %s = %d %s, want 409 deployment_unresolved naming %s", s2a, w.path, code, s.scrub(string(b)), id)
		}
	}
	if code, _, b := s.call("GET", "/v1/live", "", ""); code != 200 {
		t.Errorf("%s: GET /v1/live = %d %s", s2a, code, s.scrub(string(b)))
	}
	since := s.answer(s2a, id, "finish")
	s.check(s2a, id, before, since, drEnd{row: "applied", op: "done", live: live, applied: true, history: 1, asked: 1, starts: 1})
}

// TestDeploymentNotLoadedOldEndToEnd: the same question answered with
// put_back, and closed by a restart of dhcpd by hand.
func TestDeploymentNotLoadedOldEndToEnd(t *testing.T) {
	s := drStart(t)

	// 2b. Put the old file back.
	const s2b = "point 2b"
	id, before, _, _ := s.killNotLoaded(s2b, 10)
	since := s.answer(s2b, id, "put_back")
	s.check(s2b, id, before, since, drEnd{row: "restored", op: "failed", live: before.live, asked: 1, starts: 1})
	s.reset(s2b)

	// 2c. dhcpd restarted by hand: no answer is given.
	const s2c = "point 2c"
	id, before, live, _ := s.killNotLoaded(s2c, 20)
	since = time.Now()
	if out, err := docker(t, "restart", "--timeout", "2", e2eDhcpd); err != nil {
		t.Fatalf("%s: docker restart: %v: %s", s2c, err, s.scrub(out))
	}
	s.check(s2c, id, before, since, drEnd{row: "applied", op: "done", live: live, applied: true, history: 1, asked: 1, starts: 1})
}

// TestDeploymentPutBackEndToEnd: the API killed while it waits for dhcpd on
// the file it put back after a refused one. Without the subnet of its interface, dhcpd -t accepts the
// file and dhcpd does not run on it.
func TestDeploymentPutBackEndToEnd(t *testing.T) {
	s := drStartPlain(t)
	const s4 = "point 4"
	var list struct {
		Subnets []struct {
			ID      string `json:"id"`
			Network string `json:"network"`
		} `json:"subnets"`
	}
	s.csGet(s4, "/v1/subnets", &list)
	subnet := ""
	for _, v := range list.Subnets {
		if strings.HasPrefix(v.Network, "172.31.250.") {
			subnet = v.ID
		}
	}
	if subnet == "" {
		t.Fatalf("%s: no subnet of the interface in %+v", s4, list.Subnets)
	}

	hit := false
	for try := 1; try <= drTries && !hit; try++ {
		if code, _, b := s.call("DELETE", "/v1/subnets/"+subnet, s.etag(s4), ""); code/100 != 2 {
			t.Fatalf("%s: delete the subnet = %d %s", s4, code, s.scrub(string(b)))
		}
		before := s.view(s4)
		id := s.post(s4, "/v1/deployments", before)
		// Put back and restarted: dhcpd started after the old file was written.
		s.until(s4, "dhcpd restarted on the old file", func() bool {
			op := s.op(s4, id)
			if op.Status != "running" {
				t.Fatalf("%s: the deployment ended before the put-back was seen: %+v", s4, op)
			}
			sum, _ := s.liveState()
			return sum == before.live && slices.Contains(op.Steps, drStep{"restore", "start"}) &&
				s.startedAfterLive(s4)
		})
		since := s.kill(s4)
		status, st := s.stored(s4, id)
		hit = status == "running" && st.Mark == "restore" && !drStepped(st, "restore", "ok")
		s.csStartAPI(s4, s.apiID)
		s.until(s4, "the deployment decided", func() bool { return s.op(s4, id).Status != "running" })
		if !hit {
			t.Logf("%s: try %d missed: %s", s4, try, status)
			s.reset(s4)
			continue
		}
		s.check(s4, id, before, since, drEnd{row: "restored", op: "failed", live: before.live})
		if !strings.Contains(s.liveText(s4), "subnet 172.31.250.0 ") {
			t.Errorf("%s: the old file is not live: it lacks the subnet", s4)
		}
	}
	if !hit {
		t.Fatalf("%s: missed %d times", s4, drTries)
	}
}

// startedAfterLive reports whether dhcpd runs and started after the live file
// was last written.
func (s drStack) startedAfterLive(step string) bool {
	s.t.Helper()
	fi, err := os.Stat(filepath.Join(s.configDir, "dhcpd.conf"))
	if err != nil {
		s.t.Fatalf("%s: %v", step, err)
	}
	out, err := docker(s.t, "inspect", "-f", "{{.State.Running}} {{.State.StartedAt}}", e2eDhcpd)
	if err != nil {
		s.t.Fatalf("%s: docker inspect: %v", step, err)
	}
	running, at, _ := strings.Cut(out, " ")
	started, err := time.Parse(time.RFC3339Nano, at)
	return running == "true" && err == nil && started.After(fi.ModTime())
}

func (s drStack) liveText(step string) string {
	s.t.Helper()
	b, err := os.ReadFile(filepath.Join(s.configDir, "dhcpd.conf"))
	if err != nil {
		s.t.Fatalf("%s: %v", step, err)
	}
	return string(b)
}
