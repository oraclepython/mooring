package helperproto

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const testName = ".mooring-test-0123456789abcdef.conf"

func TestTestOpRunsExec(t *testing.T) {
	f := newFakeEngine(t)
	f.exitCode = 1
	f.execOut = []byte("/config/x.conf line 3: semicolon expected.\n  secret \"c2VjcmV0\"\n")
	var logBuf bytes.Buffer
	s := newTestServer(f)
	s.Log = slog.New(slog.NewJSONHandler(&logBuf, nil))

	resp := s.Handle(context.Background(), Request{Op: "test", Name: testName})

	want := []string{"dhcpd", "-t", "-4", "-cf", "/config/" + testName}
	if !slices.Equal(f.execCmd, want) {
		t.Fatalf("exec cmd = %q, want %q", f.execCmd, want)
	}
	if resp.OK || resp.RC != 1 {
		t.Fatalf("resp = %+v, want ok=false rc=1", resp)
	}
	if strings.Contains(resp.Output, "c2VjcmV0") || !strings.Contains(resp.Output, "secret [REDACTED]") {
		t.Fatalf("output not masked: %q", resp.Output)
	}
	if !strings.Contains(resp.Output, "stdout line") || !strings.Contains(resp.Output, "semicolon expected") {
		t.Fatalf("output lost a stream: %q", resp.Output)
	}
	if strings.Contains(logBuf.String(), "semicolon") || strings.Contains(logBuf.String(), "c2VjcmV0") {
		t.Fatalf("log carries output: %s", logBuf.String())
	}
	if !strings.Contains(logBuf.String(), `"op":"test"`) || !strings.Contains(logBuf.String(), `"rc":1`) {
		t.Fatalf("log line lacks op/rc: %s", logBuf.String())
	}

	f.exitCode = 0
	if resp := s.Handle(context.Background(), Request{Op: "test", Name: testName}); !resp.OK || resp.RC != 0 {
		t.Fatalf("rc 0: resp = %+v, want ok", resp)
	}
}

func TestRejectsBadNames(t *testing.T) {
	for _, name := range []string{
		"../dhcpd.conf",
		".mooring-test-x.conf",
		testName + ";x",
		".mooring-test-0123456789abcdef.conf\n",
		".mooring-test-0123456789ABCDEF.conf",
		"/config/" + testName,
		"dhcpd.conf",
		"",
	} {
		f := newFakeEngine(t)
		resp := newTestServer(f).Handle(context.Background(), Request{Op: "test", Name: name})
		if resp.OK || resp.RC != RCNotRun {
			t.Errorf("name %q: resp = %+v, want refused", name, resp)
		}
		if c := f.callList(); len(c) != 0 {
			t.Errorf("name %q: engine called: %v", name, c)
		}
	}
}

func TestRejectsUnknownOp(t *testing.T) {
	for _, req := range []Request{
		{Op: "exec", Name: testName},
		{Op: "TEST", Name: testName},
		{Op: ""},
		{Op: "restart", Name: testName},
		{Op: "restart", TimeoutS: 5},
		{Op: "test", Name: testName, Since: "2026-11-29T10:00:00Z"},
		{Op: "wait-ready", Since: "2026-11-29T10:00:00Z", TimeoutS: 0},
		{Op: "wait-ready", Since: "2026-11-29T10:00:00Z", TimeoutS: 6}, // above the helper's 5 s
		{Op: "wait-ready", Since: "yesterday", TimeoutS: 1},
		{Op: "wait-ready", Since: "2026-11-29T10:00:00Z", TimeoutS: 1, Name: testName},
	} {
		f := newFakeEngine(t)
		resp := newTestServer(f).Handle(context.Background(), req)
		if resp.OK || resp.RC != RCNotRun {
			t.Errorf("%+v: resp = %+v, want refused", req, resp)
		}
		if c := f.callList(); len(c) != 0 {
			t.Errorf("%+v: engine called: %v", req, c)
		}
	}
}

func TestRestartReturnsTime(t *testing.T) {
	f := newFakeEngine(t)
	before := time.Now().UTC()
	resp := newTestServer(f).Handle(context.Background(), Request{Op: "restart"})
	if !resp.OK || resp.RC != 0 {
		t.Fatalf("resp = %+v", resp)
	}
	got, err := time.Parse(time.RFC3339Nano, resp.Time)
	if err != nil {
		t.Fatalf("time %q: %v", resp.Time, err)
	}
	if got.Before(before.Add(-time.Second)) || got.After(time.Now().Add(time.Second)) || got.Location() != time.UTC {
		t.Fatalf("time %v not now UTC", got)
	}
	if !slices.Contains(f.callList(), "POST /v1.43/containers/dhcp/restart") {
		t.Fatalf("calls = %v", f.callList())
	}
}

func TestWaitReadyMarker(t *testing.T) {
	f := newFakeEngine(t)
	f.logs = "Listening on LPF/eth0\nSending on LPF/eth0\nServer starting service.\n"
	since := time.Date(2026, 11, 29, 10, 0, 0, 500_000_000, time.UTC)
	resp := newTestServer(f).Handle(context.Background(), Request{Op: "wait-ready", Since: since.Format(time.RFC3339Nano), TimeoutS: 2})
	if !resp.OK {
		t.Fatalf("resp = %+v, want ok", resp)
	}
	if len(f.logsSince) == 0 || f.logsSince[0] != "1795946400.500000000" {
		t.Fatalf("logs since = %v", f.logsSince)
	}
}

func TestWaitReadyFailsOnRestartingOrCount(t *testing.T) {
	for name, states := range map[string][]fakeState{
		"is restarting":      {{Running: true}, {Running: true, Restarting: true}},
		"restart count grew": {{Running: true, RestartCount: 2}, {Running: true, RestartCount: 3}},
		"is not running":     {{Running: false}},
	} {
		f := newFakeEngine(t)
		f.states = states
		f.logs = "Server starting service.\nCan't open lease file\n" // marker alone is not enough
		if name != "is not running" {
			f.logs = "No subnet declaration for eth0\n"
		}
		start := time.Now()
		resp := newTestServer(f).Handle(context.Background(), Request{Op: "wait-ready", Since: time.Now().UTC().Format(time.RFC3339Nano), TimeoutS: 5})
		if resp.OK {
			t.Errorf("%s: resp = %+v, want not ok", name, resp)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s: took %v, want before the 5 s timeout", name, d)
		}
		if !strings.Contains(resp.Output, "container "+name) {
			t.Errorf("%s: output %q does not name the failure", name, resp.Output)
		}
	}
}

func TestWaitReadyCountFromRestart(t *testing.T) {
	// The restart op records RestartCount; a crash-loop restart between
	// restart and wait-ready is caught although the count is then stable.
	f := newFakeEngine(t)
	f.states = []fakeState{{Running: true, RestartCount: 1}, {Running: true, RestartCount: 2}}
	f.logs = "Server starting service.\n"
	s := newTestServer(f)
	r := s.Handle(context.Background(), Request{Op: "restart"})
	if !r.OK {
		t.Fatalf("restart = %+v", r)
	}
	resp := s.Handle(context.Background(), Request{Op: "wait-ready", Since: r.Time, TimeoutS: 2})
	if resp.OK || !strings.Contains(resp.Output, "restart count grew from 1 to 2") {
		t.Fatalf("resp = %+v, want not ok naming the count", resp)
	}
}

func TestWaitReadyTimeout(t *testing.T) {
	f := newFakeEngine(t)
	f.logs = "Listening on LPF/eth0\n"
	start := time.Now()
	resp := newTestServer(f).Handle(context.Background(), Request{Op: "wait-ready", Since: time.Now().UTC().Format(time.RFC3339Nano), TimeoutS: 1})
	d := time.Since(start)
	if resp.OK {
		t.Fatalf("resp = %+v, want not ok", resp)
	}
	if d < time.Second || d > 3*time.Second {
		t.Fatalf("took %v, want about 1 s", d)
	}
	if !strings.Contains(resp.Output, "timeout") {
		t.Fatalf("output %q does not name the timeout", resp.Output)
	}
}

func TestOneRequestPerConnection(t *testing.T) {
	f := newFakeEngine(t)
	sock := filepath.Join(t.TempDir(), "h.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	go newTestServer(f).Serve(l)
	t.Cleanup(func() { l.Close() })

	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	c.Write([]byte("{\"op\":\"restart\"}\n{\"op\":\"restart\"}\n"))
	sc := bufio.NewScanner(c)
	var lines []string
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if len(lines) != 1 {
		t.Fatalf("got %d response lines %q, want 1", len(lines), lines)
	}
	var r Response
	if err := json.Unmarshal([]byte(lines[0]), &r); err != nil || !r.OK {
		t.Fatalf("response %q: %v", lines[0], err)
	}
	n := 0
	for _, c := range f.callList() {
		if strings.HasSuffix(c, "/restart") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("restarts = %d, want 1", n)
	}

	// Through Call, and a malformed line is refused without touching Docker.
	if resp, err := Call(context.Background(), sock, Request{Op: "restart"}); err != nil || !resp.OK {
		t.Fatalf("Call: %+v %v", resp, err)
	}
	before := len(f.callList())
	c2, _ := net.Dial("unix", sock)
	defer c2.Close()
	c2.SetDeadline(time.Now().Add(5 * time.Second))
	c2.Write([]byte("{\"op\":\"restart\",\"target\":\"other\"}\n"))
	sc = bufio.NewScanner(c2)
	if !sc.Scan() || json.Unmarshal(sc.Bytes(), &r) != nil || r.OK || r.RC != RCNotRun {
		t.Fatalf("unknown field: %q", sc.Text())
	}
	if len(f.callList()) != before {
		t.Fatalf("unknown field reached the engine")
	}
}

func TestTestOpMasksBothStreams(t *testing.T) {
	f := newFakeEngine(t)
	f.exitCode = 1
	f.execStd = []byte("line 2: x\nSECRET\"b3V0\";\n")
	f.execOut = []byte("line 3: y\nsecret \"ZXJy\";\n")
	resp := newTestServer(f).Handle(context.Background(), Request{Op: "test", Name: testName})
	for _, v := range []string{"b3V0", "ZXJy"} {
		if strings.Contains(resp.Output, v) {
			t.Fatalf("output leaks %s: %q", v, resp.Output)
		}
	}
	if strings.Count(resp.Output, "secret [REDACTED]") != 2 {
		t.Fatalf("output = %q, want two masked secrets", resp.Output)
	}
}

func TestWaitReadySettleReinspect(t *testing.T) {
	// The marker is seen while running, then dhcpd dies within the settle
	// window: wait-ready must fail on the second inspect.
	f := newFakeEngine(t)
	f.states = []fakeState{{Running: true}, {Running: false}}
	f.logs = "Server starting service.\n"
	resp := newTestServer(f).Handle(context.Background(), Request{Op: "wait-ready", Since: time.Now().UTC().Format(time.RFC3339Nano), TimeoutS: 2})
	if resp.OK || !strings.Contains(resp.Output, "container is not running") {
		t.Fatalf("resp = %+v, want not running after settle", resp)
	}
	for name, after := range map[string]fakeState{
		"is restarting":      {Running: true, Restarting: true},
		"restart count grew": {Running: true, RestartCount: 1},
	} {
		f := newFakeEngine(t)
		f.states = []fakeState{{Running: true}, after}
		f.logs = "Server starting service.\n"
		resp := newTestServer(f).Handle(context.Background(), Request{Op: "wait-ready", Since: time.Now().UTC().Format(time.RFC3339Nano), TimeoutS: 2})
		if resp.OK || !strings.Contains(resp.Output, "container "+name) {
			t.Errorf("%s: resp = %+v", name, resp)
		}
	}
}

// holdLock takes the server's request lock until the returned func runs.
func holdLock(t *testing.T, s *Server) func() {
	t.Helper()
	if err := s.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s.release
}

func TestQueuedRequestTimesOut(t *testing.T) {
	f := newFakeEngine(t)
	s := newTestServer(f)
	s.Timeout = 100 * time.Millisecond
	release := holdLock(t, s)
	resp := s.Handle(context.Background(), Request{Op: "restart"})
	release()
	if resp.OK || resp.RC != RCNotRun || !strings.Contains(resp.Output, "timeout") {
		t.Fatalf("resp = %+v, want refused on timeout", resp)
	}
	if c := f.callList(); len(c) != 0 {
		t.Fatalf("engine called: %v", c)
	}
}

// serveTest serves s on a temp socket and returns its path.
func serveTest(t *testing.T, s *Server) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "h.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(l)
	t.Cleanup(func() { l.Close() })
	return sock
}

func TestQueuedRequestDisconnected(t *testing.T) {
	f := newFakeEngine(t)
	s := newTestServer(f)
	sock := serveTest(t, s)
	release := holdLock(t, s)
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	c.Write([]byte("{\"op\":\"restart\"}\n"))
	time.Sleep(100 * time.Millisecond) // queued behind the held lock
	c.Close()
	time.Sleep(100 * time.Millisecond)
	release()
	time.Sleep(200 * time.Millisecond)
	if c := f.callList(); len(c) != 0 {
		t.Fatalf("abandoned request reached the engine: %v", c)
	}
}

func TestConnectionLimit(t *testing.T) {
	f := newFakeEngine(t)
	s := newTestServer(f)
	sock := serveTest(t, s)
	release := holdLock(t, s)
	defer release()
	for range maxConns {
		c, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.Write([]byte("{\"op\":\"restart\"}\n"))
	}
	time.Sleep(100 * time.Millisecond)
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	sc := bufio.NewScanner(c)
	var r Response
	if !sc.Scan() || json.Unmarshal(sc.Bytes(), &r) != nil || r.OK || r.RC != RCNotRun || !strings.Contains(r.Output, "busy") {
		t.Fatalf("connection over the limit: %q", sc.Text())
	}
}

func TestPeerAllowed(t *testing.T) {
	for _, tc := range []struct {
		uid, gid uint32
		want     bool
	}{
		{1000, 1000, true}, // the API: the socket's group
		{1001, 1000, true}, // another user in the group
		{2000, 2000, true}, // the helper's own UID
		{0, 0, false},      // root is not the API
		{1001, 1001, false},
	} {
		if got := peerAllowed(tc.uid, tc.gid, 2000, 1000); got != tc.want {
			t.Errorf("peerAllowed(uid %d, gid %d) = %v, want %v", tc.uid, tc.gid, got, tc.want)
		}
	}
}

func TestPeerCredChecked(t *testing.T) {
	// The test process is its own peer: accepted as configured...
	f := newFakeEngine(t)
	if resp, err := Call(context.Background(), serveTest(t, newTestServer(f)), Request{Op: "restart"}); err != nil || !resp.OK {
		t.Fatalf("own peer: %+v %v", resp, err)
	}
	// ...and refused, without Docker, when neither its UID nor GID match.
	f = newFakeEngine(t)
	s := newTestServer(f)
	s.PeerUID, s.PeerGID = s.PeerUID+1, s.PeerGID+1
	resp, err := Call(context.Background(), serveTest(t, s), Request{Op: "restart"})
	if err != nil || resp.OK || resp.RC != RCNotRun || !strings.Contains(resp.Output, "peer") {
		t.Fatalf("foreign peer: %+v %v", resp, err)
	}
	if c := f.callList(); len(c) != 0 {
		t.Fatalf("engine called: %v", c)
	}
}

func TestRestartStopTimeout(t *testing.T) {
	f := newFakeEngine(t)
	s := newTestServer(f)
	s.Handle(context.Background(), Request{Op: "restart"})
	s.StopS = 15
	s.Handle(context.Background(), Request{Op: "restart"})
	if !slices.Equal(f.restartQ, []string{"", "t=15"}) {
		t.Fatalf("restart queries = %q, want [\"\" \"t=15\"]", f.restartQ)
	}
}

// syncBuf is a goroutine-safe log sink.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestRestartSurvivesPeerGone(t *testing.T) {
	f := newFakeEngine(t)
	f.restartDelay = 300 * time.Millisecond
	s := newTestServer(f)
	var logs syncBuf
	s.Log = slog.New(slog.NewJSONHandler(&logs, nil))
	c, err := net.Dial("unix", serveTest(t, s))
	if err != nil {
		t.Fatal(err)
	}
	c.Write([]byte("{\"op\":\"restart\"}\n"))
	time.Sleep(100 * time.Millisecond) // the restart is running
	c.(*net.UnixConn).CloseWrite()
	time.Sleep(50 * time.Millisecond)
	c.Close()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(logs.String(), "answer not delivered") {
		time.Sleep(20 * time.Millisecond)
	}
	f.mu.Lock()
	done := f.restartDone
	f.mu.Unlock()
	if done != 1 {
		t.Fatalf("restart completed %d times, want 1: a running restart was cancelled", done)
	}
	if !strings.Contains(logs.String(), "answer not delivered") {
		t.Fatalf("write failure not logged: %s", logs.String())
	}
}

func TestServeDrainsRunningRequest(t *testing.T) {
	f := newFakeEngine(t)
	f.restartDelay = 300 * time.Millisecond
	s := newTestServer(f)
	l, err := net.Listen("unix", filepath.Join(t.TempDir(), "h.sock"))
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- s.Serve(l) }()
	go Call(context.Background(), l.Addr().String(), Request{Op: "restart"})
	time.Sleep(100 * time.Millisecond) // the restart is running
	l.Close()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	done := f.restartDone
	f.mu.Unlock()
	if done != 1 {
		t.Fatalf("Serve returned before the running restart finished (done = %d)", done)
	}
}

// TestServeRefusesQueuedAfterClose: a request still queued when the
// listener closes is refused "helper stopping" once it gets the lock, and
// never reaches the engine.
func TestServeRefusesQueuedAfterClose(t *testing.T) {
	f := newFakeEngine(t)
	s := newTestServer(f)
	l, err := net.Listen("unix", filepath.Join(t.TempDir(), "h.sock"))
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- s.Serve(l) }()
	release := holdLock(t, s)
	answer := make(chan Response, 1)
	go func() {
		resp, _ := Call(context.Background(), l.Addr().String(), Request{Op: "restart"})
		answer <- resp
	}()
	time.Sleep(100 * time.Millisecond) // queued behind the held lock
	l.Close()
	time.Sleep(50 * time.Millisecond)
	release()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	resp := <-answer
	if resp.OK || resp.RC != RCNotRun || !strings.Contains(resp.Output, "helper stopping") {
		t.Fatalf("resp = %+v, want refused: helper stopping", resp)
	}
	if c := f.callList(); len(c) != 0 {
		t.Fatalf("queued request reached the engine after close: %v", c)
	}
}

const statusStart = "2026-12-04T10:00:00.5Z"

func TestStatusRunning(t *testing.T) {
	f := newFakeEngine(t)
	f.states = []fakeState{{Running: true, StartedAt: statusStart}}
	f.logs = "2026-12-04T10:00:01Z noise\n2026-12-04T10:00:02Z Server starting service.\n"
	resp := newTestServer(f).Handle(context.Background(), Request{Op: OpStatus})
	if !resp.OK || resp.RC != 0 || resp.Status == nil {
		t.Fatalf("resp = %+v", resp)
	}
	if st := *resp.Status; !st.Running || !st.Ready || st.StartedAt != "2026-12-04T10:00:00.5Z" {
		t.Fatalf("status = %+v", st)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.logsSince) != 1 || !strings.HasPrefix(f.logsSince[0], "1796378400.5") {
		t.Fatalf("logs since = %v, want StartedAt", f.logsSince)
	}
}

func TestStatusNotReady(t *testing.T) {
	f := newFakeEngine(t)
	f.states = []fakeState{{Running: true, StartedAt: statusStart}}
	f.logs = "2026-12-04T10:00:01Z noise\n"
	resp := newTestServer(f).Handle(context.Background(), Request{Op: OpStatus})
	if !resp.OK || resp.Status == nil || !resp.Status.Running || resp.Status.Ready {
		t.Fatalf("resp = %+v", resp)
	}
}

// statusAt answers one status with the clock at startedAt + age.
func statusAt(f *fakeEngine, age time.Duration) *Response {
	s := newTestServer(f)
	start, _ := time.Parse(time.RFC3339Nano, statusStart)
	s.Now = func() time.Time { return start.Add(age) }
	r := s.Handle(context.Background(), Request{Op: OpStatus})
	return &r
}

func TestStatusReadyWithoutMarkerAfterWindow(t *testing.T) {
	f := newFakeEngine(t)
	f.states = []fakeState{{Running: true, StartedAt: statusStart}}
	f.logs = "2026-12-04T10:00:01Z noise\n" // the marker was rotated out
	if r := statusAt(f, 2*time.Minute); !r.OK || r.Status == nil || !r.Status.Running || !r.Status.Ready {
		t.Fatalf("resp = %+v", r)
	}
	// a failing log read: the engine's log endpoint hangs until the request
	// context ends
	f.logHang = true
	s := newTestServer(f)
	start, _ := time.Parse(time.RFC3339Nano, statusStart)
	s.Now = func() time.Time { return start.Add(2 * time.Minute) }
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if r := s.Handle(ctx, Request{Op: OpStatus}); !r.OK || r.Status == nil || !r.Status.Ready {
		t.Fatalf("log read failed: %+v", r)
	}
}

func TestStatusNotReadyWithinWindow(t *testing.T) {
	f := newFakeEngine(t)
	f.states = []fakeState{{Running: true, StartedAt: statusStart}}
	f.logs = "2026-12-04T10:00:01Z noise\n"
	if r := statusAt(f, 10*time.Second); !r.OK || r.Status == nil || !r.Status.Running || r.Status.Ready {
		t.Fatalf("resp = %+v", r)
	}
}

func TestStatusStopped(t *testing.T) {
	f := newFakeEngine(t)
	f.states = []fakeState{{Running: false, StartedAt: "0001-01-01T00:00:00Z"}}
	resp := newTestServer(f).Handle(context.Background(), Request{Op: OpStatus})
	if !resp.OK || resp.RC != 0 || resp.Status == nil || resp.Status.Running || resp.Status.Ready || resp.Status.StartedAt != "" {
		t.Fatalf("resp = %+v", resp)
	}
	for _, c := range f.callList() {
		if strings.Contains(c, "/logs") {
			t.Fatalf("logs read for a stopped target: %v", f.callList())
		}
	}
}

func TestStatusDockerError(t *testing.T) {
	f := newFakeEngine(t)
	s := newTestServer(f)
	s.Docker = NewDocker(filepath.Join(t.TempDir(), "none.sock"))
	resp := s.Handle(context.Background(), Request{Op: OpStatus})
	if resp.OK || resp.RC != RCNotRun || resp.Output == "" || resp.Status != nil {
		t.Fatalf("resp = %+v", resp)
	}
}

func TestStatusArgsRefused(t *testing.T) {
	for _, req := range []Request{
		{Op: OpStatus, Name: testName},
		{Op: OpStatus, Since: "2026-12-04T10:00:00Z"},
		{Op: OpStatus, TimeoutS: 1},
	} {
		f := newFakeEngine(t)
		resp := newTestServer(f).Handle(context.Background(), req)
		if resp.OK || resp.RC != RCNotRun || !strings.Contains(resp.Output, "status takes no arguments") {
			t.Errorf("%+v: resp = %+v", req, resp)
		}
		if c := f.callList(); len(c) != 0 {
			t.Errorf("%+v: engine called: %v", req, c)
		}
	}
}

func TestStatusDuringRestart(t *testing.T) {
	f := newFakeEngine(t)
	f.restartDelay = 2 * time.Second
	f.states = []fakeState{{Running: true, StartedAt: statusStart}}
	s := newTestServer(f)
	done := make(chan Response)
	go func() { done <- s.Handle(context.Background(), Request{Op: OpRestart}) }()
	deadline := time.Now().Add(time.Second)
	for len(f.callList()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	t0 := time.Now()
	resp := s.Handle(context.Background(), Request{Op: OpStatus})
	if d := time.Since(t0); d > time.Second || !resp.OK || resp.Status == nil || !resp.Status.Running {
		t.Fatalf("status took %s, resp = %+v", d, resp)
	}
	<-done
}

func TestStatusSocketOnlyStatus(t *testing.T) {
	f := newFakeEngine(t)
	f.states = []fakeState{{Running: true, StartedAt: statusStart}}
	s := newTestServer(f)
	sock := filepath.Join(t.TempDir(), "s.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	go s.ServeStatus(l)
	t.Cleanup(func() { l.Close() })
	ask := func(line string) Response {
		c, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.Write([]byte(line + "\n"))
		var r Response
		if err := json.NewDecoder(c).Decode(&r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := ask(`{"op":"status"}`); !r.OK || r.Status == nil || !r.Status.Running {
		t.Fatalf("status = %+v", r)
	}
	before := len(f.callList())
	for _, line := range []string{
		`{"op":"test","name":"` + testName + `"}`,
		`{"op":"restart"}`,
		`{"op":"wait-ready","since":"2026-12-04T10:00:00Z","timeout_s":1}`,
		`{"op":"ddns-log"}`,
		`{"op":"bogus"}`,
	} {
		r := ask(line)
		if r.OK || r.RC != RCNotRun || !strings.Contains(r.Output, "this socket serves only status") {
			t.Errorf("%s: %+v", line, r)
		}
	}
	if n := len(f.callList()); n != before {
		t.Fatalf("Docker called by refused ops: %v", f.callList()[before:])
	}
}

// A health probe connects and closes at once: neither socket logs or answers.
func TestConnectAndCloseIsSilent(t *testing.T) {
	f := newFakeEngine(t)
	s := newTestServer(f)
	var logs bytes.Buffer
	var mu sync.Mutex
	s.Log = slog.New(slog.NewTextHandler(&lockedWriter{&mu, &logs}, nil))
	for name, serve := range map[string]func(net.Listener) error{"main": s.Serve, "status": s.ServeStatus} {
		l, err := net.Listen("unix", filepath.Join(t.TempDir(), name+".sock"))
		if err != nil {
			t.Fatal(err)
		}
		go serve(l)
		t.Cleanup(func() { l.Close() })
		c, err := net.Dial("unix", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
	}
	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if logs.Len() != 0 {
		t.Fatalf("connect-and-close logged: %s", logs.String())
	}
}

type lockedWriter struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}
