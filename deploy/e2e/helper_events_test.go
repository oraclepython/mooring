package e2e

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestHelperEventsEndToEnd brings the stack up, waits for the helper to be
// healthy and reads the publisher's events with the README's command: a
// no-cursor gap, then a dhcpd-started for each restart of the dhcpd container
// (a start before the first cursor is not replayed).
func TestHelperEventsEndToEnd(t *testing.T) {
	needDocker(t)
	e, _, _, helperID := startE2E(t, e2eFixture(t), e2eLiveMode)

	deadline := time.Now().Add(120 * time.Second)
	health := ""
	for time.Now().Before(deadline) {
		health, _ = docker(t, "inspect", "-f", "{{.State.Health.Status}}", helperID)
		if health == "healthy" {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if health != "healthy" {
		logs, _ := docker(t, "logs", "--tail", "40", helperID)
		t.Fatalf("helper not healthy in 120s (%q)\n%s", health, e.scrub(logs))
	}

	events := func() string {
		so, se, err := e.compose("exec", "-T", "mooring-helper", "/mooring-helper", "events", "--after", "0")
		if err != nil {
			t.Logf("events exec: %v\n%s\n%s", err, e.scrub(so), e.scrub(se))
		}
		return so
	}
	var out string
	wait := func(what string, ok func(string) bool) {
		t.Helper()
		end := time.Now().Add(60 * time.Second)
		for time.Now().Before(end) {
			if out = events(); ok(out) {
				return
			}
			time.Sleep(2 * time.Second)
		}
		t.Fatalf("%s not seen in 60s:\n%s", what, e.scrub(out))
	}
	// dhcpd started before the publisher had a cursor: the first thing it
	// reports is the no-cursor gap, not that start.
	wait("no-cursor gap", func(s string) bool { return strings.Contains(s, `"no-cursor"`) })

	for n := 1; n <= 2; n++ {
		if o, err := docker(t, "restart", e2eDhcpd); err != nil {
			t.Fatalf("restart dhcpd: %v\n%s", err, o)
		}
		wait("dhcpd-started after restart", func(s string) bool {
			return strings.Count(s, `"dhcpd-started"`) >= n
		})
	}
	if i, j := strings.Index(out, `"no-cursor"`), strings.Index(out, `"dhcpd-started"`); i > j {
		t.Errorf("gap came after dhcpd-started:\n%s", e.scrub(out))
	}
}

// TestAPIEventsEndToEnd: the API subscribes to the helper's events. A dhcpd
// restart shows as a stored dhcpd-started and an open gate; stopping the
// target closes the gate with dhcpd-died; starting it opens the gate again.
// The waits are test-side bounds, not product polling.
func TestAPIEventsEndToEnd(t *testing.T) {
	needDocker(t)
	e, _, _, helperID := startE2E(t, e2eFixture(t), e2eLiveMode)

	end := time.Now().Add(120 * time.Second)
	health := ""
	for time.Now().Before(end) {
		health, _ = docker(t, "inspect", "-f", "{{.State.Health.Status}}", helperID)
		if health == "healthy" {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if health != "healthy" {
		t.Fatalf("helper not healthy in 120s (%q)", health)
	}

	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("setup: POST /v1/import/live = %d %s", code, e.scrub(string(b)))
	}
	gate := func() (bool, string) {
		code, _, b := e.call("GET", "/v1/drift", "", "")
		var v struct {
			Dhcpd struct {
				Gate struct {
					Open   bool   `json:"open"`
					Reason string `json:"reason"`
				} `json:"gate"`
			} `json:"dhcpd"`
		}
		if code != 200 || json.Unmarshal(b, &v) != nil {
			t.Fatalf("GET /v1/drift = %d %s", code, e.scrub(string(b)))
		}
		return v.Dhcpd.Gate.Open, v.Dhcpd.Gate.Reason
	}
	waitGate := func(what string, d time.Duration, ok func(bool, string) bool) {
		t.Helper()
		var open bool
		var reason string
		for stop := time.Now().Add(d); time.Now().Before(stop); time.Sleep(time.Second) {
			if open, reason = gate(); ok(open, reason) {
				return
			}
		}
		t.Fatalf("%s: gate open=%v reason=%q after %v", what, open, reason, d)
	}

	restarted := time.Now().UTC()
	if o, err := docker(t, "restart", e2eDhcpd); err != nil {
		t.Fatalf("restart dhcpd: %v\n%s", err, o)
	}
	seen := false
	var last string
	for stop := time.Now().Add(60 * time.Second); time.Now().Before(stop) && !seen; time.Sleep(2 * time.Second) {
		code, _, b := e.call("GET", "/v1/dhcp-events?limit=50", "", "")
		var v struct {
			Items []struct {
				Type string `json:"type"`
				Time string `json:"time"`
			} `json:"items"`
		}
		last = string(b)
		if code != 200 || json.Unmarshal(b, &v) != nil {
			continue
		}
		for _, it := range v.Items {
			if ts, err := time.Parse(time.RFC3339Nano, it.Time); err == nil && it.Type == "dhcpd-started" && ts.After(restarted) {
				seen = true
			}
		}
	}
	if !seen {
		t.Fatalf("no dhcpd-started after the restart in 60s:\n%s", e.scrub(last))
	}
	waitGate("after restart", 60*time.Second, func(open bool, _ string) bool { return open })

	if o, err := docker(t, "stop", e2eDhcpd); err != nil {
		t.Fatalf("stop dhcpd: %v\n%s", err, o)
	}
	waitGate("after stop", 30*time.Second, func(open bool, r string) bool { return !open && r == "dhcpd-died" })

	if o, err := docker(t, "start", e2eDhcpd); err != nil {
		t.Fatalf("start dhcpd: %v\n%s", err, o)
	}
	waitGate("after start", 60*time.Second, func(open bool, _ string) bool { return open })
}
