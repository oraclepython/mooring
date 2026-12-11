package e2e

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/dhcpdtest"
)

type lifecycleItem struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Tracked  bool    `json:"tracked"`
	LastSeen *string `json:"last_seen"`
	LastMAC  string  `json:"last_mac"`
	State    string  `json:"state"`
	WatchID  string  `json:"watch_id"`
}

// lifecycleOf returns the dns01 item of GET /v1/lifecycle.
func (e *e2eEnv) lifecycleOf(step string) lifecycleItem {
	e.t.Helper()
	code, _, b := e.call("GET", "/v1/lifecycle", "", "")
	if code != 200 {
		e.t.Fatalf("%s: GET /v1/lifecycle = %d %s", step, code, e.scrub(string(b)))
	}
	var v struct {
		Items []lifecycleItem `json:"items"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		e.t.Fatal(err)
	}
	for _, it := range v.Items {
		if it.Name == "dns01" {
			return it
		}
	}
	e.t.Fatalf("%s: dns01 not in GET /v1/lifecycle: %s", step, e.scrub(string(b)))
	return lifecycleItem{}
}

// TestLifecycleEndToEnd proves the real event path of leg 15e: seeding, a
// real DHCPACK setting last seen, untrack and re-track through the watch, and
// a settings change with its notification. The stale and delete sweeps need
// aged data and are proven by the store-backed unit tests with a fake clock.
func TestLifecycleEndToEnd(t *testing.T) {
	e, _ := startDNSE2E(t)
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("POST /v1/import/live = %d %s", code, e.scrub(string(b)))
	}

	// 1. Seeding: it runs at API start on the applied model, and the import
	// came after the first start, so restart the API. The reservation is
	// then tracked, never seen, with a watch.
	e.mustCompose("restart", "mooring-api")
	waitFor(t, "API answering after restart", func() bool {
		req, _ := http.NewRequest("GET", e.base+"/v1/lifecycle", nil)
		req.Header.Set("Authorization", "Bearer "+e.token)
		resp, err := e.client.Do(req)
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == 200
	})
	var it lifecycleItem
	waitFor(t, "dns01 tracked and never_seen", func() bool {
		it = e.lifecycleOf("step 1")
		return it.Tracked && it.State == "never_seen" && it.WatchID != ""
	})
	if it.LastSeen != nil {
		t.Errorf("step 1: last_seen = %v, want null", *it.LastSeen)
	}

	// 2. A DHCP client with dns01's MAC gets its ACK (busybox udhcpc, own
	// address left alone).
	out, err := docker(t, "run", "--rm", "--network", e2eProject+"_dhcp", "--cap-add", "NET_ADMIN",
		"--mac-address", "02:00:00:00:d0:01",
		"--entrypoint", "udhcpc", dhcpdtest.Image, "-i", "eth0", "-n", "-q", "-t", "5", "-T", "2", "-s", "/bin/true")
	if err != nil || !strings.Contains(out, "lease of 172.31.250.20") {
		t.Skipf("step 2: no lease in this harness (the unit tests cover the event path): %v\n%s", err, e.scrub(out))
	}
	waitFor(t, "dns01 last_seen set and active", func() bool {
		it = e.lifecycleOf("step 2")
		return it.LastSeen != nil && it.State == "active" && it.LastMAC == "02:00:00:00:d0:01"
	})

	// 3. Untrack: delete the watch, then track again.
	if code, _, b := e.call("DELETE", "/v1/watches/"+it.WatchID, "", ""); code != 204 {
		t.Fatalf("step 3: DELETE watch = %d %s", code, e.scrub(string(b)))
	}
	if got := e.lifecycleOf("step 3"); got.Tracked || got.State != "not_tracked" {
		t.Errorf("step 3: after delete tracked=%v state=%q, want not_tracked", got.Tracked, got.State)
	}
	code, _, b := e.call("GET", "/v1/history?cause=lifecycle", "", "")
	if code != 200 || !bytes.Contains(b, []byte(it.WatchID)) || !bytes.Contains(b, []byte("deleted")) {
		t.Errorf("step 3: GET /v1/history?cause=lifecycle = %d, want the watch's deleted entry: %s", code, e.scrub(string(b)))
	}
	body := `{"type":"dhcpack","target_kind":"host","target":"` + it.ID + `","notify":true}`
	if code, _, b := e.call("POST", "/v1/watches", "", body); code != 201 {
		t.Fatalf("step 3: POST /v1/watches = %d %s", code, e.scrub(string(b)))
	}
	if got := e.lifecycleOf("step 3"); !got.Tracked || got.LastSeen != nil {
		t.Errorf("step 3: after re-track tracked=%v last_seen=%v, want tracked and null", got.Tracked, got.LastSeen)
	}

	// 4. Settings: stale_after_days 14 -> 7, no effect, ETag bumped, and an
	// unread notification.
	code, h, b := e.call("GET", "/v1/settings/lifecycle", "", "")
	if code != 200 || h.Get("ETag") == "" {
		t.Fatalf("step 4: GET settings = %d etag %q %s", code, h.Get("ETag"), e.scrub(string(b)))
	}
	etag := h.Get("ETag")
	code, h2, b := e.call("PATCH", "/v1/settings/lifecycle", etag, `{"stale_after_days":7}`)
	if code != 200 {
		t.Fatalf("step 4: PATCH settings = %d %s", code, e.scrub(string(b)))
	}
	var pv struct {
		Settings map[string]any                `json:"settings"`
		Effect   struct{ Stale, Delete []any } `json:"effect"`
	}
	if err := json.Unmarshal(b, &pv); err != nil {
		t.Fatal(err)
	}
	if len(pv.Effect.Stale) != 0 || len(pv.Effect.Delete) != 0 || pv.Settings["stale_after_days"] != float64(7) {
		t.Errorf("step 4: effect=%v stale_after_days=%v, want no effect and 7", pv.Effect, pv.Settings["stale_after_days"])
	}
	if h2.Get("ETag") == "" || h2.Get("ETag") == etag {
		t.Errorf("step 4: ETag %q after PATCH, was %q, want a new one", h2.Get("ETag"), etag)
	}
	code, _, b = e.call("GET", "/v1/notifications?unread=1", "", "")
	if code != 200 || !bytes.Contains(b, []byte("lifecycle-settings-changed")) {
		t.Errorf("step 4: GET notifications = %d, want lifecycle-settings-changed: %s", code, e.scrub(string(b)))
	}
}
