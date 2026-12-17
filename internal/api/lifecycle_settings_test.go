package api

import (
	"context"
	"github.com/oraclepython/mooring/internal/conf/model"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/store"
)

func settingsFx(t *testing.T) (*leaseFx, string, string) {
	t.Helper()
	f := newLeaseFx(t)
	f.srv.RegisterLifecycleSettings()
	f.srv.RegisterHistory()
	m := mustLcModel(t)
	f.srv.appliedFn = func(context.Context) (*model.Model, error) { return m, nil }
	return f, resv(t, m, "h1").ID, resv(t, m, "h2").ID
}

func (f *leaseFx) patchSettings(ifm, body string, q ...string) (int, string, map[string]string) {
	hdr := []string{}
	if ifm != "" {
		hdr = append(hdr, "If-Match", ifm)
	}
	path := "/v1/settings/lifecycle"
	if len(q) > 0 {
		path += q[0]
	}
	w := f.do("PATCH", path, f.authHdr(), body, hdr...)
	return w.Code, w.Body.String(), map[string]string{"ETag": w.Header().Get("ETag")}
}

func TestSettingsGetDefaults(t *testing.T) {
	f, _, _ := settingsFx(t)
	w := f.do("GET", "/v1/settings/lifecycle", f.authHdr(), "")
	m := body(t, w, 200)
	if w.Header().Get("ETag") != `"0"` {
		t.Errorf("etag %q", w.Header().Get("ETag"))
	}
	want := map[string]any{"tracking_new_reservations": true, "stale_enabled": true, "stale_after_days": float64(14),
		"delete_enabled": false, "delete_after_days": float64(90), "dynamic_cleanup_enabled": true, "dynamic_grace_minutes": float64(60)}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %v, want %v", k, m[k], v)
		}
	}
}

func TestSettingsPatchValidation(t *testing.T) {
	f, _, _ := settingsFx(t)
	tests := []struct{ name, body, field string }{
		{"stale 0", `{"stale_after_days":0}`, "stale_after_days"},
		{"stale 366", `{"stale_after_days":366}`, "stale_after_days"},
		{"delete le stale", `{"delete_after_days":14}`, "delete_after_days"},
		{"delete 3651", `{"delete_after_days":3651}`, "delete_after_days"},
		{"grace 4", `{"dynamic_grace_minutes":4}`, "dynamic_grace_minutes"},
		{"grace 1441", `{"dynamic_grace_minutes":1441}`, "dynamic_grace_minutes"},
		{"delete without stale", `{"stale_enabled":false,"delete_enabled":true}`, "delete_enabled"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, b, _ := f.patchSettings(`"0"`, tc.body)
			if c != 422 || !strings.Contains(b, `"`+tc.field+`"`) || problemCode(t, b) != "invalid_setting" {
				t.Errorf("%d %s", c, b)
			}
		})
	}
	if c, b, _ := f.patchSettings(`"0"`, `{"stale_after_days":20,"delete_after_days":10}`); c != 422 ||
		!strings.Contains(b, "delete_after_days must be greater than stale_after_days (20)") {
		t.Errorf("message %d %s", c, b)
	}
	if c, b, _ := f.patchSettings(`"0"`, `{"nope":1}`); c != 400 || problemCode(t, b) != "invalid_body" {
		t.Errorf("unknown %d %s", c, b)
	}
	if got := body(t, f.do("GET", "/v1/settings/lifecycle", f.authHdr(), ""), 200); got["stale_after_days"] != float64(14) {
		t.Errorf("stored %v", got)
	}
}

func TestSettingsPatchIfMatch(t *testing.T) {
	f, _, _ := settingsFx(t)
	if c, b, _ := f.patchSettings("", `{"stale_after_days":20}`); c != 428 {
		t.Errorf("missing %d %s", c, b)
	}
	if c, b, _ := f.patchSettings(`"7"`, `{"stale_after_days":20}`); c != 412 {
		t.Errorf("stale %d %s", c, b)
	}
	c, b, h := f.patchSettings(`"0"`, `{"stale_after_days":20}`)
	if c != 200 || h["ETag"] != `"1"` {
		t.Errorf("ok %d %s %v", c, b, h)
	}
	if c, _, _ := f.patchSettings(`"0"`, `{"stale_after_days":21}`); c != 412 {
		t.Errorf("replay %d", c)
	}
}

func TestSettingsDryRunStoresNothing(t *testing.T) {
	f, h1, _ := settingsFx(t)
	seedLC(t, f, h1, 20*24*time.Hour)
	c, b, h := f.patchSettings(`"0"`, `{"stale_after_days":3}`, "?dry_run=true")
	if c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	if h["ETag"] != `"0"` {
		t.Errorf("etag %q", h["ETag"])
	}
	m := decodeBytes(t, b)
	eff := m["effect"].(map[string]any)
	if m["settings"].(map[string]any)["stale_after_days"] != float64(3) || eff["stale"] == nil || eff["delete"] == nil || len(m) != 2 {
		t.Errorf("%v", m)
	}
	if c, b, _ := f.patchSettings(`"0"`, `{"stale_after_days":3}`, "?dry_run=1"); c != 200 || decodeBytes(t, b)["settings"] == nil {
		t.Errorf("dry_run=1 %d %s", c, b)
	}
	if c, _, _ := f.patchSettings(`"0"`, `{"stale_after_days":3}`, "?dry_run=maybe"); c != 400 {
		t.Errorf("dry_run=maybe %d", c)
	}
	set, err := f.srv.store.LifecycleSettingsGet(t.Context())
	if err != nil || set.Version != 0 || set.StaleAfterDays != 14 {
		t.Errorf("stored %+v %v", set, err)
	}
	if n := notes(t, f.srv.store, "lifecycle-settings-changed"); len(n) != 0 {
		t.Errorf("notifications %v", n)
	}
	hs, _ := f.srv.store.ListHistory(t.Context(), store.HistoryQuery{Limit: 10})
	if len(hs) != 0 {
		t.Errorf("history %v", hs)
	}
}

func TestSettingsPatchEffectAndHistory(t *testing.T) {
	f, h1, h2 := settingsFx(t)
	hub := events.NewHub()
	f.srv.SetHub(hub)
	sub, unsub := hub.Subscribe()
	defer unsub()
	kicks := 0
	f.srv.SetLifecycleKick(func() { kicks++ })
	seedLC(t, f, h1, 20*24*time.Hour)
	seedLC(t, f, h2, 5*24*time.Hour)
	c, b, _ := f.patchSettings(`"0"`, `{"stale_after_days":3,"delete_enabled":true,"delete_after_days":10}`)
	if c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	env := decodeBytes(t, b)
	if env["settings"].(map[string]any)["stale_after_days"] != float64(3) || env["version"] != nil {
		t.Errorf("envelope %v", env)
	}
	eff := env["effect"].(map[string]any)
	if got := idsOf(eff["stale"]); !slices.Equal(got, []string{h2}) {
		t.Errorf("stale %v, want [%s]", got, h2)
	}
	if got := idsOf(eff["delete"]); !slices.Equal(got, []string{h1}) {
		t.Errorf("delete %v, want [%s]", got, h1)
	}
	it := eff["stale"].([]any)[0].(map[string]any)
	if it["name"] != "h2" || it["state"] != "stale" || len(it["ips"].([]any)) != 1 || it["ips"].([]any)[0] != "10.0.1.6" || it["last_seen"] == nil {
		t.Errorf("item %v", it)
	}
	hs, err := f.srv.store.ListHistory(t.Context(), store.HistoryQuery{Cause: "lifecycle", Limit: 10})
	if err != nil || len(hs) != 1 {
		t.Fatalf("history %v %v", hs, err)
	}
	e := hs[0]
	if e.Cause != "lifecycle" || e.Entity != "settings=lifecycle" || e.Kind != "lifecycle-settings" || e.Action != "changed" || e.By != "manual" {
		t.Errorf("%+v", e)
	}
	bs, as := decodeBytes(t, string(e.Before)), decodeBytes(t, string(e.After))
	if bs["stale_after_days"] != float64(14) || bs["delete_enabled"] != false || as["stale_after_days"] != float64(3) ||
		as["delete_enabled"] != true || as["delete_after_days"] != float64(10) || len(as) != 7 || len(bs) != 7 {
		t.Errorf("before %v after %v", bs, as)
	}
	if n := notes(t, f.srv.store, "lifecycle-settings-changed"); len(n) != 1 || !strings.Contains(string(n[0].Detail), h1) {
		t.Errorf("notifications %+v", n)
	}
	if kicks != 1 {
		t.Errorf("kicks %d", kicks)
	}
	seen := false
	for len(sub) > 0 {
		if ev := <-sub; ev.Name == "lifecycle-settings" {
			seen = true
		}
	}
	if !seen {
		t.Error("no lifecycle-settings event")
	}
	if got := f.do("GET", "/v1/history?cause=lifecycle", f.authHdr(), ""); got.Code != 200 {
		t.Errorf("history filter %d %s", got.Code, got.Body.String())
	}
}

func TestHistoryCauseLifecycle(t *testing.T) {
	f, _ := newDNSFx(t)
	f.putHistory(t, store.HistoryEntry{ID: "l1", Cause: "lifecycle", By: "manual", Entity: "settings=lifecycle", Kind: "lifecycle-settings", Name: "lifecycle settings", Action: "changed", Time: time.Now().UTC()})
	if w := f.do("GET", "/v1/history?cause=lifecycle", f.authHdr(), ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"l1"`) {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
	if w := f.do("GET", "/v1/history?cause=bogus", f.authHdr(), ""); w.Code != 400 || !strings.Contains(w.Body.String(), "lifecycle") {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func TestRemoveAcceptsDynamicLeftover(t *testing.T) {
	f, d := newDNSFx(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	id := f.putFinding(t, "dns-finding=0190a000-0000-7000-8000-000000000001", "z.", "dynamic_leftover", t0, nil)
	f.srv.cfg.EnvSet = map[string]bool{"MOORING_DNS_WRITES": true}
	f.srv.cfg.DNSWrites = true
	w := f.do("POST", "/v1/dns/findings/"+id+"/remove", f.authHdr(), "")
	if w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if got := d.list(); len(got) != 1 || got[0].Kind != "remove" || got[0].Target != id {
		t.Errorf("%+v", got)
	}
}

func TestSettingsPatchNoOpStoresNothing(t *testing.T) {
	f, _, _ := settingsFx(t)
	check := func(label string) {
		t.Helper()
		set, err := f.srv.store.LifecycleSettingsGet(t.Context())
		if err != nil || set.Version != 1 {
			t.Errorf("%s: stored %+v %v", label, set, err)
		}
		if n := notes(t, f.srv.store, "lifecycle-settings-changed"); len(n) != 1 {
			t.Errorf("%s: notifications %v", label, n)
		}
		hs, _ := f.srv.store.ListHistory(t.Context(), store.HistoryQuery{Limit: 10})
		if len(hs) != 1 {
			t.Errorf("%s: history %v", label, hs)
		}
	}
	if c, b, h := f.patchSettings(`"0"`, `{"stale_after_days":20}`); c != 200 || h["ETag"] != `"1"` {
		t.Fatalf("first %d %s %v", c, b, h)
	}
	c, b, h := f.patchSettings(`"1"`, `{"stale_after_days":20}`)
	if c != 200 || h["ETag"] != `"1"` {
		t.Fatalf("same %d %s %v", c, b, h)
	}
	eff := decodeBytes(t, b)["effect"].(map[string]any)
	for _, k := range []string{"stale", "delete"} {
		a, ok := eff[k].([]any)
		if !ok || len(a) != 0 {
			t.Errorf("effect %s = %v", k, eff[k])
		}
	}
	check("same")
	if c, b, h := f.patchSettings(`"1"`, `{}`); c != 200 || h["ETag"] != `"1"` {
		t.Fatalf("empty %d %s %v", c, b, h)
	}
	check("empty")
	if c, _, _ := f.patchSettings(`"0"`, `{}`); c != 412 {
		t.Errorf("stale etag %d", c)
	}
}

func TestSettingsEffectUsesEngineClock(t *testing.T) {
	f, h1, _ := settingsFx(t)
	seedLC(t, f, h1, 10*day)
	if c, b, h := f.patchSettings(`"0"`, `{"stale_after_days":30}`); c != 200 || h["ETag"] != `"1"` {
		t.Fatalf("%d %s %v", c, b, h)
	}
	f.srv.nowFn = func() time.Time { return time.Now().Add(10 * day) }
	c, b, _ := f.patchSettings(`"1"`, `{"stale_after_days":18}`, "?dry_run=true")
	if c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	st, _ := decodeBytes(t, b)["effect"].(map[string]any)["stale"].([]any)
	found := false
	for _, it := range st {
		if it.(map[string]any)["id"] == h1 {
			found = true
		}
	}
	if !found {
		t.Errorf("stale effect lacks %s: %s", h1, b)
	}
}
