package equiv_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/equiv"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

func load(t *testing.T, src string) *model.Model {
	t.Helper()
	m, _, err := model.FromFileNoSemantic(src) // equiv compares structural models, incl. ones dhcpd refuses
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	return m
}

// TestDiffEmptyAfterRoundTrip: importing a fixture's render gives a model
// with no semantic difference from the fixture's.
func TestDiffEmptyAfterRoundTrip(t *testing.T) {
	for _, name := range []string{"ns10-anon.conf", "features.conf", "crlf.conf"} {
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "conf", name))
			if err != nil {
				t.Fatal(err)
			}
			m := load(t, string(b))
			out, err := render.Render(m)
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			if d := diff(t, m, load(t, string(out))); len(d) != 0 {
				t.Errorf("diff after round trip: %v", d)
			}
			if d := diff(t, m, m); len(d) != 0 {
				t.Errorf("diff with itself: %v", d)
			}
		})
	}
}

const base = `option domain-name "example.org"; # note
class "a" { match if option host-name = "a"; }
class "b" { match if option host-name = "b"; }
subnet 10.0.0.0 netmask 255.255.255.0 {
	pool { range 10.0.0.10 10.0.0.20; }
	pool { range 10.0.0.30 10.0.0.40; }
}
host h1 { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; }
host h2 { hardware ethernet 00:11:22:33:44:66; fixed-address 10.0.0.6; }
`

const peer = `failover peer "p" { primary; address 10.0.0.1; port 647; peer address 10.0.0.2; peer port 647; max-response-delay 60; max-unacked-updates 10; mclt 3600; split 128; load balance max seconds 3; }
`

func swap(s, a, b string) string {
	return strings.NewReplacer(a, b, b, a).Replace(s)
}

// TestDiffDetects: each edit gives exactly the changes listed (kind and a
// path fragment); reorders count only where dhcpd's behaviour depends on
// the order.
func TestDiffDetects(t *testing.T) {
	h1 := "host h1 { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; }"
	h2 := "host h2 { hardware ethernet 00:11:22:33:44:66; fixed-address 10.0.0.6; }"
	ca := `class "a" { match if option host-name = "a"; }`
	cb := `class "b" { match if option host-name = "b"; }`
	p1 := "pool { range 10.0.0.10 10.0.0.20; }"
	p2 := "pool { range 10.0.0.30 10.0.0.40; }"
	type want struct {
		kind equiv.ChangeKind
		path string
	}
	for _, tc := range []struct {
		name string
		src  string
		want []want
	}{
		{"changed MAC", strings.Replace(base, "44:55", "44:57", 1), []want{{equiv.Changed, "Host(h1)#0/Hardware#0"}}},
		{"host reorder", swap(base, h1, h2), nil},
		{"class reorder", swap(base, ca, cb), []want{{equiv.Moved, "Class("}}},
		{"changed comment", strings.Replace(base, "# note", "# notes", 1), []want{{equiv.Changed, "Option(domain-name)#0"}}},
		{"added option", strings.Replace(base, "fixed-address 10.0.0.6;", "fixed-address 10.0.0.6; option host-name \"h2\";", 1), []want{{equiv.Added, "Host(h2)#0/Option(host-name)#0"}}},
		{"pool reorder", swap(base, p1, p2), []want{{equiv.Moved, "/Pool("}}},
		{"key after its zone", "zone example.org. { primary 10.0.0.1; key k; }\nkey k { algorithm hmac-md5; secret c2VjcmV0; }\n", []want{{equiv.Moved, "Zone(example.org.)"}}},
		{"peer after its pool", "subnet 10.0.0.0 netmask 255.255.255.0 { pool { failover peer \"p\"; range 10.0.0.10 10.0.0.20; } }\n" + peer, []want{{equiv.Moved, "Subnet("}}},
		{"same MAC reorder", swap(strings.Replace(base, "44:66", "44:55", 1), h1, strings.Replace(h2, "44:66", "44:55", 1)), []want{{equiv.Moved, "Host(h"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := base
			switch tc.name {
			case "same MAC reorder":
				a = strings.Replace(base, "44:66", "44:55", 1)
			case "key after its zone":
				a = "key k { algorithm hmac-md5; secret c2VjcmV0; }\nzone example.org. { primary 10.0.0.1; key k; }\n"
			case "peer after its pool":
				a = peer + "subnet 10.0.0.0 netmask 255.255.255.0 { pool { failover peer \"p\"; range 10.0.0.10 10.0.0.20; } }\n"
			}
			d := diff(t, load(t, a), load(t, tc.src))
			if len(d) != len(tc.want) {
				t.Fatalf("got %d changes %v, want %v", len(d), d, tc.want)
			}
			for i, w := range tc.want {
				if d[i].Kind != w.kind || !strings.Contains(d[i].Path, w.path) {
					t.Errorf("change %d = %v, want %v at %q", i, d[i], w.kind, w.path)
				}
			}
		})
	}
}

// TestDiffMasksSecret: a changed TSIG secret is reported, masked on both
// sides, and the secret appears nowhere in the changes.
func TestDiffMasksSecret(t *testing.T) {
	src := "key k { algorithm hmac-md5; secret c2VjcmV0MQ==; }\n"
	d := diff(t, load(t, src), load(t, strings.Replace(src, "MQ==", "Mg==", 1)))
	if len(d) != 1 || d[0].Kind != equiv.Changed {
		t.Fatalf("got %v, want one Changed", d)
	}
	if !strings.Contains(d[0].Old, model.Redacted) || !strings.Contains(d[0].New, model.Redacted) {
		t.Errorf("not masked: %+v", d[0])
	}
	if all := fmt.Sprintf("%+v %#v", d, d); strings.Contains(all, "c2Vj") {
		t.Error("secret in the changes")
	}
}

// TestAtoiSitesDecimal: dhcpd reads port and lease limit with atoi, so
// leading zeros are decimal, not octal; the value survives a round trip.
func TestAtoiSitesDecimal(t *testing.T) {
	src := `failover peer "p" { primary; address 10.0.0.1; port 0647; peer address 10.0.0.2; peer port 647; mclt 3600; split 128; }
class "c" { lease limit 010; }
`
	m := load(t, src)
	out, err := render.Render(m)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	for _, want := range []string{"port 647;", "lease limit 10;"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("render lacks %q:\n%s", want, out)
		}
	}
	if d := diff(t, m, load(t, string(out))); len(d) != 0 {
		t.Errorf("diff after round trip: %v", d)
	}
	if d := diff(t, m, load(t, strings.Replace(src, "port 0647", "port 423", 1))); len(d) == 0 {
		t.Error("port 0647 and port 423 compare equal")
	}
}

func diff(t *testing.T, a, b *model.Model) []equiv.Change {
	t.Helper()
	d, err := equiv.Diff(a, b)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	return d
}

// TestDomainListKeepsCase: a domain list renders as stored and a case-only
// edit is a change.
func TestDomainListKeepsCase(t *testing.T) {
	src := "option domain-search \"Example.COM\", \"b.example.org\";\n"
	m := load(t, src)
	out, err := render.Render(m)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if string(out) != src {
		t.Errorf("render = %q, want %q", out, src)
	}
	if d := diff(t, m, load(t, strings.Replace(src, "Example.COM", "example.com", 1))); len(d) != 1 {
		t.Errorf("case-only edit: %v", d)
	}
}

// TestDiffParamExpr: a parameter switching between arguments and an
// expression, or to a different expression, is a change; the same
// expression is not.
func TestDiffParamExpr(t *testing.T) {
	args := load(t, `ddns-hostname "h";`+"\n")
	e1 := load(t, `ddns-hostname = concat("h", "");`+"\n")
	e1b := load(t, `ddns-hostname = concat ( "h" , "" ) ;`+"\n")
	e2 := load(t, `ddns-hostname = concat("g", "");`+"\n")
	for _, tc := range []struct {
		name   string
		a, b   *model.Model
		change bool
	}{
		{"args to expr", args, e1, true},
		{"expr to args", e1, args, true},
		{"other expr", e1, e2, true},
		{"same expr", e1, e1b, false},
	} {
		d, err := equiv.Diff(tc.a, tc.b)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := len(d) > 0; got != tc.change {
			t.Errorf("%s: changes %v", tc.name, d)
			continue
		}
		if tc.change && (d[0].Kind != equiv.Changed || !strings.Contains(d[0].Path, "Param(ddns-hostname)")) {
			t.Errorf("%s: %+v", tc.name, d[0])
		}
	}
}
