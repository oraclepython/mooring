package events

import (
	"slices"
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
	for i := 0; i <= subBuffer; i++ {
		h.Publish(Event{Name: "n", Data: i})
		<-fast
	}
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("Publish blocked: %v", d)
	}
	n := 0
	for range slow { // closed after subBuffer buffered events
		n++
	}
	if n != subBuffer {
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

// TestLossyEventsSkipFullSubscriber: a burst of lossy events beyond the
// buffer skips the subscriber instead of dropping it; a later normal event
// still arrives once there is room (leg 17d: log lines during a deployment).
func TestLossyEventsSkipFullSubscriber(t *testing.T) {
	h := NewHub()
	ch, cancel := h.Subscribe()
	defer cancel()
	for i := 0; i < subBuffer+50; i++ {
		h.Publish(Event{Name: "log-line", Lossy: true})
	}
	if h.Subscribers() != 1 {
		t.Fatalf("subscriber dropped by lossy events")
	}
	for i := 0; i < lossyLimit; i++ {
		<-ch
	}
	h.Publish(Event{Name: "deploy-result"})
	if e, ok := <-ch; !ok || e.Name != "deploy-result" {
		t.Fatalf("got %+v %v", e, ok)
	}
}

// TestFullSubscriberDroppedByNormalEvent: a normal event to a full
// subscriber still drops it (its stream ends and the client reconnects).
func TestFullSubscriberDroppedByNormalEvent(t *testing.T) {
	h := NewHub()
	_, cancel := h.Subscribe()
	defer cancel()
	for i := 0; i <= subBuffer; i++ {
		h.Publish(Event{Name: "drift"})
	}
	if h.Subscribers() != 0 {
		t.Fatalf("full subscriber kept")
	}
}

func TestSkippedEventIsOwedOnce(t *testing.T) {
	h := NewHub()
	_, owed, cancel := h.SubscribeOwed()
	defer cancel()
	for i := 0; i < lossyLimit; i++ {
		h.Publish(Event{Name: "dhcp-event", Lossy: true, Missed: "dhcp-events-missed"})
	}
	if got := owed(); got != nil {
		t.Fatalf("owed before any skip: %v", got)
	}
	for i := 0; i < 3; i++ {
		h.Publish(Event{Name: "dhcp-event", Lossy: true, Missed: "dhcp-events-missed"})
	}
	if got := owed(); !slices.Equal(got, []string{"dhcp-events-missed"}) {
		t.Fatalf("owed %v", got)
	}
	if got := owed(); got != nil {
		t.Fatalf("second owed %v", got)
	}
	if h.Subscribers() != 1 {
		t.Fatal("subscriber dropped")
	}
}

func TestDeliveredEventOwesNothing(t *testing.T) {
	h := NewHub()
	_, owed, cancel := h.SubscribeOwed()
	defer cancel()
	h.Publish(Event{Name: "dhcp-event", Lossy: true, Missed: "dhcp-events-missed"})
	if got := owed(); got != nil {
		t.Fatalf("owed %v", got)
	}
}

func TestLossyWithoutMissedOwesNothing(t *testing.T) {
	h := NewHub()
	_, owed, cancel := h.SubscribeOwed()
	defer cancel()
	for i := 0; i < subBuffer+3; i++ {
		h.Publish(Event{Name: "log-line", Lossy: true})
	}
	if got := owed(); got != nil {
		t.Fatalf("owed %v", got)
	}
}

func TestOwedPerSubscriber(t *testing.T) {
	h := NewHub()
	_, slowOwed, cancelSlow := h.SubscribeOwed()
	defer cancelSlow()
	fast, fastOwed, cancelFast := h.SubscribeOwed()
	defer cancelFast()
	for i := 0; i < subBuffer+1; i++ {
		h.Publish(Event{Name: "dhcp-event", Lossy: true, Missed: "dhcp-events-missed"})
		<-fast
	}
	if got := fastOwed(); got != nil {
		t.Fatalf("fast owed %v", got)
	}
	if got := slowOwed(); !slices.Equal(got, []string{"dhcp-events-missed"}) {
		t.Fatalf("slow owed %v", got)
	}
}

// TestBurstLeavesRoomForNormalEvents: a burst of lossy events never fills
// the buffer, so a deployment's result still gets through (leg 21d).
func TestBurstLeavesRoomForNormalEvents(t *testing.T) {
	h := NewHub()
	ch, cancel := h.Subscribe()
	defer cancel()
	for i := 0; i < subBuffer+50; i++ {
		h.Publish(Event{Name: "dhcp-event", Lossy: true})
	}
	h.Publish(Event{Name: "deploy-result"})
	if h.Subscribers() != 1 {
		t.Fatal("subscriber dropped after a burst of lossy events")
	}
	for i := 0; i < lossyLimit; i++ {
		<-ch
	}
	if e := <-ch; e.Name != "deploy-result" {
		t.Fatalf("got %+v", e)
	}
}
