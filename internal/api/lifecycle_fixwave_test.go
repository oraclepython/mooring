package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/lifecycle"
	"github.com/oraclepython/mooring/internal/store"
)

// I1

func TestLifecycleStartBeforePrune(t *testing.T) {
	s, st, _, _ := lcServer(t)
	ctx := context.Background()
	s.cfg.EnvSet = map[string]bool{"MOORING_LEASE_HISTORY_DAYS": true}
	s.cfg.LeaseHistoryDays = 30
	now := time.Now()
	if err := st.OutageAdd(ctx, now.Add(-50*24*time.Hour), now.Add(-40*24*time.Hour), "old"); err != nil {
		t.Fatal(err)
	}
	s.gateState = func() dhcpgate.State { return dhcpgate.State{Open: true} }
	if err := s.StartWatch(ctx); err != nil {
		t.Fatal(err)
	}
	os, _ := st.Outages(ctx, now.Add(-60*24*time.Hour))
	var found bool
	for _, o := range os {
		if o.Reason == "mooring-down" && o.Start.Before(now.Add(-39*24*time.Hour)) {
			found = true
		}
	}
	if !found {
		t.Fatalf("no mooring-down outage from the pre-retention evidence: %+v", os)
	}
}

func TestOutagePruneKeepsOutagesWithinOldestSince(t *testing.T) {
	s, st, _, _ := lcServer(t)
	ctx := context.Background()
	s.cfg.EnvSet = map[string]bool{"MOORING_LEASE_HISTORY_DAYS": true}
	s.cfg.LeaseHistoryDays = 30
	now := time.Now()
	if _, err := st.HostLifecycleEnsure(ctx, "h-a", now.Add(-60*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := st.OutageAdd(ctx, now.Add(-50*24*time.Hour), now.Add(-45*24*time.Hour), "keep"); err != nil {
		t.Fatal(err)
	}
	if err := st.OutageAdd(ctx, now.Add(-80*24*time.Hour), now.Add(-70*24*time.Hour), "drop"); err != nil {
		t.Fatal(err)
	}
	s.pruneAll(ctx)
	os, _ := st.Outages(ctx, now.Add(-100*24*time.Hour))
	if len(os) != 1 || os[0].Reason != "keep" {
		t.Fatalf("outages %+v", os)
	}
}

// I2

type failStore struct {
	store.Store
	lastWatched, outageOpen bool
}

func (f failStore) LastWatched(ctx context.Context) (time.Time, bool, error) {
	if f.lastWatched {
		return time.Time{}, false, errors.New("boom")
	}
	return f.Store.LastWatched(ctx)
}

func (f failStore) OutageOpen(ctx context.Context, at time.Time, reason string) error {
	if f.outageOpen {
		return errors.New("boom")
	}
	return f.Store.OutageOpen(ctx, at, reason)
}

func heldCheck(t *testing.T, f *leaseFx, e *Engine, h1 string) {
	t.Helper()
	e.pass(t.Context())
	e.pass(t.Context())
	if staleSet(t, f)[h1] {
		t.Fatal("host marked stale while the watch record is broken")
	}
	ns := notes(t, f.srv.store, "lifecycle-held")
	if len(ns) != 1 || ns[0].Severity != "error" || !strings.HasPrefix(ns[0].Title, "lifecycle held: Mooring could not record") {
		t.Fatalf("notes %+v", ns)
	}
	if n := notes(t, f.srv.store, "host-stale"); len(n) != 0 {
		t.Fatalf("host-stale %+v", n)
	}
}

func TestEngineHeldAfterStartFailure(t *testing.T) {
	f, e, _, h1, _ := engineFx(t)
	seedLC(t, f, h1, 20*day)
	f.srv.store = failStore{Store: f.srv.store, lastWatched: true}
	if err := f.srv.LifecycleStart(t.Context()); err == nil {
		t.Fatal("start did not fail")
	}
	heldCheck(t, f, e, h1)
}

func TestEngineHeldAfterOutageWriteFailure(t *testing.T) {
	f, e, _, h1, _ := engineFx(t)
	seedLC(t, f, h1, 20*day)
	f.srv.store = failStore{Store: f.srv.store, outageOpen: true}
	f.srv.LifecycleGate(dhcpgate.State{Open: false, Reason: dhcpgate.EventsUnavailable})
	heldCheck(t, f, e, h1)
}

// I3

type failLifecycles struct{ store.Store }

func (failLifecycles) HostLifecycles(context.Context) ([]store.HostLifecycle, error) {
	return nil, errors.New("boom")
}

func TestReservationGetLifecycleErrorIsNull(t *testing.T) {
	f, _ := hostFixture(t, regionSrc)
	h1 := semantic.Reservations(headModel(t, f))[0].ID
	f.srv.store = failLifecycles{f.srv.store}
	w := f.do("GET", "/v1/reservations/"+h1, f.authHdr(), "")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	b := decodeBytes(t, w.Body.String())
	if v, ok := b["lifecycle"]; !ok || v != nil {
		t.Fatalf("lifecycle %v", v)
	}
}

// I4

type failEnsure struct {
	store.Store
	bad string
}

func (f failEnsure) HostLifecycleEnsure(ctx context.Context, id string, since time.Time) (store.HostLifecycle, error) {
	if id == f.bad {
		return store.HostLifecycle{}, errors.New("boom")
	}
	return f.Store.HostLifecycleEnsure(ctx, id, since)
}

func TestSeedContinuesOnHostError(t *testing.T) {
	s, st, m, logs := lcServer(t)
	h1, h2 := resv(t, m, "h1").ID, resv(t, m, "h2").ID
	s.store = failEnsure{Store: st, bad: h1}
	if err := s.LifecycleSeed(t.Context()); err != nil {
		t.Fatal(err)
	}
	rows, _ := st.HostLifecycles(t.Context())
	if len(rows) != 1 || rows[0].HostID != h2 {
		t.Fatalf("rows %+v", rows)
	}
	if set, _ := st.LifecycleSettingsGet(t.Context()); !set.Seeded {
		t.Fatal("not seeded")
	}
	if !strings.Contains(logs.String(), `"level":"ERROR"`) {
		t.Fatalf("host error not logged: %s", logs.String())
	}
}

func TestSeedNoAppliedModelQuiet(t *testing.T) {
	s, st, _, logs := lcServer(t)
	s.appliedFn = func(context.Context) (*model.Model, error) { return nil, store.ErrNotFound }
	if err := s.LifecycleSeed(t.Context()); err != nil {
		t.Fatal(err)
	}
	if set, _ := st.LifecycleSettingsGet(t.Context()); set.Seeded {
		t.Fatal("seeded without a model")
	}
	if logs.Len() != 0 {
		t.Fatalf("log %s", logs.String())
	}
}

func TestSeedAfterImport(t *testing.T) {
	f := newFixture(t, 0)
	f.srv.RegisterRead()
	w := f.do("POST", "/v1/import", "Bearer "+f.token, readFixture(t), "Content-Type", "text/plain")
	if w.Code != 201 {
		t.Fatalf("import %d %s", w.Code, w.Body.String())
	}
	rows, _ := f.srv.store.HostLifecycles(t.Context())
	set, _ := f.srv.store.LifecycleSettingsGet(t.Context())
	if len(rows) == 0 || !set.Seeded {
		t.Fatalf("rows %d seeded %v", len(rows), set.Seeded)
	}
}

// M1, M2

func TestEngineStaleHistoryAndActiveAgain(t *testing.T) {
	f, e, _, h1, _ := engineFx(t)
	seedLC(t, f, h1, 20*day)
	e.pass(t.Context())
	if _, err := f.srv.store.HostSeen(t.Context(), h1, time.Now(), "00:11:22:33:44:55"); err != nil {
		t.Fatal(err)
	}
	e.pass(t.Context())
	es, err := f.srv.store.ListHistory(t.Context(), store.HistoryQuery{Entity: h1, Cause: "lifecycle", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var reasons []string
	for _, x := range es {
		if x.Kind != "reservation" || x.Name != "h1" || x.Action != "changed" || x.By != "automatic" || x.Actor != "mooring" || x.MAC == "" || len(x.IPs) == 0 {
			t.Fatalf("entry %+v", x)
		}
		reasons = append(reasons, x.Reason)
	}
	got := strings.Join(reasons, "|")
	if !strings.Contains(got, "stale: not seen for 20 days — DNS records are being removed") || !strings.Contains(got, "seen again — DNS records are being restored") {
		t.Fatalf("reasons %q", got)
	}
}

func TestHostMarkStaleMissingRow(t *testing.T) {
	_, st, _, _ := lcServer(t)
	now := time.Now()
	if err := st.HostMarkStale(t.Context(), "nope", &now); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err %v", err)
	}
}

func TestMarkStaleEnsuresRow(t *testing.T) {
	f, e, _, h1, _ := engineFx(t)
	seedLC(t, f, h1, 20*day)
	if err := f.srv.store.HostLifecycleDelete(t.Context(), h1); err != nil {
		t.Fatal(err)
	}
	_ = e // a tracked host whose row vanished must not be reported stale without a row
	r := LifecycleRow{Host: lifecycle.Host{ID: h1, Name: "h1", TrackedSince: time.Now().Add(-30 * day)}}
	if f.srv.markStale(t.Context(), r, time.Now()) != true {
		t.Fatal("markStale failed")
	}
	if !staleSet(t, f)[h1] {
		t.Fatal("no mark")
	}
}

// M3

func TestNotifyPublishesFullRow(t *testing.T) {
	s, _, _, _ := lcServer(t)
	hub := events.NewHub()
	s.SetHub(hub)
	ch, cancel := hub.Subscribe()
	defer cancel()
	s.Notify(t.Context(), "gap", "warning", "events were missed", "e1", map[string]string{"a": "b"})
	select {
	case e := <-ch:
		d := e.Data.(map[string]any)
		for _, k := range []string{"id", "time", "type", "severity", "title", "entity", "detail", "read_at"} {
			if _, ok := d[k]; !ok {
				t.Errorf("missing %s in %v", k, d)
			}
		}
		if d["read_at"] != nil || d["detail"] == nil {
			t.Errorf("%v", d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no event")
	}
}

func TestOutagePruneCompactsKeptOutages(t *testing.T) {
	s, st, _, _ := lcServer(t)
	ctx := context.Background()
	s.cfg.EnvSet = map[string]bool{"MOORING_LEASE_HISTORY_DAYS": true}
	s.cfg.LeaseHistoryDays = 30
	now := time.Now()
	if _, err := st.HostLifecycleEnsure(ctx, "h-a", now.Add(-60*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	m := now.Add(-45 * 24 * time.Hour).UTC()
	base := time.Date(m.Year(), m.Month(), 1, 0, 0, 0, 0, time.UTC)
	if lim := now.Add(-58 * 24 * time.Hour); lim.After(base) {
		base = lim
	}
	base = base.Add(time.Hour)
	if err := st.OutageAdd(ctx, base, base.Add(time.Hour), "a"); err != nil {
		t.Fatal(err)
	}
	if err := st.OutageAdd(ctx, base.Add(2*time.Hour), base.Add(3*time.Hour), "b"); err != nil {
		t.Fatal(err)
	}
	s.pruneAll(ctx)
	os, _ := st.Outages(ctx, now.Add(-100*24*time.Hour))
	if len(os) != 1 || os[0].Reason != "compacted" || !os[0].Start.Equal(base) || !os[0].End.Equal(base.Add(3*time.Hour)) {
		t.Fatalf("outages %+v", os)
	}
}
