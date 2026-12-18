package e2e

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// leaseEntry is a complete dhcpd.leases entry in dhcpd's own layout.
func leaseEntry(addr, mac, host, state string) string {
	ts := time.Now().UTC().Add(-time.Minute)
	end := "never"
	if state != "active" {
		end = fmt.Sprintf("%d %s", int(ts.Weekday()), ts.Add(time.Minute).Format("2006/01/02 15:04:05"))
	}
	return fmt.Sprintf("lease %s {\n  starts %d %s;\n  ends %s;\n  cltt %d %s;\n  binding state %s;\n  next binding state free;\n  hardware ethernet %s;\n  client-hostname \"%s\";\n}\n",
		addr, int(ts.Weekday()), ts.Format("2006/01/02 15:04:05"), end, int(ts.Weekday()), ts.Format("2006/01/02 15:04:05"), state, mac, host)
}

type leaseRow struct {
	ID       string `json:"id"`
	Address  string `json:"address"`
	EndState string `json:"end_state"`
}

// TestLeasesEndToEnd runs the leases mirror (mooring-leases) on the real
// stack beside a real ISC dhcpd, writing dhcpd.leases the way dhcpd does.
func TestLeasesEndToEnd(t *testing.T) {
	if os.Getenv("MOORING_E2E") != "1" {
		t.Skip("set MOORING_E2E=1 to run the Docker end-to-end tests")
	}
	fixture := append(bytes.TrimSuffix(e2eFixture(t), []byte(e2eSubnet)),
		[]byte("subnet 172.31.250.0 netmask 255.255.255.0 {\n  range 172.31.250.50 172.31.250.99;\n}\n")...)
	e, _, _, _ := startE2E(t, fixture, e2eLiveMode)
	leasesFile := filepath.Join(e.configDir, "dhcpd.leases")
	leasesTok := ""
	sc := func(s string) string {
		if leasesTok != "" {
			s = strings.ReplaceAll(s, leasesTok, "[LEASES-TOKEN]")
		}
		return e.scrub(s)
	}

	// Setup (README §4 step 8, §5): pin from the API certificate, scoped
	// token into .env.leases (0600, never printed), short timings.
	conn, err := tls.Dial("tcp", strings.TrimPrefix(e.base, "https://"), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	spki := conn.ConnectionState().PeerCertificates[0].RawSubjectPublicKeyInfo
	conn.Close()
	h := sha256.Sum256(spki)
	pin := base64.StdEncoding.EncodeToString(h[:])
	envBytes, err := os.ReadFile(e.envFile)
	if err != nil {
		t.Fatal(err)
	}
	envText := strings.Replace(string(envBytes), "MOORING_API_PIN="+examplePin, "MOORING_API_PIN="+pin, 1)
	if envText == string(envBytes) {
		t.Fatal("setup: placeholder pin not found in the env file")
	}
	if err := os.WriteFile(e.envFile, []byte(envText), 0o600); err != nil {
		t.Fatal(err)
	}
	so := e.mustCompose("exec", "-T", "mooring-api", "/mooring-api", "token", "create", "-scope", "leases")
	leasesTok = strings.TrimSpace(so)
	if leasesTok == "" || strings.ContainsAny(leasesTok, " \t\n") {
		t.Fatal("setup: token create did not print one token line")
	}
	envLeases := filepath.Join("..", ".env.leases")
	body := "MOORING_LEASES_TOKEN=" + leasesTok + "\nMOORING_LEASES_DEBOUNCE_MS=300\nMOORING_LEASES_SAFETY_NET_S=30\n"
	if err := os.WriteFile(envLeases, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(envLeases) })
	if _, se, err := e.compose("up", "-d", "mooring-leases"); err != nil {
		t.Fatalf("setup: up mooring-leases: %v\n%s", err, sc(se))
	}
	// Anything the API holds comes from the import of the live file.
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("setup: import = %d %s", code, e.scrub(string(b)))
	}
	subnetID := ""
	_, _, b := e.call("GET", "/v1/subnets", "", "")
	var sl struct {
		Subnets []map[string]any `json:"subnets"`
	}
	if err := json.Unmarshal(b, &sl); err != nil {
		t.Fatal(err)
	}
	for _, s := range sl.Subnets {
		if j, _ := json.Marshal(s); strings.Contains(string(j), "172.31.250.0") {
			subnetID, _ = s["id"].(string)
		}
	}
	if subnetID == "" {
		t.Fatalf("setup: no subnet 172.31.250.0 in %s", e.scrub(string(b)))
	}

	appendLease := func(s string) {
		t.Helper()
		f, err := os.OpenFile(leasesFile, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatalf("open dhcpd.leases for append: %v", err)
		}
		defer f.Close()
		if _, err := f.WriteString(s); err != nil {
			t.Fatal(err)
		}
	}
	list := func() (map[string]string, []byte) {
		t.Helper()
		code, _, b := e.call("GET", "/v1/leases", "", "")
		if code != 200 {
			t.Fatalf("GET /v1/leases = %d %s", code, e.scrub(string(b)))
		}
		var v struct {
			Leases []leaseRow `json:"leases"`
		}
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		m := map[string]string{}
		for _, l := range v.Leases {
			m[l.Address] = l.ID
		}
		return m, b
	}
	waitLease := func(addr string, d time.Duration) string {
		t.Helper()
		end := time.Now().Add(d)
		for time.Now().Before(end) {
			if id := func() string { m, _ := list(); return m[addr] }(); id != "" {
				return id
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatalf("lease %s not in GET /v1/leases within %v", addr, d)
		return ""
	}
	waitGone := func(addr string, d time.Duration) {
		t.Helper()
		end := time.Now().Add(d)
		for time.Now().Before(end) {
			if m, _ := list(); m[addr] == "" {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatalf("lease %s still in GET /v1/leases after %v", addr, d)
	}
	var id60 string

	t.Run("append while running", func(t *testing.T) {
		appendLease(leaseEntry("172.31.250.60", "02:00:00:00:00:60", "e2e-a", "active"))
		id60 = waitLease("172.31.250.60", 10*time.Second)
		code, _, b := e.call("GET", "/v1/subnets/"+subnetID+"/grid", "", "")
		if code != 200 {
			t.Fatalf("grid = %d %s", code, e.scrub(string(b)))
		}
		var g struct {
			Cells []struct{ Address, State string } `json:"cells"`
		}
		if err := json.Unmarshal(b, &g); err != nil {
			t.Fatal(err)
		}
		for _, c := range g.Cells {
			if c.Address == "172.31.250.60" {
				if c.State != "leased" {
					t.Fatalf("grid cell .60 state = %q, want leased", c.State)
				}
				return
			}
		}
		t.Fatal("grid has no cell for 172.31.250.60")
	})

	t.Run("cut-off append", func(t *testing.T) {
		full := leaseEntry("172.31.250.61", "02:00:00:00:00:61", "e2e-b", "active")
		cut := strings.Index(full, "binding state")
		appendLease(full[:cut])
		end := time.Now().Add(2 * time.Second)
		for time.Now().Before(end) {
			if m, _ := list(); m["172.31.250.60"] == "" {
				t.Fatal("lease .60 vanished while an append was cut off")
			}
			time.Sleep(200 * time.Millisecond)
		}
		appendLease(full[cut:])
		waitLease("172.31.250.61", 10*time.Second)
		if m, _ := list(); m["172.31.250.60"] != id60 {
			t.Fatalf("lease .60 id changed: %q -> %q", id60, m["172.31.250.60"])
		}
	})

	t.Run("rewrite", func(t *testing.T) {
		cur, err := os.ReadFile(leasesFile)
		if err != nil {
			t.Fatal(err)
		}
		nu := leasesFile + ".new"
		next := string(cur) + leaseEntry("172.31.250.63", "02:00:00:00:00:63", "e2e-d", "active")
		if err := os.WriteFile(nu, []byte(next), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(leasesFile, leasesFile+"~"); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(nu, leasesFile); err != nil {
			t.Fatal(err)
		}
		waitLease("172.31.250.63", 10*time.Second)
		if m, _ := list(); m["172.31.250.60"] != id60 || m["172.31.250.61"] == "" {
			t.Fatalf("after rewrite: .60 id %q (want %q), .61 %q", m["172.31.250.60"], id60, m["172.31.250.61"])
		}
	})

	var id61 string
	t.Run("stopped and hand edit", func(t *testing.T) {
		m0, _ := list()
		id61 = m0["172.31.250.61"]
		if out, err := docker(t, "stop", e2eDhcpd); err != nil {
			t.Fatalf("docker stop: %v %s", err, out)
		}
		time.Sleep(1500 * time.Millisecond) // let the status reach the leases service
		appendLease(leaseEntry("172.31.250.62", "02:00:00:00:00:62", "e2e-c", "active"))
		end := time.Now().Add(5 * time.Second)
		for time.Now().Before(end) {
			m, _ := list()
			if len(m) != len(m0) || m["172.31.250.62"] != "" {
				t.Fatalf("GET /v1/leases changed while dhcpd was stopped: %v", m)
			}
			time.Sleep(250 * time.Millisecond)
		}
		code, _, b := e.call("POST", "/v1/leases/sync", "", "")
		var r struct {
			Stored  bool `json:"stored"`
			Preview bool `json:"preview"`
		}
		if err := json.Unmarshal(b, &r); err != nil || code != 200 || !r.Preview || r.Stored {
			t.Fatalf("sync while stopped = %d %s (want preview true, stored false)", code, e.scrub(string(b)))
		}
		if out, err := docker(t, "start", e2eDhcpd); err != nil {
			t.Fatalf("docker start: %v %s", err, out)
		}
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			_, raw := list()
			if bytes.Contains(raw, []byte("L-edited-while-stopped")) {
				m, _ := list()
				t.Logf("after dhcpd start, .62 present: %v", m["172.31.250.62"] != "")
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
		_, raw := list()
		t.Fatalf("no L-edited-while-stopped within 30s: %s", e.scrub(string(raw)))
	})

	t.Run("on-demand sync", func(t *testing.T) {
		code, _, b := e.call("POST", "/v1/leases/sync", "", "")
		var r struct {
			Stored bool            `json:"stored"`
			Counts json.RawMessage `json:"counts"`
		}
		if err := json.Unmarshal(b, &r); err != nil || code != 200 || !r.Stored || len(r.Counts) == 0 || string(r.Counts) == "null" {
			t.Fatalf("sync = %d %s (want stored true with counts)", code, e.scrub(string(b)))
		}
	})

	t.Run("ended binding", func(t *testing.T) {
		m, _ := list()
		if id61 == "" || m["172.31.250.61"] != id61 {
			t.Fatalf(".61 id %q not kept across dhcpd's start (now %q): per-binding identity broken", id61, m["172.31.250.61"])
		}
		appendLease(leaseEntry("172.31.250.61", "02:00:00:00:00:61", "e2e-b", "free"))
		waitGone("172.31.250.61", 10*time.Second)
		code, _, b := e.call("GET", "/v1/leases/history", "", "")
		if code != 200 {
			t.Fatalf("history = %d %s", code, e.scrub(string(b)))
		}
		var v struct {
			Leases []leaseRow `json:"leases"`
		}
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		for _, l := range v.Leases {
			if l.Address == "172.31.250.61" {
				if l.EndState != "free" || l.ID != id61 {
					t.Fatalf("history .61 = %+v, want end_state free and id %s", l, id61)
				}
				return
			}
		}
		t.Fatal("172.31.250.61 not in GET /v1/leases/history")
	})

	t.Run("leases settings reach the service", func(t *testing.T) {
		_, h, _ := e.call("GET", "/v1/settings/mooring", "", "")
		code, _, b := e.call("PATCH", "/v1/settings/mooring", h.Get("ETag"), `{"leases_debounce_ms": 500, "leases_safety_net_seconds": 30}`)
		if code != 200 {
			t.Fatalf("PATCH settings = %d %s", code, e.scrub(string(b)))
		}
		// A touch of the leases file makes the service push; the answer
		// to that push carries the settings.
		appendLease(leaseEntry("172.31.250.64", "02:00:00:00:00:64", "e2e-e", "active"))
		waitLease("172.31.250.64", 10*time.Second)
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			so, se, _ := e.compose("logs", "mooring-leases")
			logs := so + se
			if strings.Contains(logs, "leases settings changed") && strings.Contains(logs, `"debounce_ms":500`) {
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
		so, se, _ := e.compose("logs", "mooring-leases")
		t.Fatalf("no 'leases settings changed' with debounce_ms 500 in the mooring-leases log:\n%s", sc(so+se))
	})

	t.Run("scoped token", func(t *testing.T) {
		scoped := *e
		scoped.token = leasesTok
		code, _, b := scoped.call("GET", "/v1/draft", "", "")
		if code != 403 || !bytes.Contains(b, []byte("scope_denied")) {
			t.Fatalf("leases token on GET /v1/draft = %d %s (want 403 scope_denied)", code, sc(string(b)))
		}
	})

	t.Run("leases service down", func(t *testing.T) {
		e.mustCompose("stop", "mooring-leases")
		code, _, b := e.call("POST", "/v1/leases/sync", "", "")
		if code != 503 || !bytes.Contains(b, []byte("leases_unavailable")) {
			t.Fatalf("sync with the service stopped = %d %s (want 503 leases_unavailable)", code, e.scrub(string(b)))
		}
	})
}
