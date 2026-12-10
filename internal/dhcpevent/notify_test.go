package dhcpevent

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestSubscribeNotifyConnected(t *testing.T) {
	connectGrace = 50 * time.Millisecond
	for _, n := range []int{0, 1} {
		r := newSrv(t, SpoolOptions{}, time.Hour)
		appendN(t, r.sp, n)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		connected := 0
		events := 0
		stop := errors.New("stop")
		done := make(chan error, 1)
		go func() {
			done <- SubscribeNotify(ctx, r.sock, 0, func() { connected++ }, func(Event) error {
				if connected != 1 {
					t.Errorf("event before connected")
				}
				events++
				return stop
			})
		}()
		if n == 0 {
			time.Sleep(200 * time.Millisecond)
			cancel()
		}
		<-done
		cancel()
		if connected != 1 || events != n {
			t.Fatalf("n=%d connected=%d events=%d", n, connected, events)
		}
	}
}

func TestSubscribeNotifyBusyNotConnected(t *testing.T) {
	connectGrace = 100 * time.Millisecond
	sock := fakeServer(t, func(c net.Conn) { c.Write([]byte("{\"error\":\"busy\"}\n")) })
	for i := 0; i < 20; i++ {
		called := false
		err := SubscribeNotify(context.Background(), sock, 0, func() { called = true }, func(Event) error { return nil })
		if err == nil || !strings.Contains(err.Error(), "busy") || called {
			t.Fatalf("round %d: err %v connected %v", i, err, called)
		}
	}
}

func TestSubscribeNotifyEmptyAfterGrace(t *testing.T) {
	connectGrace = 100 * time.Millisecond
	r := newSrv(t, SpoolOptions{}, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	at := make(chan time.Duration, 1)
	start := time.Now()
	go SubscribeNotify(ctx, r.sock, 0, func() { at <- time.Since(start) }, func(Event) error { return nil })
	select {
	case d := <-at:
		if d < 90*time.Millisecond {
			t.Fatalf("connected after %v, before the grace", d)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("never connected")
	}
}
