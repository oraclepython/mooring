package api

import (
	"bytes"
	"log/slog"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/store"
)

func moptFx(t *testing.T, c ...func(*Config)) *leaseFx {
	t.Helper()
	f := newLeaseFx(t)
	for _, fn := range c {
		fn(&f.srv.cfg)
	}
	f.srv.RegisterMooringSettings()
	f.srv.RegisterHistory()
	if err := f.srv.LoadMooringSettings(t.Context()); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *leaseFx) patchMooring(ifm, body string, q ...string) (int, string, string) {
	var hdr []string
	if ifm != "" {
		hdr = append(hdr, "If-Match", ifm)
	}
	path := "/v1/settings/mooring"
	if len(q) > 0 {
		path += q[0]
	}
	w := f.do("PATCH", path, f.authHdr(), body, hdr...)
	return w.Code, w.Body.String(), w.Header().Get("ETag")
}

func TestMooringGetDefaults(t *testing.T) {
	f := moptFx(t)
	w := f.do("GET", "/v1/settings/mooring", f.authHdr(), "")
	m := body(t, w, 200)
	if w.Header().Get("ETag") != `"0"` || m["version"] != float64(0) {
		t.Errorf("etag %q %v", w.Header().Get("ETag"), m["version"])
	}
	set, origin := m["settings"].(map[string]any), m["origin"].(map[string]any)
	if len(set) != 20 || len(origin) != 20 || set["page_size"] != float64(25) || set["time_display"] != "local" || set["impact_notes"] != true {
		t.Errorf("%v", m)
	}
	for k, v := range origin {
		if v != "default" {
			t.Errorf("origin %s = %v", k, v)
		}
	}
}

func TestMooringEnvOrigin(t *testing.T) {
	f := moptFx(t, func(c *Config) { c.EnvSet = map[string]bool{"MOORING_DNS_SWEEP_HOURS": true}; c.DNSSweepHours = 6 },
		func(c *Config) { c.EnvSet["MOORING_RESTART_WAIT_S"] = true; c.RestartWait = 2 * time.Second })
	m := body(t, f.do("GET", "/v1/settings/mooring", f.authHdr(), ""), 200)
	set, origin := m["settings"].(map[string]any), m["origin"].(map[string]any)
	if set["dns_sweep_hours"] != float64(6) || set["restart_wait_seconds"] != float64(5) {
		t.Errorf("%v", set)
	}
	for k, v := range origin {
		want := "default"
		if k == "dns_sweep_hours" || k == "restart_wait_seconds" {
			want = "environment"
		}
		if v != want {
			t.Errorf("origin %s = %v", k, v)
		}
	}
}

func TestMooringEnvPollOff(t *testing.T) {
	f := moptFx(t, func(c *Config) {
		c.EnvSet = map[string]bool{"MOORING_DRIFT_SAFETY_POLL": true, "MOORING_DRIFT_SAFETY_POLL_S": true}
		c.DriftSafetyPoll, c.DriftSafetyPollSeconds = 0, 90
	})
	m := body(t, f.do("GET", "/v1/settings/mooring", f.authHdr(), ""), 200)
	set := m["settings"].(map[string]any)
	if set["drift_safety_poll"] != false || set["drift_safety_poll_seconds"] != float64(90) {
		t.Errorf("%v", set)
	}
}

// TestMooringStoredRow: every setting survives the store: a second server on
// the same store reads back what the patch wrote.
func TestMooringStoredRow(t *testing.T) {
	f := moptFx(t)
	patch := `{"impact_notes":false,"page_size":100,"time_display":"utc","session_idle_minutes":31,"session_max_hours":13,` +
		`"drift_safety_poll":false,"drift_safety_poll_seconds":90,"restart_wait_seconds":31,"leases_stale_minutes":13,` +
		`"dns_writes":true,"dns_sweep_hours":25,"history_days":181,"lease_history_days":91,"audit_retention_days":366,` +
		`"audit_prune_hours":25,"leases_debounce_ms":2001,"leases_safety_net_seconds":301,` +
		`"deployment_days":31,"deployment_keep":11,"deployment_max_months":7}`
	if c, b, _ := f.patchMooring(`"0"`, patch); c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	want := f.srv.Mooring()
	def := store.DefaultMooringSettings()
	for _, fl := range moptFields {
		if fieldValue(fl, &want) == fieldValue(fl, &def) {
			t.Errorf("%s still has its default", fl.name)
		}
	}
	s2 := NewServer(f.srv.cfg, f.srv.store, nil, f.srv.log)
	if err := s2.LoadMooringSettings(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := s2.Mooring()
	for _, fl := range moptFields {
		if fieldValue(fl, &got) != fieldValue(fl, &want) {
			t.Errorf("%s: %v, want %v", fl.name, fieldValue(fl, &got), fieldValue(fl, &want))
		}
	}
}

func TestMooringPatchStores(t *testing.T) {
	f := moptFx(t, func(c *Config) { c.EnvSet = map[string]bool{"MOORING_DNS_SWEEP_HOURS": true}; c.DNSSweepHours = 6 })
	hub := events.NewHub()
	f.srv.SetHub(hub)
	sub, unsub := hub.Subscribe()
	defer unsub()
	var got []store.MooringSettings
	f.srv.OnMooringSettings(func(v store.MooringSettings) { got = append(got, v) })
	if c, b, _ := f.patchMooring(`"0"`, `{"page_size":100}`, "?dry_run=true"); c != 200 || len(got) != 0 {
		t.Fatalf("dry %d %s %v", c, b, got)
	}
	c, b, tag := f.patchMooring(`"0"`, `{"page_size":100}`)
	if c != 200 || tag != `"1"` {
		t.Fatalf("%d %s %s", c, b, tag)
	}
	m := decodeBytes(t, b)
	if m["version"] != float64(1) || m["settings"].(map[string]any)["page_size"] != float64(100) || len(m["warnings"].([]any)) != 0 {
		t.Errorf("%v", m)
	}
	for k, v := range m["origin"].(map[string]any) {
		if v != "saved" {
			t.Errorf("origin %s = %v", k, v)
		}
	}
	row, _ := f.srv.store.MooringSettingsGet(t.Context())
	if row.PageSize != 100 || row.DNSSweepHours != 6 || row.Version != 1 {
		t.Errorf("row %+v", row)
	}
	if len(got) != 1 || got[0].PageSize != 100 {
		t.Errorf("hook %v", got)
	}
	hs, err := f.srv.store.ListHistory(t.Context(), store.HistoryQuery{Cause: "settings", Limit: 10})
	if err != nil || len(hs) != 1 || hs[0].Entity != "settings=mooring" || hs[0].Kind != "mooring-settings" || hs[0].Name != "Mooring settings" {
		t.Fatalf("history %+v %v", hs, err)
	}
	if n := notes(t, f.srv.store, "mooring-settings-changed"); len(n) != 1 || !strings.Contains(string(n[0].Detail), "page_size") {
		t.Errorf("notes %+v", n)
	}
	seen := false
	for len(sub) > 0 {
		if ev := <-sub; ev.Name == "mooring-settings" {
			seen = true
		}
	}
	if !seen {
		t.Error("no mooring-settings event")
	}
	if c, _, _ := f.patchMooring(`"0"`, `{"page_size":50}`); c != 412 {
		t.Errorf("replay %d", c)
	}
	if c, _, _ := f.patchMooring("", `{"page_size":50}`); c != 428 {
		t.Errorf("missing %d", c)
	}
	c, b, tag = f.patchMooring(`"1"`, `{"page_size":50}`, "?dry_run=true")
	if c != 200 || tag != `"1"` || decodeBytes(t, b)["version"] != float64(1) {
		t.Errorf("dry %d %s %s", c, b, tag)
	}
	if row, _ = f.srv.store.MooringSettingsGet(t.Context()); row.Version != 1 || row.PageSize != 100 {
		t.Errorf("row %+v", row)
	}
	if hs, _ = f.srv.store.ListHistory(t.Context(), store.HistoryQuery{Limit: 10}); len(hs) != 1 {
		t.Errorf("history %d", len(hs))
	}
}

func TestMooringWarnings(t *testing.T) {
	f := moptFx(t)
	_, b, _ := f.patchMooring(`"0"`, `{"dns_writes":true}`, "?dry_run=true")
	w := decodeBytes(t, b)["warnings"].([]any)
	if len(w) != 1 || w[0] != "DNS writes on: Mooring will add and remove records in the zones it manages." {
		t.Errorf("%v", w)
	}
	_, b, _ = f.patchMooring(`"0"`, `{"page_size":10}`, "?dry_run=true")
	if !strings.Contains(b, `"warnings":[]`) {
		t.Errorf("%s", b)
	}
}

func TestMooringValidation(t *testing.T) {
	f := moptFx(t)
	tests := []struct{ body, path, msg string }{
		{`{"page_size":30}`, "page_size", "page_size must be 10, 25, 50, 100 or 200"},
		{`{"time_display":"gmt"}`, "time_display", "time_display must be local or utc"},
		{`{"session_idle_minutes":4}`, "session_idle_minutes", "session_idle_minutes must be between 5 and 480"},
		{`{"session_max_hours":169}`, "session_max_hours", "session_max_hours must be between 1 and 168"},
		{`{"session_max_hours":1,"session_idle_minutes":90}`, "session_max_hours", "session_max_hours must be at least session_idle_minutes"},
		{`{"drift_safety_poll_seconds":59}`, "drift_safety_poll_seconds", "drift_safety_poll_seconds must be between 60 and 120"},
		{`{"restart_wait_seconds":4}`, "restart_wait_seconds", "restart_wait_seconds must be between 5 and 300"},
		{`{"leases_stale_minutes":121}`, "leases_stale_minutes", "leases_stale_minutes must be between 5 and 120"},
		{`{"dns_sweep_hours":0}`, "dns_sweep_hours", "dns_sweep_hours must be between 1 and 168"},
		{`{"history_days":29}`, "history_days", "history_days must be between 30 and 3650"},
		{`{"lease_history_days":-1}`, "lease_history_days", "lease_history_days must be between 0 (keep all) and 3650"},
		{`{"audit_retention_days":3651}`, "audit_retention_days", "audit_retention_days must be between 0 (keep all) and 3650"},
		{`{"audit_prune_hours":0}`, "audit_prune_hours", "audit_prune_hours must be between 1 and 168"},
	}
	for _, tc := range tests {
		c, b, _ := f.patchMooring(`"0"`, tc.body)
		e := decodeBytes(t, b)
		errs, _ := e["errors"].([]any)
		if c != 422 || len(errs) != 1 {
			t.Errorf("%s: %d %s", tc.body, c, b)
			continue
		}
		fe := errs[0].(map[string]any)
		if fe["path"] != tc.path || fe["message"] != tc.msg || fe["code"] != "invalid_setting" {
			t.Errorf("%s: %v", tc.body, fe)
		}
	}
	if c, b, _ := f.patchMooring(`"0"`, `{"nope":1}`); c != 400 || problemCode(t, b) != "invalid_body" {
		t.Errorf("unknown %d %s", c, b)
	}
	if c, b, _ := f.patchMooring(`"0"`, `{"page_size":"x"}`); c != 400 {
		t.Errorf("type %d %s", c, b)
	}
}

func TestMooringLoadEnvIgnored(t *testing.T) {
	f := moptFx(t)
	if c, b, _ := f.patchMooring(`"0"`, `{"page_size":50}`); c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	var buf bytes.Buffer
	f.srv.log = slog.New(slog.NewTextHandler(&buf, nil))
	f.srv.cfg.EnvSet = map[string]bool{"MOORING_DNS_SWEEP_HOURS": true}
	f.srv.cfg.DNSSweepHours = 6
	if err := f.srv.LoadMooringSettings(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.srv.Mooring().DNSSweepHours != 24 || !strings.Contains(buf.String(), "MOORING_DNS_SWEEP_HOURS is ignored") {
		t.Errorf("%d %s", f.srv.Mooring().DNSSweepHours, buf.String())
	}
}

func TestMooringBeforeLoad(t *testing.T) {
	f := newLeaseFx(t)
	f.srv.cfg.EnvSet = map[string]bool{"MOORING_HISTORY_DAYS": true}
	f.srv.cfg.HistoryDays = 200
	if f.srv.Mooring().HistoryDays != 200 {
		t.Error("env not used before load")
	}
}

func TestHostSettings(t *testing.T) {
	f := moptFx(t, func(c *Config) {
		c.TLSHosts = []string{"mooring.example.org"}
		c.AllowedOrigins = []string{"https://mooring.example.org"}
		c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
		c.HelperTimeout = 20 * time.Second
	})
	w := f.do("GET", "/v1/settings/host", f.authHdr(), "")
	m := body(t, w, 200)
	items := m["items"].([]any)
	want := []string{"listen", "data_dir", "config_file", "helper_socket", "helper_events_socket", "leases_socket", "tls_hosts",
		"allowed_origins", "trusted_proxies", "profile", "dns_port", "helper_timeout_seconds", "ready_settle_seconds", "target_stop_seconds"}
	if len(items) != len(want) {
		t.Fatalf("%d items", len(items))
	}
	for i, it := range items {
		if it.(map[string]any)["name"] != want[i] || !strings.HasPrefix(it.(map[string]any)["env"].(string), "MOORING_") {
			t.Errorf("item %d %v", i, it)
		}
	}
	if items[6].(map[string]any)["value"].([]any)[0] != "mooring.example.org" || items[8].(map[string]any)["value"].([]any)[0] != "10.0.0.0/8" ||
		items[9].(map[string]any)["value"] != nil || items[11].(map[string]any)["value"] != float64(20) {
		t.Errorf("%v", items)
	}
	if s := strings.ToLower(w.Body.String()); strings.Contains(s, "secret") || strings.Contains(s, "hmac") || strings.Contains(s, strings.ToLower(f.token)) || strings.Contains(s, strings.ToLower(fakeSecretA)) {
		t.Errorf("leak %s", s)
	}
}

func TestTokensList(t *testing.T) {
	f := moptFx(t)
	w := f.do("GET", "/v1/tokens", f.authHdr(), "")
	m := body(t, w, 200)
	items := m["items"].([]any)
	if len(items) < 2 || strings.Contains(w.Body.String(), "hash") {
		t.Fatalf("%s", w.Body.String())
	}
	cur, leases := 0, 0
	for _, it := range items {
		x := it.(map[string]any)
		if x["current"] == true {
			cur++
			if x["id"] != f.tokID {
				t.Errorf("current is %v", x["id"])
			}
		}
		if x["scope"] == "leases" {
			leases++
		}
		if _, err := time.Parse(time.RFC3339, x["created_at"].(string)); err != nil {
			t.Error(err)
		}
	}
	if cur != 1 || leases != 1 {
		t.Errorf("current %d leases %d", cur, leases)
	}
}

func TestMooringRoutesRefuseLeasesScope(t *testing.T) {
	f := moptFx(t)
	for _, p := range []string{"/v1/settings/mooring", "/v1/settings/host", "/v1/tokens"} {
		w := f.do("GET", p, "Bearer "+f.tok, "")
		assertScopeDenied(t, w.Code, w.Body.String())
	}
}

func TestHistoryCauseSettings(t *testing.T) {
	f := moptFx(t)
	if w := f.do("GET", "/v1/history?cause=settings", f.authHdr(), ""); w.Code != 200 {
		t.Errorf("%d", w.Code)
	}
	w := f.do("GET", "/v1/history?cause=bogus", f.authHdr(), "")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "cause must be deploy, restore, reconcile, dns, lifecycle or settings") {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func TestMooringPatchNoChange(t *testing.T) {
	f := moptFx(t)
	hooks := 0
	f.srv.OnMooringSettings(func(store.MooringSettings) { hooks++ })
	c, b, tag := f.patchMooring(`"0"`, `{"page_size":25}`)
	if c != 200 || tag != `"0"` || !strings.Contains(b, `"version":0`) {
		t.Fatalf("no-op on defaults: %d %s %s", c, tag, b)
	}
	if _, _, tag = f.patchMooring(`"0"`, `{"page_size":100}`); tag != `"1"` {
		t.Fatalf("change: tag %s", tag)
	}
	c, _, tag = f.patchMooring(`"1"`, `{"page_size":100}`)
	if c != 200 || tag != `"1"` || hooks != 1 {
		t.Fatalf("no-op after save: %d %s hooks=%d", c, tag, hooks)
	}
	if s, _ := f.srv.store.MooringSettingsGet(t.Context()); s.Version != 1 {
		t.Fatalf("stored version %d", s.Version)
	}
}

func TestMooringLeasesSettings(t *testing.T) {
	f := moptFx(t)
	m := body(t, f.do("GET", "/v1/settings/mooring", f.authHdr(), ""), 200)
	set, origin := m["settings"].(map[string]any), m["origin"].(map[string]any)
	if set["leases_debounce_ms"] != float64(2000) || set["leases_safety_net_seconds"] != float64(300) ||
		origin["leases_debounce_ms"] != "default" || origin["leases_safety_net_seconds"] != "default" {
		t.Errorf("%v %v", set, origin)
	}
	c, b, _ := f.patchMooring(`"0"`, `{"leases_debounce_ms":50}`)
	if c != 422 || problemCode(t, b) != "invalid_setting" || !strings.Contains(b, "leases_debounce_ms must be between 100 and 60000") {
		t.Errorf("low %d %s", c, b)
	}
	c, b, _ = f.patchMooring(`"0"`, `{"leases_safety_net_seconds":10}`)
	if c != 422 || !strings.Contains(b, "leases_safety_net_seconds must be between 30 and 3600") {
		t.Errorf("net %d %s", c, b)
	}
	if c, b, _ = f.patchMooring(`"0"`, `{"leases_debounce_ms":5000}`); c != 200 {
		t.Errorf("ok %d %s", c, b)
	}
	g := moptFx(t, func(c *Config) {
		c.EnvSet = map[string]bool{"MOORING_LEASES_DEBOUNCE_MS": true}
		c.LeasesDebounceMs = 700
	})
	m = body(t, g.do("GET", "/v1/settings/mooring", g.authHdr(), ""), 200)
	if m["settings"].(map[string]any)["leases_debounce_ms"] != float64(700) || m["origin"].(map[string]any)["leases_debounce_ms"] != "environment" {
		t.Errorf("%v", m)
	}
}

func TestLeasesPutAnswersSettings(t *testing.T) {
	f := moptFx(t)
	if c, b, _ := f.patchMooring(`"0"`, `{"leases_debounce_ms":5000,"leases_safety_net_seconds":120}`); c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	m := body(t, f.put(snapBody(t, time.Now().UTC().Truncate(time.Second), false, nil)), 200)
	st, _ := m["settings"].(map[string]any)
	if st["debounce_ms"] != float64(5000) || st["safety_net_seconds"] != float64(120) {
		t.Errorf("%v", m["settings"])
	}
}
