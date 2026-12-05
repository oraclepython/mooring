package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSocketMode0660(t *testing.T) {
	path := filepath.Join(t.TempDir(), "helper.sock")
	// A stale socket from a crashed run is replaced.
	if err := os.WriteFile(path+".x", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := listen(path)
	if err != nil {
		t.Fatal(err)
	}
	l.(interface{ SetUnlinkOnClose(bool) }).SetUnlinkOnClose(false)
	l.Close()
	l, err = listen(path)
	if err != nil {
		t.Fatalf("stale socket: %v", err)
	}
	defer l.Close()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm() != 0o660 {
		t.Fatalf("mode = %v, want socket 0660", fi.Mode())
	}
	if gid := fi.Sys().(*syscall.Stat_t).Gid; int(gid) != os.Getgid() {
		t.Fatalf("gid = %d, want %d", gid, os.Getgid())
	}

	// A regular file in its place is not removed.
	if _, err := listen(path + ".x"); err == nil {
		t.Fatal("listen over a regular file succeeded")
	}
}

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
