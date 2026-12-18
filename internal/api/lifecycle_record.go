package api

import (
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/store"
)

// SetLifecycleKick sets the engine wake-up that kick calls.
func (s *Server) SetLifecycleKick(f func()) { s.kickFn = f }

// kick wakes the lifecycle engine; a no-op while none is set.
func (s *Server) kick() {
	if s.kickFn != nil {
		s.kickFn()
	}
}

// LifecycleGate records the watched-time clock: an outage opens when the
// gate closes and ends when it opens.
func (s *Server) LifecycleGate(st dhcpgate.State) {
	if s.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var err error
	if st.Open {
		err = s.store.OutageClose(ctx, time.Now())
		s.kick()
	} else {
		err = s.store.OutageOpen(ctx, time.Now(), string(st.Reason))
	}
	if err != nil {
		s.watchBroken.Store(true)
		s.log.Error("outage not recorded", "err_type", errType(err))
	}
}

// LifecycleStart records the time Mooring was down as an outage, and opens
// one while the gate is not open. It runs before the subscriber starts.
func (s *Server) LifecycleStart(ctx context.Context) error {
	defer s.watchReady.Store(true)
	s.ackLost.Store(false)
	err := s.lifecycleStart(ctx)
	if err != nil {
		s.watchBroken.Store(true)
		return err
	}
	s.watchBroken.Store(false)
	return nil
}

// StartWatch is the start-up order that matters: the watch record is read
// (LifecycleStart) before the start-time retention can prune its evidence.
func (s *Server) StartWatch(ctx context.Context) error {
	err := s.LifecycleStart(ctx)
	s.StartLeases(ctx)
	return err
}

func (s *Server) lifecycleStart(ctx context.Context) error {
	now := s.clock()
	last, ok, err := s.store.LastWatched(ctx)
	if err != nil {
		return err
	}
	if ok {
		if err := s.store.OutageAdd(ctx, last, now, "mooring-down"); err != nil {
			return err
		}
	}
	if !s.gate().Open {
		return s.store.OutageOpen(ctx, now, "starting")
	}
	return nil
}

// LifecycleEvent is the events subscriber's first OnEvent: last seen,
// watch notifications, server-event notifications and gap outages.
func (s *Server) LifecycleEvent(e dhcpevent.Event) {
	ctx := context.Background()
	switch e.Type {
	case dhcpevent.Died:
		s.Notify(ctx, e.Type, "error", "dhcpd died", "", e)
		return
	case dhcpevent.ConfigError:
		s.Notify(ctx, e.Type, "error", "dhcpd reported a configuration error", "", e)
		return
	case dhcpevent.Gap:
		s.lifecycleGap(ctx, e)
		return
	case dhcpevent.Started:
		return
	}
	m, err := s.appliedModel(ctx)
	if err != nil {
		s.log.Warn("lifecycle: applied model unavailable", "err_type", errType(err))
		if e.Type == dhcpevent.DHCPAck && s.store != nil {
			s.ackLostNotify(ctx, e)
		}
	}
	var hosts []semantic.Reservation
	if m != nil {
		hosts = semantic.Reservations(m)
	}
	if e.Type == dhcpevent.DHCPAck {
		s.lifecycleAck(ctx, e, hosts)
	}
	if s.store == nil {
		return
	}
	ws, err := s.store.WatchList(ctx, store.WatchQuery{Type: e.Type})
	if err != nil {
		s.log.Error("lifecycle: watches unreadable", "err_type", errType(err))
		return
	}
	subOf, cidr := subnetFunc(m), subnetCIDRFunc(m)
	who := e.IP
	if who == "" {
		who = e.MAC
	}
	for _, w := range ws {
		if w.Notify && matchWatch(w, e, hosts, subOf, cidr) {
			s.Notify(ctx, "watch-match", "info", e.Type+" "+who+" ("+w.Target+")", w.ID, e)
		}
	}
}

// ackLostNotify holds automatic deletion until a restart and says why.
func (s *Server) ackLostNotify(ctx context.Context, e dhcpevent.Event) {
	s.ackLost.Store(true)
	s.notifyDaily(ctx, time.Now(), "lifecycle-ack-lost", "error",
		"a DHCPACK could not be recorded (applied model or last-seen write failed): automatic deletion holds until Mooring restarts",
		"",
		map[string]any{"ip": e.IP, "mac": e.MAC, "time": e.Time})
}

// mismatchDue reports whether ip-mac-mismatch for key may be raised at now
// (none within 24 h) and records it; entries older than 24 h are dropped.
func (s *Server) mismatchDue(key string, now time.Time) bool {
	s.mismatchMu.Lock()
	defer s.mismatchMu.Unlock()
	if s.mismatchAt == nil {
		s.mismatchAt = map[string]time.Time{}
	}
	for k, t := range s.mismatchAt {
		if now.Sub(t) >= 24*time.Hour {
			delete(s.mismatchAt, k)
		}
	}
	if _, ok := s.mismatchAt[key]; ok {
		return false
	}
	s.mismatchAt[key] = now
	return true
}

func (s *Server) lifecycleAck(ctx context.Context, e dhcpevent.Event, hosts []semantic.Reservation) {
	mac := strings.ToLower(e.MAC)
	for _, h := range hosts {
		if !slices.Contains(h.Addresses, e.IP) {
			continue
		}
		if h.MAC != mac && !h.ClientID {
			if s.mismatchDue(h.ID+"|"+mac, s.clock()) {
				s.Notify(ctx, "ip-mac-mismatch", "warning",
					e.IP+" answered to "+e.MAC+", reserved for "+h.Name, h.ID,
					map[string]string{"ip": e.IP, "mac": e.MAC, "host_id": h.ID, "host": h.Name})
			}
			return
		}
		moved, err := s.store.HostSeen(ctx, h.ID, e.Time, mac)
		if err != nil {
			s.log.Error("last seen not recorded", "err_type", errType(err))
			if s.store != nil {
				s.ackLostNotify(ctx, e)
			}
			return
		}
		if moved {
			if s.hub != nil {
				s.hub.Publish(events.Event{Name: "lifecycle", Data: map[string]any{"ids": []string{h.ID}}})
			}
			s.kick()
		}
		return
	}
}

func (s *Server) lifecycleGap(ctx context.Context, e dhcpevent.Event) {
	var d struct {
		Start *string `json:"start"`
		End   *string `json:"end"`
	}
	_ = json.Unmarshal(e.Detail, &d)
	end := e.Time
	if d.End != nil {
		if t, err := time.Parse(time.RFC3339Nano, *d.End); err == nil {
			end = t
		}
	}
	var start time.Time
	if d.Start != nil {
		if t, err := time.Parse(time.RFC3339Nano, *d.Start); err == nil {
			start = t
		}
	}
	if s.store != nil && start.IsZero() {
		at := time.Now()
		if got, err := s.store.DhcpEventGet(ctx, e.ID); err == nil {
			at = got.ReceivedAt
		}
		if prev, ok, err := s.store.DhcpEventBefore(ctx, at); err != nil {
			s.log.Error("gap start unreadable", "err_type", errType(err))
		} else if ok {
			start = prev.ReceivedAt
		}
	}
	s.Notify(ctx, "gap", "warning", "events were missed", "", e)
	if s.store == nil || start.IsZero() {
		return
	}
	if err := s.store.OutageAdd(ctx, start, end, "gap"); err != nil {
		s.watchBroken.Store(true)
		s.log.Error("gap outage not recorded", "err_type", errType(err))
	}
}

// matchWatch reports whether the host event e is one the watch w is about.
// subnetOf is the id of the subnet holding an address, cidrOf the
// "<network>/<bits>" of a subnet id.
func matchWatch(w store.Watch, e dhcpevent.Event, hosts []semantic.Reservation, subnetOf func(netip.Addr) string, cidrOf func(id string) string) bool {
	if w.Type != e.Type {
		return false
	}
	switch w.TargetKind {
	case "all":
		return true
	case "ip":
		return e.IP != "" && e.IP == w.Target
	case "mac":
		return e.MAC != "" && strings.EqualFold(e.MAC, w.Target)
	case "host":
		for _, h := range hosts {
			if h.ID == w.Target {
				return (e.IP != "" && slices.Contains(h.Addresses, e.IP)) ||
					(e.MAC != "" && !h.ClientID && h.MAC != "" && strings.EqualFold(e.MAC, h.MAC))
			}
		}
	case "subnet":
		if a, err := netip.ParseAddr(e.IP); err == nil && subnetOf(a) == w.Target {
			return true
		}
		if e.Type == dhcpevent.NoFreeLeases {
			var d struct {
				Network string `json:"network"`
			}
			if json.Unmarshal(e.Detail, &d) == nil && d.Network != "" {
				c := cidrOf(w.Target)
				return c != "" && c == d.Network
			}
		}
	}
	return false
}

// pruneLifecycle drops the notifications and closed outages older than cut.
func (s *Server) pruneLifecycle(ctx context.Context, cut time.Time) {
	if n, err := s.store.NotificationPrune(ctx, cut); err != nil {
		s.log.Error("notification retention failed", "err_type", errType(err))
	} else if n > 0 {
		s.log.Info("notifications pruned", "deleted", n)
	}
	ocut := cut
	if rows, err := s.store.HostLifecycles(ctx); err != nil {
		s.log.Error("outage retention skipped", "err_type", errType(err))
		return
	} else {
		for _, r := range rows {
			since := r.TrackedSince
			if r.LastSeen != nil && r.LastSeen.After(since) {
				since = *r.LastSeen
			}
			if since.Before(ocut) {
				ocut = since
			}
		}
	}
	if n, err := s.store.OutagePrune(ctx, ocut); err != nil {
		s.log.Error("outage retention failed", "err_type", errType(err))
	} else if n > 0 {
		s.log.Info("outages pruned", "deleted", n)
	}
	if n, err := s.store.OutageCompact(ctx, cut); err != nil {
		s.log.Error("outage compaction failed", "err_type", errType(err))
	} else if n > 0 {
		s.log.Info("outages compacted", "merged", n)
	}
}
