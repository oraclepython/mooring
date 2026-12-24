// Package lifecycle is the pure model of host lifecycle: a watched-time
// clock that stops during Mooring outages, host states, the projected
// stale and delete times, and the effect of changing the settings. It does
// no I/O and never reads the clock; callers pass the time in.
package lifecycle

import (
	"fmt"
	"slices"
	"time"

	"github.com/oraclepython/mooring/internal/store"
)

// Host states.
const (
	Active     = "active"
	Stale      = "stale"
	NotTracked = "not_tracked"
	NeverSeen  = "never_seen"
)

// Interval is a period during which Mooring was not watching. A nil End
// means the outage is still open.
type Interval struct {
	Start time.Time
	End   *time.Time
}

// Settings are the lifecycle thresholds as durations.
type Settings struct {
	StaleEnabled  bool
	StaleAfter    time.Duration
	DeleteEnabled bool
	DeleteAfter   time.Duration
}

// FromStore converts stored settings (days) to durations.
func FromStore(s store.LifecycleSettings) Settings {
	return Settings{
		StaleEnabled:  s.StaleEnabled,
		StaleAfter:    time.Duration(s.StaleAfterDays) * 24 * time.Hour,
		DeleteEnabled: s.DeleteEnabled,
		DeleteAfter:   time.Duration(s.DeleteAfterDays) * 24 * time.Hour,
	}
}

// Host is what the lifecycle knows of one reservation.
type Host struct {
	ID, Name, MAC string
	IPs           []string
	Tracked       bool
	TrackedSince  time.Time
	LastSeen      *time.Time
	LastMAC       string
}

// Status is the evaluated lifecycle state of one host.
type Status struct {
	HostID, State  string
	Age            time.Duration
	StaleAt        *time.Time
	DeleteAt       *time.Time
	DeleteEligible bool
}

// Watched is the time between from and now during which Mooring watched:
// (now-from) minus the union of the outages clipped to [from, now].
func Watched(from, now time.Time, outs []Interval) time.Duration {
	total := now.Sub(from)
	if total <= 0 {
		return 0
	}
	type span struct{ s, e time.Time }
	var spans []span
	for _, o := range outs {
		s, e := o.Start, now
		if o.End != nil {
			e = *o.End
		}
		if s.Before(from) {
			s = from
		}
		if e.After(now) {
			e = now
		}
		if e.After(s) {
			spans = append(spans, span{s, e})
		}
	}
	slices.SortFunc(spans, func(a, b span) int { return a.s.Compare(b.s) })
	var out time.Duration
	var cur *span
	for i := range spans {
		sp := spans[i]
		if cur == nil {
			cur = &sp
			continue
		}
		if !sp.s.After(cur.e) {
			if sp.e.After(cur.e) {
				cur.e = sp.e
			}
			continue
		}
		out += cur.e.Sub(cur.s)
		cur = &sp
	}
	if cur != nil {
		out += cur.e.Sub(cur.s)
	}
	return max(total-out, 0)
}

func openOutage(outs []Interval, now time.Time) bool {
	for _, o := range outs {
		if o.End == nil && !o.Start.After(now) {
			return true
		}
	}
	return false
}

// Evaluate computes the state of h at now under s and the outages outs.
func Evaluate(h Host, s Settings, outs []Interval, now time.Time) Status {
	st := Status{HostID: h.ID, State: NotTracked}
	since := h.TrackedSince
	if h.LastSeen != nil && h.LastSeen.After(since) {
		since = *h.LastSeen
	}
	st.Age = Watched(since, now, outs)
	if !h.Tracked {
		return st
	}
	stale := s.StaleEnabled && st.Age >= s.StaleAfter
	switch {
	case stale:
		st.State = Stale
	case h.LastSeen == nil:
		st.State = NeverSeen
	default:
		st.State = Active
	}
	st.DeleteEligible = s.DeleteEnabled && st.Age >= s.DeleteAfter
	if openOutage(outs, now) {
		return st
	}
	if s.StaleEnabled && !stale {
		t := now.Add(s.StaleAfter - st.Age)
		st.StaleAt = &t
	}
	if s.DeleteEnabled && !st.DeleteEligible {
		t := now.Add(s.DeleteAfter - st.Age)
		st.DeleteAt = &t
	}
	return st
}

// Effect lists the ids of hosts that are newly stale and newly
// delete-eligible under after compared with before, each sorted.
func Effect(hs []Host, before, after Settings, outs []Interval, now time.Time) (stale, del []string) {
	for _, h := range hs {
		b, a := Evaluate(h, before, outs, now), Evaluate(h, after, outs, now)
		if a.State == Stale && b.State != Stale {
			stale = append(stale, h.ID)
		}
		if a.DeleteEligible && !b.DeleteEligible {
			del = append(del, h.ID)
		}
	}
	slices.Sort(stale)
	slices.Sort(del)
	return stale, del
}

// NextDue is the time until the earliest future StaleAt or DeleteAt,
// clamped to [1h, 24h]; 24h when there is none.
func NextDue(sts []Status, now time.Time) time.Duration {
	best := 24 * time.Hour
	found := false
	for _, st := range sts {
		for _, p := range []*time.Time{st.StaleAt, st.DeleteAt} {
			if p == nil || !p.After(now) {
				continue
			}
			if d := p.Sub(now); !found || d < best {
				best, found = d, true
			}
		}
	}
	return min(max(best, time.Hour), 24*time.Hour)
}

// Reason is the human text for why a host is stale.
func Reason(h Host, deleteAfterDays int) string {
	if h.LastSeen == nil {
		return "stale: never seen since tracking began " + h.TrackedSince.UTC().Format("02 Jan 2006 MST")
	}
	return fmt.Sprintf("stale: not seen for %d days (last DHCPACK %s from %s)",
		deleteAfterDays, h.LastSeen.UTC().Format("02 Jan 2006, 15:04 MST"), h.LastMAC)
}
