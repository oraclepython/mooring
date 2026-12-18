package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
)

func watchFx(t *testing.T) (*leaseFx, string, string) {
	t.Helper()
	f, h1, h2 := settingsFx(t)
	f.srv.RegisterWatches()
	return f, h1, h2
}

func TestWatchCreateCodes(t *testing.T) {
	f, h1, _ := watchFx(t)
	tests := []struct {
		name, body, code string
		status           int
	}{
		{"server event", `{"type":"gap","target_kind":"all"}`, "server_event", 422},
		{"dhcpd event", `{"type":"dhcpd-died","target_kind":"all"}`, "server_event", 422},
		{"bad type", `{"type":"nope","target_kind":"all"}`, "invalid_type", 422},
		{"bad kind", `{"type":"decline","target_kind":"zone","target":"x"}`, "invalid_target_kind", 422},
		{"unknown host", `{"type":"decline","target_kind":"host","target":"host=0190a000-0000-7000-8000-00000000ffff"}`, "unknown_target", 422},
		{"malformed host", `{"type":"decline","target_kind":"host","target":"h1"}`, "unknown_target", 422},
		{"unknown subnet", `{"type":"decline","target_kind":"subnet","target":"subnet=0190a000-0000-7000-8000-00000000ffff"}`, "unknown_target", 422},
		{"bad ip", `{"type":"decline","target_kind":"ip","target":"300.1.1.1"}`, "invalid_target", 422},
		{"bad mac", `{"type":"decline","target_kind":"mac","target":"zz:11"}`, "invalid_target", 422},
		{"all with target", `{"type":"decline","target_kind":"all","target":"1.2.3.4"}`, "invalid_target", 422},
		{"ok", `{"type":"decline","target_kind":"host","target":"` + h1 + `"}`, "", 201},
		{"duplicate", `{"type":"decline","target_kind":"host","target":"` + h1 + `"}`, "duplicate_watch", 409},
	}
	for _, tc := range tests {
		w := f.do("POST", "/v1/watches", f.authHdr(), tc.body)
		if w.Code != tc.status {
			t.Errorf("%s: status %d, want %d: %s", tc.name, w.Code, tc.status, w.Body.String())
			continue
		}
		if tc.code != "" && problemCode(t, w.Body.String()) != tc.code {
			t.Errorf("%s: %s, want code %s", tc.name, w.Body.String(), tc.code)
		}
	}
}

func TestWatchCRUDRoundTrip(t *testing.T) {
	f, _, _ := watchFx(t)
	w := f.do("POST", "/v1/watches", f.authHdr(), `{"type":"dhcprelease","target_kind":"mac","target":"AA-BB-CC-DD-EE-01"}`)
	m := body(t, w, 201)
	id := m["id"].(string)
	if !strings.HasPrefix(id, "watch=") || w.Header().Get("Location") != "/v1/watches/"+id ||
		m["target"] != "aa:bb:cc:dd:ee:01" || m["notify"] != true || m["auto"] != false || m["created"] == "" {
		t.Fatalf("created %v, Location %q", m, w.Header().Get("Location"))
	}
	if g := body(t, f.do("GET", "/v1/watches/"+id, f.authHdr(), ""), 200); g["id"] != id {
		t.Errorf("get %v", g)
	}
	if l := body(t, f.do("GET", "/v1/watches?type=dhcprelease", f.authHdr(), ""), 200); len(l["items"].([]any)) != 1 {
		t.Errorf("list %v", l)
	}
	if l := body(t, f.do("GET", "/v1/watches?type=decline", f.authHdr(), ""), 200); len(l["items"].([]any)) != 0 {
		t.Errorf("filtered list %v", l)
	}
	if p := body(t, f.do("PATCH", "/v1/watches/"+id, f.authHdr(), `{"notify":false}`), 200); p["notify"] != false || p["target"] != "aa:bb:cc:dd:ee:01" {
		t.Errorf("patch %v", p)
	}
	if w := f.do("DELETE", "/v1/watches/"+id, f.authHdr(), ""); w.Code != 204 {
		t.Fatalf("delete %d", w.Code)
	}
	for _, m := range []string{"GET", "DELETE"} {
		if w := f.do(m, "/v1/watches/"+id, f.authHdr(), ""); w.Code != 404 || problemCode(t, w.Body.String()) != "not_found" {
			t.Errorf("%s after delete: %d %s", m, w.Code, w.Body.String())
		}
	}
}

func hostState(t *testing.T, f *leaseFx, id string) lcHostView {
	t.Helper()
	hosts, outs, set, err := f.srv.lifecycleHosts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_ = outs
	_ = set
	for _, h := range hosts {
		if h.ID == id {
			return lcHostView{Tracked: h.Tracked, TrackedSince: h.TrackedSince, LastSeen: h.LastSeen}
		}
	}
	t.Fatalf("no host %s", id)
	return lcHostView{}
}

type lcHostView struct {
	Tracked      bool
	TrackedSince time.Time
	LastSeen     *time.Time
}

func TestDeleteTrackingWatchUntracks(t *testing.T) {
	f, h1, _ := watchFx(t)
	seedLC(t, f, h1, time.Hour)
	if !hostState(t, f, h1).Tracked {
		t.Fatal("not tracked after seeding")
	}
	ws, _ := f.srv.store.WatchList(t.Context(), store.WatchQuery{TargetKind: "host", Target: h1})
	if w := f.do("DELETE", "/v1/watches/"+ws[0].ID, f.authHdr(), ""); w.Code != 204 {
		t.Fatalf("delete %d", w.Code)
	}
	if hostState(t, f, h1).Tracked {
		t.Error("still tracked")
	}
	m, _ := f.srv.appliedModel(t.Context())
	if _, _, ok := model.FindByID(m, h1); !ok {
		t.Error("reservation gone from the applied model")
	}
}

func TestRetrackRestartsClock(t *testing.T) {
	f, h1, _ := watchFx(t)
	seedLC(t, f, h1, 30*24*time.Hour)
	ws, _ := f.srv.store.WatchList(t.Context(), store.WatchQuery{TargetKind: "host", Target: h1})
	f.do("DELETE", "/v1/watches/"+ws[0].ID, f.authHdr(), "")
	before := time.Now().Add(-time.Second)
	body(t, f.do("POST", "/v1/watches", f.authHdr(), `{"type":"dhcpack","target_kind":"host","target":"`+h1+`"}`), 201)
	s := hostState(t, f, h1)
	if !s.Tracked || s.TrackedSince.Before(before) || s.LastSeen != nil {
		t.Errorf("after re-track: %+v", s)
	}
}

func TestAppliedNewHostTracked(t *testing.T) {
	for _, tracking := range []bool{true, false} {
		f, _, _ := watchFx(t)
		after := mustLcModel(t)
		h1 := resv(t, after, "h1").ID
		before := &model.Model{}
		if !tracking {
			set, _ := f.srv.store.LifecycleSettingsGet(t.Context())
			set.TrackingNewReservations = false
			if _, err := f.srv.store.LifecycleSettingsPut(t.Context(), set, set.Version); err != nil {
				t.Fatal(err)
			}
		}
		if err := f.srv.lifecycleApplied(t.Context(), draft.Applied{Before: before, After: after, Cause: draft.CauseDeploy}); err != nil {
			t.Fatal(err)
		}
		rows, _ := f.srv.store.HostLifecycles(t.Context())
		if len(rows) != 2 {
			t.Fatalf("tracking=%v: %d rows", tracking, len(rows))
		}
		ws, _ := f.srv.store.WatchList(t.Context(), store.WatchQuery{Type: "dhcpack", TargetKind: "host", Target: h1})
		if tracking && (len(ws) != 1 || !ws[0].Auto || ws[0].Notify) {
			t.Errorf("watch %+v", ws)
		}
		if !tracking && len(ws) != 0 {
			t.Errorf("watch with tracking off: %+v", ws)
		}
	}
	// Before nil: the first import is seeded (leg 15e fix wave).
	f, _, _ := watchFx(t)
	f.srv.noAutoSeed = false
	if err := f.srv.lifecycleApplied(t.Context(), draft.Applied{After: mustLcModel(t)}); err != nil {
		t.Fatal(err)
	}
	if rows, _ := f.srv.store.HostLifecycles(t.Context()); len(rows) != 2 {
		t.Errorf("rows with nil Before: %d", len(rows))
	}
}

func TestAppliedDeletedHostCleaned(t *testing.T) {
	f, h1, h2 := watchFx(t)
	seedLC(t, f, h1, time.Hour)
	seedLC(t, f, h2, time.Hour)
	other := "host=0190a000-0000-7000-8000-00000000abcd" // not in Before: untouched
	seedLC(t, f, other, time.Hour)
	applied, _ := f.srv.appliedModel(t.Context())
	if err := f.srv.lifecycleApplied(t.Context(), draft.Applied{Before: applied, After: &model.Model{}}); err != nil {
		t.Fatal(err)
	}
	ws, _ := f.srv.store.WatchList(t.Context(), store.WatchQuery{})
	if len(ws) != 1 || ws[0].Target != other {
		t.Errorf("watches left: %v", ws)
	}
	rows, _ := f.srv.store.HostLifecycles(t.Context())
	if len(rows) != 1 || rows[0].HostID != other {
		t.Errorf("rows %v", rows)
	}
}

func TestSeedOnceOnly(t *testing.T) {
	f, h1, _ := watchFx(t)
	ctx := t.Context()
	if err := f.srv.LifecycleSeed(ctx); err != nil {
		t.Fatal(err)
	}
	ws, _ := f.srv.store.WatchList(ctx, store.WatchQuery{Type: "dhcpack", TargetKind: "host"})
	if len(ws) != 2 {
		t.Fatalf("seeded %d watches", len(ws))
	}
	rows, _ := f.srv.store.HostLifecycles(ctx)
	if len(rows) != 2 {
		t.Fatalf("seeded %d rows", len(rows))
	}
	if err := f.srv.store.WatchDelete(ctx, watchOf(t, ws, h1).ID); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.LifecycleSeed(ctx); err != nil {
		t.Fatal(err)
	}
	if ws, _ := f.srv.store.WatchList(ctx, store.WatchQuery{Target: h1}); len(ws) != 0 {
		t.Errorf("re-seeded: %v", ws)
	}
}

func watchOf(t *testing.T, ws []store.Watch, target string) store.Watch {
	t.Helper()
	for _, w := range ws {
		if w.Target == target {
			return w
		}
	}
	t.Fatalf("no watch for %s", target)
	return store.Watch{}
}

func TestWatchHistoryEntries(t *testing.T) {
	f, h1, _ := watchFx(t)
	ctx := t.Context()
	list := func() []any {
		return body(t, f.do("GET", "/v1/history?cause=lifecycle", f.authHdr(), ""), 200)["items"].([]any)
	}
	m := body(t, f.do("POST", "/v1/watches", f.authHdr(), `{"type":"decline","target_kind":"host","target":"`+h1+`"}`), 201)
	id := m["id"].(string)
	body(t, f.do("PATCH", "/v1/watches/"+id, f.authHdr(), `{"notify":false}`), 200)
	if n := len(list()); n != 1 {
		t.Fatalf("notify patch wrote a history entry: %d", n)
	}
	body(t, f.do("PATCH", "/v1/watches/"+id, f.authHdr(), `{"type":"abandoned"}`), 200)
	f.do("DELETE", "/v1/watches/"+id, f.authHdr(), "")
	items := list()
	if len(items) != 3 {
		t.Fatalf("%d entries: %v", len(items), items)
	}
	var actions []string
	for _, it := range items { // newest first
		e := it.(map[string]any)
		actions = append(actions, e["action"].(string))
		if e["kind"] != "watch" || e["entity"] != id || e["by"] != "manual" {
			t.Errorf("entry %v", e)
		}
	}
	if strings.Join(actions, ",") != "deleted,changed,created" {
		t.Errorf("actions %v", actions)
	}
	// An automatic watch: by automatic, actor mooring.
	if err := f.srv.watchHistory(ctx, store.Watch{ID: "watch=x", Type: "dhcpack", TargetKind: "host", Target: h1, Auto: true}, "created", "automatic", "mooring"); err != nil {
		t.Fatal(err)
	}
	es, _ := f.srv.store.ListHistory(ctx, store.HistoryQuery{Entity: "watch=x", Limit: 10})
	if len(es) != 1 || es[0].By != "automatic" || es[0].Actor != "mooring" || es[0].Name != "dhcpack host "+h1 || es[0].Cause != "lifecycle" {
		t.Errorf("auto entry %+v", es)
	}
}

func TestWatchPatchNotifyOnGoneHost(t *testing.T) {
	f, _, _ := watchFx(t)
	wt, err := f.srv.store.WatchCreate(t.Context(), store.Watch{Type: "decline", TargetKind: "host",
		Target: "host=0190a000-0000-7000-8000-00000000ffff", Notify: true})
	if err != nil {
		t.Fatal(err)
	}
	m := body(t, f.do("PATCH", "/v1/watches/"+wt.ID, f.authHdr(), `{"notify":false}`), 200)
	if m["notify"] != false {
		t.Fatalf("notify = %v", m["notify"])
	}
}

func TestWatchPatchRetargetClearsAuto(t *testing.T) {
	f, h1, _ := watchFx(t)
	wt, err := f.srv.store.WatchCreate(t.Context(), store.Watch{Type: "decline", TargetKind: "host", Target: h1, Auto: true})
	if err != nil {
		t.Fatal(err)
	}
	m := body(t, f.do("PATCH", "/v1/watches/"+wt.ID, f.authHdr(), `{"notify":false}`), 200)
	if m["auto"] != true {
		t.Fatalf("notify-only patch cleared auto: %v", m)
	}
	m = body(t, f.do("PATCH", "/v1/watches/"+wt.ID, f.authHdr(), `{"target_kind":"all","target":""}`), 200)
	if m["auto"] != false {
		t.Fatalf("retarget kept auto: %v", m)
	}
}
