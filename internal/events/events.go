// Package events is the in-process hub of server events for the GUI stream.
package events

import (
	"maps"
	"slices"
	"sync"
)

// Event is one server event for the GUI stream. Data is JSON-encodable and
// already masked.
type Event struct {
	Name string // SSE event name, e.g. "drift"
	Data any
	// Lossy events (live dhcpd log lines and DHCP events) are skipped for a
	// subscriber that is too far behind (lossyLimit) instead of dropping the
	// subscriber: a burst of them must not end a stream that carries a deployment's result.
	Lossy bool
	// Missed is, for a Lossy event, the name of the event a subscriber that
	// was skipped is owed; empty = none.
	Missed string
}

// subBuffer is each subscriber's buffer.
const subBuffer = 256

// lossyLimit is how much of the buffer Lossy events may fill: the rest stays
// free for normal ones, so a burst of leases or log lines does not end a
// stream that is about to carry a deployment's result.
const lossyLimit = subBuffer - 64

// Hub fans events out to subscribers.
type Hub struct {
	mu   sync.Mutex
	subs map[chan Event]*sub
	done bool // closed: no subscribers, no events
}

// sub is one subscription's state, under Hub.mu.
type sub struct {
	owed map[string]struct{} // Missed names of skipped events
}

// NewHub returns an empty hub.
func NewHub() *Hub { return &Hub{subs: map[chan Event]*sub{}} }

// Subscribe returns a channel (buffer subBuffer) of events and a cancel func that
// removes the subscription and closes the channel; it may be called more
// than once.
func (h *Hub) Subscribe() (<-chan Event, func()) {
	ch, _, cancel := h.SubscribeOwed()
	return ch, cancel
}

// SubscribeOwed is Subscribe for a subscriber that wants to know what it
// missed: owed returns, sorted, the Missed names of the events skipped since
// the last call and clears them; nil when none or after cancel or Close.
func (h *Hub) SubscribeOwed() (<-chan Event, func() []string, func()) {
	ch := make(chan Event, subBuffer)
	h.mu.Lock()
	if h.done {
		h.mu.Unlock()
		close(ch)
		return ch, func() []string { return nil }, func() {}
	}
	h.subs[ch] = &sub{}
	h.mu.Unlock()
	return ch, func() []string { return h.takeOwed(ch) }, func() { h.drop(ch) }
}

func (h *Hub) takeOwed(ch chan Event) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.subs[ch]
	if s == nil || len(s.owed) == 0 {
		return nil
	}
	names := slices.Sorted(maps.Keys(s.owed))
	s.owed = nil
	return names
}

func (h *Hub) drop(ch chan Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.subs[ch]; ok {
		delete(h.subs, ch)
		close(ch)
	}
}

// Publish sends e to every subscriber without blocking: a subscriber whose
// buffer is full is dropped (its channel closed). A Lossy event is skipped
// for a subscriber holding lossyLimit events or more and, when it names a
// Missed event, noted as owed to it.
func (h *Hub) Publish(e Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch, s := range h.subs {
		// Only Publish sends, under mu: len(ch) can only shrink meanwhile.
		if e.Lossy && len(ch) >= lossyLimit {
			if e.Missed != "" {
				if s.owed == nil {
					s.owed = map[string]struct{}{}
				}
				s.owed[e.Missed] = struct{}{}
			}
			continue
		}
		select {
		case ch <- e:
		default:
			delete(h.subs, ch)
			close(ch)
		}
	}
}

// Subscribers is the number of current subscriptions.
func (h *Hub) Subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// Close closes every subscriber channel; later Subscribe calls return a
// closed channel and Publish does nothing. It may be called more than once.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.done = true
	for ch := range h.subs {
		delete(h.subs, ch)
		close(ch)
	}
}
