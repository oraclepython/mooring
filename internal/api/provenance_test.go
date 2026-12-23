package api

import (
	"slices"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/store"
)

// globalItem finds the option (by name) or statement (by keyword) in a GET /v1/global answer.
func globalItem(t *testing.T, g map[string]any, list, key, name string) map[string]any {
	t.Helper()
	items, _ := g[list].([]any)
	for _, it := range items {
		m := it.(map[string]any)
		if m[key] == name {
			return m
		}
	}
	t.Fatalf("no %s %q in %v", list, name, items)
	return nil
}

// TestGlobalLastChange pins the recorded path format of global items and shows
// last_change per item: the second deploy changes two items, the others keep the first.
func TestGlobalLastChange(t *testing.T) {
	d := newDepFixture(t)
	deployGlobal := func(tag, dns, lease string) (string, string) {
		w := d.do("PATCH", "/v1/global", d.authHdr(),
			`{"options":[{"name":"domain-name-servers","op":"option","value":"`+dns+`"},{"name":"ntp-servers","op":"option","value":"192.0.2.123"}],`+
				`"statements":[{"text":"default-lease-time `+lease+`"},{"text":"max-lease-time 7200"}]}`,
			"If-Match", tag, "Content-Type", "application/json")
		if w.Code != 200 {
			t.Fatalf("patch: %d %s", w.Code, w.Body.String())
		}
		w = d.deploy(w.Header().Get("ETag"))
		m := body(t, w, 201)
		return w.Header().Get("ETag"), m["revision_id"].(string)
	}
	tag, rev1 := deployGlobal(d.tag, "192.0.2.53", "600")
	_, rev2 := deployGlobal(tag, "192.0.2.54", "4242")
	es, err := d.srv.store.ListHistory(t.Context(), store.HistoryQuery{Entity: "global", Limit: 1000})
	if err != nil || len(es) < 2 {
		t.Fatal(es, err)
	}
	var paths []string
	for _, c := range es[0].Changes {
		paths = append(paths, c.Path)
	}
	slices.Sort(paths)
	if want := []string{"Global/Option(domain-name-servers)#0", "Global/Param(default-lease-time)#0"}; !slices.Equal(paths, want) {
		t.Fatalf("recorded paths %v, want %v", paths, want)
	}
	g := body(t, d.do("GET", "/v1/global", d.authHdr(), ""), 200)
	rev := func(list, key, name string) any {
		lc, _ := globalItem(t, g, list, key, name)["last_change"].(map[string]any)
		if lc == nil || lc["cause"] != "deploy" {
			return lc
		}
		return lc["revision"]
	}
	for _, c := range []struct {
		list, key, name, want string
	}{
		{"options", "name", "domain-name-servers", rev2},
		{"statements", "keyword", "default-lease-time", rev2},
		{"options", "name", "ntp-servers", rev1},
		{"statements", "keyword", "max-lease-time", rev1},
	} {
		if got := rev(c.list, c.key, c.name); got != c.want {
			t.Errorf("%s: last_change revision %v, want %v", c.name, got, c.want)
		}
	}
}

// TestReservationOriginLifecycleFilters covers last_change on reservations and the
// origin and lifecycle list filters.
func TestReservationOriginLifecycleFilters(t *testing.T) {
	f := newLeaseFx(t)
	f.srv.RegisterLifecycle()
	tag := f.addHost(t, f.tag, "oh1", "02:00:00:00:00:d1", "192.168.30.61")
	tag = f.addHost(t, tag, "oh2", "02:00:00:00:00:d2", "192.168.30.62")
	tag = f.addHost(t, tag, "oh3", "02:00:00:00:00:d3", "192.168.30.63")
	body(t, f.deploy(tag), 201)
	ids := []string{idOf(t, f.fixture, "host:oh1"), idOf(t, f.fixture, "host:oh2"), idOf(t, f.fixture, "host:oh3")}
	for i, id := range ids {
		if _, err := f.srv.store.HostLifecycleEnsure(t.Context(), id, time.Now().Add(-30*day)); err != nil {
			t.Fatal(err)
		}
		if i < 2 {
			if _, err := f.srv.store.HostSeen(t.Context(), id, time.Now().Add(-day), "00:11:22:33:44:55"); err != nil {
				t.Fatal(err)
			}
		}
	}
	// a hand edit reconciled after the deploy: newest entry of host 0
	f.putHistory(t, store.HistoryEntry{ID: "zz-p1", Time: time.Now().Add(time.Hour), RevisionID: "rev-a", Cause: "reconcile", By: "x", Entity: ids[0], Kind: "host", Action: "updated"})
	list := func(q string) map[string]any {
		return body(t, f.do("GET", "/v1/reservations"+q, f.authHdr(), ""), 200)
	}
	all := list("")
	for _, r := range all["reservations"].([]any) {
		m := r.(map[string]any)
		lc, has := m["last_change"]
		if !has {
			t.Fatalf("row lacks last_change: %v", m)
		}
		if m["id"] == ids[0] && lc.(map[string]any)["revision"] != "rev-a" {
			t.Errorf("host 0: %v", lc)
		}
		if m["id"] == ids[1] && lc.(map[string]any)["cause"] != "deploy" {
			t.Errorf("host 1: %v", lc)
		}
	}
	if got := idsOf(list("?origin=hand")["reservations"]); !slices.Equal(got, []string{ids[0]}) {
		t.Errorf("hand: %v", got)
	}
	m := list("?origin=mooring")
	got := idsOf(m["reservations"])
	if slices.Contains(got, ids[0]) || !slices.Contains(got, ids[1]) {
		t.Errorf("mooring: %v", got)
	}
	if pg := m["page"].(map[string]any); int(pg["total"].(float64)) != len(got) {
		t.Errorf("page %v", pg)
	}
	for _, q := range []string{"?origin=x", "?lifecycle=bogus"} {
		if w := f.do("GET", "/v1/reservations"+q, f.authHdr(), ""); w.Code != 400 {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
	want := itemIDs(body(t, f.do("GET", "/v1/lifecycle?state=never_seen", f.authHdr(), ""), 200))
	m = list("?lifecycle=never_seen")
	got = idsOf(m["reservations"])
	slices.Sort(want)
	slices.Sort(got)
	if len(want) == 0 || !slices.Equal(got, want) {
		t.Errorf("never_seen: %v want %v", got, want)
	}
	if pg := m["page"].(map[string]any); int(pg["total"].(float64)) != len(want) {
		t.Errorf("page %v", pg)
	}
}
