package dhcpevent

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

const marker = "Server starting service."

var ts0 = time.Date(2026, 12, 8, 16, 46, 56, 245273000, time.UTC)

func splitStamp(l string) (time.Time, string) {
	l = strings.TrimRight(l, "\r\n")
	if t, rest, ok := strings.Cut(l, " "); ok {
		if ts, err := time.Parse(time.RFC3339Nano, t); err == nil {
			return ts, rest
		}
	}
	return time.Time{}, l
}

func TestParseFixture(t *testing.T) {
	b, err := os.ReadFile("testdata/ns10-dhcpd.log")
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	var ack, fwd, rev *Event
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		ts, msg := splitStamp(l)
		ev, ok := Parse(ts, msg, marker)
		if !ok {
			continue
		}
		counts[ev.Type]++
		switch {
		case ev.Type == DHCPAck && ack == nil:
			ack = &ev
		case ev.Type == DDNSUpdate && strings.Contains(msg, "forward") && fwd == nil:
			fwd = &ev
		case ev.Type == DDNSUpdate && strings.Contains(msg, "reverse map from") && rev == nil:
			rev = &ev
		}
	}
	want := map[string]int{DHCPAck: 6, DDNSUpdate: 77, Started: 3}
	if len(counts) != len(want) {
		t.Fatalf("counts = %v, want %v", counts, want)
	}
	for k, v := range want {
		if counts[k] != v {
			t.Errorf("%s = %d, want %d", k, counts[k], v)
		}
	}
	if ack == nil || ack.IP != "192.168.40.47" || ack.MAC != "02:00:00:00:00:01" {
		t.Errorf("ack = %+v", ack)
	}
	if fwd == nil || fwd.Name != "host002.example.org" || fwd.IP != "192.168.40.47" || string(fwd.Detail) != `{"op":"add-forward"}` {
		t.Errorf("fwd = %+v", fwd)
	}
	if rev == nil || rev.IP != "192.168.40.47" || !strings.HasSuffix(rev.Name, ".example.org") || string(rev.Detail) != `{"op":"add-reverse"}` {
		t.Errorf("rev = %+v", rev)
	}
}

func TestParseBuilt(t *testing.T) {
	tests := []struct {
		msg                    string
		typ, ip, mac, name, dt string
	}{
		{"DHCPACK on 192.168.40.5 to aa:bb:cc:dd:ee:ff (laptop) via eth0", DHCPAck, "192.168.40.5", "aa:bb:cc:dd:ee:ff", "laptop", ""},
		{"DHCPACK on 192.168.40.5 to aa:bb:cc:dd:ee:ff via 192.168.40.1", DHCPAck, "192.168.40.5", "aa:bb:cc:dd:ee:ff", "", ""},
		{"DHCPACK to 192.168.40.5 (aa:bb:cc:dd:ee:ff) via eth0", DHCPAck, "192.168.40.5", "aa:bb:cc:dd:ee:ff", "", ""},
		{"DHCPACK on 192.168.40.5 to AA:BB:CC:DD:EE:FF via eth0", DHCPAck, "192.168.40.5", "aa:bb:cc:dd:ee:ff", "", ""},
		{"DHCPACK on 192.168.40.5 to aa:bb:cc:dd:ee via eth0", "", "", "", "", ""},
		{"DHCPRELEASE of 192.168.40.5 from aa:bb:cc:dd:ee:ff (laptop) via eth0 (found)", DHCPRelease, "192.168.40.5", "aa:bb:cc:dd:ee:ff", "laptop", ""},
		{"DHCPRELEASE of 192.168.40.5 from aa:bb:cc:dd:ee:ff via eth0 (not found)", DHCPRelease, "192.168.40.5", "aa:bb:cc:dd:ee:ff", "", ""},
		{"DHCPDECLINE of 192.168.40.5 from aa:bb:cc:dd:ee:ff (laptop) via eth0: not found", Decline, "192.168.40.5", "aa:bb:cc:dd:ee:ff", "laptop", ""},
		{"DHCPDECLINE of 192.168.40.5 from aa:bb:cc:dd:ee:ff via 10.0.0.1", Decline, "192.168.40.5", "aa:bb:cc:dd:ee:ff", "", ""},
		{"Abandoning IP address 192.168.40.5: declined.", Abandoned, "192.168.40.5", "", "", ""},
		{"DHCPDISCOVER from aa:bb:cc:dd:ee:ff (laptop) via eth0: network 192.168.40/24: no free leases", NoFreeLeases, "", "aa:bb:cc:dd:ee:ff", "laptop", `{"network":"192.168.40/24"}`},
		{"DHCPDISCOVER from aa:bb:cc:dd:ee:ff via eth0: peer holds all free leases", NoFreeLeases, "", "aa:bb:cc:dd:ee:ff", "", ""},
		{"DHCPDISCOVER from aa:bb:cc:dd:ee:ff via eth0: network lan: peer holds all free leases", NoFreeLeases, "", "aa:bb:cc:dd:ee:ff", "", `{"network":"lan"}`},
		{"DHCPDISCOVER from aa:bb:cc:dd:ee:ff via eth0", "", "", "", "", ""},
		{"DHCPNAK on 192.168.40.5 to aa:bb:cc:dd:ee:ff via eth0", "", "", "", "", ""},
		{"DHCPREQUEST for 192.168.40.5 from aa:bb:cc:dd:ee:ff via eth0", "", "", "", "", ""},
		{"Added new forward map from a.example.org to 192.168.40.9", DDNSUpdate, "192.168.40.9", "", "a.example.org", `{"op":"add-forward"}`},
		{"Added reverse map from 9.40.168.192.in-addr.arpa. to a.example.org", DDNSUpdate, "192.168.40.9", "", "a.example.org", `{"op":"add-reverse"}`},
		{"Removed forward map from a.example.org to 192.168.40.9", DDNSUpdate, "192.168.40.9", "", "a.example.org", `{"op":"remove-forward"}`},
		{"Removed reverse map on 9.40.168.192.in-addr.arpa.", DDNSUpdate, "192.168.40.9", "", "", `{"op":"remove-reverse"}`},
		{"DHCPACK on 192.168.40.300 to aa:bb:cc:dd:ee:ff via eth0", DHCPAck, "", "aa:bb:cc:dd:ee:ff", "", ""},
		{"Removed reverse map on 9.40.168.192.IN-ADDR.ARPA.", DDNSUpdate, "192.168.40.9", "", "", `{"op":"remove-reverse"}`},
		{"Removed reverse map on 9.40.168.300.in-addr.arpa.", DDNSUpdate, "", "", "", `{"op":"remove-reverse"}`},
		{"Unable to add forward map from a.example.org to 192.168.40.9: timed out", DDNSFailure, "192.168.40.9", "", "", ""},
		{"Unable to perform DDNS update, address family not supported", DDNSFailure, "", "", "", ""},
		{"Unable to add reverse map from 9.40.168.192.in-addr.arpa. to a.example.org: timed out", DDNSFailure, "192.168.40.9", "", "", ""},
		{"Can't remove reverse map on 9.40.168.192.in-addr.arpa.: not found", DDNSFailure, "192.168.40.9", "", "", ""},
		{"Forward map from a.example.org to 192.168.40.9 FAILED: timed out", DDNSFailure, "192.168.40.9", "", "", ""},
		{"ddns.c(123): ddns_update_lease_ptr failed", DDNSFailure, "", "", "", ""},
		{"DDNS: bad zone information, repudiating zone example.org", DDNSFailure, "", "", "", ""},
		{"DDNS: Failed to retry after zone failure", DDNSFailure, "", "", "", ""},
		{"Failed to properly update internal lease structure with DDNS", DDNSFailure, "", "", "", ""},
		{"dhcp.c(9): Failed to update lease database with DDNS info", DDNSFailure, "", "", "", ""},
		{"ddns_update: bad", DDNSFailure, "", "", "", ""},
		{"ddns_modify_fwd: Invalid state: 3", DDNSFailure, "", "", "", ""},
		{"find_zone_start: x", DDNSFailure, "", "", "", ""},
		{"find_zone_ns: x", DDNSFailure, "", "", "", ""},
		{"dns_client_setservers failed: 5.", DDNSFailure, "", "", "", ""},
		{"Unable to set resolver from resolv.conf; startup continuing but DDNS support may be affected: result 1", DDNSFailure, "", "", "", ""},
		{"DHCPDISCOVER from aa:bb:cc:dd:ee:ff (Unable to perform DDNS update) via eth0", "", "", "", "", ""},
		{"DHCPREQUEST for 192.168.40.5 from aa:bb:cc:dd:ee:ff (ddns_update: x) via eth0", "", "", "", "", ""},
		{"Wrote x (Unable to perform DDNS update) via y", "", "", "", "", ""},
		{"DHCPACK on 192.168.40.5 to aa:bb:cc:dd:ee:ff (pc (2)) via eth0", DHCPAck, "192.168.40.5", "aa:bb:cc:dd:ee:ff", "pc (2)", ""},
		{"DHCPACK on 192.168.40.5 to aa:bb:cc:dd:ee:ff (Hostname Unsuitable for Printing) via eth0", DHCPAck, "192.168.40.5", "aa:bb:cc:dd:ee:ff", "", ""},
		{"ddns.c(1234): ddns_update_lease_ptr failed. Lease for 192.168.40.9 not found.", DDNSFailure, "192.168.40.9", "", "", ""},
		{"ddns.c(1234): Failed to update lease database with DDNS info for address 192.168.40.9. Lease database inconsistent. Unable to recover. Terminating.", DDNSFailure, "192.168.40.9", "", "", ""},
		{"DHCPACK on 192.168.40.5 to aa:bb:cc:dd:ee:ff (secret abc) via eth0", DHCPAck, "192.168.40.5", "aa:bb:cc:dd:ee:ff", "secret [REDACTED]", ""},
		{"DHCPDECLINE of 192.168.40.5 from aa:bb:cc:dd:ee:ff via eth0 relay 1.2.3.4", Decline, "192.168.40.5", "aa:bb:cc:dd:ee:ff", "", ""},
		{"DHCPDISCOVER from aa:bb:cc:dd:ee:ff via eth0 relay x: network lan: no free leases", NoFreeLeases, "", "aa:bb:cc:dd:ee:ff", "", `{"network":"lan"}`},
		{"Added new forward map from a.example.org to 192.168.40.9 \t", DDNSUpdate, "192.168.40.9", "", "a.example.org", `{"op":"add-forward"}`},
		{marker + " ", Started, "", "", "", ""},
		{marker, Started, "", "", "", ""},
		{"  " + marker + " ", Started, "", "", "", ""},
		{"Configuration file errors encountered -- exiting", ConfigError, "", "", "", ""},
		{"Wrote 61 leases to leases file.", "", "", "", "", ""},
		{"Internet Systems Consortium DHCP Server 4.4.3-P1", "", "", "", "", ""},
	}
	for _, tc := range tests {
		ev, ok := Parse(ts0, tc.msg, marker)
		if tc.typ == "" {
			if ok {
				t.Errorf("%q: unexpected event %+v", tc.msg, ev)
			}
			continue
		}
		if !ok {
			t.Errorf("%q: no event", tc.msg)
			continue
		}
		if ev.Type != tc.typ || ev.IP != tc.ip || ev.MAC != tc.mac || ev.Name != tc.name || string(ev.Detail) != tc.dt {
			t.Errorf("%q: got %+v", tc.msg, ev)
		}
		if ev.Source != SourceLog || !ev.Time.Equal(ts0) || ev.ID != ID(ts0, tc.msg) || ev.Line == "" {
			t.Errorf("%q: common fields %+v", tc.msg, ev)
		}
	}
}

func TestParseMasks(t *testing.T) {
	ev, ok := Parse(ts0, `Unable to add forward map from a.example.org to 192.168.40.9: key x secret "abc"`, marker)
	if !ok || ev.Type != DDNSFailure {
		t.Fatalf("ev = %+v ok=%v", ev, ok)
	}
	if !strings.Contains(ev.Line, "[REDACTED]") || strings.Contains(ev.Line, "abc") {
		t.Errorf("line = %q", ev.Line)
	}
}

func TestID(t *testing.T) {
	a, b := ID(ts0, "x"), ID(ts0, "y")
	if a != ID(ts0, "x") || a == b {
		t.Errorf("ids %q %q", a, b)
	}
	if !regexp.MustCompile(`^\d{4}-.*Z-[0-9a-f]{16}$`).MatchString(a) {
		t.Errorf("format %q", a)
	}
}

func TestEventJSON(t *testing.T) {
	b, err := json.Marshal(Event{ID: "i", Type: Gap, Time: ts0, Source: SourcePublisher})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"seq", "ip", "mac", "name", "line", "detail"} {
		if strings.Contains(string(b), `"`+k+`"`) {
			t.Errorf("%s not omitted: %s", k, b)
		}
	}
}

func TestParseNameCut(t *testing.T) {
	ev, ok := Parse(ts0, "DHCPACK on 192.168.40.5 to aa:bb:cc:dd:ee:ff ("+strings.Repeat("é", 300)+") via eth0", marker)
	if !ok || len(ev.Name) > 253 || !strings.HasPrefix(ev.Name, "é") {
		t.Errorf("name len %d ok=%v", len(ev.Name), ok)
	}
}

func TestParseEmptyMarker(t *testing.T) {
	if ev, ok := Parse(ts0, "", ""); ok {
		t.Errorf("empty marker matched: %+v", ev)
	}
	if _, ok := Parse(ts0, marker, marker+" "); !ok {
		t.Error("marker with trailing space did not match")
	}
}
