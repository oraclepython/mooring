package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/oraclepython/mooring/internal/api"
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/deploy/deploytest"
	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/durable"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

// The answers of a scripted helper's wait-ready.
const (
	waitReady  = "ready"
	waitNot    = "not ready"
	waitSilent = "no answer" // until the client gives up
)

// lookHelper is a helper socket whose wait-ready answer is scripted; it
// records every operation asked of it.
type lookHelper struct {
	sock string

	mu     sync.Mutex
	wait   string
	ops    []string
	waited chan struct{} // receives once per wait-ready
}

func newLookHelper(t *testing.T, wait string) *lookHelper {
	t.Helper()
	h := &lookHelper{sock: filepath.Join(t.TempDir(), "h.sock"), wait: wait, waited: make(chan struct{}, 100)}
	l, err := net.Listen("unix", h.sock)
	if err != nil {
		t.Fatal(err)
	}
	gone := make(chan struct{})
	t.Cleanup(func() { close(gone); l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var req helperproto.Request
				line, _ := bufio.NewReader(c).ReadBytes('\n')
				json.Unmarshal(line, &req)
				resp := helperproto.Response{OK: true}
				h.mu.Lock()
				h.ops = append(h.ops, req.Op)
				answer := h.wait
				h.mu.Unlock()
				switch req.Op {
				case helperproto.OpWaitReady:
					h.waited <- struct{}{}
					switch answer {
					case waitSilent:
						<-gone
						return
					case waitNot:
						resp = helperproto.Response{Output: "dhcpd has not started since the file was written"}
					}
				case helperproto.OpStatus:
					resp.Status = &helperproto.TargetStatus{Running: true, Ready: true, StartedAt: time.Now().UTC().Format(time.RFC3339Nano)}
				case helperproto.OpRestart:
					resp.Time = time.Now().UTC().Format(time.RFC3339Nano)
				}
				b, _ := json.Marshal(resp)
				c.Write(append(b, '\n'))
			}()
		}
	}()
	return h
}

func (h *lookHelper) answer(wait string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.wait = wait
}

func (h *lookHelper) called(op string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Contains(h.ops, op)
}

// parkedHelper stops its process for good at Restart or at WaitReady.
type parkedHelper struct {
	*deploytest.Helper
	atRestart bool
	reached   chan struct{}
}

func (h parkedHelper) Restart(ctx context.Context) (time.Time, error) {
	if h.atRestart {
		close(h.reached)
		select {}
	}
	return h.Helper.Restart(ctx)
}

func (h parkedHelper) WaitReady(context.Context, time.Time, time.Duration) error {
	close(h.reached)
	select {}
}

// left is a data folder and a live file as a process leaves them that stopped
// during a deployment or restore.
type left struct {
	dir, live, id, tok string
	base               string // the draft's base before it
	st                 *store.SQLite
}

// leaveStopped stops a deployment (restore: a restore of the import) after the
// new file was renamed into place: atRestart before dhcpd was restarted, else
// after it. DBOS keeps its workflow.
func leaveStopped(t *testing.T, restore, atRestart bool) *left {
	t.Helper()
	ctx := context.Background()
	dir, h, tok := renderSetup(t, false)
	live := filepath.Join(t.TempDir(), "dhcpd.conf")
	if err := os.WriteFile(live, headBytes(t, dir), 0o640); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	imported, err := st.Draft(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w := renderDo(h, tok, "PATCH", "/api/v1/global", `{"options":[{"name":"domain-name","op":"option","value":"stopped.example"}]}`,
		"If-Match", renderDo(h, tok, "GET", "/api/v1/global", "").Header().Get("ETag"), "Content-Type", "application/json")
	if w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	// Without one of the reservations: its DNS records change too.
	h.(*api.Server).RegisterReservations()
	var list struct{ Reservations []struct{ ID string } }
	w = renderDo(h, tok, "GET", "/api/v1/reservations?limit=200", "")
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list.Reservations) == 0 {
		t.Fatalf("reservations: %d %v", w.Code, err)
	}
	removed := false
	for _, r := range list.Reservations {
		tag := renderDo(h, tok, "GET", "/api/v1/global", "").Header().Get("ETag")
		if w := renderDo(h, tok, "DELETE", "/api/v1/reservations/"+r.ID, "", "If-Match", tag); w.Code == 200 {
			removed = true
			break
		}
	}
	if !removed {
		t.Fatal("no reservation removed")
	}
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	old := &draft.Pipeline{Store: st, Log: log}
	ops, err := durable.Start(ctx, durable.Config{DB: st.DB(), Log: log,
		Abandoned: func(context.Context, store.SQLTx, string) error { return nil },
		Follow: map[string]durable.Follow{durable.KindDeployment: {Ready: make(chan struct{}),
			Wait:  func(context.Context, string) error { return nil },
			Close: func(context.Context, store.SQLTx, string) error { return nil }}}})
	if err != nil {
		t.Fatal(err)
	}
	old.Ops = durable.Operations{Runner: ops, Store: st}
	d := &deploy.Deployer{ConfigDir: filepath.Dir(live), LiveName: "dhcpd.conf", DataDir: dir, Log: log,
		Helper: &deploytest.Helper{Dir: filepath.Dir(live), Live: "dhcpd.conf"}}
	dr, err := st.Draft(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if restore {
		if _, err := old.Deploy(ctx, draft.ETag(dr.HeadID), d); err != nil {
			t.Fatal(err)
		}
		if dr, err = st.Draft(ctx); err != nil {
			t.Fatal(err)
		}
	}
	reached := make(chan struct{})
	d.Helper = parkedHelper{Helper: d.Helper.(*deploytest.Helper), atRestart: atRestart, reached: reached}
	var run *draft.Run
	if restore {
		run, err = old.BeginRestore(ctx, draft.ETag(dr.HeadID), imported.BaseID, d)
	} else {
		run, err = old.BeginDeploy(ctx, draft.ETag(dr.HeadID), d)
	}
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-reached:
	case <-run.Done():
		t.Fatal("the run ended before the stop")
	}
	if err := ops.Stop(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	return &left{dir: dir, live: live, id: run.Row.ID, tok: tok, base: dr.BaseID, st: st}
}

// served is a running serve on a left data folder.
type served struct {
	url    string
	out    *syncBuffer
	stop   context.CancelFunc
	done   chan error
	client *http.Client
	tok    string
}

func (l *left) serve(t *testing.T, env map[string]string) *served {
	t.Helper()
	env["MOORING_DATA"] = l.dir
	ctx, cancel := context.WithCancel(context.Background())
	s := &served{out: &syncBuffer{}, stop: cancel, done: make(chan error, 1), tok: l.tok,
		client: &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}}
	go func() {
		s.done <- run(ctx, []string{"serve", "-listen", "127.0.0.1:0", "-config", l.live}, func(k string) string { return env[k] }, s.out, io.Discard)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err, ok := <-s.done:
			if ok && err != nil {
				t.Error(err)
			}
		case <-time.After(20 * time.Second):
			t.Error("serve did not return")
		}
	})
	s.until(t, "serve listens", func() bool {
		var line struct{ Addr string }
		for l := range strings.SplitSeq(s.out.String(), "\n") {
			if strings.Contains(l, `"listening"`) {
				json.Unmarshal([]byte(l), &line)
				s.url = "https://" + line.Addr
			}
		}
		return s.url != ""
	})
	return s
}

func (s *served) until(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); !f(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never happened: %s\n%s", what, s.out.String())
		}
	}
}

// stopped sends the stop and waits for serve to return.
func (s *served) stopped(t *testing.T) {
	t.Helper()
	s.stop()
	select {
	case err := <-s.done:
		if err != nil {
			t.Errorf("serve: %v", err)
		}
		close(s.done)
	case <-time.After(10 * time.Second):
		t.Fatalf("serve waits:\n%s", s.out.String())
	}
}

func (s *served) do(t *testing.T, method, path, body string, hdr ...string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, s.url+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+s.tok)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (l *left) status(t *testing.T) string {
	t.Helper()
	op, err := l.st.OperationGet(context.Background(), l.id)
	if err != nil {
		t.Fatal(err)
	}
	return op.Status
}

func (l *left) notes(t *testing.T) []store.Notification {
	t.Helper()
	ns, _, _, err := l.st.Notifications(context.Background(), store.NotificationQuery{Type: "deployment-attention", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	return ns
}

type stamp struct {
	text string
	at   time.Time
}

func (l *left) file(t *testing.T) stamp {
	t.Helper()
	b, err := os.ReadFile(l.live)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(l.live)
	if err != nil {
		t.Fatal(err)
	}
	return stamp{string(b), fi.ModTime()}
}

// wantFinished checks the record of the finished deployment.
func (l *left) wantFinished(t *testing.T, s *served, rows int) {
	t.Helper()
	ctx := context.Background()
	s.until(t, "the deployment is finished", func() bool { return l.status(t) == store.OperationDone })
	row, err := l.st.DeploymentGet(ctx, l.id)
	if err != nil || row.Status != store.DeploymentApplied {
		t.Errorf("row %+v, %v", row, err)
	}
	if list, err := l.st.DeploymentList(ctx); err != nil || len(list) != rows {
		t.Errorf("rows %d, want %d, %v", len(list), rows, err)
	}
	if d, err := l.st.Draft(ctx); err != nil || d.BaseID == l.base || d.BaseID != d.HeadID {
		t.Errorf("draft %+v, %v", d, err)
	}
	es, err := l.st.ListHistory(ctx, store.HistoryQuery{DeploymentID: l.id, Limit: 100})
	if err != nil || len(es) == 0 {
		t.Errorf("history %d, %v", len(es), err)
	}
	s.until(t, "the deployment's DNS sweep is queued", func() bool {
		js, err := l.st.DNSJobs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(js, func(j store.DNSJob) bool { return j.Kind == "sweep" && j.Target != "" })
	})
}

// TestStartEndsDeployment: after a stop the running program brings the
// deployment to its end, and never restarts dhcpd or writes the live file.
func TestStartEndsDeployment(t *testing.T) {
	for name, restore := range map[string]bool{"deployment": false, "restore": true} {
		t.Run(name+" stopped after the restart", func(t *testing.T) {
			l := leaveStopped(t, restore, false)
			before := l.file(t)
			h := newLookHelper(t, waitReady)
			s := l.serve(t, map[string]string{"MOORING_HELPER_SOCKET": h.sock})
			rows := 1
			if restore {
				rows = 2
			}
			l.wantFinished(t, s, rows)
			s.stopped(t)
			if h.called(helperproto.OpRestart) || l.file(t) != before {
				t.Errorf("Mooring restarted dhcpd or wrote the live file: %v", h.ops)
			}
			if ns := l.notes(t); len(ns) != 0 {
				t.Errorf("notes %+v", ns)
			}
		})
	}
	for title, restore := range map[string]bool{"A deployment needs your answer": false, "A restore needs your answer": true} {
		t.Run(title, func(t *testing.T) {
			l := leaveStopped(t, restore, true)
			before := l.file(t)
			h := newLookHelper(t, waitNot)
			events, started := eventsSocket(t)
			s := l.serve(t, map[string]string{"MOORING_HELPER_SOCKET": h.sock, "MOORING_HELPER_EVENTS_SOCKET": events})
			s.until(t, "it asks", func() bool { return l.status(t) == store.OperationNeedsAttention })
			s.until(t, "the looks are over", func() bool { code, _ := s.do(t, "POST", "/api/v1/draft/validate", ""); return code == 200 })
			// DNS jobs wait too: the base may not be what dhcpd serves.
			s.until(t, "the gate waits for the answer", func() bool { return s.gate(t) == "deploying" })
			h.answer(waitReady)
			started()
			rows := 1
			if restore {
				rows = 2
			}
			l.wantFinished(t, s, rows)
			s.until(t, "the gate opens", func() bool { return s.gate(t) == "" })
			if ns := l.notes(t); len(ns) != 1 || ns[0].Severity != "error" || ns[0].Title != title {
				t.Errorf("notes %+v", ns)
			}
			s.stopped(t)
			if h.called(helperproto.OpRestart) || l.file(t) != before {
				t.Errorf("Mooring restarted dhcpd or wrote the live file: %v", h.ops)
			}
		})
	}
}

// eventsSocket is a helper's events socket; started sends one dhcpd-started
// event on it.
func eventsSocket(t *testing.T) (sock string, started func()) {
	t.Helper()
	sock = filepath.Join(t.TempDir(), "e.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	send, gone := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(gone); l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				line, _ := bufio.NewReader(c).ReadBytes('\n')
				if !strings.Contains(string(line), `"subscribe"`) {
					return
				}
				hello, _ := json.Marshal(map[string]any{"hello": dhcpevent.Health{Epoch: "e1"}})
				c.Write(append(hello, '\n'))
				select {
				case <-send:
				case <-gone:
					return
				}
				b, _ := json.Marshal(dhcpevent.Event{ID: "started-1", Seq: 1, Type: dhcpevent.Started, Time: time.Now().UTC(), Source: dhcpevent.SourceDocker})
				c.Write(append(b, '\n'))
				<-gone
			}()
		}
	}()
	return sock, func() { send <- struct{}{} }
}

// gate is why the dhcpd gate is closed, or "".
func (s *served) gate(t *testing.T) string {
	t.Helper()
	code, b := s.do(t, "GET", "/api/v1/dns", "")
	var v struct {
		Gate struct {
			Open   bool   `json:"open"`
			Reason string `json:"reason"`
		} `json:"gate"`
	}
	if err := json.Unmarshal([]byte(b), &v); code != 200 || err != nil {
		t.Fatalf("gate: %d %v %s", code, err, b)
	}
	if v.Gate.Open != (v.Gate.Reason == "") {
		t.Fatalf("gate %+v", v.Gate)
	}
	return v.Gate.Reason
}

// TestLookAgain: a restart of dhcpd, and the events stream connecting, make
// Mooring look again.
func TestLookAgain(t *testing.T) {
	ask := func(t *testing.T, env map[string]string) (*left, *lookHelper, *served) {
		l := leaveStopped(t, false, true)
		h := newLookHelper(t, waitNot)
		env["MOORING_HELPER_SOCKET"] = h.sock
		s := l.serve(t, env)
		s.until(t, "it asks", func() bool { return l.status(t) == store.OperationNeedsAttention })
		s.until(t, "the looks are over", func() bool { code, _ := s.do(t, "POST", "/api/v1/draft/validate", ""); return code == 200 })
		return l, h, s
	}
	t.Run("restart of dhcpd", func(t *testing.T) {
		l, h, s := ask(t, map[string]string{})
		h.answer(waitReady)
		if code, b := s.do(t, "POST", "/api/v1/dhcpd/restart", ""); code != 200 {
			t.Fatalf("restart: %d %s", code, b)
		}
		s.until(t, "the deployment is finished", func() bool { return l.status(t) == store.OperationDone })
	})
	t.Run("start with an open question", func(t *testing.T) {
		l, h, s := ask(t, map[string]string{})
		s.stopped(t)
		h.answer(waitReady)
		s = l.serve(t, map[string]string{"MOORING_HELPER_SOCKET": h.sock})
		s.until(t, "the deployment is finished", func() bool { return l.status(t) == store.OperationDone })
	})
	t.Run("events stream connects", func(t *testing.T) {
		sock := filepath.Join(t.TempDir(), "later.sock")
		l, h, s := ask(t, map[string]string{"MOORING_HELPER_EVENTS_SOCKET": sock})
		h.answer(waitReady)
		from, _ := eventsSocket(t)
		if err := os.Symlink(from, sock); err != nil {
			t.Fatal(err)
		}
		s.until(t, "the deployment is finished", func() bool { return l.status(t) == store.OperationDone })
	})
}

// TestStartWithoutHelper: the start goes on; the deployment stays open and is
// named once.
func TestStartWithoutHelper(t *testing.T) {
	l := leaveStopped(t, false, false)
	s := l.serve(t, map[string]string{})
	const warning = "a deployment is still open; it is decided once the helper is configured"
	s.until(t, "the warning", func() bool { return strings.Contains(s.out.String(), warning) })
	s.stopped(t)
	if n := strings.Count(s.out.String(), warning); n != 1 || l.status(t) != store.OperationRunning {
		t.Errorf("%d warnings, operation %s", n, l.status(t))
	}
}

// TestLoadOpenBeforeServing: the first request is already refused.
func TestLoadOpenBeforeServing(t *testing.T) {
	for _, c := range []struct{ status, code string }{
		{store.OperationRunning, "deployment_running"},
		{store.OperationNeedsAttention, "deployment_unresolved"},
	} {
		t.Run(c.status, func(t *testing.T) {
			l := leaveStopped(t, false, false)
			if c.status == store.OperationNeedsAttention {
				op, err := l.st.OperationGet(context.Background(), l.id)
				if err != nil {
					t.Fatal(err)
				}
				if ok, err := l.st.OperationUpdate(context.Background(), store.OperationUpdate{ID: l.id,
					From: []string{store.OperationRunning}, Status: c.status, Result: op.Result}); err != nil || !ok {
					t.Fatal(ok, err)
				}
			}
			s := l.serve(t, map[string]string{})
			dr, err := l.st.Draft(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			code, b := s.do(t, "DELETE", "/api/v1/draft", "", "If-Match", draft.ETag(dr.HeadID))
			if code != 409 || !strings.Contains(b, `"`+c.code+`"`) {
				t.Errorf("%d %s", code, b)
			}
		})
	}
}

// TestStopDoesNotWaitForHold: an undecided deployment holds the writes, not
// the stop.
func TestStopDoesNotWaitForHold(t *testing.T) {
	g := shutdownGrace
	t.Cleanup(func() { shutdownGrace = g })
	shutdownGrace = 200 * time.Millisecond
	l := leaveStopped(t, false, false)
	s := l.serve(t, map[string]string{})
	s.stopped(t)
	if strings.Contains(s.out.String(), "a deployment is running") {
		t.Errorf("the stop waited: %s", s.out.String())
	}
}

// TestStopDuringLook: a stop ends a look that waits; the next start decides.
func TestStopDuringLook(t *testing.T) {
	l := leaveStopped(t, false, false)
	h := newLookHelper(t, waitSilent)
	s := l.serve(t, map[string]string{"MOORING_HELPER_SOCKET": h.sock})
	select {
	case <-h.waited:
	case <-time.After(15 * time.Second):
		t.Fatalf("no look: %s", s.out.String())
	}
	s.stopped(t)
	if l.status(t) != store.OperationRunning || len(l.notes(t)) != 0 {
		t.Errorf("operation %s, notes %+v", l.status(t), l.notes(t))
	}
}

// TestMarkInterruptedSparesOperations: a row whose deployment has an open
// operation is left to it.
func TestMarkInterruptedSparesOperations(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	row := func(id string) store.Deployment {
		return store.Deployment{ID: id, RevisionID: "r1", Status: store.DeploymentRunning, RenderedSHA256: "aa", Started: time.Now().UTC()}
	}
	running, asks := uuid.NewV7().String(), uuid.NewV7().String()
	for _, id := range []string{running, asks} {
		if err := st.DeploymentBegin(ctx, row(id), store.Operation{ID: id, Kind: store.OperationDeployment,
			Status: store.OperationRunning, Result: []byte(`{}`), CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := st.OperationUpdate(ctx, store.OperationUpdate{ID: asks, From: []string{store.OperationRunning},
		Status: store.OperationNeedsAttention, Result: []byte(`{}`)}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	plain, err := st.DeploymentCreate(ctx, row(""))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := deploy.MarkInterrupted(ctx, st, nil); err != nil || n != 1 {
		t.Errorf("marked %d, %v; want 1", n, err)
	}
	for id, want := range map[string]store.DeploymentStatus{running: store.DeploymentRunning, asks: store.DeploymentRunning,
		plain.ID: store.DeploymentInterrupted} {
		if got, err := st.DeploymentGet(ctx, id); err != nil || got.Status != want {
			t.Errorf("%s: %+v, %v", id, got.Status, err)
		}
	}
}
