package events

import (
	"testing"
	"time"
)

func recv(t *testing.T, ch <-chan Event) Event {
	t.Helper()
	select {
	case e, ok := <-ch:
		if !ok {
			t.Fatal("channel closed")
		}
		return e
	case <-time.After(time.Second):
		t.Fatal("no event")
	}
	return Event{}
}

func TestTwoSubscribersReceive(t *testing.T) {
	h := NewHub()
	a, ca := h.Subscribe()
	b, cb := h.Subscribe()
	defer ca()
	defer cb()
	h.Publish(Event{Name: "drift", Data: 1})
	if e := recv(t, a); e.Name != "drift" || e.Data != 1 {
		t.Fatalf("%v", e)
	}
	if e := recv(t, b); e.Name != "drift" {
		t.Fatalf("%v", e)
	}
}

func TestCancelStopsAndCloses(t *testing.T) {
	h := NewHub()
	a, cancel := h.Subscribe()
	cancel()
	cancel() // idempotent
	if _, ok := <-a; ok {
		t.Fatal("channel not closed")
	}
	h.Publish(Event{Name: "x"}) // must not panic
}

func TestFullSubscriberDropped(t *testing.T) {
	h := NewHub()
	slow, cancel := h.Subscribe()
	defer cancel()
	fast, cf := h.Subscribe()
	defer cf()
	start := time.Now()
	for i := 0; i < 17; i++ {
		h.Publish(Event{Name: "n", Data: i})
		<-fast
	}
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("Publish blocked: %v", d)
	}
	n := 0
	for range slow { // closed after 16 buffered events
		n++
	}
	if n != 16 {
		t.Fatalf("buffered %d", n)
	}
}

func TestCloseClosesSubscribers(t *testing.T) {
	h := NewHub()
	a, _ := h.Subscribe()
	h.Close()
	if _, ok := <-a; ok {
		t.Error("existing subscriber channel not closed")
	}
	b, cancel := h.Subscribe()
	if _, ok := <-b; ok {
		t.Error("channel from a closed hub is open")
	}
	cancel()
	h.Publish(Event{Name: "x"})
	h.Close()
	if h.Subscribers() != 0 {
		t.Error("subscribers after close")
	}
}
