package dhcpevent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type srvRig struct {
	sp   *Spool
	sock string
	l    net.Listener
	logs *syncBuf
	done chan error
}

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

func newSrv(t *testing.T, o SpoolOptions, hb time.Duration) *srvRig {
	t.Helper()
	return newSrvHook(t, o, hb, nil)
}

func newSrvHook(t *testing.T, o SpoolOptions, hb time.Duration, hook func(string)) *srvRig {
	t.Helper()
	return newSrvFull(t, o, hb, hook, nil)
}

func newSrvHealth(t *testing.T, o SpoolOptions, hb time.Duration, health func() Health) *srvRig {
	t.Helper()
	return newSrvFull(t, o, hb, nil, health)
}

func newSrvFull(t *testing.T, o SpoolOptions, hb time.Duration, hook func(string), health func() Health) *srvRig {
	t.Helper()
	sp := openT(t, t.TempDir(), o)
	sock := filepath.Join(t.TempDir(), "ev.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuf{}
	s := &Server{Spool: sp, PeerUID: os.Getuid(), PeerGID: os.Getgid(),
		Log: slog.New(slog.NewTextHandler(logs, nil)), Heartbeat: hb, hook: hook, Health: health}
	r := &srvRig{sp: sp, sock: sock, l: l, logs: logs, done: make(chan error, 1)}
	go func() { r.done <- s.Serve(l) }()
	t.Cleanup(func() { l.Close(); <-r.done })
	return r
}

// collectAfter subscribes and returns events until n arrived. The 5 s
// budget starts when producerDone is closed, so a slow producer (each
// Append fsyncs) does not eat into it (#77).
func (r *srvRig) collectAfter(t *testing.T, after uint64, n int, producerDone <-chan struct{}) []Event {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-producerDone:
		case <-ctx.Done():
			return
		}
		tm := time.NewTimer(5 * time.Second)
		defer tm.Stop()
		select {
		case <-tm.C:
			cancel()
		case <-ctx.Done():
		}
	}()
	var got []Event
	err := Subscribe(ctx, r.sock, after, func(e Event) error {
		got = append(got, e)
		if len(got) == n {
			return errors.New("enough")
		}
		return nil
	})
	if len(got) != n {
		t.Fatalf("got %d events, want %d (err %v)", len(got), n, err)
	}
	return got
}

// collect is collectAfter for events that are already stored.
func (r *srvRig) collect(t *testing.T, after uint64, n int) []Event {
	t.Helper()
	done := make(chan struct{})
	close(done)
	return r.collectAfter(t, after, n, done)
}

func seqList(es []Event) []uint64 {
	var o []uint64
	for _, e := range es {
		o = append(o, e.Seq)
	}
	return o
}

func eq(a, b []uint64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestServerReplay(t *testing.T) {
	r := newSrv(t, opts(), 0)
	fill(t, r.sp, 5)
	if got := seqList(r.collect(t, 2, 3)); !eq(got, []uint64{3, 4, 5}) {
		t.Fatalf("got %v", got)
	}
}

func TestServerLive(t *testing.T) {
	r := newSrv(t, opts(), 0)
	fill(t, r.sp, 3)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := make(chan Event, 100)
	go Subscribe(ctx, r.sock, 3, func(e Event) error { ch <- e; return nil })
	time.Sleep(100 * time.Millisecond)
	fill(t, r.sp, 2)
	for _, want := range []uint64{4, 5} {
		select {
		case e := <-ch:
			if e.Seq != want {
				t.Fatalf("got %d want %d", e.Seq, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timeout")
		}
	}
	select {
	case e := <-ch:
		t.Fatalf("extra event %d", e.Seq)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestServerAppendWhileReplaying(t *testing.T) {
	r := newSrv(t, opts(), 0)
	fill(t, r.sp, 200)
	produced := make(chan struct{})
	go func() {
		defer close(produced)
		for i := 0; i < 300; i++ {
			fill(t, r.sp, 1)
		}
	}()
	got := seqList(r.collectAfter(t, 0, 500, produced))
	<-produced
	for i, s := range got {
		if s != uint64(i+1) {
			t.Fatalf("position %d has seq %d", i, s)
		}
	}
}

func TestServerOverflow(t *testing.T) {
	o := opts()
	o.KeepMax, o.SegmentMax = 3, 2
	r := newSrv(t, o, 0)
	fill(t, r.sp, 8)
	oldest := r.sp.Oldest()
	if oldest <= 1 {
		t.Fatalf("retention kept everything, oldest %d", oldest)
	}
	got := r.collect(t, 0, 1+int(r.sp.Last()-oldest+1))
	g := got[0]
	if g.Type != Gap || g.Seq != 0 || g.Source != SourcePublisher {
		t.Fatalf("first = %+v", g)
	}
	var d struct {
		Start    *time.Time `json:"start"`
		End      time.Time  `json:"end"`
		Reason   string     `json:"reason"`
		After    uint64     `json:"after"`
		FirstSeq uint64     `json:"first_seq"`
	}
	if err := json.Unmarshal(g.Detail, &d); err != nil {
		t.Fatal(err)
	}
	if d.Reason != "spool-overflow" || d.FirstSeq != oldest || d.Start != nil || d.After != 0 {
		t.Fatalf("detail %+v", d)
	}
	if !d.End.Equal(ev("x").Time) {
		t.Fatalf("end %v", d.End)
	}
	if got[1].Seq != oldest {
		t.Fatalf("next seq %d", got[1].Seq)
	}
}

func TestServerReset(t *testing.T) {
	r := newSrv(t, opts(), 0)
	fill(t, r.sp, 3)
	got := r.collect(t, 100, 4)
	if got[0].Type != Gap || got[0].Seq != 0 {
		t.Fatalf("first %+v", got[0])
	}
	if !strings.Contains(string(got[0].Detail), `"spool-reset"`) || !strings.Contains(string(got[0].Detail), `"first_seq":1`) {
		t.Fatalf("detail %s", got[0].Detail)
	}
	if s := seqList(got[1:]); !eq(s, []uint64{1, 2, 3}) {
		t.Fatalf("got %v", s)
	}
}

func TestServerResetEndIsOldestEventTime(t *testing.T) {
	r := newSrv(t, opts(), 0)
	fill(t, r.sp, 3)
	var first Event
	r.sp.After(0, func(e Event) bool { first = e; return false })
	got := r.collect(t, 100, 4)
	var d struct {
		End time.Time `json:"end"`
	}
	if err := json.Unmarshal(got[0].Detail, &d); err != nil {
		t.Fatal(err)
	}
	if !d.End.Equal(first.Time) {
		t.Fatalf("end %v, want oldest event time %v", d.End, first.Time)
	}
}

func rawExchange(t *testing.T, sock, req string) string {
	t.Helper()
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.Write([]byte(req))
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return line
}

func TestServerBadRequest(t *testing.T) {
	r := newSrv(t, opts(), 0)
	for _, req := range []string{
		`{"op":"other","after":0}` + "\n",
		`{"op":"subscribe","after":0,"x":1}` + "\n",
		"not json\n",
	} {
		if line := rawExchange(t, r.sock, req); !strings.HasPrefix(line, `{"error":"bad request`) {
			t.Fatalf("%q -> %q", req, line)
		}
	}
}

func TestServerSilentClose(t *testing.T) {
	r := newSrv(t, opts(), 0)
	for i := 0; i < 3; i++ {
		c, err := net.Dial("unix", r.sock)
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
	}
	time.Sleep(200 * time.Millisecond)
	if s := r.logs.String(); s != "" {
		t.Fatalf("logged: %s", s)
	}
}

func TestServerBusy(t *testing.T) {
	old := overCapWait
	overCapWait = 100 * time.Millisecond
	t.Cleanup(func() { overCapWait = old })
	r := newSrv(t, opts(), 0)
	var held []net.Conn
	for i := 0; i < 8; i++ {
		c, err := net.Dial("unix", r.sock)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}
	time.Sleep(100 * time.Millisecond)
	if line := rawExchange(t, r.sock, ""); line != "{\"error\":\"busy\"}\n" {
		t.Fatalf("got %q", line)
	}
	for _, c := range held {
		c.Close()
	}
	// The server frees the closed slots asynchronously: let it, or some of
	// the next 8 connections would be refused and the server not be full.
	time.Sleep(300 * time.Millisecond)
	// Subscribe reports the server's error text.
	var busy []net.Conn
	for i := 0; i < 8; i++ {
		c, _ := net.Dial("unix", r.sock)
		busy = append(busy, c)
	}
	defer func() {
		for _, c := range busy {
			c.Close()
		}
	}()
	time.Sleep(100 * time.Millisecond)
	bctx, bcancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer bcancel()
	err := Subscribe(bctx, r.sock, 0, func(Event) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("err %v", err)
	}
}

func TestServerHeartbeat(t *testing.T) {
	r := newSrv(t, opts(), 50*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	n := 0
	old := clientIdle
	clientIdle = 200 * time.Millisecond
	defer func() { clientIdle = old }()
	err := Subscribe(ctx, r.sock, 0, func(Event) error { n++; return nil })
	if n != 0 || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("n=%d err=%v", n, err)
	}
	// raw: a heartbeat line is sent
	c, _ := net.Dial("unix", r.sock)
	defer c.Close()
	c.Write([]byte(`{"op":"subscribe","after":0}` + "\n"))
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, `{"heartbeat":"`) || !strings.Contains(line, `"last":0`) || !strings.Contains(line, `"stuck":false`) {
		t.Fatalf("line %q err %v", line, err)
	}
}

func TestSubscribeSilentServer(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "s.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err == nil {
			defer c.Close()
			time.Sleep(2 * time.Second)
		}
	}()
	old := clientIdle
	clientIdle = 100 * time.Millisecond
	defer func() { clientIdle = old }()
	start := time.Now()
	err = Subscribe(context.Background(), sock, 0, func(Event) error { return nil })
	if err == nil || time.Since(start) > time.Second {
		t.Fatalf("err %v after %v", err, time.Since(start))
	}
}

func TestSubscribeCancelAndClose(t *testing.T) {
	r := newSrv(t, opts(), 0)
	ctx, cancel := context.WithCancel(context.Background())
	res := make(chan error, 1)
	go func() { res <- Subscribe(ctx, r.sock, 0, func(Event) error { return nil }) }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	if err := <-res; !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}

	go func() { res <- Subscribe(context.Background(), r.sock, 0, func(Event) error { return nil }) }()
	time.Sleep(100 * time.Millisecond)
	r.l.Close()
	if err := <-r.done; err != nil {
		t.Fatalf("Serve: %v", err)
	}
	select {
	case err := <-res:
		if err == nil {
			t.Fatal("Subscribe returned nil")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Subscribe still running after listener close")
	}
	r.done <- nil // for cleanup
}

// appendN appends n events; safe from any goroutine.
func appendN(t *testing.T, sp *Spool, n int) {
	for i := 0; i < n; i++ {
		if _, added, err := sp.Append(ev("a-" + time.Now().Format(time.RFC3339Nano) + "-" + itoa(i) + "-" + itoa(int(sp.Last())+1))); err != nil || !added {
			t.Errorf("append: added=%v err=%v", added, err)
			return
		}
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// parkHook reports "wait" points on parked and blocks "read" points while
// block is set.
type parkHook struct {
	parked chan struct{}
	mu     sync.Mutex
	gate   chan struct{}
	hit    chan struct{}
}

func newParkHook() *parkHook {
	return &parkHook{parked: make(chan struct{}, 100), hit: make(chan struct{}, 100)}
}

func (h *parkHook) fn(point string) {
	switch point {
	case "wait":
		select {
		case h.parked <- struct{}{}:
		default:
		}
	case "read":
		h.mu.Lock()
		g := h.gate
		h.mu.Unlock()
		if g != nil {
			h.hit <- struct{}{}
			<-g
		}
	}
}

func (h *parkHook) block() chan struct{} {
	g := make(chan struct{})
	h.mu.Lock()
	h.gate = g
	h.mu.Unlock()
	return g
}

func (h *parkHook) unblock(g chan struct{}) {
	h.mu.Lock()
	h.gate = nil
	h.mu.Unlock()
	close(g)
}

func waitCh(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting for " + what)
	}
}

func TestServerHoleMidStream(t *testing.T) {
	o := opts()
	o.KeepMax, o.SegmentMax = 3, 2
	h := newParkHook()
	r := newSrvHook(t, o, time.Hour, h.fn)
	fill(t, r.sp, 3)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := make(chan Event, 100)
	go Subscribe(ctx, r.sock, 3, func(e Event) error { ch <- e; return nil })
	waitCh(t, h.parked, "parked")
	g := h.block()
	appendN(t, r.sp, 1)
	waitCh(t, h.hit, "blocked read")
	appendN(t, r.sp, 9) // retention drops segments past the subscriber
	oldest, last := r.sp.Oldest(), r.sp.Last()
	if oldest <= 5 {
		t.Fatalf("no hole: oldest %d", oldest)
	}
	h.unblock(g)
	var got []Event
	for len(got) < 1+int(last-oldest+1) {
		select {
		case e := <-ch:
			got = append(got, e)
		case <-time.After(3 * time.Second):
			t.Fatalf("got only %d events", len(got))
		}
	}
	if got[0].Type != Gap || got[0].Seq != 0 {
		t.Fatalf("first %+v", got[0])
	}
	d := string(got[0].Detail)
	if !strings.Contains(d, `"spool-overflow"`) || !strings.Contains(d, `"after":3`) ||
		!strings.Contains(d, `"first_seq":`+itoa(int(oldest))+`,`) {
		t.Fatalf("detail %s (oldest %d)", d, oldest)
	}
	if got[1].Seq != oldest {
		t.Fatalf("next %d", got[1].Seq)
	}
}

func TestServerNoGapAtBoundary(t *testing.T) {
	o := opts()
	o.KeepMax, o.SegmentMax = 3, 2
	r := newSrv(t, o, 0)
	fill(t, r.sp, 8)
	oldest := r.sp.Oldest()
	got := r.collect(t, oldest-1, 1)
	if got[0].Type == Gap || got[0].Seq != oldest {
		t.Fatalf("got %+v", got[0])
	}
	// after == Last: nothing until a new event
	r2 := newSrv(t, opts(), 0)
	fill(t, r2.sp, 2)
	ch := make(chan Event, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Subscribe(ctx, r2.sock, 2, func(e Event) error { ch <- e; return nil })
	select {
	case e := <-ch:
		t.Fatalf("unexpected %+v", e)
	case <-time.After(150 * time.Millisecond):
	}
}

func TestServerWakeUpDeterministic(t *testing.T) {
	h := newParkHook()
	r := newSrvHook(t, opts(), time.Hour, h.fn)
	fill(t, r.sp, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := make(chan Event, 10)
	go Subscribe(ctx, r.sock, 2, func(e Event) error { ch <- e; return nil })
	waitCh(t, h.parked, "parked")
	fill(t, r.sp, 1)
	select {
	case e := <-ch:
		if e.Seq != 3 {
			t.Fatalf("seq %d", e.Seq)
		}
	case <-time.After(time.Second):
		t.Fatal("wake-up lost")
	}
}

func TestServerTightAppendLoop(t *testing.T) {
	o := opts()
	o.KeepMax = 5000
	r := newSrv(t, o, time.Hour)
	fill(t, r.sp, 3)
	produced := make(chan struct{})
	go func() { defer close(produced); appendN(t, r.sp, 1000) }()
	got := seqList(r.collectAfter(t, 3, 1000, produced))
	<-produced
	for i, s := range got {
		if s != uint64(i+4) {
			t.Fatalf("position %d has seq %d", i, s)
		}
	}
}

func TestServerStrictRequests(t *testing.T) {
	old := requestTimeout
	t.Cleanup(func() { requestTimeout = old })
	requestTimeout = 150 * time.Millisecond
	r := newSrv(t, opts(), 0)
	for name, req := range map[string]string{
		"trailing garbage": `{"op":"subscribe","after":0} x` + "\n",
		"over 1 KiB":       `{"op":"subscribe","pad":"` + strings.Repeat("a", 2000) + `"}` + "\n",
		"no newline":       `{"op":"subscribe"`,
	} {
		if line := rawExchange(t, r.sock, req); !strings.HasPrefix(line, `{"error":"bad request`) {
			t.Fatalf("%s: %q", name, line)
		}
	}
}

func TestServerMissingAfterIsZero(t *testing.T) {
	r := newSrv(t, opts(), 0)
	fill(t, r.sp, 2)
	c, _ := net.Dial("unix", r.sock)
	defer c.Close()
	c.Write([]byte(`{"op":"subscribe"}` + "\n"))
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil || !strings.Contains(line, `"seq":1`) {
		t.Fatalf("%q %v", line, err)
	}
}

// fakeServer accepts connections and runs fn on each.
func fakeServer(t *testing.T, fn func(net.Conn)) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "f.sock")
	l, err := net.Listen("unix", sock)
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
			go func() { defer c.Close(); fn(c) }()
		}
	}()
	return sock
}

func TestSubscribeStrictEventLines(t *testing.T) {
	good := `"id":"x","type":"dhcpack","time":"2026-12-10T00:00:00Z","source":"log"`
	for name, line := range map[string]string{
		"unknown field": `{"seq":1,` + good + `,"bogus":1}`,
		"over 1 MiB":    `{"seq":1,` + good + `,"line":"` + strings.Repeat("a", 1<<20) + `"}`,
	} {
		sock := fakeServer(t, func(c net.Conn) {
			bufio.NewReader(c).ReadString('\n')
			c.Write([]byte(line + "\n"))
			time.Sleep(500 * time.Millisecond)
		})
		called := false
		err := Subscribe(context.Background(), sock, 0, func(Event) error { called = true; return nil })
		if err == nil || called {
			t.Fatalf("%s: err %v called %v", name, err, called)
		}
	}
}

func TestSubscribeBusyAlways(t *testing.T) {
	sock := fakeServer(t, func(c net.Conn) { c.Write([]byte("{\"error\":\"busy\"}\n")) })
	for i := 0; i < 50; i++ {
		err := Subscribe(context.Background(), sock, 0, func(Event) error { return nil })
		if err == nil || !strings.Contains(err.Error(), "busy") {
			t.Fatalf("round %d: %v", i, err)
		}
	}
}

// newLogSrv serves ring on a fresh socket.
func newLogSrv(t *testing.T, ring *LogRing, hook func(string)) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "ev.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Spool: openT(t, t.TempDir(), opts()), Lines: ring, PeerUID: os.Getuid(), PeerGID: os.Getgid(),
		Log: slog.New(slog.NewTextHandler(&syncBuf{}, nil)), Heartbeat: time.Hour, hook: hook}
	done := make(chan error, 1)
	go func() { done <- s.Serve(l) }()
	t.Cleanup(func() { l.Close(); <-done })
	return sock
}

func dialLog(t *testing.T, sock string) *bufio.Reader {
	t.Helper()
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write([]byte(`{"op":"log"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	return bufio.NewReader(c)
}

func readMap(t *testing.T, br *bufio.Reader) map[string]any {
	t.Helper()
	line, err := br.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(line, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestServeLogStreamsRingThenNew(t *testing.T) {
	ring := &LogRing{}
	ring.Add(t0, "one")
	ring.Add(t0, "two")
	br := dialLog(t, newLogSrv(t, ring, nil))
	for _, want := range []string{"one", "two"} {
		m := readMap(t, br)
		if m["line"] != want || m["time"] == nil {
			t.Fatalf("got %v, want %q", m, want)
		}
	}
	ring.Add(t0, "three")
	if m := readMap(t, br); m["line"] != "three" {
		t.Fatalf("got %v", m)
	}
}

func TestServeLogNotAvailable(t *testing.T) {
	sock := newLogSrv(t, nil, nil)
	line := rawExchange(t, sock, `{"op":"log"}`+"\n")
	if line != `{"error":"bad request: log not available"}`+"\n" {
		t.Fatalf("line = %q", line)
	}
}

func TestServeLogOverflow(t *testing.T) {
	ring := &LogRing{Size: 2}
	ring.Add(t0, "a")
	reads := 0
	hook := func(p string) {
		if p != "read" {
			return
		}
		reads++
		if reads == 2 { // between Notify and Since of the second pass
			for _, m := range []string{"b", "c", "d", "e", "f"} {
				ring.Add(t0, m)
			}
		}
	}
	br := dialLog(t, newLogSrv(t, ring, hook))
	if m := readMap(t, br); m["line"] != "a" {
		t.Fatalf("got %v", m)
	}
	ring.Add(t0, "wake") // wakes the parked server; its second pass adds b..f first
	m := readMap(t, br)
	if m["gap"] != "log-overflow" || m["lost"].(float64) <= 0 {
		t.Fatalf("want gap, got %v", m)
	}
	if m := readMap(t, br); m["line"] != "e" {
		t.Fatalf("got %v", m)
	}
	if m := readMap(t, br); m["line"] != "f" {
		t.Fatalf("got %v", m)
	}
}

// epochCollect subscribes with an epoch until n events arrived.
func epochCollect(t *testing.T, sock, epoch string, after uint64, n int, conn func(string)) []Event {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var got []Event
	err := SubscribeEpoch(ctx, sock, epoch, after, conn, func(e Event) error {
		got = append(got, e)
		if len(got) == n {
			return errors.New("enough")
		}
		return nil
	})
	if len(got) != n {
		t.Fatalf("got %d events, want %d (err %v)", len(got), n, err)
	}
	return got
}

func TestServerHelloEpoch(t *testing.T) {
	r := newSrv(t, opts(), time.Hour)
	fill(t, r.sp, 2)
	c, err := net.Dial("unix", r.sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.Write([]byte(`{"op":"subscribe","after":0,"epoch":""}` + "\n"))
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	br := bufio.NewReader(c)
	l1, err := br.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	var h struct {
		Hello Health `json:"hello"`
	}
	if err := json.Unmarshal([]byte(l1), &h); err != nil || h.Hello.Epoch != r.sp.Epoch() || h.Hello.Last != 2 || h.Hello.Stuck {
		t.Fatalf("hello %q %+v %v", l1, h, err)
	}
	l2, err := br.ReadString('\n')
	if err != nil || !strings.Contains(l2, `"seq":1`) {
		t.Fatalf("%q %v", l2, err)
	}
}

func TestServerNoHelloWithoutEpoch(t *testing.T) {
	r := newSrv(t, opts(), time.Hour)
	fill(t, r.sp, 1)
	line := rawExchange(t, r.sock, `{"op":"subscribe","after":0}`+"\n")
	if !strings.Contains(line, `"seq":1`) || strings.Contains(line, "hello") {
		t.Fatalf("%q", line)
	}
}

func TestServerEpochMismatchResets(t *testing.T) {
	r := newSrv(t, opts(), time.Hour)
	fill(t, r.sp, 3)
	var conns []string
	got := epochCollect(t, r.sock, "0190a1b2-0000-7000-8000-000000000000", 2, 4, func(e string) { conns = append(conns, e) })
	if got[0].Type != Gap || got[0].Seq != 0 {
		t.Fatalf("first %+v", got[0])
	}
	var d struct {
		Reason   string `json:"reason"`
		After    uint64 `json:"after"`
		FirstSeq uint64 `json:"first_seq"`
	}
	if err := json.Unmarshal(got[0].Detail, &d); err != nil || d.Reason != "spool-reset" || d.After != 2 || d.FirstSeq != 1 {
		t.Fatalf("detail %s %+v %v", got[0].Detail, d, err)
	}
	for i, want := range []uint64{1, 2, 3} {
		if got[i+1].Seq != want {
			t.Fatalf("seqs %+v", got)
		}
	}
	if len(conns) != 1 || conns[0] != r.sp.Epoch() {
		t.Fatalf("connected %v", conns)
	}
}

func TestServerEpochMatchNoGap(t *testing.T) {
	r := newSrv(t, opts(), time.Hour)
	fill(t, r.sp, 3)
	got := epochCollect(t, r.sock, r.sp.Epoch(), 2, 1, nil)
	if got[0].Seq != 3 {
		t.Fatalf("%+v", got[0])
	}
}

func TestServerEmptyEpochTrustsAfter(t *testing.T) {
	r := newSrv(t, opts(), time.Hour)
	fill(t, r.sp, 3)
	got := epochCollect(t, r.sock, "", 2, 1, nil)
	if got[0].Seq != 3 {
		t.Fatalf("%+v", got[0])
	}
}

func TestServerHealthOp(t *testing.T) {
	r := newSrvHealth(t, opts(), time.Hour, func() Health { return Health{Stuck: true, Problem: "docker down"} })
	fill(t, r.sp, 3)
	h, err := Probe(context.Background(), r.sock)
	want := Health{Epoch: r.sp.Epoch(), Last: 3, Stuck: true, Problem: "docker down"}
	if err != nil || h != want {
		t.Fatalf("%+v %v", h, err)
	}
	r2 := newSrv(t, opts(), time.Hour)
	h, err = Probe(context.Background(), r2.sock)
	if err != nil || h.Stuck || h.Problem != "" {
		t.Fatalf("%+v %v", h, err)
	}
}

func TestProbeNoAnswer(t *testing.T) {
	sock := fakeServer(t, func(c net.Conn) { time.Sleep(3 * time.Second) })
	old := probeTimeout
	probeTimeout = 100 * time.Millisecond
	defer func() { probeTimeout = old }()
	start := time.Now()
	if _, err := Probe(context.Background(), sock); err == nil || time.Since(start) > time.Second {
		t.Fatalf("err %v after %v", err, time.Since(start))
	}
}

func TestSubscribeEpochStuckHello(t *testing.T) {
	r := newSrvHealth(t, opts(), time.Hour, func() Health { return Health{Stuck: true, Problem: "docker down"} })
	fill(t, r.sp, 1)
	called := false
	err := SubscribeEpoch(context.Background(), r.sock, "", 0, func(string) { called = true },
		func(Event) error { called = true; return nil })
	if err == nil || err.Error() != "events: helper: docker down" || called {
		t.Fatalf("err %v called %v", err, called)
	}
}

func TestSubscribeEpochStuckHeartbeat(t *testing.T) {
	var stuck atomic.Bool
	r := newSrvHealth(t, opts(), 30*time.Millisecond, func() Health {
		return Health{Stuck: stuck.Load(), Problem: "docker down"}
	})
	fill(t, r.sp, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := SubscribeEpoch(ctx, r.sock, "", 0, nil, func(Event) error { stuck.Store(true); return nil })
	if err == nil || !strings.HasPrefix(err.Error(), "events: helper: ") {
		t.Fatalf("err %v", err)
	}
}

func TestSubscribeEpochNeedsHello(t *testing.T) {
	sock := fakeServer(t, func(c net.Conn) {
		bufio.NewReader(c).ReadString('\n')
		c.Write([]byte(`{"seq":1,"id":"x","type":"dhcpack","time":"2026-12-10T00:00:00Z","source":"log"}` + "\n"))
	})
	err := SubscribeEpoch(context.Background(), sock, "", 0, nil, func(Event) error { return nil })
	if err == nil || err.Error() != "events: no hello from the helper" {
		t.Fatalf("err %v", err)
	}
}

func TestSubscribeEpochServerError(t *testing.T) {
	sock := fakeServer(t, func(c net.Conn) {
		bufio.NewReader(c).ReadString('\n')
		c.Write([]byte(`{"error":"busy"}` + "\n"))
	})
	called := false
	err := SubscribeEpoch(context.Background(), sock, "", 0, func(string) { called = true }, func(Event) error { return nil })
	if err == nil || err.Error() != "events: server: busy" || called {
		t.Fatalf("err %v called %v", err, called)
	}
}

func TestServerBusyHealthStillAnswers(t *testing.T) {
	r := newSrvHealth(t, opts(), time.Hour, func() Health { return Health{} })
	fill(t, r.sp, 2)
	var held []net.Conn
	for i := 0; i < 8; i++ {
		c, err := net.Dial("unix", r.sock)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}
	defer func() {
		for _, c := range held {
			c.Close()
		}
	}()
	time.Sleep(100 * time.Millisecond)
	h, err := Probe(context.Background(), r.sock)
	if err != nil {
		t.Fatal(err)
	}
	if h.Last != 2 || h.Epoch != r.sp.Epoch() {
		t.Fatalf("health %+v", h)
	}
	if line := rawExchange(t, r.sock, "{\"op\":\"subscribe\",\"after\":0}\n"); line != "{\"error\":\"busy\"}\n" {
		t.Fatalf("got %q", line)
	}
}

// A follower or server blocked on the spool must fail the healthcheck.
func TestProbeFailsOnHeldSpool(t *testing.T) {
	r := newSrvHealth(t, opts(), time.Hour, func() Health { return Health{} })
	old := probeTimeout
	probeTimeout = 200 * time.Millisecond
	defer func() { probeTimeout = old }()
	r.sp.mu.Lock()
	defer r.sp.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := Probe(context.Background(), r.sock)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("healthy with the spool's lock held")
		}
	case <-time.After(probeTimeout + time.Second):
		t.Fatal("Probe did not return")
	}
}
