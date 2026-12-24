package dhcpevent

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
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

func TestQuietLineAtLimitOnce(t *testing.T) {
	r := quietRig(t, time.Minute, time.Minute)
	r.f.QuietAfter = 50 * time.Millisecond
	r.f.Lines = &LogRing{Size: 10}
	lineB := ln(3600, ackMsg2)
	r.d.logScripts = []logScript{{lines: []string{lineA, lineB}}}
	r.d.repeatLog = &logScript{lines: []string{lineA, lineB}, hold: forever()}
	r.f.Lines.mu.Lock() // holds the callback of line B under way
	var unlocked bool
	unlock := func() {
		if !unlocked {
			unlocked = true
			r.f.Lines.mu.Unlock()
		}
	}
	stop := r.start()
	t.Cleanup(unlock) // runs before the stop
	r.waitFor("connection closed", func() bool {
		r.d.mu.Lock()
		defer r.d.mu.Unlock()
		return len(r.d.logCtxs) > 0 && r.d.logCtxs[0].Err() != nil
	})
	unlock()
	r.waitFor("third connection", func() bool { return r.d.counts().logs >= 3 })
	stop()
	if got := r.types(); !slices.Equal(got, []string{DHCPAck}) {
		t.Errorf("types = %v", got)
	}
	if !slices.Contains(r.d.refused, lineB) {
		t.Errorf("the callback did not end the closed connection: %v", r.d.refused)
	}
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

func TestSilentStuck(t *testing.T) {
	const since = "the log stream of dhcpd delivers nothing since 2026-12-10T11:00:00Z, "
	for name, c := range map[string]struct {
		read readScript
		want string
	}{
		"line":   {readScript{lines: []string{lineA}}, since + "though Docker has lines"},
		"error":  {readScript{err: errors.New("boom")}, since + "and reading the log failed: boom"},
		"blocks": {readScript{block: true}, since + "and reading the log failed: context deadline exceeded"},
	} {
		t.Run(name, func(t *testing.T) {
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
	}{
		"waiting silent":          {time.Minute, []string{ln(20, ackMsg2)}, 20},
		"during the bounded read": {20 * time.Millisecond, nil, 10},
	} {
		t.Run(name, func(t *testing.T) {
			r := quietRig(t, c.silent, 30*time.Second)
			r.f.QuietAfter = time.Hour
			r.f.Lines = &LogRing{Size: 10}
			r.d.read = readScript{block: true}
			r.d.logScripts = []logScript{{lines: c.lines, hold: forever()}}
			stop := r.start()
			r.waitFor("waiting", func() bool {
				if c.lines == nil {
					n, _ := r.d.reads()
					return n == 1
				}
				return r.ringLen() == 1
			})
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
			"the dhcpd log stream had stopped delivering; last delivery 2026-12-10T10:00:01Z; reopened"},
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
