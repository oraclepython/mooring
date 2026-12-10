package render_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/dhcpdtest"
	"github.com/oraclepython/mooring/internal/conf/equiv"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// probeExpr is the data expression of the spec §1 probe.
const probeExpr = `concat("h-", binary-to-ascii(16, 8, "-", substring(hardware, 1, 6)))`

// TestParamExprRoundTrip: a parameter set by "= expression" imports,
// renders, re-imports with no semantic difference and passes SelfCheck in
// every scope where it is allowed.
func TestParamExprRoundTrip(t *testing.T) {
	stmt := "ddns-hostname = " + probeExpr + ";"
	for _, tc := range []struct{ scope, src string }{
		{"global", stmt + "\n"},
		{"subnet", "subnet 10.0.0.0 netmask 255.255.255.0 {\n  " + stmt + "\n}\n"},
		{"host", "host h1 {\n  hardware ethernet 00:11:22:33:44:55;\n  " + stmt + "\n}\n"},
		{"class", "class \"c\" {\n  match if option host-name = \"a\";\n  " + stmt + "\n}\n"},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			m, _, err := model.FromFile(tc.src)
			if err != nil {
				t.Fatalf("import: %v", err)
			}
			out, err := render.SelfCheck(m)
			if err != nil {
				t.Fatalf("SelfCheck: %v", err)
			}
			if !bytes.Contains(out, []byte(stmt)) {
				t.Errorf("render lacks %q:\n%s", stmt, out)
			}
			again, _, err := model.FromFile(string(out))
			if err != nil {
				t.Fatalf("re-import: %v", err)
			}
			if d, err := equiv.Diff(m, again); err != nil || len(d) != 0 {
				t.Errorf("diff after round trip: %v %v", d, err)
			}
		})
	}
}

// TestRenderUnchangedFromMain: ns10 and features.conf render to the bytes
// main rendered before parameter expressions existed.
func TestRenderUnchangedFromMain(t *testing.T) {
	for _, name := range []string{"ns10-anon", "features"} {
		// Import mints random ids for keys and zones, so render the model
		// main wrote (its ids are fixed) rather than a fresh import.
		js, err := os.ReadFile("../../../testdata/conf/" + name + ".model.golden.json")
		if err != nil {
			t.Fatal(err)
		}
		m := new(model.Model)
		if err := json.Unmarshal(js, m); err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile("../../../testdata/conf/" + name + ".render.golden")
		if err != nil {
			t.Fatal(err)
		}
		if got := mustRender(t, m); !bytes.Equal(got, want) {
			t.Errorf("%s: render differs from main", name)
		}
	}
}

// TestDynHostnameExprRoundTrip: the dynamic pool ns10 needs (ddns-hostname
// from the leased address) imports, renders byte-for-byte, and, when the
// real dhcpd is enabled, passes dhcpd -t.
func TestDynHostnameExprRoundTrip(t *testing.T) {
	const src = `subnet 10.0.0.0 netmask 255.255.255.0
{
	pool
	{
		range 10.0.0.100 10.0.0.150;
		ddns-hostname = concat("dyn-", binary-to-ascii(10, 8, "-", leased-address));
	}
}
`
	m, _, err := model.FromFile(src)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	out, err := render.SelfCheck(m)
	if err != nil {
		t.Fatalf("SelfCheck: %v", err)
	}
	// SelfCheck stamps fresh "# mooring-id:" marker lines; compare without.
	var plain []string
	for _, l := range strings.SplitAfter(string(out), "\n") {
		if !strings.Contains(l, "# mooring-id:") {
			plain = append(plain, l)
		}
	}
	if got := strings.Join(plain, ""); got != src {
		t.Errorf("render differs:\n%s", out)
	}
	var found bool
	for _, it := range m.Global.Body {
		sn, ok := it.(*model.Subnet)
		if !ok {
			continue
		}
		for _, b := range sn.Body {
			pl, ok := b.(*model.Pool)
			if !ok {
				continue
			}
			for _, pi := range pl.Body {
				if p, ok := pi.(*model.Param); ok && p.Name == "ddns-hostname" {
					found = true
					if p.Expr == nil || p.Args != nil {
						t.Errorf("param: Expr %v, Args %v", p.Expr, p.Args)
					}
				}
			}
		}
	}
	if !found {
		t.Fatal("pool has no ddns-hostname param")
	}
	if !dhcpdtest.Enabled() {
		return
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dyn.conf"), out, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := dhcpdtest.Verify(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !got["dyn.conf"] {
		t.Error("dyn.conf rejected by dhcpd -t")
	}
}
