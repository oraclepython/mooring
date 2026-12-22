// Package dhcpsub subscribes to the helper's DHCP event stream, stores every
// event and streams the fresh ones on to the GUI hub.
package dhcpsub

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

// Default back-off between connection attempts.
const (
	defaultBackoffMin = time.Second
	defaultBackoffMax = 60 * time.Second
)

// stableAfter is how long a connection must stay up to reset the back-off.
const stableAfter = 5 * time.Minute

// Recorder is the store side. Recording is idempotent per event id.
type Recorder interface {
	DhcpEventRecordAt(context.Context, store.DhcpEvent, *store.HelperCursor) (bool, error)
	DhcpEventHelperCursor(context.Context) (store.HelperCursor, error)
	DhcpEventCursorSet(context.Context, store.HelperCursor) error
}

// Gate is told about the connection and about each event.
type Gate interface {
	Connected(ctx context.Context, at time.Time)
	Disconnected()
	Event(ctx context.Context, e dhcpevent.Event)
}

// Status is the subscriber's connection state.
type Status struct {
	Connected   bool
	Since       time.Time
	LastEventAt time.Time
	LastError   string
}

// Subscriber consumes the helper's event socket.
type Subscriber struct {
	Socket string
	Store  Recorder
	Gate   Gate
	Hub    *events.Hub
	Log    *slog.Logger
	Now    func() time.Time // nil: time.Now
	// OnEvent, when set, is called once for each newly stored event.
	OnEvent func(dhcpevent.Event)

	// Back-off bounds, zero = default; fields so tests can shorten them.
	backoffMin, backoffMax time.Duration

	mu sync.Mutex
	st Status
	// a store write failed and none succeeded since (leg 21); under mu
	storeFailing bool
}

func (s *Subscriber) failing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.storeFailing
}

func (s *Subscriber) setFailing(v bool) {
	s.mu.Lock()
	s.storeFailing = v
	s.mu.Unlock()
}

func (s *Subscriber) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Status returns a snapshot of the connection state.
func (s *Subscriber) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st
}

func (s *Subscriber) update(f func(*Status)) {
	s.mu.Lock()
	f(&s.st)
	s.mu.Unlock()
}

// Run subscribes until ctx is done, reconnecting with back-off; it returns
// nil then.
func (s *Subscriber) Run(ctx context.Context) error {
	minDelay := cmp.Or(s.backoffMin, defaultBackoffMin)
	maxDelay := cmp.Or(s.backoffMax, defaultBackoffMax)
	delay := minDelay
	for ctx.Err() == nil {
		start := s.now()
		delivered, err := s.once(ctx)
		if ctx.Err() != nil {
			break
		}
		s.Gate.Disconnected()
		s.update(func(st *Status) { st.Connected = false; st.LastError = err.Error() })
		wait := pause(delay, minDelay, delivered, s.now().Sub(start))
		s.Log.Warn("helper events: disconnected", "err", err, "retry_in", wait.String())
		delay = min(wait*2, maxDelay)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-t.C:
		}
		t.Stop()
	}
	s.Gate.Disconnected()
	s.update(func(st *Status) { st.Connected = false })
	return nil
}

// pause is the pause before the next attempt: min after a connection that
// delivered an event or stayed up stableAfter, else cur.
func pause(cur, min time.Duration, delivered bool, up time.Duration) time.Duration {
	if delivered || up >= stableAfter {
		return min
	}
	return cur
}

// once makes one connection; it always returns a non-nil error.
func (s *Subscriber) once(ctx context.Context) (delivered bool, err error) {
	cur, err := s.Store.DhcpEventHelperCursor(ctx)
	if err != nil {
		s.Log.Error("helper events: read cursor", "err", err)
		return false, err
	}
	var basis time.Time
	epoch := cur.Epoch
	gateOpen := false
	connected := func(helloEpoch string) {
		if cur.Epoch == "" && helloEpoch != "" {
			// A cursor from before leg 20: the helper accepted our after
			// under its epoch, so keep the pair from now on.
			if err := s.Store.DhcpEventCursorSet(ctx, store.HelperCursor{Epoch: helloEpoch, After: cur.After}); err != nil {
				s.Log.Error("helper events: store epoch", "err", err)
				s.setFailing(true)
			}
		}
		epoch = helloEpoch
		basis = s.now()
		s.update(func(st *Status) { st.Connected = true; st.Since = basis; st.LastError = "" })
		if s.failing() {
			// A write probe: open the gate only once the store takes writes again.
			probe := store.HelperCursor{Epoch: cmp.Or(cur.Epoch, helloEpoch), After: cur.After}
			if err := s.Store.DhcpEventCursorSet(ctx, probe); err != nil {
				s.Log.Error("helper events: store still failing; the gate stays closed", "err", err)
				s.update(func(st *Status) { st.LastError = "store: " + err.Error() })
				return
			}
			s.setFailing(false)
		}
		gateOpen = true
		s.Gate.Connected(ctx, basis)
	}
	// open is called for a stored event: the store works, so the gate may open.
	open := func() {
		if !gateOpen {
			s.setFailing(false)
			s.update(func(st *Status) { st.LastError = "" })
			gateOpen = true
			s.Gate.Connected(ctx, basis)
		}
	}
	err = dhcpevent.SubscribeEpoch(ctx, s.Socket, cur.Epoch, cur.After, connected, func(e dhcpevent.Event) error {
		if err := s.handle(ctx, basis, epoch, e, open); err != nil {
			return err // a store failure is not a delivery: the back-off grows
		}
		delivered = true
		return nil
	})
	return delivered, err
}

// cursorFor is where the cursor moves when e is stored (leg 20): to e.Seq
// for a spooled event; to first_seq-1 for the server's spool-reset or
// spool-overflow gap (seq 0), so a reconnect resumes in the new range;
// nowhere (nil) for anything else.
func cursorFor(epoch string, e dhcpevent.Event) *store.HelperCursor {
	if e.Seq > 0 {
		return &store.HelperCursor{Epoch: epoch, After: e.Seq}
	}
	if e.Type != dhcpevent.Gap {
		return nil
	}
	var d struct {
		Reason   string `json:"reason"`
		FirstSeq uint64 `json:"first_seq"`
	}
	if json.Unmarshal(e.Detail, &d) != nil || d.FirstSeq < 1 || (d.Reason != "spool-reset" && d.Reason != "spool-overflow") {
		return nil
	}
	return &store.HelperCursor{Epoch: epoch, After: d.FirstSeq - 1}
}

func (s *Subscriber) handle(ctx context.Context, basis time.Time, epoch string, e dhcpevent.Event, open func()) error {
	e.Line = helperproto.Mask(e.Line)
	e.Name = helperproto.Mask(e.Name)
	received := s.now().UTC()
	if e.Time.IsZero() {
		s.Log.Warn("helper events: event without time; using the receive time", "id", e.ID)
		e.Time = received
	}
	stored, err := s.Store.DhcpEventRecordAt(ctx, store.DhcpEvent{
		ID: e.ID, Seq: e.Seq, Type: e.Type, Time: e.Time, Source: e.Source,
		IP: e.IP, MAC: e.MAC, Name: e.Name, Line: e.Line, Detail: e.Detail,
		ReceivedAt: received,
	}, cursorFor(epoch, e))
	if err != nil {
		s.Log.Error("helper events: store event", "id", e.ID, "seq", e.Seq, "err", err)
		s.setFailing(true)
		return err
	}
	if open != nil {
		open()
	}
	s.update(func(st *Status) { st.LastEventAt = received })
	if stored && !e.Time.Before(basis) && s.Hub != nil {
		s.Hub.Publish(events.Event{Name: "dhcp-event", Data: s.view(e, received),
			Lossy: true, Missed: "dhcp-events-missed"})
	}
	if stored && s.OnEvent != nil {
		s.OnEvent(e)
	}
	s.Gate.Event(ctx, e)
	return nil
}

// view is the event JSON plus received_at.
func (s *Subscriber) view(e dhcpevent.Event, received time.Time) map[string]any {
	m := map[string]any{}
	b, err := json.Marshal(e)
	if err == nil {
		err = json.Unmarshal(b, &m)
	}
	if err != nil {
		s.Log.Error("helper events: build event view", "id", e.ID, "err", err)
	}
	m["received_at"] = received.Format(time.RFC3339Nano)
	return m
}
