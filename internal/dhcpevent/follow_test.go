package dhcpevent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
)

type logScript struct {
	lines []string
	hold  chan struct{} // when set, the stream stays open until closed
	gate  chan struct{} // when set, lines are delivered only after it is closed
	pace  time.Duration // pause before each line
	do    func()        // when set, called at the opening
	err   error         // what the stream ends with
}

// readScript is what LogLines does: its lines, then err; block waits for ctx.
type readScript struct {
	lines []string
	err   error
	block bool
}

type evScript struct {
	events []helperproto.DockerEvent
	hold   chan struct{}
	wait   chan struct{}                // when set, events are delivered only after it is closed
	feed   chan helperproto.DockerEvent // live events while the stream is held
}

type fakeDocker struct {
	mu           sync.Mutex
	state        helperproto.State
	inspectFail  int // fail this many Inspect calls
	logScripts   []logScript
	repeatLog    *logScript // when logScripts is empty, every call replays this one
	logSince     []time.Time
	evScripts    []evScript
	evSince      []time.Time
	inspects     int
	inspectBlock bool // Inspect blocks until its ctx ends
	logCtxs      []context.Context
	refused      []string   // lines the callback answered with false
	read         readScript // every LogLines call does this
	readSince    []time.Time
	readsDone    int
}

func (f *fakeDocker) reads() (started, done int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.readSince), f.readsDone
}

func (f *fakeDocker) LogLines(ctx context.Context, c string, since time.Time, fn func(string) bool) error {
	f.mu.Lock()
	f.readSince = append(f.readSince, since)
	sc := f.read
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.readsDone++
		f.mu.Unlock()
	}()
	for _, l := range sc.lines {
		if !fn(l) {
			return nil
		}
	}
	if sc.block {
		<-ctx.Done()
		return ctx.Err()
	}
	return sc.err
}

type callCounts struct{ inspects, logs int }

func (f *fakeDocker) counts() callCounts {
	f.mu.Lock()
	defer f.mu.Unlock()
	return callCounts{f.inspects, len(f.logSince)}
}

func (f *fakeDocker) Inspect(ctx context.Context, c string) (helperproto.State, error) {
	f.mu.Lock()
	f.inspects++
	if f.inspectFail > 0 {
		f.inspectFail--
		f.mu.Unlock()
		return helperproto.State{}, errors.New("docker down")
	}
	if f.inspectBlock {
		f.mu.Unlock()
		<-ctx.Done()
		return helperproto.State{}, ctx.Err()
	}
	st := f.state
	f.mu.Unlock()
	return st, nil
}

func (f *fakeDocker) FollowLogs(ctx context.Context, c string, since time.Time, fn func(string) bool) error {
	f.mu.Lock()
	f.logSince = append(f.logSince, since)
	f.logCtxs = append(f.logCtxs, ctx)
	var sc logScript
	switch {
	case len(f.logScripts) > 0:
		sc = f.logScripts[0]
		f.logScripts = f.logScripts[1:]
	case f.repeatLog != nil:
		sc = *f.repeatLog
	default:
		f.mu.Unlock()
		<-ctx.Done()
		return ctx.Err()
	}
	f.mu.Unlock()
	if sc.do != nil {
		sc.do()
	}
	if sc.gate != nil {
		select {
		case <-sc.gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	for _, l := range sc.lines {
		if sc.pace > 0 {
			select {
			case <-time.After(sc.pace):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if !fn(l) {
			f.mu.Lock()
			f.refused = append(f.refused, l)
			f.mu.Unlock()
			return nil
		}
	}
	if sc.hold != nil {
		select {
		case <-sc.hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return sc.err
}

func (f *fakeDocker) Events(ctx context.Context, c string, since time.Time, fn func(helperproto.DockerEvent) bool) error {
	f.mu.Lock()
	f.evSince = append(f.evSince, since)
	if len(f.evScripts) == 0 {
		f.mu.Unlock()
		<-ctx.Done()
		return ctx.Err()
	}
	sc := f.evScripts[0]
	f.evScripts = f.evScripts[1:]
	f.mu.Unlock()
	if sc.wait != nil {
		select {
		case <-sc.wait:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	for _, e := range sc.events {
		if !fn(e) {
			return nil
		}
	}
	for sc.hold != nil {
		select {
		case e := <-sc.feed: // nil: never
			if !fn(e) {
				return nil
			}
		case <-sc.hold:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

var t0 = time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)

const (
	ackMsg  = "DHCPACK on 192.168.40.5 to aa:bb:cc:dd:ee:ff (laptop) via eth0"
	ackMsg2 = "DHCPACK on 192.168.40.6 to aa:bb:cc:dd:ee:01 (phone) via eth0"
	ackMsg3 = "DHCPACK on 192.168.40.7 to aa:bb:cc:dd:ee:02 (tv) via eth0"
)

func ln(sec int, msg string) string {
	return t0.Add(time.Duration(sec)*time.Second).Format(time.RFC3339Nano) + " " + msg
}

type rig struct {
	t      *testing.T
	d      *fakeDocker
	spool  *Spool
	cursor string
	f      *Follower
}

func newRig(t *testing.T, st helperproto.State) *rig {
	t.Helper()
	dir := t.TempDir()
	sp, err := OpenSpool(filepath.Join(dir, "spool"), SpoolOptions{SegmentMax: 100})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sp.Close() })
	d := &fakeDocker{state: st}
	r := &rig{t: t, d: d, spool: sp, cursor: filepath.Join(dir, "cursor.json")}
	r.f = &Follower{
		Docker: d, Target: "dhcpd", Marker: "Server starting service.", Spool: sp, CursorPath: r.cursor,
		Now:        func() time.Time { return t0.Add(time.Hour) },
		Log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Backoff:    func(int) time.Duration { return 0 },
		ReplayWait: 50 * time.Millisecond,
	}
	return r
}

// run starts the follower; stop cancels it and returns Run's error.
func (r *rig) run() (stop func() error) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.f.Run(ctx) }()
	return func() error {
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(5 * time.Second):
			r.t.Fatal("Run did not return")
			return nil
		}
	}
}

func (r *rig) events() []Event {
	var out []Event
	r.spool.After(0, func(e Event) bool { out = append(out, e); return true })
	return out
}

func (r *rig) types() []string {
	var out []string
	for _, e := range r.events() {
		out = append(out, e.Type)
	}
	return out
}

func (r *rig) waitFor(what string, cond func() bool) {
	r.t.Helper()
	for i := 0; i < 500; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.t.Fatalf("timeout waiting for %s; events: %v", what, r.types())
}

func (r *rig) waitTypes(n int) {
	r.t.Helper()
	r.waitFor("events", func() bool { return len(r.events()) >= n })
}

func (r *rig) gaps() []gapDetail {
	var out []gapDetail
	for _, e := range r.events() {
		if e.Type == Gap {
			var g gapDetail
			if err := json.Unmarshal(e.Detail, &g); err != nil {
				r.t.Fatal(err)
			}
			out = append(out, g)
		}
	}
	return out
}

type gapDetail struct {
	Start  *time.Time `json:"start"`
	End    time.Time  `json:"end"`
	Reason string     `json:"reason"`
}

func (r *rig) count(typ string) int {
	n := 0
	for _, e := range r.events() {
		if e.Type == typ {
			n++
		}
	}
	return n
}

func (r *rig) saveCursor(c Cursor) {
	r.t.Helper()
	if err := SaveCursor(r.cursor, c); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) loadCursor() Cursor {
	r.t.Helper()
	c, ok, err := LoadCursor(r.cursor)
	if err != nil || !ok {
		r.t.Fatalf("cursor: ok=%v err=%v", ok, err)
	}
	return c
}

func TestFirstRunNoCursorGap(t *testing.T) {
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: t0})
	hold := make(chan struct{})
	r.d.logScripts = []logScript{{lines: []string{ln(3601, ackMsg)}, hold: hold}}
	stop := r.run()
	r.waitTypes(2)
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if got := r.types(); len(got) != 2 || got[0] != Gap || got[1] != DHCPAck {
		t.Fatalf("types = %v", got)
	}
	g := r.gaps()
	if len(g) != 1 || g[0].Reason != "no-cursor" || g[0].Start != nil || !g[0].End.Equal(t0.Add(time.Hour)) {
		t.Errorf("gap = %+v", g)
	}
	if !r.d.logSince[0].Equal(t0.Add(time.Hour)) {
		t.Errorf("since = %v, want now", r.d.logSince[0])
	}
	if ev := r.events()[0]; ev.Source != SourcePublisher || ev.ID == "" {
		t.Errorf("gap event = %+v", ev)
	}
}

func TestRestartSameContainerNoGapNoDuplicates(t *testing.T) {
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: t0})
	r.d.logScripts = []logScript{{lines: []string{ln(10, ackMsg), ln(20, ackMsg2)}, hold: make(chan struct{})}}
	r.saveCursor(Cursor{ContainerID: "c1"}) // so the first run is not "no cursor"
	r.f.Now = func() time.Time { return t0.Add(time.Hour) }
	stop := r.run()
	r.waitTypes(2)
	stop()
	c := r.loadCursor()
	if c.ContainerID != "c1" || !c.LogTime.Equal(t0.Add(20*time.Second)) {
		t.Fatalf("cursor = %+v", c)
	}
	// Restart: the log still holds both lines, plus a new one.
	r.d.logScripts = []logScript{{lines: []string{ln(10, ackMsg), ln(20, ackMsg2), ln(30, ackMsg3)}, hold: make(chan struct{})}}
	r.d.logSince = nil
	stop = r.run()
	r.waitTypes(3)
	stop()
	if got := r.types(); len(got) != 3 {
		t.Fatalf("types = %v", got)
	}
	if len(r.gaps()) != 0 {
		t.Errorf("gaps = %+v", r.gaps())
	}
	if want := t0.Add(19 * time.Second); !r.d.logSince[0].Equal(want) {
		t.Errorf("since = %v, want cursor-1s %v", r.d.logSince[0], want)
	}
}

func TestLogRotatedGap(t *testing.T) {
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: t0})
	r.saveCursor(Cursor{ContainerID: "c1", LogTime: t0.Add(20 * time.Second), LogHash: "0123456789abcdef"})
	r.d.logScripts = []logScript{{lines: []string{ln(50, ackMsg)}, hold: make(chan struct{})}}
	stop := r.run()
	r.waitTypes(2)
	stop()
	if got := r.types(); got[0] != Gap || got[1] != DHCPAck {
		t.Fatalf("types = %v", got)
	}
	g := r.gaps()
	if len(g) != 1 || g[0].Reason != "log-rotated" || g[0].Start == nil || !g[0].Start.Equal(t0.Add(20*time.Second)) || !g[0].End.Equal(t0.Add(50*time.Second)) {
		t.Errorf("gap = %+v", g)
	}
}

func TestContainerRecreatedGap(t *testing.T) {
	started := t0.Add(5 * time.Minute)
	r := newRig(t, helperproto.State{ID: "new", Running: true, StartedAt: started})
	r.f.ReplayWait = time.Hour // no replayed start is scripted: the replay timer must not add a docker-events gap
	r.saveCursor(Cursor{ContainerID: "old", LogTime: t0.Add(20 * time.Second), LogHash: "0123456789abcdef"})
	r.d.logScripts = []logScript{{lines: []string{ln(301, ackMsg), ln(302, ackMsg2)}, hold: make(chan struct{})}}
	stop := r.run()
	r.waitTypes(3)
	stop()
	g := r.gaps()
	if len(g) != 1 || g[0].Reason != "container-recreated" || !g[0].Start.Equal(t0.Add(20*time.Second)) || !g[0].End.Equal(started) {
		t.Errorf("gap = %+v", g)
	}
	if !r.d.logSince[0].IsZero() {
		t.Errorf("since = %v, want zero", r.d.logSince[0])
	}
	if c := r.loadCursor(); c.ContainerID != "new" {
		t.Errorf("cursor = %+v", c)
	}
}

func TestStreamEndReconnectNoGapNoDuplicates(t *testing.T) {
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: t0})
	r.saveCursor(Cursor{ContainerID: "c1"})
	r.d.logScripts = []logScript{
		{lines: []string{ln(10, ackMsg)}},                                             // ends at once
		{lines: []string{ln(10, ackMsg), ln(20, ackMsg2)}, hold: make(chan struct{})}, // reconnect re-sends
	}
	stop := r.run()
	r.waitTypes(2)
	time.Sleep(50 * time.Millisecond)
	stop()
	if got := r.types(); len(got) != 2 {
		t.Fatalf("types = %v", got)
	}
	if len(r.gaps()) != 0 {
		t.Errorf("gaps = %+v", r.gaps())
	}
}

func TestDockerDieAndReplay(t *testing.T) {
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: t0})
	r.saveCursor(Cursor{ContainerID: "c1", EventTime: t0})
	die := helperproto.DockerEvent{Action: "die", Time: t0.Add(time.Minute), ContainerID: "c1", ExitCode: 137, HasExit: true}
	r.d.evScripts = []evScript{{events: []helperproto.DockerEvent{die}, hold: make(chan struct{})}}
	stop := r.run()
	r.waitFor("died", func() bool { return r.count(Died) == 1 })
	stop()
	var ev Event
	for _, e := range r.events() {
		if e.Type == Died {
			ev = e
		}
	}
	if ev.Source != SourceDocker || !ev.Time.Equal(die.Time) || string(ev.Detail) != `{"exit_code":137}` {
		t.Errorf("died = %+v detail %s", ev, ev.Detail)
	}
	if c := r.loadCursor(); !c.EventTime.Equal(die.Time) {
		t.Errorf("cursor event time = %v", c.EventTime)
	}
	// Restart: Docker replays the same die.
	r.d.evScripts = []evScript{{events: []helperproto.DockerEvent{die}, hold: make(chan struct{})}}
	r.d.evSince = nil
	stop = r.run()
	r.waitFor("replay read", func() bool { r.d.mu.Lock(); defer r.d.mu.Unlock(); return len(r.d.evScripts) == 0 })
	time.Sleep(50 * time.Millisecond)
	stop()
	if n := r.count(Died); n != 1 {
		t.Errorf("died events = %d, want 1", n)
	}
	if !r.d.evSince[0].Equal(die.Time) {
		t.Errorf("events since = %v", r.d.evSince[0])
	}
}

func TestDieWithoutExitCode(t *testing.T) {
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: t0})
	r.saveCursor(Cursor{ContainerID: "c1", EventTime: t0})
	r.d.evScripts = []evScript{{events: []helperproto.DockerEvent{{Action: "die", Time: t0.Add(time.Minute), ContainerID: "c1"}}, hold: make(chan struct{})}}
	stop := r.run()
	r.waitFor("died", func() bool { return r.count(Died) == 1 })
	stop()
	for _, e := range r.events() {
		if e.Type == Died && len(e.Detail) != 0 && string(e.Detail) != `{}` {
			t.Errorf("detail = %s", e.Detail)
		}
	}
}

func TestStartedWhileUnwatchedGap(t *testing.T) {
	started := t0.Add(10 * time.Minute)
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: started})
	r.saveCursor(Cursor{ContainerID: "c1", EventTime: t0})
	r.d.evScripts = []evScript{{hold: make(chan struct{})}} // nothing replayed
	stop := r.run()
	r.waitFor("gap", func() bool { return r.count(Gap) == 1 })
	stop()
	g := r.gaps()
	if g[0].Reason != "docker-events" || !g[0].Start.Equal(t0) || !g[0].End.Equal(started) {
		t.Errorf("gap = %+v", g[0])
	}
}

func TestStartedReplayedNoGap(t *testing.T) {
	started := t0.Add(10 * time.Minute)
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: started})
	r.saveCursor(Cursor{ContainerID: "c1", EventTime: t0})
	r.d.evScripts = []evScript{{events: []helperproto.DockerEvent{{Action: "start", Time: started.Add(time.Millisecond), ContainerID: "c1"}}, hold: make(chan struct{})}}
	stop := r.run()
	time.Sleep(300 * time.Millisecond) // well past ReplayWait
	stop()
	if n := r.count(Gap); n != 0 {
		t.Errorf("gaps = %+v", r.gaps())
	}
}

func TestCursorSaved(t *testing.T) {
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: t0})
	r.saveCursor(Cursor{ContainerID: "c1"})
	r.d.logScripts = []logScript{{lines: []string{ln(10, ackMsg), ln(11, "some noise line")}, hold: make(chan struct{})}}
	stop := r.run()
	r.waitFor("noise line", func() bool { return r.f.snapshot().LogTime.Equal(t0.Add(11 * time.Second)) })
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	c := r.loadCursor()
	if c.ContainerID != "c1" || !c.LogTime.Equal(t0.Add(11*time.Second)) || len(c.LogHash) != 16 {
		t.Errorf("cursor = %+v", c)
	}
}

func TestSpoolErrorIsReturned(t *testing.T) {
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: t0})
	r.saveCursor(Cursor{ContainerID: "c1"})
	r.spool.Close()
	r.d.logScripts = []logScript{{lines: []string{ln(10, ackMsg)}, hold: make(chan struct{})}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.f.Run(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("Run err = %v (ctx %v), want a spool error", err, ctx.Err())
	}
}

func TestDockerErrorsRetried(t *testing.T) {
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: t0})
	r.saveCursor(Cursor{ContainerID: "c1"})
	r.d.inspectFail = 3
	r.d.logScripts = []logScript{{lines: []string{ln(10, ackMsg)}, hold: make(chan struct{})}}
	stop := r.run()
	r.waitTypes(1)
	if err := stop(); err != nil {
		t.Fatal(err)
	}
}

func TestReplayBaselineFromLogTime(t *testing.T) {
	started := t0.Add(10 * time.Minute)
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: started})
	// A crash left a cursor with the log position but no EventTime.
	r.saveCursor(Cursor{ContainerID: "c1", LogTime: t0.Add(time.Minute), LogHash: "0123456789abcdef"})
	r.d.evScripts = []evScript{{hold: make(chan struct{})}}
	stop := r.run()
	r.waitFor("gap", func() bool { return r.count(Gap) >= 1 })
	stop()
	g := r.gaps()
	if len(g) < 1 || g[0].Reason != "docker-events" || !g[0].Start.Equal(t0.Add(time.Minute)) || !g[0].End.Equal(started) {
		t.Errorf("gaps = %+v", g)
	}
	if !r.d.evSince[0].Equal(t0.Add(time.Minute)) {
		t.Errorf("events since = %v", r.d.evSince[0])
	}
}

func TestDiedFromInspect(t *testing.T) {
	fin := t0.Add(5 * time.Minute)
	st := helperproto.State{ID: "c1", Running: false, StartedAt: t0, FinishedAt: fin, ExitCode: 137}
	r := newRig(t, st)
	r.saveCursor(Cursor{ContainerID: "c1", EventTime: t0.Add(time.Minute)})
	r.d.evScripts = []evScript{{hold: make(chan struct{})}}
	stop := r.run()
	r.waitFor("died", func() bool { return r.count(Died) == 1 })
	stop()
	for _, e := range r.events() {
		if e.Type == Died {
			if !e.Time.Equal(fin) || e.Source != SourceDocker || string(e.Detail) != `{"exit_code":137,"from_inspect":true}` ||
				e.ID != ID(fin, "docker die c1 137") {
				t.Errorf("died = %+v detail %s", e, e.Detail)
			}
		}
	}
	if len(r.gaps()) != 0 {
		t.Errorf("gaps = %+v", r.gaps())
	}
	if c := r.loadCursor(); !c.EventTime.Equal(fin) {
		t.Errorf("event time = %v", c.EventTime)
	}
}

func TestDiedReplayedNotDuplicated(t *testing.T) {
	fin := t0.Add(5 * time.Minute)
	r := newRig(t, helperproto.State{ID: "c1", Running: false, StartedAt: t0, FinishedAt: fin, ExitCode: 137})
	r.saveCursor(Cursor{ContainerID: "c1", EventTime: t0.Add(time.Minute)})
	die := helperproto.DockerEvent{Action: "die", Time: fin.Add(time.Millisecond), ContainerID: "c1", ExitCode: 137, HasExit: true}
	r.d.evScripts = []evScript{{events: []helperproto.DockerEvent{die}, hold: make(chan struct{})}}
	stop := r.run()
	r.waitFor("died", func() bool { return r.count(Died) == 1 })
	time.Sleep(300 * time.Millisecond) // well past ReplayWait
	stop()
	if n := r.count(Died); n != 1 {
		t.Errorf("died events = %d, want 1", n)
	}
}

func lateDieRig(t *testing.T, dies ...helperproto.DockerEvent) (*rig, func() error, chan struct{}) {
	fin := t0.Add(5 * time.Minute)
	r := newRig(t, helperproto.State{ID: "c1", Running: false, StartedAt: t0, FinishedAt: fin, ExitCode: 137})
	r.saveCursor(Cursor{ContainerID: "c1", EventTime: t0.Add(time.Minute)})
	gate := make(chan struct{})
	r.d.evScripts = []evScript{{wait: gate, events: dies, hold: make(chan struct{})}}
	return r, r.run(), gate
}

func lateDie(at time.Duration, code int) helperproto.DockerEvent {
	return helperproto.DockerEvent{Action: "die", Time: t0.Add(5*time.Minute + at), ContainerID: "c1", ExitCode: code, HasExit: true}
}

func TestLateDieNotDuplicated(t *testing.T) {
	r, stop, gate := lateDieRig(t, lateDie(time.Millisecond, 137))
	r.waitFor("died", func() bool { return r.count(Died) == 1 })
	close(gate)
	time.Sleep(300 * time.Millisecond)
	stop()
	if n := r.count(Died); n != 1 {
		t.Fatalf("died events = %d, want 1", n)
	}
	for _, e := range r.events() {
		if e.Type == Died && !strings.Contains(string(e.Detail), `"from_inspect":true`) {
			t.Errorf("detail = %s", e.Detail)
		}
	}
}

func TestLateDieOtherDeathKept(t *testing.T) {
	for name, die := range map[string]helperproto.DockerEvent{
		"later":      lateDie(5*time.Second, 137),
		"other code": lateDie(time.Millisecond, 1),
	} {
		r, stop, gate := lateDieRig(t, die)
		r.waitFor(name+" inspect died", func() bool { return r.count(Died) == 1 })
		close(gate)
		r.waitFor(name+" second died", func() bool { return r.count(Died) == 2 })
		stop()
		if n := r.count(Died); n != 2 {
			t.Errorf("%s: died events = %d, want 2", name, n)
		}
	}
}

func TestLateDieOnlyOnce(t *testing.T) {
	r, stop, gate := lateDieRig(t, lateDie(time.Millisecond, 137), lateDie(-200*time.Millisecond, 137))
	r.waitFor("died", func() bool { return r.count(Died) == 1 })
	close(gate)
	r.waitFor("second died", func() bool { return r.count(Died) == 2 })
	time.Sleep(200 * time.Millisecond)
	stop()
	if n := r.count(Died); n != 2 {
		t.Errorf("died events = %d, want 2", n)
	}
}

func TestLateDieAfterStartKept(t *testing.T) {
	start := helperproto.DockerEvent{Action: "start", Time: t0.Add(5*time.Minute + 500*time.Millisecond), ContainerID: "c1"}
	r, stop, gate := lateDieRig(t, start, lateDie(time.Second, 137))
	r.waitFor("inspect died", func() bool { return r.count(Died) == 1 })
	close(gate)
	r.waitFor("second died", func() bool { return r.count(Died) == 2 })
	stop()
	if n := r.count(Died); n != 2 {
		t.Errorf("died events = %d, want 2", n)
	}
}

func TestStoppedContainerWaitsForStartEvent(t *testing.T) {
	r := newRig(t, helperproto.State{ID: "c1", Running: false, StartedAt: t0})
	r.saveCursor(Cursor{ContainerID: "c1", LogTime: t0.Add(10 * time.Second), LogHash: lineHash(ackMsg), EventTime: t0})
	r.d.repeatLog = &logScript{lines: []string{ln(10, ackMsg)}} // ends at once, only the cursor line
	r.f.Backoff = func(int) time.Duration { return 5 * time.Millisecond }
	gate := make(chan struct{})
	start := helperproto.DockerEvent{Action: "start", Time: t0.Add(time.Minute), ContainerID: "c1"}
	r.d.evScripts = []evScript{{wait: gate, events: []helperproto.DockerEvent{start}, hold: make(chan struct{})}}
	stop := r.run()
	defer stop()
	r.waitFor("first stream", func() bool { return r.d.counts().logs >= 1 })
	time.Sleep(100 * time.Millisecond)
	before := r.d.counts()
	time.Sleep(400 * time.Millisecond) // many back-off steps
	if after := r.d.counts(); after != before || after.logs != 1 {
		t.Fatalf("polled while stopped: before %+v after %+v", before, after)
	}
	close(gate)
	r.waitFor("re-stream after the start event", func() bool { return r.d.counts().logs >= 2 })
}

func TestFollowerFeedsLines(t *testing.T) {
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: t0})
	ring := &LogRing{}
	r.f.Lines = ring
	hold := make(chan struct{})
	r.d.logScripts = []logScript{{lines: []string{ln(3601, "noise one"), ln(3602, ackMsg), ln(3603, "noise two")}, hold: hold}}
	stop := r.run()
	r.waitFor("3 lines", func() bool { _, n := ring.Since(0); return n >= 3 })
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	ls, _ := ring.Since(0)
	if len(ls) != 3 || ls[0].Line != "noise one" || ls[1].Line != ackMsg || ls[2].Line != "noise two" {
		t.Fatalf("ring = %v", ls)
	}
	if got := r.count(DHCPAck); got != 1 {
		t.Fatalf("acks = %d, types %v", got, r.types())
	}
	for _, ty := range r.types() {
		if ty != Gap && ty != DHCPAck {
			t.Fatalf("spool holds %v", r.types())
		}
	}
}

func TestCorruptCursorGap(t *testing.T) {
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: t0})
	if err := os.WriteFile(r.cursor, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	stop := r.run()
	r.waitTypes(1)
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	g := r.gaps()
	if len(g) != 1 || g[0].Reason != "cursor-corrupt" || g[0].Start != nil {
		t.Errorf("gap = %+v", g)
	}
	if b, err := os.ReadFile(r.cursor + ".corrupt"); err != nil || string(b) != "{bad" {
		t.Errorf("corrupt copy = %q, %v", b, err)
	}
	if c := r.loadCursor(); c.ContainerID != "c1" {
		t.Errorf("cursor = %+v", c)
	}
}

func TestGapEventShape(t *testing.T) {
	e := GapEvent(t0, nil, t0.Add(time.Second), "x")
	if e.Type != Gap || e.Source != SourcePublisher || e.ID != ID(t0, "gap x null") {
		t.Errorf("event = %+v", e)
	}
	var g gapDetail
	if err := json.Unmarshal(e.Detail, &g); err != nil || g.Reason != "x" || g.Start != nil {
		t.Errorf("detail = %+v, %v", g, err)
	}
}

func TestHealthStuckAfterInspectFails(t *testing.T) {
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: t0})
	var mu sync.Mutex
	now := t0
	r.f.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	r.f.Backoff = func(int) time.Duration { return 10 * time.Millisecond }
	r.d.inspectFail = 1 << 30
	stop := r.run()
	r.waitFor("inspects", func() bool { return r.d.counts().inspects >= 4 })
	if r.f.Health().Stuck {
		t.Fatal("stuck too early")
	}
	mu.Lock()
	now = now.Add(2 * time.Minute)
	mu.Unlock()
	h := r.f.Health()
	if !h.Stuck || !strings.Contains(h.Problem, "docker inspect of dhcpd failing since 10 Dec 2026, 10:00:00 UTC") || !strings.Contains(h.Problem, "docker down") {
		t.Errorf("health = %+v", h)
	}
	r.d.mu.Lock()
	r.d.inspectFail = 0
	r.d.mu.Unlock()
	r.waitFor("healthy", func() bool { return !r.f.Health().Stuck })
	stop()
}

func TestInspectTimeoutCountsAsFailure(t *testing.T) {
	r := newRig(t, helperproto.State{ID: "c1", Running: true, StartedAt: t0})
	oldT, oldS := inspectTimeout, stuckAfter
	t.Cleanup(func() { inspectTimeout, stuckAfter = oldT, oldS })
	inspectTimeout, stuckAfter = 20*time.Millisecond, 0
	r.f.Backoff = func(int) time.Duration { return 10 * time.Millisecond }
	r.d.inspectBlock = true
	stop := r.run()
	r.waitFor("stuck", func() bool { return r.f.Health().Stuck })
	if h := r.f.Health(); !strings.Contains(h.Problem, "context deadline exceeded") {
		t.Errorf("health = %+v", h)
	}
	stop()
}

func TestContainerRecreatedOneGap(t *testing.T) {
	started := t0.Add(5 * time.Minute)
	r := newRig(t, helperproto.State{ID: "new", Running: true, StartedAt: started})
	r.saveCursor(Cursor{ContainerID: "old", LogTime: t0.Add(20 * time.Second), LogHash: "0123456789abcdef", EventTime: t0.Add(20 * time.Second)})
	r.d.logScripts = []logScript{{lines: []string{ln(301, ackMsg), ln(302, ackMsg2)}, hold: make(chan struct{})}}
	stop := r.run()
	r.waitTypes(3)
	r.waitFor("events since", func() bool {
		r.d.mu.Lock()
		defer r.d.mu.Unlock()
		return len(r.d.evSince) > 0 && r.d.evSince[0].Equal(started.Add(-time.Second))
	})
	time.Sleep(150 * time.Millisecond)
	stop()
	g := r.gaps()
	if len(g) != 1 || g[0].Reason != "container-recreated" {
		t.Errorf("gaps = %+v", g)
	}
	if c := r.loadCursor(); !c.EventTime.Equal(started.Add(-time.Second)) {
		t.Errorf("cursor = %+v", c)
	}
}

// The log loop may save a baseline between the events loop's snapshot and its
// own update: the first one stays (B-136).
func TestFirstRunOneBaselineEventsLoop(t *testing.T) {
	r := newRig(t, helperproto.State{ID: "c1"})
	first := t0.Add(30 * time.Minute)
	var once sync.Once
	r.f.Now = func() time.Time {
		once.Do(func() {
			if err := r.f.update(true, func(c *Cursor) { c.EventTime = first }); err != nil {
				t.Error(err)
			}
		})
		return t0.Add(time.Hour)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.f.eventsLoop(ctx, "") }()
	r.waitFor("events stream", func() bool {
		r.d.mu.Lock()
		defer r.d.mu.Unlock()
		return len(r.d.evSince) > 0
	})
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := r.loadCursor().EventTime; !got.Equal(first) {
		t.Errorf("EventTime = %v, want %v", got, first)
	}
}

// planLogs keeps a baseline the events loop has already saved (B-136).
func TestFirstRunOneBaselineLogLoop(t *testing.T) {
	r := newRig(t, helperproto.State{ID: "c1"})
	first := t0.Add(30 * time.Minute)
	r.f.cur = Cursor{EventTime: first}
	if _, _, err := r.f.planLogs(r.d.state); err != nil {
		t.Fatal(err)
	}
	c := r.loadCursor()
	if !c.EventTime.Equal(first) || c.ContainerID != "c1" || !c.LogTime.Equal(t0.Add(time.Hour)) {
		t.Errorf("cursor = %+v", c)
	}
}
