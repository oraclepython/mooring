package semantic

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// Analyze runs every check: findings come in check order (references,
// containment, uniqueness, DDNS zones, policy), then by ID.
func TestAnalyzeOrder(t *testing.T) {
	m := load(t, `db-time-format local;
host b { fixed-address 10.9.0.5; }
host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.9.0.6; }
subnet 10.0.0.0 netmask 255.255.255.0 { lease-id-format hex; }
`)
	fs, err := Analyze(m)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, ids(fs), []string{
		"S-host-outside error S-host-outside:Host(a)/FixedAddress#0[0]",
		"S-host-outside error S-host-outside:Host(b)/FixedAddress#0[0]",
		"S-host-no-identity error S-host-no-identity:Host(b)",
		"S-global-only error S-global-only:Global/Subnet(10.0.0.0 255.255.255.0)#0/Param(lease-id-format)#0",
	})
	if _, err := Analyze(nil); err == nil {
		t.Error("Analyze(nil): no error")
	}
}

// Import keeps every semantic finding in the report and refuses only the
// conditions dhcpd itself refuses at parse time.
func TestImportSemantic(t *testing.T) {
	_, rep, err := model.FromFile("host a { fixed-address 10.9.0.5; }\n")
	if err != nil {
		t.Fatalf("silent-failure finding refused the import: %v", err)
	}
	eq(t, ids(rep.Semantic), []string{
		"S-host-outside error S-host-outside:Host(a)/FixedAddress#0[0]",
		"S-host-no-identity error S-host-no-identity:Host(a)",
	})
	refused := map[string]CheckID{
		"zone z.example. { primary 127.0.0.1; key k; }":                                                    CheckRefKey,
		"subnet 10.0.0.1 netmask 255.255.255.0 { }":                                                        CheckSubnetMask,
		"subnet 10.0.0.0 netmask 255.255.255.0 { range 10.0.0.10 10.0.1.20; }":                             CheckRangeOutside,
		"host a { hardware ethernet 00:11:22:33:44:55; }\nhost a { hardware ethernet 00:11:22:33:44:56; }": CheckDupHostName,
		"host h { group \"g\"; hardware ethernet 00:11:22:33:44:55; }":                                     CheckRefGroup,
	}
	for src, want := range refused {
		_, _, err := model.FromFile(src)
		var se *model.SemanticError
		if !errors.As(err, &se) || len(se.Findings) == 0 || se.Findings[0].Check != want {
			t.Errorf("%q: err %v, want a %s refusal", src, err, want)
			continue
		}
		if !strings.Contains(err.Error(), string(want)) {
			t.Errorf("%q: message %q does not name %s", src, err, want)
		}
	}
	// The refusal carries every refused finding, check and path only; the
	// message names the first and counts the rest.
	_, _, err = model.FromFile("zone z.example. { primary 127.0.0.1; key k; }\nsubnet 10.0.0.1 netmask 255.255.255.0 { }\n")
	var se *model.SemanticError
	switch {
	case !errors.As(err, &se) || len(se.Findings) != 2:
		t.Errorf("two refusals: err %v", err)
	case se.Findings[0].Check != CheckRefKey || se.Findings[1].Check != CheckSubnetMask || se.Findings[1].Path == "":
		t.Errorf("two refusals: findings %+v", se.Findings)
	case se.Findings[0].Msg != "" || se.Findings[0].Source != "" || se.Findings[0].ID != "":
		t.Errorf("refusal carries more than check and path: %+v", se.Findings[0])
	case !strings.Contains(err.Error(), "(1 more)"):
		t.Errorf("message %q does not count the rest", err)
	}
	for _, c := range []CheckID{CheckRefKey, CheckRefPeer, CheckRefClass, CheckRefGroup, CheckSubnetMask,
		CheckRangeOutside, CheckDupHostName, CheckPoolOverlap, CheckRefGroupDup} {
		if !DhcpdRefuses(c) {
			t.Errorf("%s: not a dhcpd refusal", c)
		}
	}
	for _, c := range []CheckID{CheckHostOutside, CheckSubnetOverlap, CheckDupHostNameCase, CheckDupFixedAddress,
		CheckHostNoIdentity, CheckDDNSZone, CheckDupGroupName} {
		if DhcpdRefuses(c) {
			t.Errorf("%s: dhcpd accepts it", c)
		}
	}
}

// dhcpd looks keys up case-insensitively (omapip/auth.c:38-41 do_case_hash,
// omapip/hash.c:231-232 casecmp) but classes, groups and failover peers by
// exact bytes (server/class.c:240 strcmp, common/tables.c:34
// do_string_hash, server/failover.c:183 strcmp); probes6, task-6 report.
func TestReferencesCase(t *testing.T) {
	const peer = `failover peer "P" { primary; address 127.0.0.1; port 647; peer address 127.0.0.2; peer port 647; max-response-delay 60; max-unacked-updates 10; mclt 3600; split 128; load balance max seconds 3; }
`
	cases := []struct {
		name, src string
		want      []string
	}{
		{"key", "key K { algorithm hmac-md5; secret \"AAAA\"; }\nzone z.example. { primary 127.0.0.1; key k; }", nil},
		{"class", "class \"C\" { match hardware; }\nsubnet 10.0.0.0 netmask 255.255.255.0 { pool { allow members of \"c\"; range 10.0.0.10 10.0.0.20; } }",
			[]string{"S-ref-class error S-ref-class:Global/Subnet(10.0.0.0 255.255.255.0)#0/Permit(allow members of)#0"}},
		{"group", "group \"G\" { }\nhost h { group \"g\"; hardware ethernet 00:11:22:33:44:55; }",
			[]string{"S-ref-group error S-ref-group:Host(h)/Param(group)#0"}},
		{"peer", peer + "subnet 10.0.0.0 netmask 255.255.255.0 { pool { failover peer \"p\"; deny dynamic bootp clients; range 10.0.0.10 10.0.0.20; } }",
			[]string{"S-ref-peer error S-ref-peer:Global/Subnet(10.0.0.0 255.255.255.0)#0/Param(failover peer)#0",
				"S-peer-unused error S-peer-unused:Global/FailoverPeer(P)#0"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, _, err := model.FromFileNoSemantic(c.src)
			if err != nil {
				t.Fatal(err)
			}
			eq(t, ids(References(m)), c.want)
		})
	}
}

// ns10 imports, and Analyze finds only the client-name warning on it.
func TestNS10Analyze(t *testing.T) {
	b, err := os.ReadFile("../../../testdata/conf/ns10-anon.conf")
	if err != nil {
		t.Fatal(err)
	}
	_, rep, err := model.FromFile(string(b))
	if err != nil {
		t.Fatal(err)
	}
	counts := map[CheckID]int{}
	for _, f := range rep.Semantic {
		counts[f.Check]++
	}
	// The copy still has "allow client-updates", which lets a client's own
	// name into dhcpd's log (issue #149); ns10 denies it since 2026-12-10.
	if len(counts) != 1 || counts[CheckDDNSClientName] != 1 {
		t.Errorf("ns10 semantic findings by check: %v", counts)
	}
}

// TestLiveSemantic analyzes the gitignored live copies of ns10's dhcpd.conf.
// It logs finding counts by check ID only, never content, and requires no
// error finding: the file dhcpd runs must not fail silently.
func TestLiveSemantic(t *testing.T) {
	paths, _ := filepath.Glob("../../../template/live/*.conf")
	n := 0
	for _, path := range paths {
		name := filepath.Base(path)
		if strings.Contains(name, ".sanitized.") {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: read failed", name)
		}
		_, rep, err := model.FromFile(string(b))
		if err != nil {
			t.Errorf("%s: import: %v", name, err)
			continue
		}
		counts := map[CheckID]int{}
		errs := 0
		for _, f := range rep.Semantic {
			counts[f.Check]++
			if f.Severity == Error {
				errs++
			}
		}
		t.Logf("%s: semantic findings by check: %v (total %d)", name, counts, len(rep.Semantic))
		if errs > 0 {
			t.Errorf("%s: %d error findings, want none", name, errs)
		}
		n++
	}
	if n == 0 {
		t.Skip("no live file in template/live")
	}
}

// Finding IDs are anchored at the nearest named ancestor, and a host's at
// its name, so inserting an anonymous group or a subclass before a subject,
// or moving a host between groups, leaves the ID unchanged (leg 6 compares
// findings with the baseline by ID, R24).
func TestFindingIDStable(t *testing.T) {
	idsOf := func(t *testing.T, src string) []string {
		t.Helper()
		fs, err := Analyze(load(t, src))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range fs {
			out = append(out, f.ID)
		}
		return out
	}
	const cls = "class \"c\" { match hardware; }\n"
	const sub = "subclass \"c\" 1:00:11:22:33:44:56;\n"
	const ref = "subclass \"c\" 1:00:11:22:33:44:55 { option dhcp-requested-address 10.0.0.9; }\n"
	const peer = "subnet 10.0.0.0 netmask 255.255.255.0 { pool { failover peer \"p\"; range 10.0.0.10 10.0.0.20; } }\n"
	const host = "host b { option dhcp-requested-address 10.0.0.9; }\n"
	cases := []struct{ name, a, b string }{
		{"anonymous group before a pool", peer,
			"subnet 10.0.0.0 netmask 255.255.255.0 { group { } pool { failover peer \"p\"; range 10.0.0.10 10.0.0.20; } }\n"},
		{"subnet moved into an anonymous group", peer, "group { " + peer + "}\n"},
		{"subclass before a subclass", cls + ref, cls + sub + ref},
		{"host into a named group", host, "group \"g\" { " + host + "}\n"},
		{"host between groups", "group \"g\" { " + host + "}\n", "group { group \"h\" { " + host + "} }\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, b := idsOf(t, c.a), idsOf(t, c.b)
			if len(a) == 0 {
				t.Fatal("no finding")
			}
			for _, id := range a {
				if !slices.Contains(b, id) {
					t.Errorf("ID %s changed: after %v", id, b)
				}
			}
		})
	}
}
