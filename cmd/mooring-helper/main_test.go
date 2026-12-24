package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestVersion(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"version"}, func(string) string { return "" }, &out); err != nil || out.String() != "dev\n" {
		t.Fatalf("version = %q, %v", out.String(), err)
	}
}

func TestConfigFromEnv(t *testing.T) {
	env := map[string]string{"MOORING_TARGET": "isc-dhcpd"}
	get := func(k string) string { return env[k] }
	c, err := loadConfig(get)
	if err != nil {
		t.Fatal(err)
	}
	if c.socket != "/run/mooring/helper.sock" || c.target != "isc-dhcpd" || c.confDir != "/config" ||
		c.marker != "Server starting service." || c.timeout != 60*time.Second ||
		c.settle != 2*time.Second || c.stopS != 0 {
		t.Fatalf("defaults = %+v", c)
	}
	env = map[string]string{"MOORING_TARGET": "isc-dhcpd", "MOORING_READY_SETTLE_S": "0", "MOORING_TARGET_STOP_S": "20"}
	if c, err := loadConfig(get); err != nil || c.settle != 0 || c.stopS != 20 {
		t.Fatalf("settle/stop = %+v, %v", c, err)
	}
	// Compose passes an unset MOORING_TARGET_STOP_S as an empty value.
	env = map[string]string{"MOORING_TARGET": "isc-dhcpd", "MOORING_TARGET_STOP_S": "", "MOORING_READY_SETTLE_S": ""}
	if c, err := loadConfig(get); err != nil || c.stopS != 0 || c.settle != 2*time.Second {
		t.Fatalf("empty values = %+v, %v; want them treated as unset", c, err)
	}
	for k, v := range map[string]string{
		"MOORING_TARGET":           "",
		"MOORING_HELPER_TIMEOUT_S": "0",
		"MOORING_TARGET_CONF_DIR":  "config",
		"MOORING_START_MARKER":     " ",
		"MOORING_READY_SETTLE_S":   "-1",
		"MOORING_TARGET_STOP_S":    "0",
	} {
		env = map[string]string{"MOORING_TARGET": "isc-dhcpd", k: v}
		if k == "MOORING_TARGET" {
			env = map[string]string{}
		}
		if _, err := loadConfig(get); err == nil {
			t.Errorf("%s=%q accepted", k, v)
		}
	}
	env = map[string]string{"MOORING_TARGET": "../x"}
	if _, err := loadConfig(get); err == nil || !strings.Contains(err.Error(), "MOORING_TARGET") {
		t.Errorf("bad target: %v", err)
	}
}

func TestStopMustLeaveStartTime(t *testing.T) {
	for _, tc := range []struct {
		env map[string]string
		ok  bool
	}{
		{map[string]string{"MOORING_TARGET_STOP_S": "49"}, true},
		{map[string]string{"MOORING_TARGET_STOP_S": "50"}, false},
		{map[string]string{"MOORING_TARGET_STOP_S": "120"}, false},
		{map[string]string{"MOORING_TARGET_STOP_S": "5", "MOORING_HELPER_TIMEOUT_S": "15"}, false},
		{map[string]string{"MOORING_TARGET_STOP_S": "4", "MOORING_HELPER_TIMEOUT_S": "15"}, true},
		{map[string]string{"MOORING_HELPER_TIMEOUT_S": "20"}, false}, // unset = Docker's 10 s
		{map[string]string{"MOORING_HELPER_TIMEOUT_S": "21"}, true},
	} {
		tc.env["MOORING_TARGET"] = "isc-dhcpd"
		_, err := loadConfig(func(k string) string { return tc.env[k] })
		if tc.ok && err != nil {
			t.Errorf("%v refused: %v", tc.env, err)
		}
		if !tc.ok && (err == nil || !strings.Contains(err.Error(), "MOORING_TARGET_STOP_S") || !strings.Contains(err.Error(), "MOORING_HELPER_TIMEOUT_S")) {
			t.Errorf("%v: err = %v, want a refusal naming both variables", tc.env, err)
		}
	}
}

func TestStatusSocketConfig(t *testing.T) {
	env := map[string]string{"MOORING_TARGET": "isc-dhcpd"}
	get := func(k string) string { return env[k] }
	c, err := loadConfig(get)
	if err != nil || c.statusSocket != "/run/mooring-status/status.sock" {
		t.Fatalf("default = %+v, %v", c, err)
	}
	env["MOORING_HELPER_STATUS_SOCKET"] = "/x/s.sock"
	if c, err := loadConfig(get); err != nil || c.statusSocket != "/x/s.sock" {
		t.Fatalf("set = %+v, %v", c, err)
	}
	env["MOORING_HELPER_STATUS_SOCKET"] = "rel.sock"
	if _, err := loadConfig(get); err == nil {
		t.Fatal("relative status socket accepted")
	}
}

func TestServeCreatesBothSockets(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{
		"MOORING_TARGET":               "isc-dhcpd",
		"MOORING_HELPER_SOCKET":        dir + "/helper.sock",
		"MOORING_HELPER_STATUS_SOCKET": dir + "/status.sock",
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, func(k string) string { return env[k] }, io.Discard) }()
	for _, p := range []string{env["MOORING_HELPER_SOCKET"], env["MOORING_HELPER_STATUS_SOCKET"]} {
		var fi os.FileInfo
		var err error
		for i := 0; i < 200; i++ {
			if fi, err = os.Stat(p); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o660 {
			t.Errorf("%s mode = %v", p, fi.Mode().Perm())
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return after cancel")
	}
}

func TestQuietCheckConfig(t *testing.T) {
	load := func(on, secs string) (config, error) {
		env := map[string]string{"MOORING_TARGET": "isc-dhcpd", "MOORING_HELPER_QUIET_CHECK": on, "MOORING_HELPER_QUIET_CHECK_S": secs}
		return loadConfig(func(k string) string { return env[k] })
	}
	for _, tc := range []struct {
		on, secs string
		want     time.Duration
	}{
		{"", "", 30 * time.Minute},
		{"on", "", 30 * time.Minute},
		{"on", "300", 5 * time.Minute},
		{"", "86400", 24 * time.Hour},
		{"off", "", 0},
		{"off", "600", 0},
	} {
		if c, err := load(tc.on, tc.secs); err != nil || c.quiet != tc.want {
			t.Errorf("check %q period %q: quiet = %v, %v; want %v", tc.on, tc.secs, c.quiet, err, tc.want)
		}
	}
	for _, tc := range []struct{ on, secs, want string }{
		{"", "299", `MOORING_HELPER_QUIET_CHECK_S="299": want 300 to 86400 seconds`},
		{"", "86401", `MOORING_HELPER_QUIET_CHECK_S="86401": want 300 to 86400 seconds`},
		{"on", "x", `MOORING_HELPER_QUIET_CHECK_S="x": want 300 to 86400 seconds`},
		{"off", "299", `MOORING_HELPER_QUIET_CHECK_S="299": want 300 to 86400 seconds`},
		{"maybe", "", `MOORING_HELPER_QUIET_CHECK="maybe": want on or off`},
	} {
		if _, err := load(tc.on, tc.secs); err == nil || err.Error() != tc.want {
			t.Errorf("check %q period %q: err = %v, want %s", tc.on, tc.secs, err, tc.want)
		}
	}
}
