package ns10

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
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
			host("p", 41, "192.168.30.41", "") + "host pads { fixed-address 192.168.30.44; " + ads + " }\n", docOK,
			[]string{"ns10-pair:Host(p)|Host(pads) ip"}},
		{"pair base-dns",
			host("p", 41, "192.168.30.41", "option domain-name-servers 192.168.10.6;") + "host pads { fixed-address 192.168.30.42; " + ads + " }\n", docOK,
			[]string{"ns10-pair:Host(p)|Host(pads) base-dns"}},
		{"pair ads-dns",
			host("p", 41, "192.168.30.41", "") + `host pads { fixed-address 192.168.30.42; option dhcp-client-identifier "\000pads"; }` + "\n", docOK,
			[]string{"ns10-pair:Host(p)|Host(pads) ads-dns"}},
		{"pair cid",
			host("p", 41, "192.168.30.41", "") + "host pads { fixed-address 192.168.30.42; option domain-name-servers 192.168.10.10; }\n", docOK,
			[]string{"ns10-pair:Host(p)|Host(pads) cid"}},
		{"pair mac",
			"host p { option dhcp-client-identifier \"\\000p\"; fixed-address 192.168.30.41; }\nhost pads { fixed-address 192.168.30.42; " + ads + " }\n", docOK,
			[]string{"ns10-pair:Host(p)|Host(pads) mac"}},
		{"twin alone", host("zads", 2, "192.168.30.50", ""), docOK, []string{"ns10-twin-alone:Host(zads)"}},
		{"dns vlan", host("q", 3, "192.168.30.60", "option domain-name-servers 192.168.10.10;"), docOK, []string{"ns10-dns:Host(q) vlan"}},
		{"dns nonstandard", host("r", 4, "192.168.30.61", "option domain-name-servers 8.8.8.8;"), docOK,
			[]string{"ns10-dns:Host(r) nonstandard", "ns10-dns:Host(r) vlan"}},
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
				switch f.Check {
				case "ns10-pair", "ns10-twin-alone", "ns10-dns":
					wantSev = model.SeverityWarning
				}
				if f.Severity != wantSev {
					t.Errorf("%s severity %v", f.ID, f.Severity)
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
