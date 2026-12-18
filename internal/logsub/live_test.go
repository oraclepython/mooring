package logsub

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/events"
)

// A line added to the helper's ring after the subscriber connected reaches the hub at once.
func TestLiveLineReachesHub(t *testing.T) {
	sp, err := dhcpevent.OpenSpool(t.TempDir(), dhcpevent.SpoolOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ring := &dhcpevent.LogRing{Size: 100}
	sock := filepath.Join(t.TempDir(), "ev.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &dhcpevent.Server{Spool: sp, Lines: ring, PeerUID: os.Getuid(), PeerGID: os.Getgid()}
	go srv.Serve(l)
	defer l.Close()
	hub := events.NewHub()
	ch, cancel := hub.Subscribe()
	defer cancel()
	s := &Subscriber{Socket: sock, Hub: hub}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go s.Run(ctx)
	time.Sleep(500 * time.Millisecond) // connected
	ring.Add(time.Now().UTC(), "DHCPACK live")
	select {
	case e := <-ch:
		if e.Name != "log-line" {
			t.Fatalf("event %q", e.Name)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no log-line event")
	}
}
