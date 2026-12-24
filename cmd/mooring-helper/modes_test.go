package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/helperproto"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestUsageExitsTwo(t *testing.T) {
	for _, args := range [][]string{nil, {"bogus"}, {"serve", "x"}, {"version", "x"}, {"run", "x"}, {"events", "--bad"}, {"events", "extra"}, {"healthcheck", "x"}} {
		err := run(context.Background(), args, envOf(nil), io.Discard)
		var buf bytes.Buffer
		if code := exitCode(err, &buf); code != 2 || !strings.HasPrefix(buf.String(), "usage: mooring-helper") {
			t.Fatalf("%v: code %d, stderr %q, err %v", args, code, buf.String(), err)
		}
	}
	var buf bytes.Buffer
	if code := exitCode(errors.New("boom"), &buf); code != 1 || !strings.Contains(buf.String(), "boom") {
		t.Fatalf("failure: code %d %q", code, buf.String())
	}
	if exitCode(nil, &buf) != 0 {
		t.Fatal("nil is not 0")
	}
}

func TestModesDispatch(t *testing.T) {
	// Modes that load the config refuse an empty environment with a plain
	// failure (exit 1), proving they were reached and are not usage errors.
	for _, m := range []string{"serve", "publish-events", "healthcheck"} {
		err := run(context.Background(), []string{m}, envOf(nil), io.Discard)
		if err == nil || errors.Is(err, errUsage) || !strings.Contains(err.Error(), "MOORING_TARGET") {
			t.Fatalf("%s: %v", m, err)
		}
	}
	err := run(context.Background(), []string{"events"}, envOf(nil), io.Discard)
	if err == nil || errors.Is(err, errUsage) {
		t.Fatalf("events: %v", err)
	}
}

func TestEventsConfig(t *testing.T) {
	base := map[string]string{"MOORING_TARGET": "isc-dhcpd"}
	with := func(kv ...string) func(string) string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return envOf(m)
	}
	c, err := loadConfig(with())
	if err != nil || c.eventsSocket != "/run/mooring/events.sock" || c.stateDir != "/var/lib/mooring-helper" {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	c, err = loadConfig(with("MOORING_HELPER_EVENTS_SOCKET", "/x/e.sock", "MOORING_HELPER_STATE_DIR", "/x/state"))
	if err != nil || c.eventsSocket != "/x/e.sock" || c.stateDir != "/x/state" {
		t.Fatalf("set: %+v %v", c, err)
	}
	for _, kv := range [][]string{
		{"MOORING_HELPER_EVENTS_SOCKET", "rel.sock"},
		{"MOORING_HELPER_EVENTS_SOCKET", "/run/mooring/helper.sock"},
		{"MOORING_HELPER_EVENTS_SOCKET", "/run/mooring-status/status.sock"},
		{"MOORING_HELPER_STATE_DIR", "state"},
		{"MOORING_HELPER_STATE_DIR", "/a/../b"},
		{"MOORING_HELPER_STATE_DIR", "/a/b/"},
	} {
		if _, err := loadConfig(with(kv...)); err == nil {
			t.Fatalf("%v accepted", kv)
		}
	}
}

// Supervisor.

type fakeProc struct {
	name   string
	exit   chan error
	sigs   chan os.Signal
	onWait func()
	obey   bool // exit when signalled
}

func (p *fakeProc) Wait() error {
	err := <-p.exit
	if p.onWait != nil {
		p.onWait()
	}
	return err
}

func (p *fakeProc) Signal(s os.Signal) error {
	p.sigs <- s
	if p.obey {
		p.exit <- nil
	}
	return nil
}

type rig struct {
	mu     sync.Mutex
	clock  time.Time
	sleeps []time.Duration
	procs  map[string][]*fakeProc
	// script decides how a started child behaves: quick exit (true) after
	// running for the returned duration, or blocks until signalled.
	script func(name string, n int) (quick bool, ran time.Duration, obey bool)
	logs   bytes.Buffer
	sup    *supervisor
}

func newRig(script func(string, int) (bool, time.Duration, bool)) *rig {
	r := &rig{clock: time.Unix(1000, 0), procs: map[string][]*fakeProc{}, script: script}
	r.sup = &supervisor{
		now: func() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.clock },
		sleep: func(ctx context.Context, d time.Duration) {
			r.mu.Lock()
			r.sleeps = append(r.sleeps, d)
			r.mu.Unlock()
		},
		log: slog.New(slog.NewJSONHandler(&lockedBuf{&r.mu, &r.logs}, nil)),
		start: func(name string) (proc, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			n := len(r.procs[name])
			quick, ran, obey := script(name, n)
			p := &fakeProc{name: name, exit: make(chan error, 1), sigs: make(chan os.Signal, 4), obey: obey}
			if quick {
				p.onWait = func() { r.mu.Lock(); r.clock = r.clock.Add(ran); r.mu.Unlock() }
				p.exit <- errors.New("exit status 1")
			}
			r.procs[name] = append(r.procs[name], p)
			return p, nil
		},
	}
	return r
}

type lockedBuf struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (w *lockedBuf) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func (r *rig) count(name string) int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.procs[name]) }

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout: %s", what)
}

func TestSuperviseBackoffDoublesCapsAndResets(t *testing.T) {
	// "a" exits at once 9 times (0..8), then runs 6 minutes and exits (9),
	// then exits at once (10), then blocks (11+).
	r := newRig(func(name string, n int) (bool, time.Duration, bool) {
		switch {
		case n <= 8:
			return true, 0, true
		case n == 9:
			return true, 6 * time.Minute, true
		case n == 10:
			return true, 0, true
		}
		return false, 0, true
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.sup.run(ctx, "a"); close(done) }()
	waitFor(t, "12 starts", func() bool { return r.count("a") >= 12 })
	cancel()
	<-done
	s := time.Second
	want := []time.Duration{1 * s, 2 * s, 4 * s, 8 * s, 16 * s, 32 * s, 60 * s, 60 * s, 60 * s, 1 * s, 2 * s}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.sleeps) != len(want) {
		t.Fatalf("sleeps %v", r.sleeps)
	}
	for i := range want {
		if r.sleeps[i] != want[i] {
			t.Fatalf("sleeps %v, want %v", r.sleeps, want)
		}
	}
	if !strings.Contains(r.logs.String(), `"child":"a"`) || !strings.Contains(r.logs.String(), `"exit_code":-1`) {
		t.Fatalf("log: %s", r.logs.String())
	}
}

func TestSuperviseTermForwardedAndWaits(t *testing.T) {
	r := newRig(func(name string, n int) (bool, time.Duration, bool) { return false, 0, name == "a" })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.sup.run(ctx, "a", "b"); close(done) }()
	waitFor(t, "both started", func() bool { return r.count("a") == 1 && r.count("b") == 1 })
	cancel()
	for _, n := range []string{"a", "b"} {
		select {
		case s := <-r.procs[n][0].sigs:
			if s != syscall.SIGTERM {
				t.Fatalf("%s got %v", n, s)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s not signalled", n)
		}
	}
	// "b" does not stop: run keeps waiting.
	select {
	case <-done:
		t.Fatal("run returned while a child still runs")
	case <-time.After(200 * time.Millisecond):
	}
	r.procs["b"][0].exit <- nil
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("run did not return after both exited")
	}
	if r.count("a") != 1 || r.count("b") != 1 {
		t.Fatal("a child was restarted while stopping")
	}
}

// Health, events, publisher.

func listenT(t *testing.T, path string) net.Listener {
	t.Helper()
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	return l
}

func serveEvents(t *testing.T, sock string, health func() dhcpevent.Health) {
	t.Helper()
	sp, err := dhcpevent.OpenSpool(filepath.Join(t.TempDir(), "spool"), dhcpevent.SpoolOptions{KeepAge: time.Hour, KeepMax: 10, SegmentMax: 10})
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		(&dhcpevent.Server{Spool: sp, PeerUID: os.Getuid(), PeerGID: os.Getgid(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Health: health}).Serve(l)
	}()
	t.Cleanup(func() { l.Close(); <-done; sp.Close() })
}

func TestHealthcheck(t *testing.T) {
	dir := t.TempDir()
	st, ev := filepath.Join(dir, "st.sock"), filepath.Join(dir, "ev.sock")
	env := envOf(map[string]string{"MOORING_TARGET": "x", "MOORING_HELPER_STATUS_SOCKET": st, "MOORING_HELPER_EVENTS_SOCKET": ev})
	if err := healthcheck(context.Background(), env); err == nil {
		t.Fatal("no sockets: healthy")
	}
	listenT(t, st)
	if err := healthcheck(context.Background(), env); err == nil {
		t.Fatal("events socket missing: healthy")
	}
	serveEvents(t, ev, nil)
	if err := healthcheck(context.Background(), env); err != nil {
		t.Fatalf("both up: %v", err)
	}

	// An events socket that accepts but never answers is unhealthy.
	dir2 := t.TempDir()
	st2, ev2 := filepath.Join(dir2, "st.sock"), filepath.Join(dir2, "ev.sock")
	env2 := envOf(map[string]string{"MOORING_TARGET": "x", "MOORING_HELPER_STATUS_SOCKET": st2, "MOORING_HELPER_EVENTS_SOCKET": ev2})
	listenT(t, st2)
	listenT(t, ev2)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := healthcheck(ctx, env2); err == nil {
		t.Fatal("silent events socket: healthy")
	}

	// A stuck follower is unhealthy.
	dir3 := t.TempDir()
	st3, ev3 := filepath.Join(dir3, "st.sock"), filepath.Join(dir3, "ev.sock")
	env3 := envOf(map[string]string{"MOORING_TARGET": "x", "MOORING_HELPER_STATUS_SOCKET": st3, "MOORING_HELPER_EVENTS_SOCKET": ev3})
	listenT(t, st3)
	serveEvents(t, ev3, func() dhcpevent.Health {
		return dhcpevent.Health{Stuck: true, Problem: "docker inspect of x failing"}
	})
	err := healthcheck(context.Background(), env3)
	if err == nil || err.Error() != "unhealthy: docker inspect of x failing" {
		t.Fatalf("stuck: %v", err)
	}
	if code := exitCode(err, io.Discard); code != 1 {
		t.Fatalf("exit %d", code)
	}
}

func corruptEnv(t *testing.T) (env func(string) string, state, sock string) {
	t.Helper()
	dir := t.TempDir()
	state = filepath.Join(dir, "state")
	sock = filepath.Join(dir, "ev.sock")
	env = envOf(map[string]string{
		"MOORING_TARGET": "x", "MOORING_HELPER_EVENTS_SOCKET": sock,
		"MOORING_HELPER_STATUS_SOCKET": filepath.Join(dir, "st.sock"),
		"MOORING_HELPER_SOCKET":        filepath.Join(dir, "h.sock"),
		"MOORING_HELPER_STATE_DIR":     state,
	})
	return
}

func TestPublishEventsCorruptSpool(t *testing.T) {
	old := newDocker
	newDocker = func(string) dhcpevent.DockerAPI { return noDocker{} }
	t.Cleanup(func() { newDocker = old })
	oldIdle := eventsIdle
	eventsIdle = 300 * time.Millisecond
	t.Cleanup(func() { eventsIdle = oldIdle })

	for round := 0; round < 2; round++ {
		env, state, sock := corruptEnv(t)
		if err := os.MkdirAll(filepath.Join(state, "spool"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(state, "spool", "last-seq"), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if round == 1 { // an older quarantine copy is replaced
			if err := os.MkdirAll(filepath.Join(state, "spool.corrupt"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(state, "spool.corrupt", "old"), []byte("o"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		var logs bytes.Buffer
		var mu sync.Mutex
		go func() { done <- publishEvents(ctx, env, &lockedBuf{&mu, &logs}) }()
		waitFor(t, "socket", func() bool { _, err := os.Stat(sock); return err == nil })
		var out, serr bytes.Buffer
		if err := eventsCmd(context.Background(), []string{"--after", "0"}, env, &out, &serr); err != nil {
			t.Fatalf("events: %v", err)
		}
		if !strings.Contains(out.String(), `"spool-corrupt"`) || !strings.Contains(out.String(), `"seq":1`) {
			t.Fatalf("events output: %q", out.String())
		}
		if b, err := os.ReadFile(filepath.Join(state, "spool.corrupt", "last-seq")); err != nil || string(b) != "x\n" {
			t.Fatalf("quarantined last-seq %q, %v", b, err)
		}
		if _, err := os.Stat(filepath.Join(state, "spool.corrupt", "old")); err == nil {
			t.Fatal("old quarantine copy kept")
		}
		if _, err := os.Stat(filepath.Join(state, "spool", "epoch")); err != nil {
			t.Fatalf("no epoch in the new spool: %v", err)
		}
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("publish-events: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("publish-events did not stop")
		}
		mu.Lock()
		if !strings.Contains(logs.String(), "spool damaged") {
			t.Fatalf("no damage log: %s", logs.String())
		}
		mu.Unlock()
	}
}

func TestPublishEventsIOErrorNotQuarantined(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores directory modes")
	}
	env, state, _ := corruptEnv(t)
	spool := filepath.Join(state, "spool")
	if err := os.MkdirAll(spool, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(spool, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(spool, 0o700) })
	done := make(chan error, 1)
	go func() { done <- publishEvents(context.Background(), env, io.Discard) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("publish-events succeeded on an unreadable spool")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("publish-events did not return")
	}
	if _, err := os.Stat(filepath.Join(state, "spool.corrupt")); err == nil {
		t.Fatal("I/O error quarantined the spool")
	}
}

type noDocker struct{}

func (noDocker) Inspect(context.Context, string) (helperproto.State, error) {
	return helperproto.State{}, errors.New("no docker in test")
}
func (noDocker) FollowLogs(context.Context, string, time.Time, func(string) bool) error {
	return errors.New("no docker in test")
}
func (noDocker) LogLines(context.Context, string, time.Time, func(string) bool) error {
	return errors.New("no docker in test")
}
func (noDocker) Events(context.Context, string, time.Time, func(helperproto.DockerEvent) bool) error {
	return errors.New("no docker in test")
}

func TestPublishEventsAndEventsCmd(t *testing.T) {
	old := newDocker
	newDocker = func(string) dhcpevent.DockerAPI { return noDocker{} }
	t.Cleanup(func() { newDocker = old })
	oldIdle := eventsIdle
	eventsIdle = 300 * time.Millisecond
	t.Cleanup(func() { eventsIdle = oldIdle })

	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	sp, err := dhcpevent.OpenSpool(filepath.Join(state, "spool"), dhcpevent.SpoolOptions{KeepAge: time.Hour, KeepMax: 10, SegmentMax: 10})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := sp.Append(dhcpevent.Event{ID: "pre-1", Type: dhcpevent.Started, Time: time.Now().UTC(), Source: dhcpevent.SourceDocker}); err != nil {
		t.Fatal(err)
	}
	sp.Close()

	sock := filepath.Join(dir, "ev.sock")
	env := envOf(map[string]string{
		"MOORING_TARGET": "x", "MOORING_HELPER_EVENTS_SOCKET": sock,
		"MOORING_HELPER_STATUS_SOCKET": filepath.Join(dir, "st.sock"),
		"MOORING_HELPER_SOCKET":        filepath.Join(dir, "h.sock"),
		"MOORING_HELPER_STATE_DIR":     state,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	var logs bytes.Buffer
	var mu sync.Mutex
	go func() { done <- publishEvents(ctx, env, &lockedBuf{&mu, &logs}) }()
	waitFor(t, "socket", func() bool { _, err := os.Stat(sock); return err == nil })

	var out, serr bytes.Buffer
	if err := eventsCmd(context.Background(), []string{"--after", "0"}, env, &out, &serr); err != nil {
		t.Fatalf("events: %v", err)
	}
	if want := "events: stopped after 300ms idle, 1 printed, last seq 1 (use --follow to keep reading)\n"; serr.String() != want {
		t.Fatalf("summary %q, want %q", serr.String(), want)
	}
	serr.Reset()
	if err := eventsCmd(context.Background(), []string{"--after", "1"}, env, io.Discard, &serr); err != nil {
		t.Fatalf("events: %v", err)
	}
	if want := "events: stopped after 300ms idle, 0 printed, last seq none (use --follow to keep reading)\n"; serr.String() != want {
		t.Fatalf("summary %q, want %q", serr.String(), want)
	}
	if !strings.Contains(out.String(), `"id":"pre-1"`) || !strings.Contains(out.String(), `"seq":1`) {
		t.Fatalf("events output: %q", out.String())
	}
	if err := healthcheck(context.Background(), env); err == nil {
		t.Fatal("status socket missing, healthcheck passed")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("publish-events: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("publish-events did not stop")
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(logs.String(), "publisher starting") {
		t.Fatalf("no start log: %s", logs.String())
	}
}

func TestEventsFollowStopsOnCancel(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "ev.sock")
	l := listenT(t, sock) // accepts and closes: Subscribe errors out
	_ = l
	env := envOf(map[string]string{"MOORING_TARGET": "x", "MOORING_HELPER_EVENTS_SOCKET": sock})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := eventsCmd(ctx, []string{"--follow"}, env, io.Discard, io.Discard); err != nil {
		t.Fatalf("cancelled follow: %v", err)
	}
}

func TestSupervisorLogsSignalExitAndShutdownExit(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Skip("no sleep binary")
	}
	cmd.Process.Kill()
	werr := cmd.Wait()
	r := newRig(func(string, int) (bool, time.Duration, bool) { return false, 0, true })
	r.sup.start = func(name string) (proc, error) {
		p := &fakeProc{exit: make(chan error, 1), sigs: make(chan os.Signal, 4)}
		p.exit <- werr
		return p, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.sup.run(ctx, "a"); close(done) }()
	waitFor(t, "exit logged", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return strings.Contains(r.logs.String(), `"signal":"killed"`)
	})
	cancel()
	<-done
}

func TestSupervisorLogsExitDuringShutdown(t *testing.T) {
	r := newRig(func(string, int) (bool, time.Duration, bool) { return false, 0, true })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.sup.run(ctx, "a"); close(done) }()
	waitFor(t, "started", func() bool { return r.count("a") == 1 })
	cancel()
	<-done
	r.mu.Lock()
	defer r.mu.Unlock()
	if !strings.Contains(r.logs.String(), `"child exited"`) || !strings.Contains(r.logs.String(), `"child":"a"`) {
		t.Fatalf("shutdown exit not logged: %s", r.logs.String())
	}
}

// wantCorruptGap fails unless the spool holds exactly one event, a spool-corrupt gap.
func wantCorruptGap(t *testing.T, sp *dhcpevent.Spool) {
	t.Helper()
	var got []string
	if err := sp.After(0, func(e dhcpevent.Event) bool {
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, string(b))
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if sp.Last() != 1 || len(got) != 1 || !strings.Contains(got[0], `"type":"gap"`) || !strings.Contains(got[0], `"reason":"spool-corrupt"`) {
		t.Fatalf("last %d, events %q", sp.Last(), got)
	}
}

func TestOpenSpoolResumesQuarantine(t *testing.T) {
	state := t.TempDir()
	if err := os.MkdirAll(filepath.Join(state, "spool.corrupt"), 0o700); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	for i := 0; i < 2; i++ { // the second open adds no second gap
		sp, err := openSpool(state, log)
		if err != nil {
			t.Fatal(err)
		}
		wantCorruptGap(t, sp)
		sp.Close()
	}
	if n := strings.Count(buf.String(), "new spool beside spool.corrupt; recording the spool-corrupt gap"); n != 1 {
		t.Fatalf("%d resume warnings: %s", n, buf.String())
	}
}

func TestOpenSpoolNoQuarantineNoGap(t *testing.T) {
	sp, err := openSpool(t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer sp.Close()
	if sp.Last() != 0 {
		t.Fatalf("last %d, want 0", sp.Last())
	}
}

func TestPublishEventsDamagedWhileStreaming(t *testing.T) {
	old := newDocker
	newDocker = func(string) dhcpevent.DockerAPI { return noDocker{} }
	t.Cleanup(func() { newDocker = old })
	oldIdle := eventsIdle
	eventsIdle = 300 * time.Millisecond
	t.Cleanup(func() { eventsIdle = oldIdle })

	env, state, sock := corruptEnv(t)
	dir := filepath.Join(state, "spool")
	sp, err := dhcpevent.OpenSpool(dir, dhcpevent.SpoolOptions{KeepAge: time.Hour, KeepMax: 10, SegmentMax: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"pre-1", "pre-2", "pre-3"} {
		if _, _, err := sp.Append(dhcpevent.Event{ID: id, Type: dhcpevent.Started, Time: time.Now().UTC(), Source: dhcpevent.SourceDocker}); err != nil {
			t.Fatal(err)
		}
	}
	epoch := sp.Epoch()
	sp.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	var logs bytes.Buffer
	var mu sync.Mutex
	go func() { done <- publishEvents(ctx, env, &lockedBuf{&mu, &logs}) }()
	waitFor(t, "socket", func() bool { _, err := os.Stat(sock); return err == nil })

	// Damage the last line in place: a reopen alone would cut it as a torn tail.
	segs, err := filepath.Glob(filepath.Join(dir, "seg-*.jsonl"))
	if err != nil || len(segs) != 1 {
		t.Fatalf("segments %v, %v", segs, err)
	}
	b, err := os.ReadFile(segs[0])
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.SplitAfter(b, []byte("\n"))
	if len(lines) != 4 { // three lines and the empty rest
		t.Fatalf("segment: %q", b)
	}
	copy(lines[2], bytes.Repeat([]byte("x"), len(lines[2])-1))
	damaged := bytes.Join(lines, nil)
	if err := os.WriteFile(segs[0], damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, serr bytes.Buffer
	_ = eventsCmd(context.Background(), []string{"--after", "0"}, env, &out, &serr)

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "spool damaged while streaming") {
			t.Fatalf("publish-events: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("publish-events did not return")
	}
	mu.Lock()
	text := logs.String()
	mu.Unlock()
	if !strings.Contains(text, "spool damaged while streaming") {
		t.Fatalf("no damage log: %s", text)
	}
	got, err := os.ReadFile(filepath.Join(state, "spool.corrupt", filepath.Base(segs[0])))
	if err != nil || !bytes.Equal(got, damaged) {
		t.Fatalf("quarantined segment %q, %v", got, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("spool still there: %v", err)
	}
	sp, err = openSpool(state, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer sp.Close()
	wantCorruptGap(t, sp)
	if sp.Epoch() == epoch {
		t.Fatalf("epoch unchanged: %s", epoch)
	}
}

// The start log names the period the follower was given.
func TestPublishEventsQuietCheck(t *testing.T) {
	old := newDocker
	newDocker = func(string) dhcpevent.DockerAPI { return noDocker{} }
	t.Cleanup(func() { newDocker = old })

	for _, tc := range []struct{ on, secs, want string }{
		{"", "", `"quiet_check":"30m0s"`},
		{"", "600", `"quiet_check":"10m0s"`},
		{"off", "", `"quiet_check":"off"`},
	} {
		dir := t.TempDir()
		env := envOf(map[string]string{
			"MOORING_TARGET": "x", "MOORING_HELPER_EVENTS_SOCKET": filepath.Join(dir, "ev.sock"),
			"MOORING_HELPER_STATE_DIR":   filepath.Join(dir, "state"),
			"MOORING_HELPER_QUIET_CHECK": tc.on, "MOORING_HELPER_QUIET_CHECK_S": tc.secs,
		})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		var logs bytes.Buffer
		var mu sync.Mutex
		go func() { done <- publishEvents(ctx, env, &lockedBuf{&mu, &logs}) }()
		started := func() string {
			mu.Lock()
			defer mu.Unlock()
			for _, l := range strings.Split(logs.String(), "\n") {
				if strings.Contains(l, "publisher starting") {
					return l
				}
			}
			return ""
		}
		waitFor(t, "start log", func() bool { return started() != "" })
		if l := started(); !strings.Contains(l, tc.want) {
			t.Errorf("check %q period %q: %s, want %s", tc.on, tc.secs, l, tc.want)
		}
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("publish-events: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("publish-events did not stop")
		}
	}
}
