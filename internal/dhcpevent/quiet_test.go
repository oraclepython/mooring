package dhcpevent

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
)

// quietRig is a rig whose cursor stands at line A (t0+10s), with shortened
// limits; the limits are restored after the follower stopped (start's cleanup
// is registered later, so it runs first).
func quietRig(t *testing.T, silent, confirm time.Duration) *rig {
	t.Helper()
	oldS, oldC := silentAfter, confirmTimeout
	t.Cleanup(func() { silentAfter, confirmTimeout = oldS, oldC })
	silentAfter, confirmTimeout = silent, confirm
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: t0})
	r.saveCursor(Cursor{ContainerID: "c1", LogTime: t0.Add(10 * time.Second), LogHash: lineHash(ackMsg), EventTime: t0})
	return r
}

// start is run with a stop that also happens when the test fails early.
func (r *rig) start() (stop func() error) {
	inner := r.run()
	var once sync.Once
	var err error
	stop = func() error { once.Do(func() { err = inner() }); return err }
	r.t.Cleanup(func() { stop() })
	return stop
}

var lineA = ln(10, ackMsg)

func forever() chan struct{} { return make(chan struct{}) }

func TestQuietHungLogRecovers(t *testing.T) {
	r := quietRig(t, time.Minute, time.Minute)
	r.f.QuietAfter = 200 * time.Millisecond
	r.f.Lines = &LogRing{Size: 10}
	r.d.logScripts = []logScript{{lines: []string{lineA}, hold: forever()}}
	r.d.repeatLog = &logScript{lines: []string{lineA, ln(20, ackMsg2), ln(30, ackMsg3)}, hold: forever()}
	stop := r.start()
	r.waitFor("third connection", func() bool { return r.d.counts().logs >= 3 })
	stop()
	if got, want := r.types(), []string{StreamHung, DHCPAck, DHCPAck}; !slices.Equal(got, want) {
		t.Fatalf("types = %v, want %v", got, want)
	}
	ev := r.events()
	if ev[1].IP != "192.168.40.6" || ev[2].IP != "192.168.40.7" {
		t.Errorf("acks = %s, %s", ev[1].IP, ev[2].IP)
	}
	if want := t0.Add(9 * time.Second); !r.d.logSince[1].Equal(want) {
		t.Errorf("since = %v, want %v", r.d.logSince[1], want)
	}
	var d struct{ Stream, Last string }
	if err := json.Unmarshal(ev[0].Detail, &d); err != nil {
		t.Fatal(err)
	}
	if d.Stream != "log" || d.Last != "2026-12-10T10:00:10Z" {
		t.Errorf("detail = %s", ev[0].Detail)
	}
}

func TestQuietOrdinary(t *testing.T) {
	r := quietRig(t, time.Minute, time.Minute)
	r.f.QuietAfter = 30 * time.Millisecond
	r.d.repeatLog = &logScript{lines: []string{lineA}, hold: forever()}
	stop := r.start()
	r.waitFor("three connections", func() bool { return r.d.counts().logs >= 3 })
	if h := r.f.Health(); h.Stuck {
		t.Errorf("health = %+v", h)
	}
	stop()
	if got := r.types(); len(got) != 0 {
		t.Errorf("types = %v", got)
	}
}

func TestQuietOff(t *testing.T) {
	r := quietRig(t, time.Minute, time.Minute)
	r.d.repeatLog = &logScript{lines: []string{lineA}, hold: forever()}
	stop := r.start()
	time.Sleep(200 * time.Millisecond)
	if n := r.d.counts().logs; n != 1 {
		t.Errorf("connections = %d, want 1", n)
	}
	stop()
}

// Skipped lines count too: the stream is alive while it calls back.
func TestQuietRearmedByLines(t *testing.T) {
	r := quietRig(t, time.Minute, time.Minute)
	r.f.QuietAfter = 250 * time.Millisecond
	lines := append(slices.Repeat([]string{lineA}, 30), ln(20, ackMsg2))
	r.d.logScripts = []logScript{{lines: lines, pace: 20 * time.Millisecond, hold: forever()}}
	stop := r.start()
	r.waitTypes(1)
	if n := r.d.counts().logs; n != 1 {
		t.Errorf("connections = %d, want 1", n)
	}
	stop()
}

// holdRing holds the callback of the first new line under way until release,
// which is also run when the test fails early (register start's stop first).
func (r *rig) holdRing() (release func()) {
	r.f.Lines.mu.Lock()
	var once sync.Once
	return func() { once.Do(r.f.Lines.mu.Unlock) }
}

// A line under way at the limit is stored once; its connection is closed only
// a whole limit after the callback ended.
func TestQuietLineAtLimitOnce(t *testing.T) {
	r := quietRig(t, time.Minute, time.Minute)
	const limit = 200 * time.Millisecond
	r.f.QuietAfter = limit
	r.f.Lines = &LogRing{Size: 10}
	lineB := ln(3600, ackMsg2)
	r.d.logScripts = []logScript{{lines: []string{lineA, lineB}, hold: forever()}}
	r.d.repeatLog = &logScript{lines: []string{lineA, lineB}, hold: forever()}
	release := r.holdRing()
	stop := r.start()
	t.Cleanup(release) // runs before the stop
	r.waitFor("first connection", func() bool { return r.d.counts().logs == 1 })
	time.Sleep(limit * 9 / 4)
	if r.d.logClosed(0) {
		t.Error("closed while its callback ran")
	}
	released := time.Now()
	release()
	r.waitFor("connection closed", func() bool { return r.d.logClosed(0) })
	if d := time.Since(released); d < limit {
		t.Errorf("closed %v after the callback ended, want %v", d, limit)
	}
	r.waitFor("third connection", func() bool { return r.d.counts().logs >= 3 })
	stop()
	if got := r.types(); !slices.Equal(got, []string{DHCPAck}) {
		t.Errorf("types = %v", got)
	}
}

// A die seen while a log callback runs closes the log only after it ended.
func TestWitnessWaitsForCallback(t *testing.T) {
	r := quietRig(t, time.Minute, time.Minute)
	const wait = 100 * time.Millisecond
	shortWitness(t, wait)
	r.f.Lines = &LogRing{Size: 10}
	events, feed := liveEvents()
	r.d.evScripts = []evScript{events}
	r.d.logScripts = []logScript{{lines: []string{lineA, ln(20, ackMsg2)}, hold: forever()}}
	release := r.holdRing()
	stop := r.start()
	t.Cleanup(release)
	r.waitFor("streams", func() bool { return r.d.counts().logs == 1 })
	feed <- dockerEvent("die", t0.Add(time.Hour+time.Second))
	r.waitFor("died", func() bool { return r.count(Died) == 1 })
	time.Sleep(3 * wait)
	if r.d.logClosed(0) {
		t.Error("closed while its callback ran")
	}
	released := time.Now()
	release()
	r.waitFor("connection closed", func() bool { return r.d.logClosed(0) })
	if d := time.Since(released); d < wait {
		t.Errorf("closed %v after the callback ended, want %v", d, wait)
	}
	stop()
}

func TestQuietHungLogRotated(t *testing.T) {
	r := quietRig(t, time.Minute, time.Minute)
	r.f.QuietAfter = 200 * time.Millisecond
	r.d.logScripts = []logScript{{lines: []string{lineA}, hold: forever()}}
	r.d.repeatLog = &logScript{lines: []string{ln(30, ackMsg3)}, hold: forever()}
	stop := r.start()
	r.waitFor("third connection", func() bool { return r.d.counts().logs >= 3 })
	stop()
	if got, want := r.types(), []string{StreamHung, Gap, DHCPAck}; !slices.Equal(got, want) {
		t.Fatalf("types = %v, want %v", got, want)
	}
	if g := r.gaps(); g[0].Reason != GapLogRotated {
		t.Errorf("gap = %+v", g)
	}
}

func TestSilentEmptyLogHealthy(t *testing.T) {
	r := quietRig(t, 30*time.Millisecond, time.Minute)
	stop := r.start()
	r.waitFor("read", func() bool { _, done := r.d.reads(); return done >= 1 })
	time.Sleep(100 * time.Millisecond)
	if h := r.f.Health(); h.Stuck {
		t.Errorf("health = %+v", h)
	}
	if n := r.d.counts().logs; n != 1 {
		t.Errorf("connections = %d, want 1", n)
	}
	stop()
	if want := t0.Add(9 * time.Second); !r.d.readSince[0].Equal(want) {
		t.Errorf("read since = %v, want %v", r.d.readSince[0], want)
	}
}

// shortProof sets hungProof; like shortWitness, call it before start.
func shortProof(t *testing.T, d time.Duration) {
	old := hungProof
	t.Cleanup(func() { hungProof = old })
	hungProof = d
}

// A line written during the bounded read is found by it before the stream has
// called back: that is not a stuck stream.
func TestSilentLineRacesRead(t *testing.T) {
	shortProof(t, 250*time.Millisecond)
	r := quietRig(t, 30*time.Millisecond, time.Minute)
	r.d.read = readScript{lines: []string{lineA}}
	gate := make(chan struct{})
	r.d.logScripts = []logScript{{gate: gate, lines: []string{ln(3600, ackMsg2)}, hold: forever()}}
	stop := r.start()
	healthy := func(d time.Duration) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(time.Millisecond) {
			if h := r.f.Health(); h.Stuck {
				t.Fatalf("health = %+v", h)
			}
		}
	}
	r.waitFor("read", func() bool { _, done := r.d.reads(); return done >= 1 })
	healthy(20 * time.Millisecond)
	close(gate)
	healthy(300 * time.Millisecond) // past the grace
	r.waitTypes(1)
	if n := r.d.counts().logs; n != 1 || r.d.logClosed(0) {
		t.Errorf("connections = %d, closed = %v", n, r.d.logClosed(0))
	}
	stop()
}

func TestSilentStuck(t *testing.T) {
	const since = "the log stream of dhcpd delivers nothing since 10 Dec 2026, 11:00:00 UTC, "
	for name, c := range map[string]struct {
		read readScript
		want string
	}{
		"line":   {readScript{lines: []string{lineA}}, since + "though Docker has lines"},
		"error":  {readScript{err: errors.New("boom")}, since + "and reading the log failed: boom"},
		"blocks": {readScript{block: true}, since + "and reading the log failed: context deadline exceeded"},
	} {
		t.Run(name, func(t *testing.T) {
			shortProof(t, 50*time.Millisecond)
			r := quietRig(t, 100*time.Millisecond, 50*time.Millisecond)
			r.f.Backoff = func(int) time.Duration { return time.Hour } // until woken
			r.d.read = c.read
			r.d.logScripts = []logScript{{hold: forever()}, {lines: []string{lineA, ln(20, ackMsg2)}, hold: forever()}}
			stop := r.start()
			r.waitFor("stuck", func() bool { return r.f.Health().Stuck })
			if h := r.f.Health(); h.Problem != c.want {
				t.Errorf("problem = %q, want %q", h.Problem, c.want)
			}
			r.waitFor("closed", func() bool {
				r.d.mu.Lock()
				defer r.d.mu.Unlock()
				return r.d.logCtxs[0].Err() != nil
			})
			r.f.wake <- struct{}{}
			r.waitTypes(2)
			if h := r.f.Health(); h.Stuck {
				t.Errorf("health after delivery = %+v", h)
			}
			stop()
			if got, want := r.types(), []string{StreamHung, DHCPAck}; !slices.Equal(got, want) {
				t.Errorf("types = %v, want %v", got, want)
			}
		})
	}
}

func TestSilentStreamDeliversDuringRead(t *testing.T) {
	r := quietRig(t, 30*time.Millisecond, 200*time.Millisecond)
	r.d.read = readScript{block: true}
	gate := make(chan struct{})
	r.d.logScripts = []logScript{{gate: gate, lines: []string{ln(3600, ackMsg2)}, hold: forever()}}
	stop := r.start()
	r.waitFor("read", func() bool { n, _ := r.d.reads(); return n >= 1 })
	close(gate)
	r.waitTypes(1)
	r.waitFor("read end", func() bool { _, done := r.d.reads(); return done >= 1 })
	time.Sleep(100 * time.Millisecond)
	if h := r.f.Health(); h.Stuck {
		t.Errorf("health = %+v", h)
	}
	if n := r.d.counts().logs; n != 1 {
		t.Errorf("connections = %d, want 1", n)
	}
	stop()
}

func TestFirstRunEmptyLogHealthy(t *testing.T) {
	r := quietRig(t, 30*time.Millisecond, time.Minute)
	if err := os.Remove(r.cursor); err != nil {
		t.Fatal(err)
	}
	stop := r.start()
	r.waitFor("read", func() bool { _, done := r.d.reads(); return done >= 1 })
	if h := r.f.Health(); h.Stuck {
		t.Errorf("health = %+v", h)
	}
	stop()
	if g := r.gaps(); len(r.events()) != 1 || len(g) != 1 || g[0].Reason != GapNoCursor {
		t.Errorf("types = %v, gaps = %+v", r.types(), g)
	}
}

func TestQuietStopDuringWaits(t *testing.T) {
	for name, c := range map[string]struct {
		silent time.Duration
		lines  []string
		at     int // seconds of the last position
		read   readScript
	}{
		"waiting silent":          {time.Minute, []string{ln(20, ackMsg2)}, 20, readScript{block: true}},
		"during the bounded read": {20 * time.Millisecond, nil, 10, readScript{block: true}},
		"during the grace":        {20 * time.Millisecond, nil, 10, readScript{lines: []string{lineA}}},
	} {
		t.Run(name, func(t *testing.T) {
			grace := !c.read.block
			shortProof(t, 30*time.Second)
			r := quietRig(t, c.silent, 30*time.Second)
			r.f.QuietAfter = time.Hour
			r.f.Lines = &LogRing{Size: 10}
			r.d.read = c.read
			r.d.logScripts = []logScript{{lines: c.lines, hold: forever()}}
			stop := r.start()
			r.waitFor("waiting", func() bool {
				if grace {
					_, done := r.d.reads()
					return done == 1
				}
				if c.lines == nil {
					n, _ := r.d.reads()
					return n == 1
				}
				return r.ringLen() == 1
			})
			if grace {
				time.Sleep(50 * time.Millisecond) // into the wait
				if h := r.f.Health(); h.Stuck || r.d.logClosed(0) {
					t.Errorf("judged without grace: %+v", h)
				}
			}
			begun := time.Now()
			if err := stop(); err != nil {
				t.Fatal(err)
			}
			if d := time.Since(begun); d > time.Second {
				t.Errorf("stop took %v", d)
			}
			if got, want := r.loadCursor().LogTime, t0.Add(time.Duration(c.at)*time.Second); !got.Equal(want) {
				t.Errorf("cursor = %v, want %v", got, want)
			}
		})
	}
}

func TestStreamHungEventShape(t *testing.T) {
	now := t0.Add(time.Hour)
	last := t0.Add(1500 * time.Millisecond)
	for _, c := range []struct {
		stream string
		last   time.Time
		detail string
		raw    string
		line   string
	}{
		{"log", last, `{"found":"2026-12-10T11:00:00Z","last":"2026-12-10T10:00:01.5Z","stream":"log"}`,
			"stream-hung log 2026-12-10T10:00:01.5Z",
			"the dhcpd log stream had stopped delivering; last delivery 10 Dec 2026, 10:00:01 UTC; reopened"},
		{"docker", time.Time{}, `{"found":"2026-12-10T11:00:00Z","last":null,"stream":"docker"}`,
			"stream-hung docker null",
			"the Docker event stream had stopped delivering; last delivery unknown; reopened"},
	} {
		got := StreamHungEvent(now, c.stream, c.last)
		if got.Type != "stream-hung" || got.Source != SourcePublisher || !got.Time.Equal(now) || got.Time.Location() != time.UTC {
			t.Errorf("%s: event = %+v", c.stream, got)
		}
		if got.ID != ID(now, c.raw) {
			t.Errorf("%s: id = %s", c.stream, got.ID)
		}
		if string(got.Detail) != c.detail {
			t.Errorf("%s: detail = %s", c.stream, got.Detail)
		}
		if got.Line != c.line || strings.Contains(got.Line, "\n") {
			t.Errorf("%s: line = %q", c.stream, got.Line)
		}
	}
}

func (r *rig) ringLen() int {
	lines, _ := r.f.Lines.Since(0)
	return len(lines)
}

// shortWitness shortens witnessWait; call it before start, so that it is
// restored after the follower stopped.
func shortWitness(t *testing.T, d time.Duration) {
	old := witnessWait
	t.Cleanup(func() { witnessWait = old })
	witnessWait = d
}

func (f *fakeDocker) setState(st helperproto.State) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state = st
}

func (f *fakeDocker) pushLog(sc logScript) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logScripts = append(f.logScripts, sc)
}

func (f *fakeDocker) eventConns() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.evSince)
}

// logClosed reports whether log connection i was opened and then cancelled.
func (f *fakeDocker) logClosed(i int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.logCtxs) > i && f.logCtxs[i].Err() != nil
}

// liveEvents is an event stream that stays open and delivers what is fed.
func liveEvents() (evScript, chan helperproto.DockerEvent) {
	feed := make(chan helperproto.DockerEvent)
	return evScript{feed: feed, hold: forever()}, feed
}

func dockerEvent(action string, at time.Time) helperproto.DockerEvent {
	return helperproto.DockerEvent{Action: action, Time: at, ContainerID: "c1"}
}

var (
	tStop  = t0.Add(5 * time.Minute)
	tStart = t0.Add(6 * time.Minute)

	stoppedState = helperproto.State{ID: "c1", StartedAt: t0, FinishedAt: tStop}
	againState   = helperproto.State{ID: "c1", Running: true, StartedAt: tStart, FinishedAt: tStop}
)

func (r *rig) wantTypes(want ...string) {
	r.t.Helper()
	if got := r.types(); !slices.Equal(got, want) {
		r.t.Errorf("types = %v, want %v", got, want)
	}
}

// hungRig runs a follower whose first event stream stays silent, then ends the
// log stream with dhcpd stopped.
func hungRig(t *testing.T, second evScript) (*rig, func() error) {
	t.Helper()
	r := quietRig(t, time.Minute, time.Minute)
	shortWitness(t, 200*time.Millisecond)
	end := make(chan struct{})
	r.d.logScripts = []logScript{{lines: []string{lineA}, hold: end}, {lines: []string{lineA, ln(400, ackMsg2)}, hold: forever()}}
	r.d.evScripts = []evScript{{hold: forever()}, second}
	stop := r.start()
	r.waitFor("streams", func() bool { return r.d.eventConns() == 1 && r.d.counts().logs == 1 })
	r.d.setState(stoppedState)
	close(end)
	r.waitFor("inspect after the log end", func() bool { return r.d.counts().inspects >= 3 })
	return r, stop
}

func TestHungEventsAcrossRestart(t *testing.T) {
	second, feed := liveEvents()
	second.events = []helperproto.DockerEvent{dockerEvent("die", tStop)}
	r, stop := hungRig(t, second)
	r.waitFor("died", func() bool { return r.count(Died) == 1 })
	r.d.setState(againState)
	feed <- dockerEvent("start", tStart)
	r.waitFor("lines", func() bool { return r.count(DHCPAck) == 1 })
	time.Sleep(100 * time.Millisecond) // past ReplayWait
	stop()
	r.wantTypes(StreamHung, Died, DHCPAck)
	var d struct{ Stream, Last string }
	if ev := r.events(); len(ev) > 0 {
		if err := json.Unmarshal(ev[0].Detail, &d); err != nil || d.Stream != "docker" || d.Last != "2026-12-10T10:00:00Z" {
			t.Errorf("detail = %s", ev[0].Detail)
		}
	}
}

func TestHungEventsEmptyReplay(t *testing.T) {
	r, stop := hungRig(t, evScript{hold: forever()})
	r.d.setState(againState)
	r.waitTypes(4)
	stop()
	got := r.types()
	if i := slices.Index(got, DHCPAck); i < 0 {
		t.Fatalf("types = %v", got)
	} else if got = slices.Delete(got, i, i+1); !slices.Equal(got, []string{StreamHung, Gap, Died}) {
		t.Fatalf("docker types = %v", got)
	}
	if g := r.gaps(); g[0].Reason != GapDockerEvents {
		t.Errorf("gap = %+v", g)
	}
}

func TestMissedStartWhileStopped(t *testing.T) {
	r := quietRig(t, time.Minute, time.Minute)
	r.f.QuietAfter = 200 * time.Millisecond
	r.saveCursor(Cursor{ContainerID: "c1", LogTime: t0.Add(10 * time.Second), LogHash: lineHash(ackMsg), EventTime: tStop})
	r.d.state = stoppedState
	r.d.logScripts = []logScript{{lines: []string{lineA}}, {lines: []string{lineA, ln(400, ackMsg2)}, hold: forever()}}
	stop := r.start()
	r.waitFor("waiting", func() bool { return r.d.counts().inspects >= 3 })
	r.d.setState(againState)
	r.waitFor("lines", func() bool { return r.count(DHCPAck) == 1 })
	r.waitFor("gap", func() bool { return r.count(Gap) == 1 })
	stop()
	if n := r.count(StreamHung); n != 1 {
		t.Errorf("types = %v", r.types())
	}
}

func TestStoppedQuietNoReport(t *testing.T) {
	r := quietRig(t, time.Minute, time.Minute)
	r.f.QuietAfter = 40 * time.Millisecond
	r.f.Backoff = func(int) time.Duration { return time.Hour } // a reopen must not wait
	r.saveCursor(Cursor{ContainerID: "c1", LogTime: t0.Add(10 * time.Second), LogHash: lineHash(ackMsg), EventTime: tStop})
	r.d.state = stoppedState
	r.d.logScripts = []logScript{{lines: []string{lineA}}}
	stop := r.start()
	r.waitFor("reopens", func() bool { return r.d.eventConns() >= 4 })
	stop()
	r.wantTypes()
	if n := r.d.counts().logs; n != 1 {
		t.Errorf("log connections = %d, want 1", n)
	}
}

func TestDieWhileLogHangs(t *testing.T) {
	r := quietRig(t, time.Minute, time.Minute)
	shortWitness(t, 100*time.Millisecond)
	events, feed := liveEvents()
	r.d.evScripts = []evScript{events}
	r.d.logScripts = []logScript{{lines: []string{lineA}, hold: forever()}}
	r.d.repeatLog = &logScript{lines: []string{lineA, ln(20, ackMsg2)}, hold: forever()}
	r.f.Backoff = func(int) time.Duration { return time.Hour } // a reopen must not wait
	stop := r.start()
	r.waitFor("streams", func() bool { return r.d.counts().logs == 1 })
	feed <- dockerEvent("die", t0.Add(time.Hour+time.Second))
	r.waitFor("lines", func() bool { return r.count(DHCPAck) == 1 })
	stop()
	r.wantTypes(Died, StreamHung, DHCPAck)
}

func TestReplayedDieKeepsLog(t *testing.T) {
	r := quietRig(t, time.Minute, time.Minute)
	shortWitness(t, 50*time.Millisecond)
	events, feed := liveEvents()
	r.d.evScripts = []evScript{events}
	r.d.logScripts = []logScript{{lines: []string{lineA}, hold: forever()}}
	stop := r.start()
	r.waitFor("streams", func() bool { return r.d.counts().logs == 1 })
	feed <- dockerEvent("die", t0.Add(5*time.Second)) // older than the log connection
	r.waitFor("died", func() bool { return r.count(Died) == 1 })
	time.Sleep(200 * time.Millisecond)
	if r.d.logClosed(0) || r.d.counts().logs != 1 {
		t.Errorf("log connections = %d, want 1", r.d.counts().logs)
	}
	stop()
}

func TestNormalRestartsNoReport(t *testing.T) {
	r := quietRig(t, time.Minute, time.Minute)
	shortWitness(t, 200*time.Millisecond)
	events, feed := liveEvents()
	r.d.evScripts = []evScript{events}
	end := forever()
	r.d.logScripts = []logScript{{hold: end}}
	stop := r.start()
	r.waitFor("streams", func() bool { return r.d.counts().logs == 1 && r.d.eventConns() == 1 })
	finished := time.Time{}
	for i := 1; i <= 10; i++ {
		// after the log openings (t0+1h), so that the die witness is armed
		finished = t0.Add(time.Hour + time.Duration(i)*time.Minute)
		started := finished.Add(time.Second)
		r.d.setState(helperproto.State{ID: "c1", StartedAt: t0, FinishedAt: finished})
		feed <- dockerEvent("die", finished)
		close(end)
		r.waitFor("died", func() bool { return r.count(Died) == i })
		end = forever()
		r.d.pushLog(logScript{hold: end})
		r.d.setState(helperproto.State{ID: "c1", Running: true, StartedAt: started, FinishedAt: finished})
		feed <- dockerEvent("start", started)
		r.waitFor("log followed", func() bool { return r.d.counts().logs == i+1 })
	}
	time.Sleep(300 * time.Millisecond) // past the last witness waits
	if r.count(Died) != 10 || len(r.events()) != 10 {
		t.Errorf("types = %v", r.types())
	}
	if l, e := r.d.counts().logs, r.d.eventConns(); l != 11 || e != 1 || r.d.logClosed(10) {
		t.Errorf("connections: log %d, events %d", l, e)
	}
	stop()
}

func TestDieThenQuickRestart(t *testing.T) {
	r := quietRig(t, time.Minute, time.Minute)
	shortWitness(t, 100*time.Millisecond)
	events, feed := liveEvents()
	r.d.evScripts = []evScript{events}
	end := forever()
	r.d.logScripts = []logScript{{hold: end}, {hold: forever()}}
	stop := r.start()
	r.waitFor("streams", func() bool { return r.d.counts().logs == 1 })
	feed <- dockerEvent("die", t0.Add(time.Hour+time.Second))
	r.waitFor("died", func() bool { return r.count(Died) == 1 })
	close(end)
	r.waitFor("second connection", func() bool { return r.d.counts().logs == 2 })
	time.Sleep(250 * time.Millisecond)
	if r.d.logClosed(1) {
		t.Error("the new connection was closed")
	}
	r.f.reopenLog <- 1 // a late number of the connection before
	time.Sleep(100 * time.Millisecond)
	if r.d.logClosed(1) || r.d.counts().logs != 2 {
		t.Error("the new connection was closed by an old number")
	}
	stop()
}

func TestRecreatedWhileEventsHang(t *testing.T) {
	r := quietRig(t, time.Minute, time.Minute)
	shortWitness(t, 100*time.Millisecond)
	end := forever()
	r.d.logScripts = []logScript{{lines: []string{lineA}, hold: end}, {lines: []string{ln(400, ackMsg2)}, hold: forever()}}
	r.d.evScripts = []evScript{{hold: forever()}, {hold: forever()}}
	stop := r.start()
	r.waitFor("streams", func() bool { return r.d.eventConns() == 1 && r.d.counts().logs == 1 })
	r.d.setState(helperproto.State{ID: "c2", Running: true, StartedAt: tStart})
	close(end)
	r.waitFor("lines", func() bool { return r.count(DHCPAck) == 1 })
	r.waitFor("events reopened", func() bool { return r.d.eventConns() == 2 })
	time.Sleep(150 * time.Millisecond) // past ReplayWait
	stop()
	r.wantTypes(Gap, DHCPAck)
	if g := r.gaps(); len(g) != 1 || g[0].Reason != GapContainerRecreate {
		t.Errorf("gaps = %+v", g)
	}
}

func TestForcedRecreatedNoReport(t *testing.T) {
	r := quietRig(t, time.Minute, time.Minute)
	r.f.QuietAfter = 200 * time.Millisecond
	r.d.logScripts = []logScript{{lines: []string{lineA}, hold: forever()}, {lines: []string{ln(400, ackMsg2)}, hold: forever()}}
	stop := r.start()
	r.waitFor("first connection", func() bool { return r.d.counts().logs == 1 })
	r.d.setState(helperproto.State{ID: "c2", Running: true, StartedAt: tStart})
	r.waitFor("lines", func() bool { return r.count(DHCPAck) == 1 })
	stop()
	r.wantTypes(Gap, DHCPAck)
	if g := r.gaps(); len(g) != 1 || g[0].Reason != GapContainerRecreate {
		t.Errorf("gaps = %+v", g)
	}
}

func TestStopDuringWitnessWaits(t *testing.T) {
	for _, name := range []string{"check of the event stream", "check of the log", "waiting for a start"} {
		t.Run(name, func(t *testing.T) {
			r := quietRig(t, time.Minute, time.Minute)
			shortWitness(t, time.Hour)
			r.f.QuietAfter = time.Hour
			events, feed := liveEvents()
			r.d.evScripts = []evScript{events}
			end := forever()
			r.d.logScripts = []logScript{{hold: end}}
			stop := r.start()
			r.waitFor("streams", func() bool { return r.d.counts().logs == 1 && r.d.eventConns() == 1 })
			switch name {
			case "check of the log":
				feed <- dockerEvent("die", t0.Add(time.Hour+time.Second))
				r.waitFor("died", func() bool { return r.count(Died) == 1 })
			default:
				r.d.setState(stoppedState)
				close(end)
				r.waitFor("inspect", func() bool { return r.d.counts().inspects >= 3 })
			}
			time.Sleep(50 * time.Millisecond) // into the wait
			begun := time.Now()
			if err := stop(); err != nil {
				t.Fatal(err)
			}
			if d := time.Since(begun); d > time.Second {
				t.Errorf("stop took %v", d)
			}
		})
	}
}

// clockRig is a quietRig with a clock that advance moves on.
func clockRig(t *testing.T) (r *rig, advance func(time.Duration)) {
	r = quietRig(t, time.Minute, time.Minute)
	var off atomic.Int64
	r.f.Now = func() time.Time { return t0.Add(time.Hour + time.Duration(off.Load())) }
	return r, func(d time.Duration) { off.Add(int64(d)) }
}

func TestHealthBlockedHandler(t *testing.T) {
	for loop, what := range map[string]string{"logs": "a log line", "events": "a Docker event"} {
		t.Run(loop, func(t *testing.T) {
			r, advance := clockRig(t)
			if loop == "logs" {
				r.d.logScripts = []logScript{{lines: []string{lineA}, hold: forever()}}
			} else {
				r.d.evScripts = []evScript{{events: []helperproto.DockerEvent{dockerEvent("die", t0.Add(time.Minute))}, hold: forever()}}
			}
			entered, gate := make(chan struct{}), make(chan struct{})
			var once, opened sync.Once
			release := func() { opened.Do(func() { close(gate) }) }
			r.f.onHandle = func(l string) {
				if l == loop {
					once.Do(func() { close(entered); <-gate })
				}
			}
			stop := r.start()
			t.Cleanup(release) // runs before the stop
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("nothing handled")
			}
			advance(stuckAfter - time.Second)
			if h := r.f.Health(); h.Stuck {
				t.Errorf("health before the limit = %+v", h)
			}
			advance(time.Second)
			want := Health{Stuck: true, Problem: "the follower is blocked on " + what + " since 10 Dec 2026, 11:00:00 UTC"}
			if h := r.f.Health(); h != want {
				t.Errorf("health = %+v, want %+v", h, want)
			}
			release()
			r.waitFor("released", func() bool { return !r.f.Health().Stuck })
			stop()
		})
	}
}

// Waiting for the next line or event is not being blocked.
func TestHealthIdleNotBlocked(t *testing.T) {
	r, advance := clockRig(t)
	r.d.logScripts = []logScript{{lines: []string{lineA, ln(20, ackMsg2)}, hold: forever()}}
	r.d.evScripts = []evScript{{events: []helperproto.DockerEvent{dockerEvent("die", t0.Add(time.Minute))}, hold: forever()}}
	stop := r.start()
	r.waitTypes(2)
	advance(2 * stuckAfter)
	r.waitFor("idle", func() bool { return !r.f.Health().Stuck })
	stop()
}

func TestHealthOrder(t *testing.T) {
	old := t0.Add(-stuckAfter)
	f := &Follower{
		Target:    "dhcpd",
		Now:       func() time.Time { return t0 },
		failSince: map[string]time.Time{"events": old},
		failErr:   map[string]string{"events": "docker down"},
		stuck:     stuckState{problem: "the log stream is stuck"},
		busy:      map[string]time.Time{"logs": old, "events": old},
	}
	for _, c := range []struct {
		want  string
		clear func()
	}{
		{"docker inspect of dhcpd failing", func() { delete(f.failSince, "events") }},
		{"the log stream is stuck", func() { f.stuck = stuckState{} }},
		{"the follower is blocked on a log line", func() { delete(f.busy, "logs") }},
		{"the follower is blocked on a Docker event", func() { delete(f.busy, "events") }},
	} {
		if h := f.Health(); !h.Stuck || !strings.HasPrefix(h.Problem, c.want) {
			t.Errorf("health = %+v, want %q", h, c.want)
		}
		c.clear()
	}
	if h := f.Health(); h.Stuck {
		t.Errorf("health = %+v", h)
	}
}

// A healthy stream closed on the quiet limit, and a reopening that fails once:
// a line written after the close is not one the closed stream should have had.
func TestQuietDelayedReopenNoReport(t *testing.T) {
	r, advance := clockRig(t)
	r.f.QuietAfter = 200 * time.Millisecond
	r.d.logScripts = []logScript{
		{lines: []string{lineA}, hold: forever()},
		{do: func() { advance(10 * time.Second) }, err: errors.New("docker down")},
		{lines: []string{lineA, ln(3601, ackMsg2)}, hold: forever()},
	}
	stop := r.start()
	r.waitFor("line", func() bool { return r.count(DHCPAck) == 1 })
	stop()
	r.wantTypes(DHCPAck)
}

// The same for the event stream, delayed by a failing inspect.
func TestEventsDelayedReopenNoReport(t *testing.T) {
	r, advance := clockRig(t)
	var fail atomic.Bool
	r.f.Backoff = func(int) time.Duration {
		if fail.CompareAndSwap(true, false) {
			advance(10 * time.Second)
		}
		return 0
	}
	die := dockerEvent("die", t0.Add(time.Hour+time.Second))
	r.d.evScripts = []evScript{{hold: forever()}, {events: []helperproto.DockerEvent{die}, hold: forever()}}
	r.d.logScripts = []logScript{{hold: forever()}}
	stop := r.start()
	r.waitFor("streams", func() bool { return r.d.counts().logs == 1 && r.d.eventConns() == 1 })
	fail.Store(true)
	r.d.mu.Lock()
	r.d.inspectFail = 1
	r.d.mu.Unlock()
	r.f.reopenEventStream()
	r.waitFor("died", func() bool { return r.count(Died) == 1 })
	stop()
	r.wantTypes(Died)
}
