package semantic

import (
	"os"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

func pol(t *testing.T, src string) []string {
	t.Helper()
	return ids(Policy(load(t, src)))
}

const polSub = "subnet 10.0.0.0 netmask 255.255.255.0 { }"
const polSubKey = "Global/Subnet(10.0.0.0 255.255.255.0)#0"

// lease-id-format sets a global variable while parsing
// (server/confpars.c:813, :1486-1499) and db-time-format does too
// (common/parse.c:2119-2126), wherever they stand.
func TestPolicyGlobalOnly(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{"global", "lease-id-format hex;\ndb-time-format local;", nil},
		{"subnet", "subnet 10.0.0.0 netmask 255.255.255.0 { lease-id-format hex; db-time-format local; }", []string{
			"S-global-only error S-global-only:" + polSubKey + "/Param(lease-id-format)#0",
			"S-global-only error S-global-only:" + polSubKey + "/Param(db-time-format)#0"}},
		{"group", "group { db-time-format local; }",
			[]string{"S-global-only error S-global-only:Global/Param(db-time-format)#0"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { eq(t, pol(t, c.src), c.want) })
	}
}

// A later "authoritative" flag assignment overwrites the earlier
// (server/confpars.c:682-697); allow/deny/ignore are supersede statements
// of one server option (common/parse.c:2214-2230), so the later replaces
// the earlier (common/options.c:2381 set_option). In a pool, allow and
// deny are permit lists (server/confpars.c:1829-1839) and both apply.
func TestPolicyContradiction(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{"authoritative", "authoritative;\nnot authoritative;",
			[]string{"S-contradiction error S-contradiction:Global/Param(authoritative)#0"}},
		{"same twice", "authoritative;\nauthoritative;", nil},
		{"allow deny", "allow bootp;\ndeny bootp;",
			[]string{"S-contradiction error S-contradiction:Global/Permit(allow bootp)#0"}},
		{"three verbs", "ignore booting;\nallow booting;\ndeny booting;", []string{
			"S-contradiction error S-contradiction:Global/Permit(ignore booting)#0",
			"S-contradiction error S-contradiction:Global/Permit(allow booting)#0"}},
		{"authoritative per subnet, global", "authoritative;\n" + polSub + "\nnot authoritative;\nsubnet 10.0.1.0 netmask 255.255.255.0 { }", nil},
		{"authoritative per subnet, group", "group { authoritative; " + polSub + " not authoritative; group { subnet 10.0.1.0 netmask 255.255.255.0 { } } }", nil},
		{"permits across subnet", "allow bootp;\n" + polSub + "\ndeny bootp;",
			[]string{"S-contradiction error S-contradiction:Global/Permit(allow bootp)#0"}},
		{"different keys", "allow bootp;\ndeny booting;", nil},
		{"different scopes", "allow bootp;\nsubnet 10.0.0.0 netmask 255.255.255.0 { deny bootp; }", nil},
		{"pool permit lists", "subnet 10.0.0.0 netmask 255.255.255.0 { pool { allow unknown-clients; deny unknown-clients; range 10.0.0.10 10.0.0.20; } }", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { eq(t, pol(t, c.src), c.want) })
	}
}

// Parameters dhcpd never reads from a host's scope (catalogue NoEffect
// Host, e.g. server/dhcp.c:2290, :2344, :2396, :2490) have no effect in a
// group that only hosts read.
func TestPolicyGroupHostsNoEffect(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{"hosts only", "group { one-lease-per-client true; min-secs 5; default-lease-time 600; host a { hardware ethernet 00:11:22:33:44:55; } }", []string{
			"S-group-hosts-noeffect error S-group-hosts-noeffect:Global/Param(one-lease-per-client)#0",
			"S-group-hosts-noeffect error S-group-hosts-noeffect:Global/Param(min-secs)#0"}},
		{"permit", "group { deny duplicates; allow unknown-clients; host a { hardware ethernet 00:11:22:33:44:55; } }", []string{
			"S-group-hosts-noeffect error S-group-hosts-noeffect:Global/Permit(deny duplicates)#0",
			"S-group-hosts-noeffect error S-group-hosts-noeffect:Global/Permit(allow unknown-clients)#0"}},
		{"nested hosts only", "group { boot-unknown-clients false; group { host a { hardware ethernet 00:11:22:33:44:55; } } }",
			[]string{"S-group-hosts-noeffect error S-group-hosts-noeffect:Global/Param(boot-unknown-clients)#0"}},
		{"with subnet", "group { one-lease-per-client true; " + polSub + " }", nil},
		{"with nested subnet", "group { min-secs 5; group { " + polSub + " } }", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { eq(t, pol(t, c.src), c.want) })
	}
}

// A scope's authoritative flag reaches only the subnets and shared
// networks cloned from it afterwards (common/memory.c:144 clone_group);
// dhcpd reads it only there (server/dhcp.c:724, :742, :1236), a shared
// network's own flag only at :742.
func TestPolicyAuthoritativeGroup(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{"before subnet", "group { authoritative; " + polSub + " }", nil},
		{"before nested shared-network", "group { not authoritative; group { shared-network n { " + polSub + " } } }", nil},
		{"after subnet", "group { " + polSub + " authoritative; }",
			[]string{"S-authoritative-group error S-authoritative-group:Global/Param(authoritative)#0"}},
		{"global first", "authoritative;\n" + polSub, nil},
		{"global after subnets", polSub + "\nauthoritative;",
			[]string{"S-authoritative-group error S-authoritative-group:Global/Param(authoritative)#0"}},
		{"global between subnets", polSub + "\nauthoritative;\nshared-network n { subnet 10.0.1.0 netmask 255.255.255.0 { } }",
			[]string{"S-authoritative-group warning S-authoritative-group:Global/Param(authoritative)#0"}},
		{"global toggle after first between", polSub + "\nauthoritative;\nsubnet 10.0.1.0 netmask 255.255.255.0 { }\nnot authoritative;\nsubnet 10.0.2.0 netmask 255.255.255.0 { }",
			[]string{"S-authoritative-group warning S-authoritative-group:Global/Param(authoritative)#0"}},
		{"shared-network between subnets", "shared-network n { " + polSub + " authoritative; subnet 10.0.1.0 netmask 255.255.255.0 { } }",
			[]string{"S-authoritative-group warning S-authoritative-group:Global/SharedNetwork(n)#0/Param(authoritative)#0"}},
		{"group between subnets", "group { " + polSub + " authoritative; subnet 10.0.1.0 netmask 255.255.255.0 { } }",
			[]string{"S-authoritative-group warning S-authoritative-group:Global/Param(authoritative)#0"}},
		{"shared-network after subnets", "shared-network n { " + polSub + " not authoritative; }",
			[]string{"S-authoritative-group warning S-authoritative-group:Global/SharedNetwork(n)#0/Param(not authoritative)#0"}},
		{"shared-network first", "shared-network n { authoritative; " + polSub + " }", nil},
		{"hosts only", "group { not authoritative; host a { hardware ethernet 00:11:22:33:44:55; } }",
			[]string{"S-authoritative-group error S-authoritative-group:Global/Param(not authoritative)#0"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { eq(t, pol(t, c.src), c.want) })
	}
}

// Dan, spec §2.1: accepted, with a warning naming what dhcpd does
// (common/options.c:656-790, :833-840, :669-670; server/dhcp.c:2232,
// :5635-5664).
func TestPolicyHarmfulOption(t *testing.T) {
	src := "option dhcp-option-overload 3;\noption dhcp-requested-address 10.0.0.1;\n" +
		"subnet 10.0.0.0 netmask 255.255.255.0 { supersede associated-ip 10.0.0.2; option agent.circuit-id \"c\"; option routers 10.0.0.1; }"
	eq(t, pol(t, src), []string{
		"S-harmful-option warning S-harmful-option:Global/Option(dhcp-option-overload)#0",
		"S-harmful-option warning S-harmful-option:Global/Option(dhcp-requested-address)#0",
		"S-harmful-option warning S-harmful-option:" + polSubKey + "/Option(associated-ip)#0",
		"S-harmful-option warning S-harmful-option:" + polSubKey + "/Option(agent.circuit-id)#0",
	})
	for _, f := range Policy(load(t, src)) {
		if f.Severity != Warning {
			t.Errorf("%s: severity %s, want warning", f.ID, f.Severity)
		}
	}
}

// A group gets no shared network from clone_group (common/memory.c:131-147),
// so a subnet in a group in a shared network gets an implicit shared
// network of its own (server/confpars.c:449-475).
func TestPolicySubnetGroupSharedNet(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{"direct", "shared-network n { " + polSub + " }", nil},
		{"in group", "shared-network n { group { " + polSub + " } }",
			[]string{"S-subnet-group-sharednet error S-subnet-group-sharednet:Global/SharedNetwork(n)#0/Subnet(10.0.0.0 255.255.255.0)#0"}},
		{"group outside", "group { shared-network n { " + polSub + " } }", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { eq(t, pol(t, c.src), c.want) })
	}
}

// supersede_group deletes the registered group and does not register the
// second (common/memory.c:58-61, :83-100, :115); a third is registered
// again (:100-104, :115-118).
func TestPolicyDupGroupName(t *testing.T) {
	eq(t, pol(t, `group "x" { }
group "x" { }
group "x" { }
group "y" { }
group { }
group { }`), []string{"S-dup-group-name warning S-dup-group-name:Global/Group(x)#1"})
}

// ns10 sets none of these.
func TestNS10Policy(t *testing.T) {
	b, err := os.ReadFile("../../../testdata/conf/ns10-anon.conf")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, pol(t, string(b)), nil)
}

// The features fixture raises no policy findings either.
func TestFeaturesPolicy(t *testing.T) {
	b, err := os.ReadFile("../../../testdata/conf/features.conf")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, pol(t, string(b)), nil)
}

// ddns-local-address4 and -6 take a value of the wrong length without a
// message (server/dhcpd.c:1271-1290); set by an expression it is unknowable.
func TestPolicyDDNSLocalAddressExpr(t *testing.T) {
	// Import refuses these startup-checked parameters, so the expression is
	// put in after import, as an API edit could (and in a subnet too).
	src := load(t, `ddns-hostname = concat("a", "b");`)
	node := src.Global.Body[0].(*model.Param).Expr
	for _, n := range []string{"ddns-local-address4", "ddns-local-address6"} {
		m := load(t, polSub)
		m.Global.Body = append(m.Global.Body, &model.Param{Name: n, Expr: node})
		sub := m.Global.Body[0].(*model.Subnet)
		sub.Body = append(sub.Body, &model.Param{Name: n, Expr: node})
		ms := Policy(m)
		if len(ms) != 2 {
			t.Fatalf("%s: %+v", n, ms)
		}
		for _, f := range ms {
			if f.Check != CheckComputedParam || f.Severity != Warning ||
				f.Msg != n+" set by an expression: dhcpd ignores a value of the wrong length without a message" ||
				f.Source != "server/dhcpd.c:1271-1290" {
				t.Fatalf("%s: %+v", n, f)
			}
		}
	}
}
