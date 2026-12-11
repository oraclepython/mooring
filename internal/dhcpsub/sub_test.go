package dhcpsub

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"reflect"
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
	failLeft int
	cursors  []uint64
	curTimes []time.Time
	got      []store.DhcpEvent
	seen     map[string]bool
}

func (f *fakeRec) DhcpEventRecord(_ context.Context, e store.DhcpEvent) (bool, error) {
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
	if f.seen[e.ID] {
		return false, nil
	}
	f.seen[e.ID] = true
	f.got = append(f.got, e)
	if e.Seq > 0 {
		f.cursor = e.Seq
	}
	return true, nil
}
func (f *fakeRec) DhcpEventCursor(context.Context) (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cursors = append(f.cursors, f.cursor)
	f.curTimes = append(f.curTimes, time.Now())
	return f.cursor, nil
}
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

func newRig(t *testing.T, serve bool) *rig {
	t.Helper()
	backoffMin, backoffMax = 10*time.Millisecond, 20*time.Millisecond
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
			Log: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), Heartbeat: time.Hour}
		done := make(chan error, 1)
		go func() { done <- srv.Serve(l) }()
		t.Cleanup(func() { l.Close(); <-done })
	}
	r := &rig{sp: sp, sock: sock, rec: &fakeRec{}, gate: &fakeGate{}, hub: events.NewHub(), logs: &syncBuf{}}
	r.sub = &Subscriber{Socket: sock, Store: r.rec, Gate: r.gate, Hub: r.hub,
		Log: slog.New(slog.NewTextHandler(r.logs, nil))}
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
	backoffMin, backoffMax = time.Second, 8*time.Second
	d := backoffMin
	var seq []time.Duration
	for i := 0; i < 6; i++ {
		w := pause(d, false, 0)
		seq = append(seq, w)
		d = min(w*2, backoffMax)
	}
	want := []time.Duration{1, 2, 4, 8, 8, 8}
	for i, w := range want {
		if seq[i] != w*time.Second {
			t.Fatalf("waits %v", seq)
		}
	}
	if w := pause(d, true, 0); w != backoffMin {
		t.Fatalf("after event: %v", w)
	}
	if w := pause(d, false, stableAfter); w != backoffMin {
		t.Fatalf("after stable: %v", w)
	}
}

// TestStoreFailureBacksOff: a connection whose only outcome is a store
// failure is not "delivered", so the retry waits grow.
func TestStoreFailureBacksOff(t *testing.T) {
	r := newRig(t, true)
	backoffMin, backoffMax = 40*time.Millisecond, 320*time.Millisecond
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
