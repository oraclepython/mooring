package leasewatch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/leases"
)

const goodLeases = "lease 10.0.0.5 {\n  starts 1 2026/12/01 10:00:00;\n  ends 1 2026/12/01 11:00:00;\n  binding state active;\n  hardware ethernet 00:11:22:33:44:55;\n}\n"
const moreLeases = goodLeases + "lease 10.0.0.6 {\n  starts 1 2026/12/01 10:00:00;\n  ends 1 2026/12/01 11:00:00;\n  binding state active;\n  hardware ethernet 00:11:22:33:44:66;\n}\n"
const cutLeases = goodLeases + "lease 10.0.0.6 {\n  starts 1 2026/12/01"

const startA = "2026-12-04T10:00:00Z"
const startB = "2026-12-04T10:05:00Z"
const startC = "2026-12-04T10:10:00Z"

type fakeHelper struct {
	mu    sync.Mutex
	st    helperproto.TargetStatus
	err   error
	calls int
	queue []helperproto.TargetStatus // answered first, in order, before st
}

func (f *fakeHelper) set(st helperproto.TargetStatus) {
	f.mu.Lock()
	f.st = st
	f.mu.Unlock()
}
func (f *fakeHelper) n() int                                 { f.mu.Lock(); defer f.mu.Unlock(); return f.calls }
func (f *fakeHelper) setQueue(q ...helperproto.TargetStatus) { f.mu.Lock(); f.queue = q; f.mu.Unlock() }
func (f *fakeHelper) get(context.Context) (helperproto.TargetStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if len(f.queue) > 0 {
		st := f.queue[0]
		f.queue = f.queue[1:]
		return st, f.err
	}
	return f.st, f.err
}

type fakePush struct {
	mu   sync.Mutex
	errs []error
	ch   chan leases.Snapshot
	set  *PushSettings
}

func (f *fakePush) failWith(errs ...error) {
	f.mu.Lock()
	f.errs = append(f.errs, errs...)
	f.mu.Unlock()
}
func (f *fakePush) push(_ context.Context, s leases.Snapshot) (PushResult, error) {
	f.mu.Lock()
	var err error
	if len(f.errs) > 0 {
		err, f.errs = f.errs[0], f.errs[1:]
	}
	f.mu.Unlock()
	f.ch <- s
	if err != nil {
		return PushResult{}, err
	}
	return PushResult{Added: 2, Kept: 1, Settings: f.set}, nil
}

type harness struct {
	t      *testing.T
	file   string
	helper *fakeHelper
	push   *fakePush
	evs    chan event
	reads  chan ReadNowRequest
	cfg    Config
	logFn  func(msg string)
}

type hookHandler struct {
	slog.Handler
	fn func(string)
}

func (h hookHandler) Handle(ctx context.Context, r slog.Record) error {
	h.fn(r.Message)
	return nil
}

func newHarness(t *testing.T, content string) *harness {
	t.Helper()
	dir := t.TempDir()
	h := &harness{t: t, file: filepath.Join(dir, "dhcpd.leases"),
		helper: &fakeHelper{st: helperproto.TargetStatus{Running: true, Ready: true, StartedAt: startA}},
		push:   &fakePush{ch: make(chan leases.Snapshot, 100)},
		evs:    make(chan event, 100), reads: make(chan ReadNowRequest)}
	h.write(content)
	h.cfg = Config{Dir: dir, File: "dhcpd.leases", Debounce: 50 * time.Millisecond, SafetyNet: time.Hour,
		TruncatedRetry: 50 * time.Millisecond,
		PushRetry:      150 * time.Millisecond, Helper: h.helper.get, Push: h.push.push, Now: time.Now}
	return h
}

func (h *harness) write(s string) {
	h.t.Helper()
	tmp := h.file + ".tmp" // atomic, so no read sees it half written
	if err := os.WriteFile(tmp, []byte(s), 0o644); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Rename(tmp, h.file); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) start() {
	h.t.Helper()
	log := slog.New(hookHandler{Handler: slog.NewTextHandler(os.Stderr, nil), fn: func(m string) {
		if h.logFn != nil {
			h.logFn(m)
		}
	}})
	h.cfg.Log = log
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = run(ctx, h.cfg, h.evs, h.reads) }()
	h.t.Cleanup(func() { cancel(); <-done })
}

func (h *harness) wait() leases.Snapshot {
	h.t.Helper()
	select {
	case s := <-h.push.ch:
		return s
	case <-time.After(5 * time.Second):
		h.t.Fatal("no push within 5s")
		return leases.Snapshot{}
	}
}

func (h *harness) none(d time.Duration) {
	h.t.Helper()
	select {
	case s := <-h.push.ch:
		h.t.Fatalf("unexpected push: %+v", s.Notes)
	case <-time.After(d):
	}
}

func TestDebounceCoalesces(t *testing.T) {
	h := newHarness(t, goodLeases)
	h.start()
	h.wait() // the first read at start
	h.write(moreLeases)
	for range 5 {
		h.evs <- event{}
		time.Sleep(5 * time.Millisecond)
	}
	s := h.wait()
	if len(s.Leases) != 2 {
		t.Fatalf("leases = %d", len(s.Leases))
	}
	h.none(300 * time.Millisecond)
}

func TestNoPushWhileStopped(t *testing.T) {
	h := newHarness(t, goodLeases)
	h.start()
	h.wait() // an earlier push, so an edit while stopped counts
	h.helper.set(helperproto.TargetStatus{})
	h.write(moreLeases)
	h.evs <- event{}
	h.none(400 * time.Millisecond)
	h.helper.set(helperproto.TargetStatus{Running: true, Ready: true, StartedAt: startB})
	readNow(t, h) // no poll: the next read pushes the owed edit
	s := h.wait()
	if !slices.Contains(s.Notes, leases.NoteEditedWhileStopped) || len(s.Leases) != 2 {
		t.Fatalf("notes %v leases %d", s.Notes, len(s.Leases))
	}
	if s.Source.DhcpdStartedAt == nil || s.Source.DhcpdStartedAt.Format(time.RFC3339) != startB || s.Source.ReadAt == nil {
		t.Fatalf("source %+v", s.Source)
	}
	h.none(300 * time.Millisecond)
}

func TestNoEditedNoteWithoutEarlierPush(t *testing.T) {
	h := newHarness(t, goodLeases)
	h.helper.set(helperproto.TargetStatus{})
	h.start()
	h.evs <- event{}
	h.none(300 * time.Millisecond)
	h.helper.set(helperproto.TargetStatus{Running: true, Ready: true, StartedAt: startA})
	readNow(t, h)
	s := h.wait()
	if slices.Contains(s.Notes, leases.NoteEditedWhileStopped) {
		t.Fatalf("false note: %v", s.Notes)
	}
	h.none(300 * time.Millisecond)
}

func TestNoStatusCallsWhenIdle(t *testing.T) {
	h := newHarness(t, goodLeases)
	h.start()
	h.wait()
	c := h.helper.n()
	time.Sleep(300 * time.Millisecond)
	if n := h.helper.n(); n != c {
		t.Fatalf("status asked %d times while idle", n-c)
	}
}

func TestReadNowPushesOwedRead(t *testing.T) {
	h := newHarness(t, goodLeases)
	h.helper.set(helperproto.TargetStatus{})
	h.start()
	h.none(200 * time.Millisecond)
	h.helper.set(helperproto.TargetStatus{Running: true, Ready: true, StartedAt: startA})
	h.none(200 * time.Millisecond) // no poll: nothing happens by itself
	r := readNow(t, h)
	if !r.Stored || r.Preview {
		t.Fatalf("read-now %+v", r)
	}
	s := h.wait()
	if len(s.Leases) != 1 {
		t.Fatalf("leases %d", len(s.Leases))
	}
}

func TestSafetyNetCatchesMissedChange(t *testing.T) {
	h := newHarness(t, goodLeases)
	h.cfg.SafetyNet = 100 * time.Millisecond
	h.start()
	h.wait()
	h.write(moreLeases)
	s := h.wait()
	if !slices.Contains(s.Notes, leases.NoteSafetyNet) || len(s.Leases) != 2 {
		t.Fatalf("notes %v leases %d", s.Notes, len(s.Leases))
	}
	// unchanged now: only heartbeats follow, without the safety-net note
	if s = h.wait(); slices.Contains(s.Notes, leases.NoteSafetyNet) {
		t.Fatalf("heartbeat carries the note: %v", s.Notes)
	}
}

func TestSafetyNetHeartbeat(t *testing.T) {
	h := newHarness(t, goodLeases)
	h.cfg.SafetyNet = 100 * time.Millisecond
	h.start()
	h.wait()
	for range 2 { // the file never changes: every tick still pushes
		s := h.wait()
		if slices.Contains(s.Notes, leases.NoteSafetyNet) || len(s.Leases) != 1 {
			t.Fatalf("notes %v leases %d", s.Notes, len(s.Leases))
		}
	}
}

func TestSafetyNetNoHeartbeatWhileStopped(t *testing.T) {
	h := newHarness(t, goodLeases)
	h.helper.set(helperproto.TargetStatus{})
	h.cfg.SafetyNet = 100 * time.Millisecond
	h.start()
	h.none(450 * time.Millisecond)
}

func TestStatusChangedAroundReadNoPush(t *testing.T) {
	h := newHarness(t, goodLeases)
	h.helper.set(helperproto.TargetStatus{})
	h.start()
	if r := readNow(t, h); !r.Preview { // orders after the initial read
		t.Fatalf("%+v", r)
	}
	ready := helperproto.TargetStatus{Running: true, Ready: true, StartedAt: startA}
	h.helper.setQueue(ready, helperproto.TargetStatus{}) // stopped while the file was read
	r := readNow(t, h)
	if r.Stored || !r.Preview || r.Snapshot == nil {
		t.Fatalf("%+v", r)
	}
	h.none(200 * time.Millisecond)
	h.helper.setQueue(ready, helperproto.TargetStatus{Running: true, Ready: true, StartedAt: startB}) // restarted
	if r = readNow(t, h); r.Stored || !r.Preview {
		t.Fatalf("%+v", r)
	}
	h.none(200 * time.Millisecond)
}

func TestTruncatedRetried(t *testing.T) {
	h := newHarness(t, cutLeases)
	var once sync.Once
	h.logFn = func(m string) {
		if strings.Contains(m, "truncated") {
			once.Do(func() { h.write(moreLeases) })
		}
	}
	h.start()
	s := h.wait()
	if s.Truncated || len(s.Leases) != 2 {
		t.Fatalf("truncated %v leases %d", s.Truncated, len(s.Leases))
	}
	h.none(300 * time.Millisecond)
}

func TestPushFailureRetries(t *testing.T) {
	h := newHarness(t, goodLeases)
	h.start()
	h.wait()
	h.push.failWith(errors.New("boom"))
	h.evs <- event{rearm: true}
	first := h.wait()
	at := time.Now()
	if !slices.Contains(first.Notes, leases.NoteWatchRearmed) {
		t.Fatalf("notes %v", first.Notes)
	}
	second := h.wait()
	if d := time.Since(at); d < h.cfg.PushRetry-20*time.Millisecond {
		t.Fatalf("retried after %v", d)
	}
	if !slices.Contains(second.Notes, leases.NoteWatchRearmed) {
		t.Fatalf("notes lost on failure: %v", second.Notes)
	}
	h.none(400 * time.Millisecond)
	h.evs <- event{}
	if s := h.wait(); len(s.Notes) != 0 {
		t.Fatalf("notes not cleared after success: %v", s.Notes)
	}
}

func TestStale409IsDone(t *testing.T) {
	h := newHarness(t, goodLeases)
	h.start()
	h.wait()
	h.push.failWith(fmt.Errorf("put: %w", ErrStale))
	h.evs <- event{rearm: true}
	h.wait()
	h.none(3 * h.cfg.PushRetry) // no retry
	h.evs <- event{}
	if s := h.wait(); len(s.Notes) != 0 {
		t.Fatalf("notes kept after stale: %v", s.Notes)
	}
}

func readNow(t *testing.T, h *harness) ReadNowResult {
	t.Helper()
	reply := make(chan ReadNowResult, 1)
	select {
	case h.reads <- ReadNowRequest{Reply: reply}:
	case <-time.After(5 * time.Second):
		t.Fatal("read-now not taken")
	}
	select {
	case r := <-reply:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("no read-now reply")
		return ReadNowResult{}
	}
}

func TestReadNowPreviewWhenStopped(t *testing.T) {
	h := newHarness(t, goodLeases)
	h.helper.set(helperproto.TargetStatus{})
	h.start()
	r := readNow(t, h)
	if !r.Preview || r.Stored || r.Snapshot == nil || r.Leases != 1 || r.Counts != nil || r.Dhcpd.Running {
		t.Fatalf("%+v", r)
	}
	h.none(200 * time.Millisecond)
}

func TestReadNowStored(t *testing.T) {
	h := newHarness(t, goodLeases)
	h.start()
	h.wait()
	h.write(moreLeases)
	r := readNow(t, h)
	if !r.Stored || r.Preview || r.Snapshot != nil || r.Leases != 2 || r.Counts == nil || r.Counts.Added != 2 || r.Error != "" {
		t.Fatalf("%+v", r)
	}
	if s := h.wait(); len(s.Leases) != 2 {
		t.Fatalf("leases %d", len(s.Leases))
	}
}

func TestHelperErrorLoggedPerOutage(t *testing.T) {
	h := newHarness(t, goodLeases)
	var mu sync.Mutex
	var down, up int
	h.logFn = func(m string) {
		mu.Lock()
		defer mu.Unlock()
		switch m {
		case "dhcpd status unavailable":
			down++
		case "dhcpd status available again":
			up++
		}
	}
	counts := func() (int, int) { mu.Lock(); defer mu.Unlock(); return down, up }
	setErr := func(err error) { h.helper.mu.Lock(); h.helper.err = err; h.helper.mu.Unlock() }
	check := func(wd, wu int) {
		t.Helper()
		if d, u := counts(); d != wd || u != wu {
			t.Fatalf("unavailable %d available-again %d, want %d %d", d, u, wd, wu)
		}
	}
	setErr(errors.New("helper down"))
	h.start()
	readNow(t, h)
	check(1, 0)
	readNow(t, h)
	check(1, 0)
	setErr(nil)
	readNow(t, h)
	check(1, 1)
	setErr(errors.New("helper down again"))
	readNow(t, h)
	check(2, 1)
}

func TestApplySettingsDirect(t *testing.T) {
	var buf bytes.Buffer
	l := &loop{c: Config{Debounce: 2 * time.Second, SafetyNet: 5 * time.Minute, Log: slog.New(slog.NewTextHandler(&buf, nil))}}
	l.net = time.NewTicker(time.Hour)
	defer l.net.Stop()
	l.applySettings(nil)
	l.applySettings(&PushSettings{DebounceMs: 500, SafetyNetSeconds: 60})
	if l.c.Debounce != 500*time.Millisecond || l.c.SafetyNet != time.Minute || !strings.Contains(buf.String(), "leases settings changed") {
		t.Fatalf("%v %v %s", l.c.Debounce, l.c.SafetyNet, buf.String())
	}
	buf.Reset()
	l.applySettings(&PushSettings{DebounceMs: 10, SafetyNetSeconds: 5})
	if l.c.Debounce != 500*time.Millisecond || l.c.SafetyNet != time.Minute || !strings.Contains(buf.String(), "leases settings ignored") ||
		strings.Contains(buf.String(), "changed") {
		t.Fatalf("%v %v %s", l.c.Debounce, l.c.SafetyNet, buf.String())
	}
	l.applySettings(&PushSettings{DebounceMs: 500, SafetyNetSeconds: 60}) // unchanged: nothing
}

func TestSettingsFromPushShortenDebounce(t *testing.T) {
	h := newHarness(t, goodLeases)
	h.cfg.Debounce = 5 * time.Second
	h.push.set = &PushSettings{DebounceMs: 100, SafetyNetSeconds: 3600}
	h.start()
	h.wait()
	h.write(moreLeases)
	h.evs <- event{}
	select {
	case <-h.push.ch:
	case <-time.After(2 * time.Second):
		t.Fatal("debounce still 5s after the API said 100ms")
	}
}

func TestEditedNoteStaysForTheRun(t *testing.T) {
	h := newHarness(t, goodLeases)
	h.start()
	h.wait()
	h.helper.set(helperproto.TargetStatus{})
	h.write(moreLeases)
	h.evs <- event{}
	h.none(400 * time.Millisecond)
	h.helper.set(helperproto.TargetStatus{Running: true, Ready: true, StartedAt: startB})
	readNow(t, h)
	s := h.wait()
	if !slices.Contains(s.Notes, leases.NoteEditedWhileStopped) || len(s.Leases) != 2 {
		t.Fatalf("notes %v leases %d", s.Notes, len(s.Leases))
	}
	readNow(t, h)
	s2 := h.wait()
	if !slices.Contains(s2.Notes, leases.NoteEditedWhileStopped) {
		t.Fatalf("second push of the run lost the note: %v", s2.Notes)
	}
	h.helper.set(helperproto.TargetStatus{Running: true, Ready: true, StartedAt: startC})
	readNow(t, h)
	s3 := h.wait()
	if slices.Contains(s3.Notes, leases.NoteEditedWhileStopped) {
		t.Fatalf("new run without edit kept the note: %v", s3.Notes)
	}
	h.none(300 * time.Millisecond)
}

func TestEditedNoteNewEditNewRun(t *testing.T) {
	h := newHarness(t, goodLeases)
	h.start()
	h.wait()
	h.helper.set(helperproto.TargetStatus{})
	h.write(moreLeases)
	h.evs <- event{}
	h.none(400 * time.Millisecond)
	h.helper.set(helperproto.TargetStatus{Running: true, Ready: true, StartedAt: startB})
	readNow(t, h)
	if s := h.wait(); !slices.Contains(s.Notes, leases.NoteEditedWhileStopped) {
		t.Fatalf("notes %v", s.Notes)
	}
	h.helper.set(helperproto.TargetStatus{})
	h.write(goodLeases)
	h.evs <- event{}
	h.none(400 * time.Millisecond)
	h.helper.set(helperproto.TargetStatus{Running: true, Ready: true, StartedAt: startC})
	readNow(t, h)
	if s := h.wait(); !slices.Contains(s.Notes, leases.NoteEditedWhileStopped) {
		t.Fatalf("fresh edit lost the note: %v", s.Notes)
	}
	readNow(t, h)
	if s := h.wait(); !slices.Contains(s.Notes, leases.NoteEditedWhileStopped) {
		t.Fatalf("same run lost the note: %v", s.Notes)
	}
}
