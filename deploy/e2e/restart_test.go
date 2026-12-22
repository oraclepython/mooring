package e2e

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestAPIRestartEndToEnd: POST /v1/dhcpd/restart restarts the dhcpd container
// (200 loaded, then a stored dhcpd-started after restarted_at). With a hand
// edit that dhcpd -t refuses it answers 502 with the masked problems; with the
// file restored it answers 200 again. The waits are test-side bounds.
func TestAPIRestartEndToEnd(t *testing.T) {
	needDocker(t)
	e, _, _, helperID := startE2E(t, e2eFixture(t), e2eDeployMode, "MOORING_TARGET_STOP_S=2")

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

	type answer struct {
		Result      string   `json:"result"`
		RestartedAt string   `json:"restarted_at"`
		Problems    []string `json:"problems"`
	}
	restart := func() (int, answer, string) {
		t.Helper()
		code, _, b := e.call("POST", "/v1/dhcpd/restart", "", "")
		var a answer
		_ = json.Unmarshal(b, &a)
		return code, a, e.scrub(string(b))
	}

	code, a, raw := restart()
	if code != 200 || a.Result != "loaded" {
		t.Fatalf("restart = %d %s, want 200 loaded", code, raw)
	}
	at, err := time.Parse(time.RFC3339Nano, a.RestartedAt)
	if err != nil {
		t.Fatalf("restarted_at %q: %v", a.RestartedAt, err)
	}
	seen := false
	var last string
	for stop := time.Now().Add(60 * time.Second); time.Now().Before(stop) && !seen; time.Sleep(2 * time.Second) {
		c, _, b := e.call("GET", "/v1/dhcp-events?type=dhcpd-started", "", "")
		var v struct {
			Items []struct {
				Type string `json:"type"`
				Time string `json:"time"`
			} `json:"items"`
		}
		last = string(b)
		if c != 200 || json.Unmarshal(b, &v) != nil {
			continue
		}
		for _, it := range v.Items {
			if ts, err := time.Parse(time.RFC3339Nano, it.Time); err == nil && it.Type == "dhcpd-started" && ts.After(at) {
				seen = true
			}
		}
	}
	if !seen {
		t.Fatalf("no dhcpd-started after restarted_at in 60s:\n%s", e.scrub(last))
	}

	live := filepath.Join(e.configDir, "dhcpd.conf")
	good, err := os.ReadFile(live)
	if err != nil {
		t.Fatal(err)
	}
	// A failure below must not leave the refused file live. Cleanups run last
	// first, so this one runs before the stack is taken down.
	t.Cleanup(func() {
		if now, err := os.ReadFile(live); err == nil && bytes.Equal(now, good) {
			return
		}
		tmp := live + ".e2e-tmp"
		if err := os.WriteFile(tmp, good, e2eDeployMode); err != nil {
			t.Logf("live file not restored: %v", err)
			return
		}
		if err := os.Rename(tmp, live); err != nil {
			t.Logf("live file not restored: %v", err)
		}
	})
	e.renameOver(append(append([]byte{}, good...), []byte("\nthis is not valid;\n")...))
	code, a, raw = restart()
	if code != 502 || a.Result != "not_ready" || len(a.Problems) == 0 {
		t.Fatalf("restart with bad file = %d %s, want 502 not_ready with problems", code, raw)
	}
	if strings.Contains(raw, e2eSecret) {
		t.Fatalf("problems leak the secret")
	}

	e.renameOver(good)
	code, a, raw = restart()
	if code != 200 || a.Result != "loaded" {
		t.Fatalf("restart after restore = %d %s, want 200 loaded", code, raw)
	}
}
