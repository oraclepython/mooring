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
	"strings"
	"sync"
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
	sp := openT(t, t.TempDir(), o)
	sock := filepath.Join(t.TempDir(), "ev.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuf{}
	s := &Server{Spool: sp, PeerUID: os.Getuid(), PeerGID: os.Getgid(),
		Log: slog.New(slog.NewTextHandler(logs, nil)), Heartbeat: hb}
	r := &srvRig{sp: sp, sock: sock, l: l, logs: logs, done: make(chan error, 1)}
	go func() { r.done <- s.Serve(l) }()
	t.Cleanup(func() { l.Close(); <-r.done })
	return r
}

// collect subscribes and returns events until n arrived.
func (r *srvRig) collect(t *testing.T, after uint64, n int) []Event {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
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
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 300; i++ {
			fill(t, r.sp, 1)
		}
	}()
	got := seqList(r.collect(t, 0, 500))
	wg.Wait()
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
	err := Subscribe(context.Background(), r.sock, 0, func(Event) error { return nil })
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
	if err != nil || !strings.HasPrefix(line, `{"heartbeat":"`) || !strings.Contains(line, `"last":0`) {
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
