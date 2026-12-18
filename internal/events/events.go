// Package events is the in-process hub of server events for the GUI stream.
package events

import "sync"

// Event is one server event for the GUI stream. Data is JSON-encodable and
// already masked.
type Event struct {
	Name string // SSE event name, e.g. "drift"
	Data any
	// Lossy events (the live dhcpd log lines) are skipped for a subscriber
	// whose buffer is full instead of dropping the subscriber: a burst of
	// log lines must not end a stream that carries a deployment's result.
	Lossy bool
}

// subBuffer is each subscriber's buffer.
const subBuffer = 256

// Hub fans events out to subscribers.
type Hub struct {
	mu   sync.Mutex
	subs map[chan Event]struct{}
	done bool // closed: no subscribers, no events
}

// NewHub returns an empty hub.
func NewHub() *Hub { return &Hub{subs: map[chan Event]struct{}{}} }

// Subscribe returns a channel (buffer subBuffer) of events and a cancel func that
// removes the subscription and closes the channel; it may be called more
// than once.
func (h *Hub) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, subBuffer)
	h.mu.Lock()
	if h.done {
		h.mu.Unlock()
		close(ch)
		return ch, func() {}
	}
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() { h.drop(ch) }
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
// buffer is full is dropped (its channel closed), unless e is Lossy, which
// is then skipped for that subscriber.
func (h *Hub) Publish(e Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- e:
		default:
			if e.Lossy {
				continue
			}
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
