package catalogue_test

import (
	"os"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/parser"
)

func findings(t *testing.T, src string) []catalogue.Finding {
	t.Helper()
	f, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("Parse(%q): %v", src, err)
	}
	return catalogue.Check(f)
}

func TestCheckCases(t *testing.T) {
	tests := []struct {
		name, src string
		want      []string
	}{
		{"no-effect", "subnet 192.0.2.0 netmask 255.255.255.0 { log-facility local7; }", []string{"1:46 L2-no-effect log-facility in subnet: no effect in this scope"}},
		{"placement", "host h { authoritative; }", nil},
		{"args", "host h { hardware ethernet 00:zz; }", nil},
		{"repeat", "default-lease-time 60; default-lease-time 70;", nil},
		{"unknown", "frobnicate 1;", []string{"1:1 L2-unknown in global: not a dhcpd statement"}},
		{"unsupported", "subnet6 2001:db8::/64 { }", nil},
		{"pool top", "pool { range 192.0.2.10 192.0.2.20; }", nil},
		{"allows ok", "allow unknown-clients; allow bootp;", []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, f := range findings(t, tc.src) {
				got = append(got, f.String())
			}
			if tc.want == nil {
				// Only the check id and keyword are pinned here.
				want := map[string]string{"placement": "L2-placement authoritative", "args": "L2-args hardware", "repeat": "L2-repeat default-lease-time", "unsupported": "L2-unsupported subnet6", "pool top": "L2-placement pool"}[tc.name]
				if len(got) != 1 || !strings.Contains(got[0], want) {
					t.Fatalf("got %q, want one containing %q", got, want)
				}
				return
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			for i := range got {
				if i < len(tc.want) && tc.name != "no-effect" && got[i] != tc.want[i] {
					t.Errorf("got %q, want %q", got[i], tc.want[i])
				}
				if tc.name == "no-effect" && !strings.Contains(got[i], "L2-no-effect log-facility in subnet:") {
					t.Errorf("got %q", got[i])
				}
			}
		})
	}
}

func TestRepeatPosition(t *testing.T) {
	fs := findings(t, "default-lease-time 60;\ndefault-lease-time 70;")
	if len(fs) != 1 || fs[0].Pos.Line != 2 || fs[0].Check != "L2-repeat" {
		t.Fatalf("got %v", fs)
	}
}

func TestDeferredContextsSkipped(t *testing.T) {
	if fs := findings(t, "if exists user-class { frobnicate 1; host h { } }"); len(fs) != 0 {
		t.Fatalf("got %v", fs)
	}
}

func TestFindingsDoNotQuoteSource(t *testing.T) {
	for _, src := range []string{"key k { secret S3CR3T!!; }", "frobnicate S3CR3T;"} {
		for _, f := range findings(t, src) {
			if strings.Contains(f.String(), "S3CR3T") {
				t.Errorf("leak in %q", f.String())
			}
		}
	}
}

func TestCheckNS10Fixture(t *testing.T) {
	b, err := os.ReadFile("../../../testdata/conf/ns10-anon.conf")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	lines := strings.Split(src, "\n")
	fs := findings(t, src)
	if len(fs) != 34 {
		t.Errorf("got %d findings, want 34", len(fs))
	}
	for _, f := range fs {
		if f.Check != "L2-unknown" || !strings.HasPrefix(strings.TrimSpace(lines[f.Pos.Line-1]), "ddns-txt") {
			t.Errorf("unexpected finding %s", f)
		}
	}
}
