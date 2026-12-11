package api

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/store"
)

func lifecycleFx(t *testing.T) (*leaseFx, string, string) {
	t.Helper()
	f, h1, h2 := settingsFx(t)
	f.srv.RegisterLifecycle()
	seedLC(t, f, h1, 1*day)
	seedLC(t, f, h2, 20*day)
	return f, h1, h2
}

func itemIDs(m map[string]any) []string {
	return idsOf(m["items"])
}

func TestLifecycleListFilterSort(t *testing.T) {
	f, h1, h2 := lifecycleFx(t)
	get := func(q string, code int) map[string]any {
		return body(t, f.do("GET", "/v1/lifecycle"+q, f.authHdr(), ""), code)
	}
	if got := itemIDs(get("", 200)); !slices.Equal(got, []string{h1, h2}) {
		t.Fatalf("default sort %v", got)
	}
	if got := itemIDs(get("?sort=last_seen", 200)); !slices.Equal(got, []string{h2, h1}) {
		t.Fatalf("last_seen %v", got)
	}
	if got := itemIDs(get("?state=stale", 200)); !slices.Equal(got, []string{h2}) {
		t.Fatalf("state %v", got)
	}
	if got := itemIDs(get("?q=H1", 200)); !slices.Equal(got, []string{h1}) {
		t.Fatalf("q name %v", got)
	}
	if got := itemIDs(get("?q=10.0.1.6", 200)); !slices.Equal(got, []string{h2}) {
		t.Fatalf("q ip %v", got)
	}
	if got := itemIDs(get("?q=00:11:22:33:44:55", 200)); !slices.Equal(got, []string{h1}) {
		t.Fatalf("q mac %v", got)
	}
	m := get("?state=bogus", 400)
	if e := m["errors"].([]any)[0].(map[string]any); e["code"] != "invalid_state" {
		t.Fatalf("%v", m)
	}
	get("?sort=bogus", 400)

	// delete_at is null while deletion is off; the row fields.
	rows := get("?sort=delete_at", 200)["items"].([]any)
	r := rows[0].(map[string]any)
	if r["delete_at"] != nil || r["id"] != h1 || r["name"] != "h1" || r["mac"] != "00:11:22:33:44:55" ||
		r["tracked"] != true || r["state"] != "active" || r["watch_id"] == nil || r["last_seen"] == nil {
		t.Fatalf("%v", r)
	}
	s, err := f.srv.store.LifecycleSettingsGet(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s.DeleteEnabled = true
	if _, err := f.srv.store.LifecycleSettingsPut(t.Context(), s, s.Version); err != nil {
		t.Fatal(err)
	}
	rows = get("?sort=delete_at", 200)["items"].([]any)
	if got := itemIDs(get("?sort=delete_at", 200)); !slices.Equal(got, []string{h2, h1}) {
		t.Fatalf("delete_at %v", got)
	}
	if rows[0].(map[string]any)["delete_at"] == nil || rows[1].(map[string]any)["stale_at"] == nil {
		t.Fatalf("%v", rows[0])
	}
}

func TestLifecycleCounts(t *testing.T) {
	f, _, _ := lifecycleFx(t)
	m := body(t, f.do("GET", "/v1/lifecycle?state=active", f.authHdr(), ""), 200)
	c := m["counts"].(map[string]any)
	want := map[string]float64{"active": 1, "stale": 1, "not_tracked": 0, "never_seen": 0}
	for k, v := range want {
		if c[k] != v {
			t.Errorf("counts %v, want %v", c, want)
			break
		}
	}
	if len(m["items"].([]any)) != 1 {
		t.Fatalf("%v", m)
	}
}

func TestReservationHasLifecycle(t *testing.T) {
	f, _ := hostFixture(t, regionSrc)
	m := headModel(t, f)
	var hs []string
	for _, r := range semantic.Reservations(m) {
		hs = append(hs, r.ID)
	}
	if len(hs) < 2 {
		t.Fatalf("need two hosts, have %d", len(hs))
	}
	f.srv.appliedFn = func(context.Context) (*model.Model, error) { return m, nil }
	if _, err := f.srv.store.WatchCreate(t.Context(), store.Watch{Type: "dhcpack", TargetKind: "host", Target: hs[0], Auto: true}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := f.srv.store.HostLifecycleEnsure(t.Context(), hs[0], now.Add(-30*day)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.store.HostSeen(t.Context(), hs[0], now.Add(-time.Hour), "00:11:22:33:44:55"); err != nil {
		t.Fatal(err)
	}
	g := body(t, f.do("GET", "/v1/reservations/"+hs[0], f.authHdr(), ""), 200)
	l, _ := g["lifecycle"].(map[string]any)
	if l == nil || l["state"] != "active" || l["tracked"] != true || l["watch_id"] == nil || l["last_seen"] == nil || l["last_mac"] != "00:11:22:33:44:55" {
		t.Fatalf("%v", g["lifecycle"])
	}
	for _, k := range []string{"id", "name", "ips", "mac"} {
		if _, ok := l[k]; ok {
			t.Errorf("lifecycle has %s", k)
		}
	}
	g = body(t, f.do("GET", "/v1/reservations/"+hs[1], f.authHdr(), ""), 200)
	l, _ = g["lifecycle"].(map[string]any)
	if l == nil || l["state"] != "not_tracked" || l["watch_id"] != nil || l["tracked"] != false {
		t.Fatalf("%v", g["lifecycle"])
	}
	// a host the applied model does not have yet
	m2 := mustLcModel(t)
	f.srv.appliedFn = func(context.Context) (*model.Model, error) { return m2, nil }
	g = body(t, f.do("GET", "/v1/reservations/"+hs[0], f.authHdr(), ""), 200)
	if v, ok := g["lifecycle"]; !ok || v != nil {
		t.Fatalf("lifecycle %v, want null", v)
	}
}
