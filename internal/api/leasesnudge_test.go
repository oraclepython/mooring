package api

import (
	"bufio"
	"bytes"
	"log/slog"
	"net"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/dhcpgate"
)

// countSock is fakeSock that counts request lines and, when hold is non-nil,
// waits for it before replying.
func countSock(t *testing.T, reply string, hold <-chan struct{}) (string, *atomic.Int32) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.sock")
	l, err := net.Listen("unix", p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	n := new(atomic.Int32)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				if _, err := bufio.NewReader(c).ReadString('\n'); err != nil {
					return
				}
				n.Add(1)
				if hold != nil {
					<-hold
				}
				_, _ = c.Write([]byte(reply + "\n"))
			}()
		}
	}()
	return p, n
}

func eventually(t *testing.T, f func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met within 2s")
}

const nudgeReply = `{"stored":true,"leases":1}`

func TestLeasesNudgeGateOpen(t *testing.T) {
	f := newLeaseFx(t)
	var n *atomic.Int32
	f.srv.cfg.LeasesSocket, n = countSock(t, nudgeReply, nil)
	f.srv.GateChanged(dhcpgate.State{Open: true})
	eventually(t, func() bool { return n.Load() == 1 })
	time.Sleep(100 * time.Millisecond)
	if n.Load() != 1 {
		t.Fatalf("reads = %d, want 1", n.Load())
	}
}

func TestLeasesNudgeGateClosed(t *testing.T) {
	f := newLeaseFx(t)
	var n *atomic.Int32
	f.srv.cfg.LeasesSocket, n = countSock(t, nudgeReply, nil)
	f.srv.GateChanged(dhcpgate.State{Open: false, Reason: dhcpgate.Died})
	time.Sleep(200 * time.Millisecond)
	if n.Load() != 0 {
		t.Fatalf("reads = %d, want 0", n.Load())
	}
}

func TestLeasesNudgeStartedEvent(t *testing.T) {
	f := newLeaseFx(t)
	var n *atomic.Int32
	f.srv.cfg.LeasesSocket, n = countSock(t, nudgeReply, nil)
	f.srv.LeasesEvent(dhcpevent.Event{Type: dhcpevent.Started})
	eventually(t, func() bool { return n.Load() == 1 })
}

func TestLeasesNudgeOtherEvent(t *testing.T) {
	f := newLeaseFx(t)
	var n *atomic.Int32
	f.srv.cfg.LeasesSocket, n = countSock(t, nudgeReply, nil)
	f.srv.LeasesEvent(dhcpevent.Event{Type: "dhcpack"})
	time.Sleep(200 * time.Millisecond)
	if n.Load() != 0 {
		t.Fatalf("reads = %d, want 0", n.Load())
	}
}

func TestLeasesNudgeCoalesces(t *testing.T) {
	f := newLeaseFx(t)
	hold := make(chan struct{})
	var n *atomic.Int32
	f.srv.cfg.LeasesSocket, n = countSock(t, nudgeReply, hold)
	for i := 0; i < 5; i++ {
		f.srv.nudgeLeases("test")
	}
	eventually(t, func() bool { return n.Load() == 1 })
	close(hold)
	eventually(t, func() bool { return n.Load() == 2 })
	time.Sleep(200 * time.Millisecond)
	if n.Load() != 2 {
		t.Fatalf("reads = %d, want 2", n.Load())
	}
}

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) count(s string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return bytes.Count(l.b.Bytes(), []byte(s))
}

func TestLeasesNudgeFailureWarnsOnce(t *testing.T) {
	f := newLeaseFx(t)
	f.srv.cfg.LeasesSocket, _ = countSock(t, "not json", nil)
	f.srv.cfg.LeasesWait = 200 * time.Millisecond
	var buf lockedBuf
	f.srv.log = slog.New(slog.NewTextHandler(&buf, nil))
	f.srv.nudgeLeases("test")
	eventually(t, func() bool { return buf.count("leases nudge failed") == 1 })
	time.Sleep(50 * time.Millisecond)
	f.srv.nudgeLeases("test")
	time.Sleep(300 * time.Millisecond)
	if c := buf.count("leases nudge failed"); c != 1 {
		t.Fatalf("warnings = %d, want 1", c)
	}
}

func TestLeasesNudgeNotListening(t *testing.T) {
	f := newLeaseFx(t)
	f.srv.cfg.LeasesSocket = filepath.Join(t.TempDir(), "none.sock")
	var buf lockedBuf
	f.srv.log = slog.New(slog.NewTextHandler(&buf, nil))
	f.srv.GateChanged(dhcpgate.State{Open: true})
	eventually(t, func() bool { return buf.count("leases nudge skipped") == 1 })
	if buf.count("level=WARN") != 0 {
		t.Fatal("a service that is not listening was warned about")
	}
	eventually(t, func() bool {
		f.srv.leasesNudge.mu.Lock()
		defer f.srv.leasesNudge.mu.Unlock()
		return !f.srv.leasesNudge.running
	})
	var n *atomic.Int32
	f.srv.cfg.LeasesSocket, n = countSock(t, nudgeReply, nil)
	f.srv.GateChanged(dhcpgate.State{Open: true})
	eventually(t, func() bool { return n.Load() == 1 && buf.count("msg=\"leases nudge\"") == 1 })
	if buf.count("leases nudge recovered") != 0 {
		t.Fatal("a skipped nudge started a failure streak")
	}
}

// An answer that carries an error is a failed read: one Warn per streak,
// shared with failed calls, and the next good answer recovers it.
func TestLeasesNudgeErrorAnswer(t *testing.T) {
	f := newLeaseFx(t)
	var buf lockedBuf
	f.srv.log = slog.New(slog.NewTextHandler(&buf, nil))
	f.srv.cfg.LeasesWait = 200 * time.Millisecond
	nudge := func(reply string) { // one whole nudge against a service that answers reply
		f.srv.cfg.LeasesSocket, _ = countSock(t, reply, nil)
		f.srv.leasesNudgeOnce("test")
	}
	const bad = `{"stored":false,"error":"boom"}`
	nudge(bad)
	nudge(bad)
	if c := buf.count("level=WARN msg=\"leases nudge failed\" cause=test stored=false preview=false error=boom"); c != 1 || buf.count("level=WARN") != 1 {
		t.Fatalf("two error answers: %d matching, %d warnings", c, buf.count("level=WARN"))
	}
	nudge(nudgeReply)
	if buf.count("leases nudge recovered") != 1 {
		t.Fatal("no recovery after a good answer")
	}
	nudge("not json")
	nudge(bad)
	if c := buf.count("level=WARN"); c != 2 {
		t.Fatalf("warnings after a failed call then an error answer = %d, want 2", c)
	}
}
