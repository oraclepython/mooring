package e2e

import (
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
