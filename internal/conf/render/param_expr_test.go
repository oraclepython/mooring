package render_test

import (
	"bytes"
	"os"
	"testing"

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
		m, _ := importFixture(t, name+".conf")
		want, err := os.ReadFile("../../../testdata/conf/" + name + ".render.golden")
		if err != nil {
			t.Fatal(err)
		}
		if got := mustRender(t, m); !bytes.Equal(got, want) {
			t.Errorf("%s: render differs from main", name)
		}
	}
}
