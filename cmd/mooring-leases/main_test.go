package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

const goodPin = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadConfigDefaults(t *testing.T) {
	c, err := loadConfig(env(map[string]string{"MOORING_API_PIN": goodPin}))
	if err != nil {
		t.Fatal(err)
	}
	if c.dir != "/config" || c.file != "dhcpd.leases" || c.apiURL != "https://mooring-api:8443" ||
		c.statusSocket != "/run/mooring-status/status.sock" || c.socket != "/run/mooring-leases/leases.sock" ||
		c.debounce != 2*time.Second || c.safetyNet != 300*time.Second || c.token != "" || c.pin != goodPin {
		t.Errorf("defaults wrong: %+v", c)
	}
}

func TestLoadConfigPinForms(t *testing.T) {
	c, err := loadConfig(env(map[string]string{"MOORING_API_PIN": "sha256//" + goodPin}))
	if err != nil || c.pin != goodPin {
		t.Errorf("sha256// form: pin %q, %v", c.pin, err)
	}
	for _, bad := range []string{"", "sha256//", "not base64!", "AAAA", "sha256//AAAA"} {
		_, err := loadConfig(env(map[string]string{"MOORING_API_PIN": bad}))
		if err == nil || !strings.Contains(err.Error(), "MOORING_API_PIN") {
			t.Errorf("pin %q: err = %v, want one naming MOORING_API_PIN", bad, err)
		}
	}
}

func TestLoadConfigInvalid(t *testing.T) {
	for k, v := range map[string]string{
		"MOORING_LEASES_DIR":           "relative",
		"MOORING_LEASES_FILE":          "a/b",
		"MOORING_LEASES_API_URL":       "http://mooring-api:8443",
		"MOORING_HELPER_STATUS_SOCKET": "rel.sock",
		"MOORING_LEASES_SOCKET":        "rel.sock",
		"MOORING_LEASES_DEBOUNCE_MS":   "99",
		"MOORING_LEASES_SAFETY_NET_S":  "29",
	} {
		_, err := loadConfig(env(map[string]string{"MOORING_API_PIN": goodPin, k: v}))
		if err == nil || !strings.Contains(err.Error(), k) {
			t.Errorf("%s=%q: err = %v, want one naming the variable", k, v, err)
		}
	}
	for k, v := range map[string]string{
		"MOORING_LEASES_DEBOUNCE_MS":  "60001",
		"MOORING_LEASES_SAFETY_NET_S": "3601",
	} {
		if _, err := loadConfig(env(map[string]string{"MOORING_API_PIN": goodPin, k: v})); err == nil {
			t.Errorf("%s=%q accepted", k, v)
		}
	}
	c, err := loadConfig(env(map[string]string{"MOORING_API_PIN": goodPin, "MOORING_LEASES_DEBOUNCE_MS": "100", "MOORING_LEASES_SAFETY_NET_S": "3600"}))
	if err != nil || c.debounce != 100*time.Millisecond || c.safetyNet != time.Hour {
		t.Errorf("bounds: %+v, %v", c, err)
	}
}

func TestVersion(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"version"}, env(nil), &out); err != nil || strings.TrimSpace(out.String()) != version {
		t.Errorf("version: %q, %v", out.String(), err)
	}
	if err := run(context.Background(), []string{"bogus"}, env(nil), &out); err == nil {
		t.Error("unknown subcommand accepted")
	}
}

// With no token the service logs once and idles until stopped, touching
// neither the sockets nor the API.
func TestNoTokenIdles(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, nil, env(map[string]string{
			"MOORING_API_PIN":       goodPin,
			"MOORING_LEASES_SOCKET": dir + "/leases.sock",
		}), &out)
	}()
	select {
	case err := <-done:
		t.Fatalf("returned before cancel: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("did not return on cancel")
	}
	if n := strings.Count(out.String(), "no token configured: the leases mirror is off"); n != 1 {
		t.Errorf("message logged %d times:\n%s", n, out.String())
	}
	if !strings.Contains(out.String(), `"level":"ERROR"`) {
		t.Errorf("not at error level:\n%s", out.String())
	}
	if _, err := os.Stat(dir + "/leases.sock"); err == nil {
		t.Error("socket created while idle")
	}
}
