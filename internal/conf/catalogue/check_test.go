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

func TestCheckUnsupported(t *testing.T) {
	fs := findings(t, "subnet6 2001:db8::/64 { }")
	if len(fs) != 1 || fs[0].Check != catalogue.CheckUnsupported || fs[0].Keyword != "subnet6" {
		t.Fatalf("got %v", fs)
	}
}

// checkCases are the leg-2 file-walk cases; TestCheckStatementMatchesFileWalk
// reuses them.
var checkCases = []struct {
	name, src string
	want      []string
}{
	{"no-effect", "subnet 192.0.2.0 netmask 255.255.255.0 { log-facility local7; }", []string{"1:42 L2-no-effect log-facility in subnet: no effect in this scope"}},
	{"placement", "host h { authoritative; }", []string{"1:10 L2-placement authoritative in host: allowed in: global, shared-network, subnet, group"}},
	{"args", "host h { hardware ethernet 00:zz; }", []string{"1:10 L2-args hardware in host: arguments do not match the expected form"}},
	{"repeat", "default-lease-time 60; default-lease-time 70;", []string{"1:24 L2-repeat default-lease-time in global: may appear only once per scope"}},
	{"unknown", "frobnicate 1;", []string{"1:1 L2-unknown in global: not a dhcpd statement"}},
	{"pool top", "pool { range 192.0.2.10 192.0.2.20; }", []string{"1:1 L2-placement pool in global: allowed in: shared-network, subnet"}},
	{"allows ok", "allow unknown-clients; allow bootp;", nil},
	{"hardware twice", "host h { hardware ethernet 00:11:22:33:44:55; hardware ethernet 00:11:22:33:44:66; }", []string{"1:47 L2-repeat hardware in host: may appear only once per scope"}},
	{"fixed-address twice", "host h { fixed-address 192.0.2.1; fixed-address 192.0.2.2; }", []string{"1:35 L2-repeat fixed-address in host: may appear only once per scope"}},
	{"sibling hosts", "host a { hardware ethernet 00:11:22:33:44:55; } host b { hardware ethernet 00:11:22:33:44:66; }", nil},
	{"lease time nested", "default-lease-time 60; subnet 192.0.2.0 netmask 255.255.255.0 { default-lease-time 70; }", nil},
	{"range twice", "subnet 192.0.2.0 netmask 255.255.255.0 { range 192.0.2.10 192.0.2.20; range 192.0.2.30 192.0.2.40; }", nil},
}

func TestCheckCases(t *testing.T) {
	for _, tc := range checkCases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, f := range findings(t, tc.src) {
				got = append(got, f.String())
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRepeatPosition(t *testing.T) {
	fs := findings(t, "default-lease-time 60;\ndefault-lease-time 70;")
	if len(fs) != 1 || fs[0].Pos.Line != 2 || fs[0].Check != catalogue.CheckRepeat {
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
		if f.Check != catalogue.CheckUnknown || !strings.HasPrefix(strings.TrimSpace(lines[f.Pos.Line-1]), "ddns-txt") {
			t.Errorf("unexpected finding %s", f)
		}
	}
}

func TestCheckFeaturesFixture(t *testing.T) {
	b, err := os.ReadFile("../../../testdata/conf/features.conf")
	if err != nil {
		t.Fatal(err)
	}
	if fs := findings(t, string(b)); len(fs) != 0 {
		for _, f := range fs {
			t.Error(f.String())
		}
	}
}

var deferredPlacementCases = []string{
	"key k { algorithm hmac-sha256; secret AAAA; option routers 192.0.2.1; }\n",
	"failover peer \"fp\" { primary; address 192.0.2.1; port 519; peer address 192.0.2.2; peer port 520; max-response-delay 30; max-unacked-updates 10; load balance max seconds 3; mclt 3600; split 128; set x = 1; }\n",
	"zone example.com. { primary 192.0.2.53; on commit { } }\n",
	"default;\n",
	"case \"a\";\n",
}

func TestDeferredPlacement(t *testing.T) {
	for _, src := range deferredPlacementCases {
		fs := findings(t, src)
		if len(fs) != 1 || fs[0].Check != catalogue.CheckPlacement {
			t.Errorf("%q: got %v", src, fs)
		}
	}
}

func TestKeywordCaseInsensitive(t *testing.T) {
	if fs := findings(t, "Default-Lease-Time 60;"); len(fs) != 0 {
		t.Errorf("got %v", fs)
	}
	fs := findings(t, "SUBNET 192.0.2.0 netmask 255.255.255.0 { host h { authoritative; } }")
	if len(fs) != 1 || fs[0].Check != catalogue.CheckPlacement || fs[0].Keyword != "authoritative" || fs[0].Allowed == 0 {
		t.Errorf("got %v", fs)
	}
}

func TestFailoverPeerStateBlock(t *testing.T) {
	fs := findings(t, "failover peer \"x\" state { my state active at 1 2023/01/01 00:00:00; }")
	if len(fs) != 1 || fs[0].Check != catalogue.CheckUnsupported ||
		fs[0].Msg != "failover peer state blocks belong to the lease file" {
		t.Errorf("got %v", fs)
	}
}

// TestAtoiSitesRefuseHex: dhcpd lexes 0x10 as NUMBER_OR_NAME, which the
// atoi sites refuse ("expecting number"); leading zeros stay decimal.
func TestAtoiSitesRefuseHex(t *testing.T) {
	for _, src := range []string{
		`failover peer "p" { port 0x10; }`,
		`class "c" { lease limit 0x10; }`,
		`subnet 10.0.0.0 netmask 255.0.0.0 { pool { range 10.0.0.1 10.0.0.2; allow after epoch 0x10; } }`,
	} {
		if len(findings(t, src)) == 0 {
			t.Errorf("%s: no finding", src)
		}
	}
	for _, src := range []string{
		`failover peer "p" { port 0647; }`,
		`class "c" { lease limit 010; }`,
	} {
		if fs := findings(t, src); len(fs) != 0 {
			t.Errorf("%s: %v", src, fs)
		}
	}
}

// TestSplitRange: dhcpd refuses split above 256 (server/confpars.c:1107).
func TestSplitRange(t *testing.T) {
	if fs := findings(t, `failover peer "p" { split 256; }`); len(fs) != 0 {
		t.Errorf("split 256: %v", fs)
	}
	if fs := findings(t, `failover peer "p" { split 257; }`); len(fs) == 0 {
		t.Error("split 257 accepted")
	}
}
