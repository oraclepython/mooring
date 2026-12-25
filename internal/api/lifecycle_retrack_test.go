package api

import (
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/store"
)

func dhcpackWatchID(t *testing.T, f *leaseFx, host string) string {
	t.Helper()
	ws, err := f.srv.store.WatchList(t.Context(), store.WatchQuery{Type: "dhcpack", TargetKind: "host", Target: host})
	if err != nil {
		t.Fatal(err)
	}
	return watchOf(t, ws, host).ID
}

// A stale host tracked anew before the engine runs is still restored by the
// engine: sweeps, one history entry, one notification (#261).
func TestEngineRetrackedStaleRestoresDNS(t *testing.T) {
	for name, track := range map[string]func(t *testing.T, f *leaseFx, h1, h2 string){
		"create": func(t *testing.T, f *leaseFx, h1, _ string) {
			body(t, f.do("POST", "/v1/watches", f.authHdr(), `{"type":"dhcpack","target_kind":"host","target":"`+h1+`"}`), 201)
		},
		"update": func(t *testing.T, f *leaseFx, h1, h2 string) {
			seedLC(t, f, h2, time.Hour)
			body(t, f.do("PATCH", "/v1/watches/"+dhcpackWatchID(t, f, h2), f.authHdr(), `{"target":"`+h1+`"}`), 200)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, e, _, h1, h2 := engineFx(t)
			seedLC(t, f, h1, 20*day)
			e.pass(t.Context())
			if w := f.do("DELETE", "/v1/watches/"+dhcpackWatchID(t, f, h1), f.authHdr(), ""); w.Code != 204 {
				t.Fatalf("delete %d", w.Code)
			}
			track(t, f, h1, h2)
			if !staleSet(t, f)[h1] {
				t.Fatal("mark cleared before the engine ran")
			}
			restored := func() int {
				t.Helper()
				hist, err := f.srv.store.ListHistory(t.Context(), store.HistoryQuery{Entity: h1, Cause: "lifecycle", Limit: 100})
				if err != nil {
					t.Fatal(err)
				}
				n := 0
				for _, h := range hist {
					if h.Reason == "tracked again — DNS records are being restored" {
						n++
					}
				}
				return n
			}
			for pass := 1; pass <= 2; pass++ {
				e.pass(t.Context())
				if staleSet(t, f)[h1] {
					t.Fatalf("pass %d: mark not cleared", pass)
				}
				wantSweeps(t, f, 1)
				if n := restored(); n != 1 {
					t.Fatalf("pass %d: %d 'tracked again' entries", pass, n)
				}
				if ns := notes(t, f.srv.store, "host-active-again"); len(ns) != 1 || ns[0].Entity != h1 {
					t.Fatalf("pass %d: notes %+v", pass, ns)
				}
			}
		})
	}
}

// Between the retrack and the engine's pass the host still shows the mark; the
// automatic deletion must not take it as due.
func TestEngineRetrackedStaleNotDeleted(t *testing.T) {
	f, rows := delFx(t, true, 0)
	f.srv.RegisterWatches()
	f.srv.gateState = func() dhcpgate.State { return dhcpgate.State{Open: true} }
	f.srv.watchReady.Store(true)
	id, ctx := rows[0].Host.ID, t.Context()
	if _, err := f.srv.store.HostLifecycleEnsure(ctx, id, time.Now().Add(-200*day)); err != nil {
		t.Fatal(err)
	}
	mk := time.Now().Add(-100 * day)
	if err := f.srv.store.HostMarkStale(ctx, id, &mk); err != nil {
		t.Fatal(err)
	}
	body(t, f.do("POST", "/v1/watches", f.authHdr(), `{"type":"dhcpack","target_kind":"host","target":"`+id+`"}`), 201)
	if !staleSet(t, f)[id] {
		t.Fatal("mark cleared before the engine ran")
	}
	f.srv.NewLifecycleEngine().pass(ctx)
	if !hasHost(t, f, id) || !draftEmpty(t, f) {
		t.Fatal("tracked-anew host deleted")
	}
}

// A never-seen host that only stops being stale because the settings changed
// was not tracked anew: it keeps the untracked text and gets no notification.
func TestEngineNeverSeenNoLongerStaleNotTrackedAgain(t *testing.T) {
	for name, change := range map[string]func(*store.LifecycleSettings){
		"threshold raised": func(s *store.LifecycleSettings) { s.StaleAfterDays = 60 },
		"stale off":        func(s *store.LifecycleSettings) { s.StaleEnabled = false },
	} {
		t.Run(name, func(t *testing.T) {
			f, e, _, h1, _ := engineFx(t)
			ctx := t.Context()
			if _, err := f.srv.store.WatchCreate(ctx, store.Watch{Type: "dhcpack", TargetKind: "host", Target: h1}); err != nil {
				t.Fatal(err)
			}
			if _, err := f.srv.store.HostLifecycleEnsure(ctx, h1, time.Now().Add(-20*day)); err != nil {
				t.Fatal(err)
			}
			e.pass(ctx)
			if !staleSet(t, f)[h1] {
				t.Fatal("not marked stale")
			}
			set, err := f.srv.store.LifecycleSettingsGet(ctx)
			if err != nil {
				t.Fatal(err)
			}
			change(&set)
			if _, err := f.srv.store.LifecycleSettingsPut(ctx, set, set.Version); err != nil {
				t.Fatal(err)
			}
			e.pass(ctx)
			if staleSet(t, f)[h1] {
				t.Fatal("mark not cleared")
			}
			hist, err := f.srv.store.ListHistory(ctx, store.HistoryQuery{Entity: h1, Cause: "lifecycle", Limit: 100})
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]int{}
			for _, h := range hist {
				got[h.Reason]++
			}
			if got["untracked — DNS records are being restored"] != 1 || got["tracked again — DNS records are being restored"] != 0 {
				t.Fatalf("reasons %v", got)
			}
			if ns := notes(t, f.srv.store, "host-active-again"); len(ns) != 0 {
				t.Fatalf("notes %+v", ns)
			}
		})
	}
}
