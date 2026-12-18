package e2e

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/dnsclient"
	"github.com/oraclepython/mooring/internal/dnsclient/dnstest"
)

// e2eDNSConf is e2eDDNSConf with static leases updating DNS and one host.
const e2eDNSConf = e2eDDNSConf + `update-static-leases on;
host dns01 {
	hardware ethernet 02:00:00:00:d0:01;
	fixed-address 172.31.250.20;
	ddns-hostname "dns01";
}
`

const (
	e2eFwdZone = "ddns.e2e.test."
	e2eRevZone = "250.31.172.in-addr.arpa."
)

// startDNSE2E starts the fake DNS server on all addresses (the containers
// reach it as the bridge gateway, 172.31.250.1) and the e2e stack with the
// DNS settings in extraEnv.
func startDNSE2E(t *testing.T, extraEnv ...string) (*e2eEnv, *dnstest.Server) {
	t.Helper()
	m, _, err := model.FromFile(e2eDNSConf)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	fake := dnstest.StartOn(t, "0.0.0.0", "e2e-key.", e2eSecret, e2eFwdZone, e2eRevZone)
	env := append([]string{"MOORING_DNS_PORT=" + strconv.Itoa(fake.Port)}, extraEnv...)
	e, _, _, _ := startE2E(t, rendered, e2eDeployMode, env...)
	return e, fake
}

// waitFor polls cond every second for up to 90 s.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("not within 90s: %s", what)
}

func hasRec(fake *dnstest.Server, zone string, want dnsclient.Record) bool {
	for _, r := range fake.Records(zone) {
		if r.Name == want.Name && r.Type == want.Type && r.Value == want.Value {
			return true
		}
	}
	return false
}

// TestDNSEndToEnd renames and re-addresses a reservation and expects the old
// A and PTR gone and the new ones written, one history entry per record
// change, and an unattributed record reported and left alone.
func TestDNSEndToEnd(t *testing.T) {
	e, fake := startDNSE2E(t, "MOORING_DNS_WRITES=on")
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("POST /v1/import/live = %d %s", code, e.scrub(string(b)))
	}

	a1 := dnsclient.Record{Name: "dns01.ddns.e2e.test.", Type: "A", Value: "172.31.250.20"}
	p1 := dnsclient.Record{Name: "20.250.31.172.in-addr.arpa.", Type: "PTR", Value: "dns01.ddns.e2e.test."}
	a2 := dnsclient.Record{Name: "dns02.ddns.e2e.test.", Type: "A", Value: "172.31.250.21"}
	p2 := dnsclient.Record{Name: "21.250.31.172.in-addr.arpa.", Type: "PTR", Value: "dns02.ddns.e2e.test."}

	// 2. The start sweep writes the host's A and PTR.
	waitFor(t, "start sweep writes dns01 A and PTR", func() bool {
		return hasRec(fake, e2eFwdZone, a1) && hasRec(fake, e2eRevZone, p1)
	})

	// 3. Rename and re-address, deploy.
	code, _, b := e.call("GET", "/v1/reservations", "", "")
	var list struct {
		Items []struct{ ID, Name string } `json:"reservations"`
	}
	id := ""
	if code == 200 && json.Unmarshal(b, &list) == nil {
		for _, it := range list.Items {
			if it.Name == "dns01" {
				id = it.ID
			}
		}
	}
	if id == "" {
		t.Fatalf("GET /v1/reservations = %d, no dns01: %s", code, e.scrub(string(b)))
	}
	patch := `{"name":"dns02","ddns_hostname":"dns02","fixed_addresses":["172.31.250.21"]}`
	if code, _, b := e.call("PATCH", "/v1/reservations/"+id, e.etag("step 3"), patch); code != 200 {
		t.Fatalf("step 3: PATCH = %d %s", code, e.scrub(string(b)))
	}
	e.deploy("step 3", "/v1/deployments")
	waitFor(t, "old records gone, new records written", func() bool {
		return !hasRec(fake, e2eFwdZone, a1) && !hasRec(fake, e2eRevZone, p1) &&
			hasRec(fake, e2eFwdZone, a2) && hasRec(fake, e2eRevZone, p2)
	})

	// History: the start sweep created dns01's two records; the rename deleted
	// them and created dns02's two, all by the automatic actor.
	type entry struct {
		Action string   `json:"action"`
		Kind   string   `json:"kind"`
		Name   string   `json:"name"`
		IPs    []string `json:"ips"`
		Actor  string   `json:"actor"`
	}
	wantHist := map[string]bool{
		"created dns-a " + a1.Name + " " + a1.Value:   true,
		"created dns-ptr " + p1.Name + " " + a1.Value: true,
		"deleted dns-a " + a1.Name + " " + a1.Value:   true,
		"deleted dns-ptr " + p1.Name + " " + a1.Value: true,
		"created dns-a " + a2.Name + " " + a2.Value:   true,
		"created dns-ptr " + p2.Name + " " + a2.Value: true,
	}
	var hist []entry
	waitFor(t, "six dns history entries", func() bool {
		code, _, b := e.call("GET", "/v1/history?cause=dns", "", "")
		var p struct {
			Items []entry `json:"items"`
		}
		if code != 200 || json.Unmarshal(b, &p) != nil {
			t.Fatalf("GET /v1/history?cause=dns = %d %s", code, e.scrub(string(b)))
		}
		hist = p.Items
		return len(hist) >= 6
	})
	for _, h := range hist {
		if h.Actor != "mooring" {
			t.Errorf("history entry %+v: actor %q, want mooring", h, h.Actor)
		}
		delete(wantHist, h.Action+" "+h.Kind+" "+h.Name+" "+strings.Join(h.IPs, ","))
	}
	if len(wantHist) != 0 || len(hist) != 6 {
		t.Errorf("dns history has %d entries, missing %v: %+v", len(hist), wantHist, hist)
	}

	// 4. An unattributed record is reported and never removed.
	stray := dnsclient.Record{Name: "stray.ddns.e2e.test.", Type: "A", Value: "172.31.250.99"}
	fake.Add(stray)
	if code, _, b := e.call("POST", "/v1/dns/sweep", "", ""); code/100 != 2 {
		t.Fatalf("step 4: POST /v1/dns/sweep = %d %s", code, e.scrub(string(b)))
	}
	waitFor(t, "stray listed as unattributed", func() bool {
		code, _, b := e.call("GET", "/v1/dns/findings?kind=unattributed", "", "")
		return code == 200 && strings.Contains(string(b), "stray.ddns.e2e.test")
	})
	if !hasRec(fake, e2eFwdZone, stray) {
		t.Errorf("step 4: the unattributed record was removed")
	}
}

// TestDNSEndToEndWritesOff runs the same stack with MOORING_DNS_WRITES unset:
// the sweep reports what it would write and sends no UPDATE.
func TestDNSEndToEndWritesOff(t *testing.T) {
	e, fake := startDNSE2E(t)
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("POST /v1/import/live = %d %s", code, e.scrub(string(b)))
	}
	waitFor(t, "both zones checked", func() bool {
		code, _, b := e.call("GET", "/v1/dns", "", "")
		if code != 200 {
			return false
		}
		var v struct {
			Zones []struct {
				LastCheck *string `json:"last_check"`
			} `json:"zones"`
		}
		if json.Unmarshal(b, &v) != nil || len(v.Zones) < 2 {
			return false
		}
		for _, z := range v.Zones {
			if z.LastCheck == nil || *z.LastCheck == "" {
				return false
			}
		}
		return true
	})
	waitFor(t, "two would_write findings", func() bool {
		code, _, b := e.call("GET", "/v1/dns/findings?kind=would_write", "", "")
		var p struct {
			Items []json.RawMessage `json:"items"`
		}
		return code == 200 && json.Unmarshal(b, &p) == nil && len(p.Items) == 2
	})
	if n := fake.Updates(); n != 0 {
		t.Errorf("writes off: the fake saw %d UPDATE messages, want 0", n)
	}
}
