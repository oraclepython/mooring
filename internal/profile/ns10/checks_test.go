package ns10

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
)

const base = `
subnet 192.168.30.0 netmask 255.255.255.0 { option routers 192.168.30.1; option domain-name-servers 192.168.10.6;
  pool { range 192.168.30.151 192.168.30.253; } }
subnet 192.168.10.0 netmask 255.255.255.0 { option routers 192.168.10.1; }
`

const docOK = `{"subnets":{"192.168.30.0_24":{"static_range":"192.168.30.2-192.168.30.19","reservation_range":"192.168.30.20-192.168.30.150"}}}`

const rng0 = "Global/Subnet(192.168.30.0 255.255.255.0)#0/Range#0"

// host builds a host with a MAC and extra statements.
func host(name string, n int, ip, extra string) string {
	return fmt.Sprintf("host %s { hardware ethernet 02:00:00:00:00:%02d; fixed-address %s; %s }\n", name, n, ip, extra)
}

func run(t *testing.T, hosts, doc string) []model.SemanticFinding {
	t.Helper()
	m, _, err := model.FromFileNoSemantic(base + hosts)
	if err != nil {
		t.Fatal(err)
	}
	if doc != "" {
		m.Profiles = map[string]json.RawMessage{Name: json.RawMessage(doc)}
	}
	fs, err := Check(m)
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

// wantMsg is the expected fixed message per check and kind.
var wantMsg = map[string]string{
	"ns10-C2 network":       "fixed address is the subnet's network address",
	"ns10-C2 broadcast":     "fixed address is the subnet's broadcast address",
	"ns10-C2 gateway":       "fixed address is the subnet's gateway (routers)",
	"ns10-C2 static":        "fixed address lies in the static range, outside the reservation range",
	"ns10-C2 pool":          "fixed address lies in a pool range, outside the reservation range",
	"ns10-C2 outside-range": "fixed address lies outside the reservation range",
}

func TestNS10Checks(t *testing.T) {
	const ads = `option dhcp-client-identifier "\000pads"; option domain-name-servers 192.168.10.10;`
	cases := []struct {
		name, hosts, doc string
		want             []string
	}{
		{"fine", host("h", 1, "192.168.30.30", ""), docOK, nil},
		{"pool", host("h", 1, "192.168.30.160", ""), docOK, []string{"ns10-C2:Host(h)[0] pool"}},
		{"static", host("h", 1, "192.168.30.5", ""), docOK, []string{"ns10-C2:Host(h)[0] static"}},
		{"gateway", host("h", 1, "192.168.30.1", ""), docOK, []string{"ns10-C2:Host(h)[0] gateway"}},
		{"network", host("h", 1, "192.168.30.0", ""), docOK, []string{"ns10-C2:Host(h)[0] network"}},
		{"broadcast", host("h", 1, "192.168.30.255", ""), docOK, []string{"ns10-C2:Host(h)[0] broadcast"}},
		{"res last", host("h", 1, "192.168.30.150", ""), docOK, nil},
		{"pool first", host("h", 1, "192.168.30.151", ""), docOK, []string{"ns10-C2:Host(h)[0] pool"}},
		{"outside", host("h", 1, "192.168.30.254", ""), docOK, []string{"ns10-C2:Host(h)[0] outside-range"}},
		{"no ranges gateway", host("h", 1, "192.168.10.1", ""), docOK, []string{"ns10-C2:Host(h)[0] gateway"}},
		{"no ranges fine", host("h", 1, "192.168.10.7", ""), docOK, nil},
		{"no doc gateway", host("h", 1, "192.168.30.1", ""), "", []string{"ns10-C2:Host(h)[0] gateway"}},
		{"no doc pool ok", host("h", 1, "192.168.30.160", ""), "", nil},
		{"pair ok",
			host("p", 41, "192.168.30.41", "") + "host pads { fixed-address 192.168.30.42; " + ads + " }\n", docOK, nil},
		{"pair ip",
			host("p", 41, "192.168.30.41", "") + "host pads { fixed-address 192.168.30.44; " + ads + " }\n", docOK, nil},
		{"pair base-dns",
			host("p", 41, "192.168.30.41", "option domain-name-servers 192.168.10.6;") + "host pads { fixed-address 192.168.30.42; " + ads + " }\n", docOK, nil},
		{"pair ads-dns",
			host("p", 41, "192.168.30.41", "") + `host pads { fixed-address 192.168.30.42; option dhcp-client-identifier "\000pads"; }` + "\n", docOK, nil},
		{"pair cid",
			host("p", 41, "192.168.30.41", "") + "host pads { fixed-address 192.168.30.42; option domain-name-servers 192.168.10.10; }\n", docOK, nil},
		{"pair mac",
			"host p { option dhcp-client-identifier \"\\000p\"; fixed-address 192.168.30.41; }\nhost pads { fixed-address 192.168.30.42; " + ads + " }\n", docOK, nil},
		{"twin alone", host("zads", 2, "192.168.30.50", ""), docOK, nil},
		{"dns vlan", host("q", 3, "192.168.30.60", "option domain-name-servers 192.168.10.10;"), docOK, nil},
		{"dns nonstandard", host("r", 4, "192.168.30.61", "option domain-name-servers 8.8.8.8;"), docOK, nil},
		{"range C3 static", "", `{"subnets":{"192.168.30.0_24":{"static_range":"192.168.30.2-192.168.30.19","reservation_range":"192.168.30.0-192.168.30.10"}}}`,
			[]string{"ns10-C3:192.168.30.0_24 static-reservation", "ns10-range:192.168.30.0_24 reservation"}},
		{"range reversed", "", `{"subnets":{"192.168.30.0_24":{"static_range":"192.168.30.2-192.168.30.19","reservation_range":"192.168.30.150-192.168.30.20"}}}`,
			[]string{"ns10-range:192.168.30.0_24 reservation"}},
		{"reservation over pool", "", `{"subnets":{"192.168.30.0_24":{"static_range":"192.168.30.2-192.168.30.19","reservation_range":"192.168.30.20-192.168.30.160"}}}`,
			[]string{"ns10-C3:" + rng0 + " reservation"}},
		{"orphan", "", `{"subnets":{"10.9.9.0_24":{"static_range":"10.9.9.2-10.9.9.9"}}}`, []string{"ns10-orphan:10.9.9.0_24"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			for _, f := range run(t, c.hosts, c.doc) {
				got = append(got, f.ID)
				if f.Msg == "" || f.Source == "" || f.Path == "" || !strings.HasPrefix(f.ID, string(f.Check)+":") {
					t.Errorf("malformed finding %+v", f)
				}
				wantSev := model.SeverityError
				if f.Severity != wantSev {
					t.Errorf("%s severity %v", f.ID, f.Severity)
				}
			}
			for _, f := range run(t, c.hosts, c.doc) {
				kind := f.ID[strings.LastIndex(f.ID, " ")+1:]
				if f.Check == "ns10-range" && (f.Msg == "range is reversed (first after last)" || f.Msg == "range is not strictly inside its subnet") {
					continue
				}
				if f.Check == "ns10-C3" {
					continue // exact text: TestC3NamesOverlap
				}
				if want, ok := wantMsg[string(f.Check)+" "+kind]; ok && f.Msg != want {
					t.Errorf("%s: msg %q, want %q", f.ID, f.Msg, want)
				} else if !ok && f.Check != "ns10-orphan" {
					t.Errorf("%s: no expected message for kind %q (msg %q)", f.ID, kind, f.Msg)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, c.want) {
				t.Fatalf("got %q\nwant %q", got, c.want)
			}
		})
	}
}

func TestRangeText(t *testing.T) {
	r, err := ParseRange("192.168.30.2-192.168.30.19")
	if err != nil || r.String() != "192.168.30.2-192.168.30.19" {
		t.Fatal(r, err)
	}
	if !r.Contains(r.First) || !r.Contains(r.Last) || r.Contains(r.Last.Next()) {
		t.Error("Contains")
	}
	if _, err := ParseRange("192.168.30.20-192.168.30.2"); err != nil {
		t.Error("reversed range must parse:", err)
	}
	for _, bad := range []string{"", "1.2.3.4", "1.2.3.4-", "a-b", "::1-::2", "1.2.3.4-5.6.7.8-9.9.9.9"} {
		if _, err := ParseRange(bad); err == nil || err.Error() != "range must be <first>-<last> (IPv4)" {
			t.Errorf("%q: %v", bad, err)
		}
	}
	b, _ := json.Marshal(Ranges{Static: &r})
	if string(b) != `{"static_range":"192.168.30.2-192.168.30.19"}` {
		t.Error(string(b))
	}
	var back Ranges
	if err := json.Unmarshal(b, &back); err != nil || *back.Static != r || back.Reservation != nil {
		t.Error(back, err)
	}
}

func TestDecodeEncode(t *testing.T) {
	m := &model.Model{}
	d, err := Decode(m)
	if err != nil || len(d.Subnets) != 0 {
		t.Fatal(d, err)
	}
	if err := Encode(m, Doc{}); err != nil || m.Profiles != nil {
		t.Fatal("empty doc on nil map", m.Profiles, err)
	}
	r, _ := ParseRange("10.0.0.2-10.0.0.9")
	d = Doc{Subnets: map[string]Ranges{"10.0.0.0_24": {Static: &r}}}
	if err := Encode(m, d); err != nil {
		t.Fatal(err)
	}
	got, err := Decode(m)
	if err != nil || *got.Subnets["10.0.0.0_24"].Static != r {
		t.Fatal(got, err)
	}
	if err := Encode(m, Doc{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Profiles[Name]; ok {
		t.Error("empty doc must delete the entry")
	}
	m.Profiles = map[string]json.RawMessage{Name: json.RawMessage(`{bad`)}
	if _, err := Decode(m); err == nil {
		t.Error("bad JSON must fail")
	}
}

func TestRangeMessages(t *testing.T) {
	for doc, want := range map[string]string{
		`{"subnets":{"192.168.30.0_24":{"reservation_range":"192.168.30.150-192.168.30.20"}}}`: "range is reversed (first after last)",
		`{"subnets":{"192.168.30.0_24":{"reservation_range":"192.168.30.20-192.168.31.1"}}}`:   "range is not strictly inside its subnet",
	} {
		var got []string
		for _, f := range run(t, "", doc) {
			if f.Check == "ns10-range" {
				got = append(got, f.Msg)
			}
		}
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s: %q, want %q", doc, got, want)
		}
	}
}

// A host with no fixed address is valid dhcpd.conf: Check judges what it
// can and never fails the model (#15).
func TestCheckUnplacedHost(t *testing.T) {
	for name, h := range map[string]string{
		"mac only": "host examplehost { hardware ethernet 02:00:00:00:00:01; }\n",
		"cid only": "host examplehost { option dhcp-client-identifier \"\\000examplehost\"; }\n",
	} {
		t.Run(name, func(t *testing.T) {
			for _, f := range run(t, h, docOK) {
				if strings.Contains(f.Path, "examplehost") {
					t.Fatalf("finding for the unplaced host: %+v", f)
				}
			}
		})
	}
}

func TestDecodeUpgradesKeys(t *testing.T) {
	m, _, err := model.FromFileNoSemantic(base + "subnet 10.9.0.0 netmask 255.255.255.0 { }\nsubnet 10.9.0.0 netmask 255.255.255.0 { }\n")
	if err != nil {
		t.Fatal(err)
	}
	subs, _, _, _ := semantic.Places(m)
	id30, id10 := subs[0].Subnet.ID, subs[1].Subnet.ID
	r1, r2 := `"static_range":"192.168.30.2-192.168.30.19"`, `"static_range":"192.168.30.3-192.168.30.19"`
	for _, c := range []struct {
		name, doc string
		want      map[string]string // key -> static range
	}{
		{"old key moves to the id", `{"subnets":{"192.168.30.0_24":{` + r1 + `}}}`, map[string]string{id30: "192.168.30.2-192.168.30.19"}},
		{"ambiguous key kept", `{"subnets":{"10.9.0.0_24":{` + r1 + `}}}`, map[string]string{"10.9.0.0_24": "192.168.30.2-192.168.30.19"}},
		{"unknown key kept", `{"subnets":{"172.16.0.0_16":{` + r1 + `}}}`, map[string]string{"172.16.0.0_16": "192.168.30.2-192.168.30.19"}},
		{"id entry wins", `{"subnets":{"192.168.30.0_24":{` + r1 + `},"` + id30 + `":{` + r2 + `}}}`, map[string]string{id30: "192.168.30.3-192.168.30.19"}},
		{"id kept", `{"subnets":{"` + id10 + `":{` + r1 + `}}}`, map[string]string{id10: "192.168.30.2-192.168.30.19"}},
	} {
		m.Profiles = map[string]json.RawMessage{Name: json.RawMessage(c.doc)}
		d, err := Decode(m)
		if err != nil {
			t.Fatal(c.name, err)
		}
		got := map[string]string{}
		for k, rs := range d.Subnets {
			got[k] = rs.Static.String()
		}
		if !maps.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// TestDecodeKeyConflict: an old-key entry equal to the id entry is dropped;
// a different one is kept in Conflicts, reported, and survives Encode (#31).
func TestDecodeKeyConflict(t *testing.T) {
	m, _, err := model.FromFileNoSemantic(base)
	if err != nil {
		t.Fatal(err)
	}
	subs, _, _, _ := semantic.Places(m)
	id30 := subs[0].Subnet.ID
	r1, r2 := `"static_range":"192.168.30.2-192.168.30.19"`, `"static_range":"192.168.30.3-192.168.30.19"`
	// Equal: dropped, no finding.
	m.Profiles = map[string]json.RawMessage{Name: json.RawMessage(`{"subnets":{"192.168.30.0_24":{` + r1 + `},"` + id30 + `":{` + r1 + `}}}`)}
	d, err := Decode(m)
	if err != nil || len(d.Conflicts) != 0 || len(d.Subnets) != 1 {
		t.Fatalf("equal: %+v %v", d, err)
	}
	fs, _ := Check(m)
	for _, f := range fs {
		if f.Check == CheckConflict {
			t.Errorf("equal ranges: finding %+v", f)
		}
	}
	// Different: id wins, old entry kept, finding names label and key.
	m.Profiles = map[string]json.RawMessage{Name: json.RawMessage(`{"subnets":{"192.168.30.0_24":{` + r1 + `},"` + id30 + `":{` + r2 + `}}}`)}
	d, err = Decode(m)
	if err != nil || d.Subnets[id30].Static.String() != "192.168.30.3-192.168.30.19" || len(d.Conflicts) != 1 {
		t.Fatalf("different: %+v %v", d, err)
	}
	var got []model.SemanticFinding
	fs, _ = Check(m)
	for _, f := range fs {
		if f.Check == CheckConflict {
			got = append(got, f)
		}
	}
	want := "profile data holds ranges for subnet 192.168.30.0_24 under both its id and its old key 192.168.30.0_24; the ranges under the old key are ignored. Write this subnet's ranges again to drop them."
	if len(got) != 1 || got[0].Msg != want || got[0].Path != subs[0].Path || got[0].Severity != model.SeverityWarning {
		t.Errorf("findings %+v", got)
	}
	// Round trip keeps the old key under subnets.
	if err := Encode(m, d); err != nil {
		t.Fatal(err)
	}
	var raw struct{ Subnets map[string]Ranges }
	if err := json.Unmarshal(m.Profiles[Name], &raw); err != nil || len(raw.Subnets) != 2 || raw.Subnets["192.168.30.0_24"].Static.String() != "192.168.30.2-192.168.30.19" {
		t.Errorf("stored %s", m.Profiles[Name])
	}
	d2, _ := Decode(m)
	if len(d2.Conflicts) != 1 {
		t.Errorf("round trip: %+v", d2)
	}
}

func TestNS10DNSLifecycle(t *testing.T) {
	const poolHN = `ddns-hostname = concat("dyn-", binary-to-ascii(10, 8, "-", leased-address));`
	mk := func(global, subnetExtra, poolExtra, hosts string) string {
		return "ddns-updates on; ddns-update-style standard; update-static-leases on;\n" + global + "\n" +
			"subnet 192.168.30.0 netmask 255.255.255.0 { " + subnetExtra + "\n  pool { " + poolExtra + " range 192.168.30.151 192.168.30.253; } }\n" + hosts
	}
	deny := "deny client-updates;"
	// mkSN puts a shared network with one pool and one subnet between open
	// and shut (the braces of enclosing groups).
	mkSN := func(global, poolExtra, subnetBody, open, shut string) string {
		return "ddns-updates on; ddns-update-style standard; update-static-leases on;\n" + global + "\n" + open +
			"shared-network sn { pool { " + poolExtra + " range 192.168.40.151 192.168.40.253; }\n" +
			"  subnet 192.168.40.0 netmask 255.255.255.0 { " + subnetBody + " } }\n" + shut
	}
	const (
		name     = `ddns-hostname "x";`
		computed = `ddns-updates = concat("o", "n");`
		sibling  = "shared-network sn { pool { range 192.168.40.151 192.168.40.253; }\n" +
			"  subnet 192.168.40.0 netmask 255.255.255.0 { }\n" +
			"  subnet 192.168.41.0 netmask 255.255.255.0 { ddns-hostname \"x\"; } }\n"
		snPool  = "ns10-dyn-name-missing:Global/SharedNetwork(sn)#0 pool#0"
		subPool = "ns10-dyn-name-missing:Global/Subnet(192.168.30.0 255.255.255.0)#0 pool#0"
		noName  = "ns10-ddns-hostname-missing:Host(h)"
	)
	nameless := func(extra string) string { return mk(deny, poolHN, "", host("h", 1, "192.168.30.30", extra)) }
	// rangeless is a shared-network pool that no subnet can be found for.
	rangeless := func(snBody string) string {
		return "ddns-updates on; ddns-update-style standard;\n" + deny + "\n" +
			"shared-network sn { " + snBody + " pool { allow unknown-clients; }\n" +
			"  subnet 192.168.40.0 netmask 255.255.255.0 { } }\n"
	}
	hostNoFix := "host n { hardware ethernet 02:00:00:00:00:09; }\n"
	cases := []struct {
		name, conf string
		want       []string
	}{
		{"host with hostname", mk(deny, poolHN, "", host("h", 1, "192.168.30.30", `ddns-hostname "h";`)), nil},
		{"host without", mk(deny, poolHN, "", host("h", 1, "192.168.30.30", "")), []string{"ns10-ddns-hostname-missing:Host(h)"}},
		{"host expression", mk(deny, poolHN, "", host("h", 1, "192.168.30.30", `ddns-hostname = concat("a", "b");`)), nil},
		{"host no fixed", mk(deny, poolHN, "", hostNoFix), nil},
		{"allow client-updates", mk("allow client-updates;", poolHN, "", ""), []string{"ns10-client-updates:global"}},
		{"no client-updates", mk("", poolHN, "", ""), []string{"ns10-client-updates:global"}},
		{"deny", mk(deny, poolHN, "", ""), nil},
		{"ignore", mk("ignore client-updates;", poolHN, "", ""), nil},
		{"style none", strings.Replace(mk("", "", "", host("h", 1, "192.168.30.30", "")), "standard", "none", 1), nil},
		{"pool without", mk(deny, "", "", ""), []string{"ns10-dyn-name-missing:Global/Subnet(192.168.30.0 255.255.255.0)#0 pool#0"}},
		{"pool with", mk(deny, "", poolHN, ""), nil},
		{"subnet with", mk(deny, poolHN, "", ""), nil},
		{"shared-network pool without", mkSN(deny, "", "", "", ""), []string{snPool}},
		{"shared-network pool with", mkSN(deny, poolHN, "", "", ""), nil},
		{"shared-network name in the pool's subnet", mkSN(deny, "", name, "", ""), nil},
		{"shared-network name in global", mkSN(deny+name, "", "", "", ""), nil},
		{"shared-network name in the enclosing group", mkSN(deny, "", "", "group { "+name, "}"), nil},
		{"shared-network name only in a sibling subnet", mk(deny, poolHN, "", "") + sibling, []string{snPool}},
		{"shared-network id in a named group", mkSN(deny, "", "", "group g { ", "}"),
			[]string{"ns10-dyn-name-missing:Global/Group(g)#0/SharedNetwork(sn)#0 pool#0"}},
		{"shared-network id in an unnamed group", mkSN(deny, "", "", "group { ", "}"), []string{snPool}},
		{"shared-network ddns-updates off", mkSN(deny, "ddns-updates off;", "", "", ""), nil},
		{"rangeless pool without", rangeless(""), []string{snPool}},
		{"rangeless pool with", rangeless(name), nil},
		{"pool ddns-updates off", mk(deny, "", "ddns-updates off;", ""), nil},
		{"pool ddns-updates computed", mk(deny, "", computed, ""), []string{subPool}},
		{"host ddns-updates off", nameless("ddns-updates off;"), nil},
		{"host ddns-updates computed", nameless(computed), []string{noName}},
		{"host update-static-leases off", nameless("update-static-leases off;"), nil},
		{"host update-static-leases unset", strings.Replace(nameless(""), "update-static-leases on;", "", 1), nil},
		{"host update-static-leases computed", nameless(`update-static-leases = concat("o", "n");`), []string{noName}},
		{"host ddns-updates off in a class only", mk(deny+` class "c" { match if true; ddns-updates off; }`, poolHN, "", host("h", 1, "192.168.30.30", "")), []string{noName}},
		{"host update-static-leases off in an if only", mk(deny+" if exists user-class { update-static-leases off; }", poolHN, "", host("h", 1, "192.168.30.30", "")), []string{noName}},
		{"pool ddns-updates off in an if only", mk(deny, "if exists user-class { ddns-updates off; }", "", ""), []string{subPool}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, _, err := model.FromFileNoSemantic(c.conf)
			if err != nil {
				t.Fatal(err)
			}
			fs, err := Check(m)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, f := range fs {
				switch f.Check {
				case CheckDDNSHostnameMissing, CheckClientUpdates, CheckDynNameMissing:
					got = append(got, f.ID)
					if f.Severity != model.SeverityWarning || f.Source != srcDNSLifecycle {
						t.Errorf("%s: severity %v source %q", f.ID, f.Severity, f.Source)
					}
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestNS10DNSLifecycleAnon(t *testing.T) {
	b, err := os.ReadFile("../../../testdata/conf/ns10-anon.conf")
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := model.FromFileNoSemantic(string(b))
	if err != nil {
		t.Fatal(err)
	}
	fs, err := Check(m)
	if err != nil {
		t.Fatal(err)
	}
	n := map[model.CheckID]int{}
	for _, f := range fs {
		n[f.Check]++
	}
	t.Logf("counts: %v", n)
	for id, want := range map[model.CheckID]int{CheckDDNSHostnameMissing: 0, CheckClientUpdates: 1, CheckDynNameMissing: 2} {
		if n[id] != want {
			t.Errorf("%s: %d, want %d", id, n[id], want)
		}
	}
}

func TestC3NamesOverlap(t *testing.T) {
	msgs := func(doc string) map[string]string {
		out := map[string]string{}
		for _, f := range run(t, "", doc) {
			if f.Check == "ns10-C3" {
				out[f.ID] = f.Msg
			}
		}
		return out
	}
	got := msgs(`{"subnets":{"192.168.30.0_24":{"static_range":"192.168.30.2-192.168.30.19","reservation_range":"192.168.30.20-192.168.30.160"}}}`)
	want := "pool or subnet range 192.168.30.151\u2013192.168.30.253 overlaps the reservation range 192.168.30.20\u2013192.168.30.160 of subnet 192.168.30.0_24 at 192.168.30.151\u2013192.168.30.160"
	if got["ns10-C3:"+rng0+" reservation"] != want {
		t.Errorf("pool form: %q\nwant %q", got, want)
	}
	got = msgs(`{"subnets":{"192.168.30.0_24":{"static_range":"192.168.30.2-192.168.30.19","reservation_range":"192.168.30.0-192.168.30.10"}}}`)
	want = "static range 192.168.30.2\u2013192.168.30.19 and reservation range 192.168.30.0\u2013192.168.30.10 of subnet 192.168.30.0_24 overlap at 192.168.30.2\u2013192.168.30.10"
	if got["ns10-C3:192.168.30.0_24 static-reservation"] != want {
		t.Errorf("static form: %q\nwant %q", got, want)
	}
}
