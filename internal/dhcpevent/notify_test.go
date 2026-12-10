package dhcpevent

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSubscribeNotifyConnected(t *testing.T) {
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
