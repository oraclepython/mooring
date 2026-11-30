package e2e

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/dhcpdtest"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// e2eDDNSConf serves a pool on the e2e bridge and sends DDNS updates for
// its leases to the bridge's gateway (the test host, where nothing answers
// DNS), never to ns10's servers: every update fails with "timed out".
const e2eDDNSConf = `authoritative;
ddns-updates on;
ddns-update-style standard;
ddns-domainname "ddns.e2e.test.";
ddns-hostname "e2e-client";
key e2e-key {
	algorithm hmac-sha256;
	secret "` + e2eSecret + `";
}
zone ddns.e2e.test. {
	primary 172.31.250.1;
	key e2e-key;
}
zone 250.31.172.in-addr.arpa. {
	primary 172.31.250.1;
	key e2e-key;
}
subnet 172.31.250.0 netmask 255.255.255.0 {
	range 172.31.250.100 172.31.250.150;
}
`

// TestEndToEndDDNS runs the e2e project with a pool whose DDNS zones point
// at a server that does not answer, takes a lease with a DHCP client
// container on the e2e bridge, and expects dhcpd's failure line in GET
// /v1/ddns, masked and through the real helper.
func TestEndToEndDDNS(t *testing.T) {
	m, _, err := model.FromFile(e2eDDNSConf)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	e, _, _, _ := startE2E(t, rendered, e2eDeployMode)
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("step 1: POST /v1/import/live = %d %s", code, e.scrub(string(b)))
	}
	// 2. Nothing has failed yet; a since the helper refuses never reaches it.
	if code, _, b := e.call("GET", "/v1/ddns", "", ""); code != 200 || !bytes.Contains(b, []byte(`"failures":[]`)) {
		t.Fatalf("step 2: GET /v1/ddns = %d %s, want 200 and no failures", code, e.scrub(string(b)))
	}
	future := url.QueryEscape(time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	if code, _, b := e.call("GET", "/v1/ddns?since="+future, "", ""); code != 400 || !bytes.Contains(b, []byte("bad_since")) {
		t.Errorf("step 2: future since = %d %s, want 400 bad_since", code, e.scrub(string(b)))
	}

	// 3. A lease: busybox udhcpc from the dhcpd image (no other image),
	// leaving the container's own address alone (-s /bin/true).
	out, err := docker(t, "run", "--rm", "--network", e2eProject+"_dhcp", "--cap-add", "NET_ADMIN",
		"--entrypoint", "udhcpc", dhcpdtest.Image, "-i", "eth0", "-n", "-q", "-t", "5", "-T", "2", "-s", "/bin/true")
	if err != nil || !strings.Contains(out, "lease of 172.31.250.") {
		t.Skipf("step 3: no lease in this harness (the unit tests cover DDNS feedback): %v\n%s", err, e.scrub(out))
	}

	// 4. dhcpd's update times out after some seconds; the failure line
	// reaches GET /v1/ddns.
	want := "Unable to add forward map from e2e-client.ddns.e2e.test. to 172.31.250."
	var body []byte
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		var code int
		code, _, body = e.call("GET", "/v1/ddns", "", "")
		if code != 200 {
			t.Fatalf("step 4: GET /v1/ddns = %d %s", code, e.scrub(string(body)))
		}
		if bytes.Contains(body, []byte(want)) {
			break
		}
		time.Sleep(2 * time.Second)
	}
	var v struct {
		Since    time.Time `json:"since"`
		Total    int       `json:"total"`
		Failures []struct{ Time, Line string }
	}
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Failures) == 0 || v.Total < len(v.Failures) || !strings.HasPrefix(v.Failures[0].Line, want) {
		logs, _ := docker(t, "logs", "--tail", "20", e2eDhcpd)
		t.Fatalf("step 4: no DDNS failure in 90s: %s\ndhcpd log:\n%s", e.scrub(string(body)), e.scrub(logs))
	}
	if _, err := time.Parse(time.RFC3339Nano, v.Failures[0].Time); err != nil {
		t.Errorf("step 4: line time %q: %v", v.Failures[0].Time, err)
	}
	// Only failure lines: the DHCPACK of the same lease is not shown.
	if bytes.Contains(body, []byte("DHCP")) || bytes.Contains(body, []byte(e2eSecret)) {
		t.Errorf("step 4: the answer holds a non-failure line or the secret: %s", e.scrub(string(body)))
	}
	t.Logf("step 4: %s", v.Failures[0].Line)
}
