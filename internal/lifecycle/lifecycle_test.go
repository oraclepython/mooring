package lifecycle

import (
	"reflect"
	"testing"
	"time"
)

const day = 24 * time.Hour

var t0 = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

func at(d time.Duration) *time.Time { x := t0.Add(d); return &x }

func iv(s, e time.Duration) Interval { return Interval{Start: t0.Add(s), End: at(e)} }

func TestWatchedSubtractsOutages(t *testing.T) {
	now := t0
	from := t0.Add(-20 * day)
	cases := []struct {
		name string
		outs []Interval
		want time.Duration
	}{
		{"none", nil, 20 * day},
		{"overlap", []Interval{iv(-10*day, -6*day), iv(-8*day, -4*day)}, 14 * day},
		{"nested", []Interval{iv(-10*day, -4*day), iv(-8*day, -6*day)}, 14 * day},
		{"clipped", []Interval{iv(-30*day, -15*day)}, 15 * day},
		{"open", []Interval{{Start: t0.Add(-5 * day)}}, 15 * day},
		{"all", []Interval{iv(-30*day, 0)}, 0},
	}
	for _, c := range cases {
		if got := Watched(from, now, c.outs); got != c.want {
			t.Errorf("%s: %v want %v", c.name, got, c.want)
		}
	}
}

func set() Settings {
	return Settings{StaleEnabled: true, StaleAfter: 14 * day, DeleteEnabled: true, DeleteAfter: 90 * day}
}

func TestEvaluateStates(t *testing.T) {
	tracked := func(since time.Duration, seen *time.Time) Host {
		return Host{ID: "h", Tracked: true, TrackedSince: t0.Add(since), LastSeen: seen}
	}
	noDel := set()
	noDel.DeleteEnabled = false
	noStale := set()
	noStale.StaleEnabled = false
	cases := []struct {
		name  string
		h     Host
		s     Settings
		outs  []Interval
		state string
		del   bool
	}{
		{"untracked", Host{ID: "h", TrackedSince: t0.Add(-100 * day)}, set(), nil, NotTracked, false},
		{"never3", tracked(-3*day, nil), set(), nil, NeverSeen, false},
		{"never15", tracked(-15*day, nil), set(), nil, Stale, false},
		{"seen2", tracked(-100*day, at(-2*day)), set(), nil, Active, false},
		{"outage", tracked(-100*day, at(-20*day)), set(), []Interval{iv(-18*day, -8*day)}, Active, false},
		{"disabled", tracked(-100*day, at(-50*day)), noStale, nil, Active, false},
		{"delete", tracked(-100*day, at(-91*day)), set(), nil, Stale, true},
	}
	for _, c := range cases {
		st := Evaluate(c.h, c.s, c.outs, t0)
		if st.State != c.state || st.DeleteEligible != c.del {
			t.Errorf("%s: %+v", c.name, st)
		}
		if c.state == NotTracked && (st.StaleAt != nil || st.DeleteAt != nil) {
			t.Errorf("%s: projections %+v", c.name, st)
		}
	}
	st := Evaluate(tracked(-3*day, nil), set(), nil, t0)
	if st.StaleAt == nil || !st.StaleAt.Equal(t0.Add(11*day)) || st.Age != 3*day {
		t.Errorf("never3: %+v", st)
	}
	if st.DeleteAt == nil || !st.DeleteAt.Equal(t0.Add(87*day)) {
		t.Errorf("never3 delete: %+v", st)
	}
	st = Evaluate(tracked(-100*day, at(-20*day)), set(), []Interval{iv(-18*day, -8*day)}, t0)
	if st.Age != 10*day {
		t.Errorf("outage age %v", st.Age)
	}
	// open outage: clock stands still, no projections.
	st = Evaluate(tracked(-3*day, nil), set(), []Interval{{Start: t0.Add(-1 * day)}}, t0)
	if st.StaleAt != nil || st.DeleteAt != nil || st.Age != 2*day {
		t.Errorf("open outage: %+v", st)
	}
}

func TestEffectLowersThreshold(t *testing.T) {
	var hs []Host
	for _, d := range []int{2, 5, 13, 20} {
		hs = append(hs, Host{ID: string(rune('a' + d)), Tracked: true, TrackedSince: t0.Add(-time.Duration(d) * day)})
	}
	before := Settings{StaleEnabled: true, StaleAfter: 14 * day}
	after := Settings{StaleEnabled: true, StaleAfter: 3 * day}
	stale, del := Effect(hs, before, after, nil, t0)
	if !reflect.DeepEqual(stale, []string{hs[1].ID, hs[2].ID}) || len(del) != 0 {
		t.Fatalf("%v %v", stale, del)
	}
}

func TestNextDueClamp(t *testing.T) {
	due := func(d time.Duration) []Status { return []Status{{StaleAt: at(d)}} }
	cases := []struct {
		sts  []Status
		want time.Duration
	}{
		{nil, 24 * time.Hour},
		{due(10 * time.Minute), time.Hour},
		{due(3 * time.Hour), 3 * time.Hour},
		{due(72 * time.Hour), 24 * time.Hour},
		{[]Status{{DeleteAt: at(5 * time.Hour)}, {StaleAt: at(2 * time.Hour)}}, 2 * time.Hour},
		{due(-time.Hour), 24 * time.Hour},
	}
	for i, c := range cases {
		if got := NextDue(c.sts, t0); got != c.want {
			t.Errorf("%d: %v want %v", i, got, c.want)
		}
	}
}

func TestReasonText(t *testing.T) {
	seen := time.Date(2026, 9, 9, 14, 2, 30, 0, time.UTC)
	h := Host{TrackedSince: time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC), LastSeen: &seen, LastMAC: "02:aa:bb:cc:dd:ee"}
	if got, want := Reason(h, 90), "stale: not seen for 90 days (last DHCPACK 09 Sep 2026, 14:02 UTC from 02:aa:bb:cc:dd:ee)"; got != want {
		t.Errorf("%q", got)
	}
	h.LastSeen = nil
	if got, want := Reason(h, 90), "stale: never seen since tracking began 12 Dec 2026 UTC"; got != want {
		t.Errorf("%q", got)
	}
}
