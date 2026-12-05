package leasewatch

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
)

func serveReadNow(t *testing.T) (string, chan ReadNowRequest) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "rn.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	reqs := make(chan ReadNowRequest)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = ServeReadNow(ctx, l, reqs) }()
	t.Cleanup(func() { cancel(); <-done })
	return sock, reqs
}

func ask(t *testing.T, sock, line string) map[string]any {
	t.Helper()
	c, err := net.DialTimeout("unix", sock, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(15 * time.Second))
	c.Write([]byte(line + "\n"))
	b, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%q: %v", b, err)
	}
	return m
}

func TestReadNowRoundTrip(t *testing.T) {
	sock, reqs := serveReadNow(t)
	go func() {
		r := <-reqs
		r.Reply <- ReadNowResult{Stored: true, Leases: 7, Dhcpd: helperproto.TargetStatus{Running: true}, ReadAt: time.Now()}
	}()
	m := ask(t, sock, `{"op":"read-now"}`)
	if m["stored"] != true || m["leases"] != float64(7) || m["preview"] != false {
		t.Fatalf("%v", m)
	}
}

func TestReadNowUnknownOp(t *testing.T) {
	sock, _ := serveReadNow(t)
	for _, l := range []string{`{"op":"restart"}`, `nonsense`} {
		if m := ask(t, sock, l); m["error"] != "unknown op" {
			t.Fatalf("%s: %v", l, m)
		}
	}
}

func TestReadNowCountsLowerCase(t *testing.T) {
	b, err := json.Marshal(ReadNowResult{Stored: true, Counts: &PushResult{Added: 1, Kept: 2, Ended: 3, Pruned: 4}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `"counts":{"added":1,"kept":2,"ended":3,"pruned":4}`; !strings.Contains(string(b), want) {
		t.Fatalf("want %s in %s", want, b)
	}
}
