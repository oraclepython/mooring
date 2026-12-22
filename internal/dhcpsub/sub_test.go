package dhcpsub

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/store"
)

type fakeRec struct {
	mu       sync.Mutex
	cursor   uint64
	epoch    string
	sets     []store.HelperCursor
	failLeft int
	// setFailLeft is failLeft for DhcpEventCursorSet.
	setFailLeft int
	cursors     []uint64
	curTimes    []time.Time
	got         []store.DhcpEvent
	seen        map[string]bool
}

func (f *fakeRec) DhcpEventRecordAt(_ context.Context, e store.DhcpEvent, cur *store.HelperCursor) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failLeft != 0 { // negative: always fail
		if f.failLeft > 0 {
			f.failLeft--
		}
		return false, os.ErrInvalid
	}
	if f.seen == nil {
		f.seen = map[string]bool{}
	}
	if cur != nil {
		f.cursor, f.epoch = cur.After, cur.Epoch
		f.sets = append(f.sets, *cur)
	}
	if f.seen[e.ID] {
		return false, nil
	}
	f.seen[e.ID] = true
	f.got = append(f.got, e)
	return true, nil
}
func (f *fakeRec) DhcpEventHelperCursor(context.Context) (store.HelperCursor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cursors = append(f.cursors, f.cursor)
	f.curTimes = append(f.curTimes, time.Now())
	return store.HelperCursor{Epoch: f.epoch, After: f.cursor}, nil
}
func (f *fakeRec) DhcpEventCursorSet(_ context.Context, c store.HelperCursor) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setFailLeft != 0 { // negative: always fail
		if f.setFailLeft > 0 {
			f.setFailLeft--
		}
		return os.ErrInvalid
	}
	f.cursor, f.epoch = c.After, c.Epoch
	f.sets = append(f.sets, c)
	return nil
}
func (f *fakeRec) ep() string  { f.mu.Lock(); defer f.mu.Unlock(); return f.epoch }
func (f *fakeRec) count() int  { f.mu.Lock(); defer f.mu.Unlock(); return len(f.got) }
func (f *fakeRec) cur() uint64 { f.mu.Lock(); defer f.mu.Unlock(); return f.cursor }
func (f *fakeRec) seqs() []uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	var o []uint64
	for _, e := range f.got {
		o = append(o, e.Seq)
	}
	return o
}

type fakeGate struct {
	mu    sync.Mutex
	calls []string
	disc  int
}

func (g *fakeGate) add(s string)                               { g.mu.Lock(); g.calls = append(g.calls, s); g.mu.Unlock() }
func (g *fakeGate) Connected(context.Context, time.Time)       { g.add("connected") }
func (g *fakeGate) Disconnected()                              { g.mu.Lock(); g.disc++; g.mu.Unlock() }
func (g *fakeGate) Event(_ context.Context, e dhcpevent.Event) { g.add("event:" + e.ID) }
func (g *fakeGate) list() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.calls...)
}
func (g *fakeGate) disconnects() int { g.mu.Lock(); defer g.mu.Unlock(); return g.disc }

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

type rig struct {
	sp   *dhcpevent.Spool
	sock string
	rec  *fakeRec
	gate *fakeGate
	hub  *events.Hub
	logs *syncBuf
	sub  *Subscriber
}

func newRig(t *testing.T, serve bool) *rig { return newRigHealth(t, serve, nil) }

func newRigHealth(t *testing.T, serve bool, health func() dhcpevent.Health) *rig {
	t.Helper()
	sp, err := dhcpevent.OpenSpool(t.TempDir(), dhcpevent.SpoolOptions{})
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(t.TempDir(), "ev.sock")
	if serve {
		l, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		srv := &dhcpevent.Server{Spool: sp, PeerUID: os.Getuid(), PeerGID: os.Getgid(),
			Log: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), Heartbeat: time.Hour, Health: health}
		done := make(chan error, 1)
		go func() { done <- srv.Serve(l) }()
		t.Cleanup(func() { l.Close(); <-done })
	}
	r := &rig{sp: sp, sock: sock, rec: &fakeRec{}, gate: &fakeGate{}, hub: events.NewHub(), logs: &syncBuf{}}
	r.sub = &Subscriber{Socket: sock, Store: r.rec, Gate: r.gate, Hub: r.hub,
		Log:        slog.New(slog.NewTextHandler(r.logs, nil)),
		backoffMin: 10 * time.Millisecond, backoffMax: 20 * time.Millisecond}
	return r
}

func (r *rig) add(t *testing.T, id string, at time.Time) {
	t.Helper()
	if _, ok, err := r.sp.Append(dhcpevent.Event{ID: id, Type: dhcpevent.DHCPAck, Time: at, Source: dhcpevent.SourceLog, IP: "10.0.0.1"}); err != nil || !ok {
		t.Fatalf("append %s: %v %v", id, ok, err)
	}
}

func (r *rig) run(t *testing.T) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.sub.Run(ctx) }()
	return func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run returned %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("Run did not stop")
		}
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func TestReplayStoredNotPublished(t *testing.T) {
	r := newRig(t, true)
	old := time.Now().Add(-time.Hour)
	r.add(t, "o1", old)
	r.add(t, "o2", old)
	r.add(t, "o3", old)
	ch, cancel := r.hub.Subscribe()
	defer cancel()
	stop := r.run(t)
	defer stop()
	waitFor(t, "replay", func() bool { return r.rec.count() == 3 })
	waitFor(t, "connected", func() bool { return r.sub.Status().Connected })
	r.add(t, "new", time.Now().Add(time.Second))
	waitFor(t, "new", func() bool { return r.rec.count() == 4 })
	select {
	case e := <-ch:
		if e.Name != "dhcp-event" {
			t.Fatalf("name %q", e.Name)
		}
		if !e.Lossy || e.Missed != "dhcp-events-missed" {
			t.Fatalf("lossy %v missed %q", e.Lossy, e.Missed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no publish")
	}
	select {
	case e := <-ch:
		t.Fatalf("extra publish %+v", e)
	case <-time.After(100 * time.Millisecond):
	}
	waitFor(t, "gate", func() bool { return len(r.gate.list()) == 5 })
	if c := r.gate.list(); c[0] != "connected" {
		t.Fatalf("gate order %v", c)
	}
}

func TestResumeFromCursor(t *testing.T) {
	r := newRig(t, true)
	for _, id := range []string{"a", "b", "c", "d"} {
		r.add(t, id, time.Now())
	}
	r.rec.cursor = 2
	stop := r.run(t)
	defer stop()
	waitFor(t, "two", func() bool { return r.rec.count() == 2 })
	if s := r.rec.seqs(); s[0] != 3 || s[1] != 4 {
		t.Fatalf("seqs %v", s)
	}
}

func TestSpoolResetFollowed(t *testing.T) {
	r := newRig(t, true)
	for _, id := range []string{"a", "b", "c"} {
		r.add(t, id, time.Now())
	}
	r.rec.cursor = 50
	stop := r.run(t)
	defer stop()
	waitFor(t, "four", func() bool { return r.rec.count() == 4 })
	s := r.rec.seqs()
	if s[0] != 0 || s[1] != 1 || s[3] != 3 {
		t.Fatalf("seqs %v", s)
	}
	if r.rec.got[0].Type != "gap" {
		t.Fatalf("first type %q", r.rec.got[0].Type)
	}
}

func TestStoreErrorRetries(t *testing.T) {
	r := newRig(t, true)
	r.add(t, "a", time.Now())
	r.rec.failLeft = 1
	stop := r.run(t)
	defer stop()
	waitFor(t, "stored", func() bool { return r.rec.count() == 1 })
	if r.rec.cur() != 1 {
		t.Fatalf("cursor %d", r.rec.cur())
	}
	r.rec.mu.Lock()
	cs := append([]uint64(nil), r.rec.cursors...)
	r.rec.mu.Unlock()
	if len(cs) < 2 || cs[0] != 0 || cs[1] != 0 {
		t.Fatalf("cursor moved between failure and retry: %v", cs)
	}
	if !strings.Contains(r.logs.String(), "level=ERROR") {
		t.Fatalf("no error log: %s", r.logs.String())
	}
	if r.gate.disconnects() < 1 {
		t.Fatal("no Disconnected")
	}
	if !strings.Contains(r.logs.String(), "retry_in=") {
		t.Fatalf("no retry_in: %s", r.logs.String())
	}
}

func (f *fakeRec) setFails(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failLeft, f.setFailLeft = n, n
}

func connects(calls []string) (n int) {
	for _, c := range calls {
		if c == "connected" {
			n++
		}
	}
	return n
}

func TestZeroTimeUsesReceived(t *testing.T) {
	r := newRig(t, true)
	r.add(t, "z", time.Time{})
	stop := r.run(t)
	defer stop()
	waitFor(t, "stored", func() bool { return r.rec.count() == 1 })
	r.rec.mu.Lock()
	at := r.rec.got[0].Time
	r.rec.mu.Unlock()
	if at.IsZero() || time.Since(at).Abs() > 5*time.Second {
		t.Fatalf("time %v", at)
	}
	if !strings.Contains(r.logs.String(), "event without time") {
		t.Fatalf("no warning: %s", r.logs.String())
	}
}

func TestStoreFailingKeepsGateClosed(t *testing.T) {
	r := newRig(t, true)
	r.add(t, "a", time.Now())
	r.rec.epoch = r.sp.Epoch() // no epoch write: the first connection opens the gate
	r.rec.setFails(-1)
	stop := r.run(t)
	defer stop()
	waitFor(t, "reconnects", func() bool { return r.gate.disconnects() >= 2 })
	if c := r.gate.list(); connects(c) != 1 {
		t.Fatalf("gate opened while the store fails: %v", c)
	}
	r.rec.setFails(0)
	waitFor(t, "stored", func() bool { return r.rec.count() == 1 })
	waitFor(t, "gate event", func() bool { return slices.Contains(r.gate.list(), "event:a") })
	if c := r.gate.list(); connects(c) != 2 {
		t.Fatalf("gate calls %v", c)
	}
	if !strings.Contains(r.logs.String(), "store still failing") {
		t.Fatalf("no probe log: %s", r.logs.String())
	}
}

func TestStoreRecoveredFirstEventReachesGate(t *testing.T) {
	r := newRig(t, true)
	if _, ok, err := r.sp.Append(dhcpevent.Event{ID: "d1", Type: dhcpevent.Died, Time: time.Now(), Source: dhcpevent.SourceLog}); err != nil || !ok {
		t.Fatalf("append: %v %v", ok, err)
	}
	r.rec.setFails(-1)
	stop := r.run(t)
	defer stop()
	waitFor(t, "reconnects", func() bool { return r.gate.disconnects() >= 2 })
	r.gate.mu.Lock()
	r.gate.calls = nil
	r.gate.mu.Unlock()
	r.rec.setFails(0)
	waitFor(t, "stored", func() bool { return r.rec.count() == 1 })
	waitFor(t, "gate calls", func() bool { return len(r.gate.list()) >= 2 })
	if c := r.gate.list(); !reflect.DeepEqual(c, []string{"connected", "event:d1"}) {
		t.Fatalf("gate calls %v", c)
	}
}

func TestStoreRecoveredFirstEventClearsLastError(t *testing.T) {
	r := newRig(t, true)
	if _, ok, err := r.sp.Append(dhcpevent.Event{ID: "d1", Type: dhcpevent.Died, Time: time.Now(), Source: dhcpevent.SourceLog}); err != nil || !ok {
		t.Fatalf("append: %v %v", ok, err)
	}
	r.rec.epoch = r.sp.Epoch() // no epoch write: the failed set is the probe
	r.rec.failLeft, r.rec.setFailLeft = 1, 1
	stop := r.run(t)
	defer stop()
	waitFor(t, "gate event", func() bool { return slices.Contains(r.gate.list(), "event:d1") })
	waitFor(t, "clean status", func() bool { st := r.sub.Status(); return st.Connected && st.LastError == "" })
	if !strings.Contains(r.logs.String(), "store still failing") {
		t.Fatalf("no probe log: %s", r.logs.String())
	}
}

func TestEpochWriteFailureKeepsGateClosed(t *testing.T) {
	r := newRig(t, true)
	r.rec.setFailLeft = -1
	stop := r.run(t)
	defer stop()
	waitFor(t, "probe log", func() bool { return strings.Contains(r.logs.String(), "store still failing") })
	if c := r.gate.list(); connects(c) != 0 {
		t.Fatalf("gate opened while the store fails: %v", c)
	}
}

func TestHelperDown(t *testing.T) {
	r := newRig(t, false)
	stop := r.run(t)
	waitFor(t, "disconnects", func() bool { return r.gate.disconnects() >= 2 })
	st := r.sub.Status()
	if st.Connected || st.LastError == "" {
		t.Fatalf("status %+v", st)
	}
	if strings.Count(r.logs.String(), "level=WARN") < 2 {
		t.Fatalf("retries not logged: %s", r.logs.String())
	}
	stop()
}

func TestDuplicateNotPublished(t *testing.T) {
	r := newRig(t, true)
	r.rec.seen = map[string]bool{"dup": true}
	ch, cancel := r.hub.Subscribe()
	defer cancel()
	stop := r.run(t)
	defer stop()
	waitFor(t, "connected", func() bool { return r.sub.Status().Connected })
	r.add(t, "dup", time.Now().Add(time.Second))
	waitFor(t, "gate event", func() bool { return len(r.gate.list()) == 2 })
	select {
	case e := <-ch:
		t.Fatalf("duplicate published: %+v", e)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestBusyNoConnected(t *testing.T) {
	r := newRig(t, false)
	l, err := net.Listen("unix", r.sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Write([]byte("{\"error\":\"busy\"}\n"))
			c.Close()
		}
	}()
	stop := r.run(t)
	waitFor(t, "disconnects", func() bool { return r.gate.disconnects() >= 3 })
	stop()
	for _, c := range r.gate.list() {
		if c == "connected" {
			t.Fatalf("Gate.Connected called on a busy refusal")
		}
	}
	if r.sub.Status().Connected {
		t.Fatal("status connected")
	}
}

func TestBackoffDoublesCapsResets(t *testing.T) {
	lo, hi := time.Second, 8*time.Second
	d := lo
	var seq []time.Duration
	for i := 0; i < 6; i++ {
		w := pause(d, lo, false, 0)
		seq = append(seq, w)
		d = min(w*2, hi)
	}
	want := []time.Duration{1, 2, 4, 8, 8, 8}
	for i, w := range want {
		if seq[i] != w*time.Second {
			t.Fatalf("waits %v", seq)
		}
	}
	if w := pause(d, lo, true, 0); w != lo {
		t.Fatalf("after event: %v", w)
	}
	if w := pause(d, lo, false, stableAfter); w != lo {
		t.Fatalf("after stable: %v", w)
	}
}

// TestStoreFailureBacksOff: a connection whose only outcome is a store
// failure is not "delivered", so the retry waits grow.
func TestStoreFailureBacksOff(t *testing.T) {
	r := newRig(t, true)
	r.sub.backoffMin, r.sub.backoffMax = 40*time.Millisecond, 320*time.Millisecond
	r.add(t, "a", time.Now())
	r.rec.failLeft = -1
	stop := r.run(t)
	defer stop()
	waitFor(t, "four attempts", func() bool {
		r.rec.mu.Lock()
		defer r.rec.mu.Unlock()
		return len(r.rec.curTimes) >= 4
	})
	r.rec.mu.Lock()
	ts := append([]time.Time(nil), r.rec.curTimes...)
	r.rec.mu.Unlock()
	g1, g2, g3 := ts[1].Sub(ts[0]), ts[2].Sub(ts[1]), ts[3].Sub(ts[2])
	if g2 < 70*time.Millisecond || g3 < 150*time.Millisecond {
		t.Fatalf("waits do not grow: %v %v %v", g1, g2, g3)
	}
}

func TestOnEventOncePerStoredEvent(t *testing.T) {
	r := newRig(t, true)
	r.rec.seen = map[string]bool{"dup": true}
	var mu sync.Mutex
	var got []string
	r.sub.OnEvent = func(e dhcpevent.Event) { mu.Lock(); got = append(got, e.ID); mu.Unlock() }
	stop := r.run(t)
	defer stop()
	waitFor(t, "connected", func() bool { return r.sub.Status().Connected })
	r.add(t, "dup", time.Now().Add(time.Second))
	r.add(t, "new", time.Now().Add(2*time.Second))
	waitFor(t, "gate events", func() bool { return len(r.gate.list()) >= 3 })
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(got, []string{"new"}) {
		t.Fatalf("OnEvent calls: %q", got)
	}
}

func TestEpochLearnedAtHello(t *testing.T) {
	r := newRig(t, true)
	for _, id := range []string{"a", "b", "c"} {
		r.add(t, id, time.Now())
	}
	r.rec.cursor, r.rec.epoch = 2, ""
	stop := r.run(t)
	defer stop()
	waitFor(t, "one", func() bool { return r.rec.count() == 1 })
	if s := r.rec.seqs(); !reflect.DeepEqual(s, []uint64{3}) {
		t.Fatalf("seqs %v", s)
	}
	if got := r.rec.sets[0]; got != (store.HelperCursor{Epoch: r.sp.Epoch(), After: 2}) {
		t.Fatalf("first set %+v", got)
	}
	if r.rec.cur() != 3 || r.rec.ep() != r.sp.Epoch() {
		t.Fatalf("final %d %q", r.rec.cur(), r.rec.ep())
	}
}

func TestEpochMismatchGapMovesCursor(t *testing.T) {
	r := newRig(t, true)
	for _, id := range []string{"a", "b", "c", "d"} {
		r.add(t, id, time.Now())
	}
	r.rec.cursor, r.rec.epoch = 2, "0190a1b2-0000-7000-8000-000000000009"
	stop := r.run(t)
	defer stop()
	waitFor(t, "five", func() bool { return r.rec.count() == 5 })
	if s := r.rec.seqs(); !reflect.DeepEqual(s, []uint64{0, 1, 2, 3, 4}) {
		t.Fatalf("seqs %v", s)
	}
	g := r.rec.got[0]
	if g.Type != "gap" || !strings.Contains(string(g.Detail), "spool-reset") {
		t.Fatalf("first %q %s", g.Type, g.Detail)
	}
	if got := r.rec.sets[0]; got != (store.HelperCursor{Epoch: r.sp.Epoch(), After: 0}) {
		t.Fatalf("first set %+v", got)
	}
	if r.rec.cur() != 4 || r.rec.ep() != r.sp.Epoch() || len(r.rec.sets) != 5 {
		t.Fatalf("final %d %q sets %d", r.rec.cur(), r.rec.ep(), len(r.rec.sets))
	}
}

func TestSameEpochResumes(t *testing.T) {
	r := newRig(t, true)
	for _, id := range []string{"a", "b", "c"} {
		r.add(t, id, time.Now())
	}
	r.rec.cursor, r.rec.epoch = 2, r.sp.Epoch()
	stop := r.run(t)
	defer stop()
	waitFor(t, "one", func() bool { return r.rec.count() == 1 })
	if s := r.rec.seqs(); !reflect.DeepEqual(s, []uint64{3}) {
		t.Fatalf("seqs %v", s)
	}
}

func TestStuckHelperNotConnected(t *testing.T) {
	r := newRigHealth(t, true, func() dhcpevent.Health {
		return dhcpevent.Health{Stuck: true, Problem: "docker inspect of x failing"}
	})
	stop := r.run(t)
	waitFor(t, "disconnects", func() bool { return r.gate.disconnects() >= 2 })
	stop()
	for _, c := range r.gate.list() {
		if c == "connected" {
			t.Fatal("Gate.Connected called for a stuck helper")
		}
	}
	if le := r.sub.Status().LastError; !strings.Contains(le, "events: helper: docker inspect of x failing") {
		t.Fatalf("last error %q", le)
	}
	if !strings.Contains(r.logs.String(), "disconnected") {
		t.Fatalf("logs %s", r.logs.String())
	}
}

func TestCursorFor(t *testing.T) {
	const E = "ep"
	gap := func(d string) dhcpevent.Event {
		return dhcpevent.Event{Type: dhcpevent.Gap, Detail: []byte(d)}
	}
	cases := []struct {
		name string
		e    dhcpevent.Event
		want *store.HelperCursor
	}{
		{"seq", dhcpevent.Event{Seq: 7, Type: dhcpevent.DHCPAck}, &store.HelperCursor{Epoch: E, After: 7}},
		{"ack0", dhcpevent.Event{Type: dhcpevent.DHCPAck}, nil},
		{"reset", gap(`{"reason":"spool-reset","first_seq":1}`), &store.HelperCursor{Epoch: E, After: 0}},
		{"overflow", gap(`{"reason":"spool-overflow","first_seq":10}`), &store.HelperCursor{Epoch: E, After: 9}},
		{"nocursor", gap(`{"reason":"no-cursor"}`), nil},
		{"first0", gap(`{"reason":"spool-reset","first_seq":0}`), nil},
		{"invalid", gap(`nope`), nil},
	}
	for _, c := range cases {
		if got := cursorFor(E, c.e); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v want %+v", c.name, got, c.want)
		}
	}
}
