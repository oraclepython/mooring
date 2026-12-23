package semantic

import (
	"os"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

func uniq(t *testing.T, src string) []string {
	t.Helper()
	m := load(t, src)
	return ids(append(Uniqueness(m), DDNSZones(m)...))
}

func TestUniqueness(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{"ok", "host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; }\nhost b { hardware ethernet 00:11:22:33:44:56; fixed-address 10.0.0.6; }", nil},
		{"name", "host a { hardware ethernet 00:11:22:33:44:55; }\nhost a { hardware ethernet 00:11:22:33:44:56; }",
			[]string{"S-dup-host-name error S-dup-host-name:Host(a)#1"}},
		{"name case", "host a { hardware ethernet 00:11:22:33:44:55; }\nhost A { hardware ethernet 00:11:22:33:44:56; }",
			[]string{"S-dup-host-name-case error S-dup-host-name-case:Host(A)"}},
		{"cid quoted vs hex", "host a { option dhcp-client-identifier \"abc\"; }\nhost b { option dhcp-client-identifier 61:62:63; }",
			[]string{"S-dup-client-id error S-dup-client-id:Host(b)"}},
		{"addr", "host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; }\nhost b { hardware ethernet 00:11:22:33:44:56; fixed-address 10.0.0.5; }",
			[]string{"S-dup-fixed-address error S-dup-fixed-address:Host(b)"}},
		{"cid", "host a { option dhcp-client-identifier \"x\"; }\nhost b { option dhcp-client-identifier \"x\"; }",
			[]string{"S-dup-client-id error S-dup-client-id:Host(b)"}},
		{"mac", "host a { hardware ethernet 00:11:22:33:44:55; }\nhost b { hardware ethernet 00:11:22:33:44:55; }",
			[]string{"S-dup-mac error S-dup-mac:Host(b)"}},
		{"mac shared with client id (R10)", "host a { hardware ethernet 00:11:22:33:44:55; option dhcp-client-identifier \"x\"; }\nhost b { hardware ethernet 00:11:22:33:44:55; option dhcp-client-identifier \"y\"; }", nil},
		// R10 (Dan): duplicates count only within one shared network, or
		// among hosts without a fixed-address (dhcp.c:2435-2470).
		{"mac cross-network", r10Nets + "host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; }\nhost b { hardware ethernet 00:11:22:33:44:55; fixed-address 10.1.0.5; }", nil},
		{"mac same network", r10Nets + "host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; }\nhost b { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.6; }",
			[]string{"S-dup-mac error S-dup-mac:Host(b)"}},
		{"mac same shared network", "shared-network s { subnet 10.0.0.0 netmask 255.255.255.0 { }\nsubnet 10.1.0.0 netmask 255.255.255.0 { } }\n" +
			"host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; }\nhost b { hardware ethernet 00:11:22:33:44:55; fixed-address 10.1.0.5; }",
			[]string{"S-dup-mac error S-dup-mac:Host(b)"}},
		{"mac fixed and dynamic", r10Nets + "host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; }\nhost b { hardware ethernet 00:11:22:33:44:55; }", nil},
		{"mac unresolved", r10Nets + "host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; }\nhost b { hardware ethernet 00:11:22:33:44:55; fixed-address 10.9.0.5; }", nil},
		{"cid cross-network", r10Nets + "host a { option dhcp-client-identifier \"x\"; fixed-address 10.0.0.5; }\nhost b { option dhcp-client-identifier \"x\"; fixed-address 10.1.0.5; }", nil},
		{"cid same network", r10Nets + "host a { option dhcp-client-identifier \"x\"; fixed-address 10.0.0.5; }\nhost b { option dhcp-client-identifier \"x\"; fixed-address 10.0.0.6; }",
			[]string{"S-dup-client-id error S-dup-client-id:Host(b)"}},
		// Ruling 12: an earlier host with the MAC counts whatever its client
		// ID (one n_ipaddr list, server/mdb.c:303-305).
		{"mac earlier host has a client id", r10Nets + "host a { hardware ethernet 00:11:22:33:44:55; option dhcp-client-identifier \"x\"; fixed-address 10.0.0.5; }\nhost b { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.6; }",
			[]string{"S-dup-mac error S-dup-mac:Host(b)"}},
		{"probe A fixed, B dynamic", r10Nets + "host a { hardware ethernet 00:11:22:33:44:55; option dhcp-client-identifier \"x\"; fixed-address 10.0.0.5; }\nhost b { hardware ethernet 00:11:22:33:44:55; }", nil},
		{"probe A dynamic, B fixed", r10Nets + "host a { hardware ethernet 00:11:22:33:44:55; option dhcp-client-identifier \"x\"; }\nhost b { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.6; }", nil},
		{"probe split layout", r10Nets + "host b { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.6; }\nhost a { hardware ethernet 00:11:22:33:44:55; option dhcp-client-identifier \"x\"; fixed-address 10.0.0.5; }", nil},
		// np rule (server/mdb.c:367-374): c joins the MAC list, not the ID
		// list, so a client sending "x" is matched to a, never to c.
		{"cid not in its chain", r10Nets + "host h { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; }\nhost a { option dhcp-client-identifier \"x\"; }\nhost c { hardware ethernet 00:11:22:33:44:55; option dhcp-client-identifier \"x\"; fixed-address 10.1.0.5; }",
			[]string{"S-id-shadow warning S-id-shadow:Host(h)", "S-dup-client-id warning S-dup-client-id:Host(c)"}},
		// S-id-shadow (warning): b first, a later host with b's MAC or a
		// type-1 ID embedding it has no fixed-address on b's network.
		{"shadow embedded elsewhere", r10Nets + "host b { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.6; }\nhost a { option dhcp-client-identifier 01:00:11:22:33:44:55; fixed-address 10.1.0.5; }",
			[]string{"S-id-shadow warning S-id-shadow:Host(b)"}},
		{"shadow hardware dynamic", r10Nets + "host b { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.6; }\nhost a { hardware ethernet 00:11:22:33:44:55; option dhcp-client-identifier \"x\"; }",
			[]string{"S-id-shadow warning S-id-shadow:Host(b)"}},
		{"shadow embedded same network", r10Nets + "host b { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.6; }\nhost a { option dhcp-client-identifier 01:00:11:22:33:44:55; fixed-address 10.0.0.5; }", nil},
		{"shadow A first, embedded", r10Nets + "host a { option dhcp-client-identifier 01:00:11:22:33:44:55; fixed-address 10.1.0.5; }\nhost b { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.6; }",
			[]string{"S-id-shadow warning S-id-shadow:Host(b)"}},
		{"shadow unrelated id", r10Nets + "host b { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.6; }\nhost a { option dhcp-client-identifier 01:00:11:22:33:44:66; }", nil},
		{"no identity", "host a { fixed-address 10.0.0.5; }",
			[]string{"S-host-no-identity error S-host-no-identity:Host(a)"}},
		{"host-identifier", "host a { host-identifier option agent.circuit-id \"c\"; }", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { eq(t, uniq(t, c.src), c.want) })
	}
}

// r10Nets is two subnets, each its own shared network.
const r10Nets = "subnet 10.0.0.0 netmask 255.255.255.0 { }\nsubnet 10.1.0.0 netmask 255.255.255.0 { }\n"

const ddnsBase = "ddns-update-style standard;\nupdate-static-leases on;\nzone example.org. { primary 127.0.0.1; }\nzone 0.0.10.in-addr.arpa. { primary 127.0.0.1; }\n"
const ddnsSub = "subnet 10.0.0.0 netmask 255.255.255.0 { option domain-name \"example.org\"; host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; } }\n"

func TestDDNSZones(t *testing.T) {
	const sub = "Global/Subnet(10.0.0.0 255.255.255.0)#0"
	cases := []struct {
		name, src string
		want      []string
	}{
		{"both declared", ddnsBase + ddnsSub, nil},
		{"no reverse", "ddns-update-style standard;\nupdate-static-leases on;\nzone example.org. { primary 127.0.0.1; }\n" + ddnsSub,
			[]string{"S-ddns-zone error S-ddns-zone:" + sub + "/reverse"}},
		{"no forward", "ddns-update-style standard;\nupdate-static-leases on;\nzone 0.0.10.in-addr.arpa. { primary 127.0.0.1; }\n" + ddnsSub,
			[]string{"S-ddns-zone error S-ddns-zone:" + sub + "/forward"}},
		{"neither", "ddns-update-style standard;\nupdate-static-leases on;\n" + ddnsSub, []string{
			"S-ddns-zone error S-ddns-zone:" + sub + "/forward", "S-ddns-zone error S-ddns-zone:" + sub + "/reverse"}},
		{"no domain", "ddns-update-style standard;\nupdate-static-leases on;\nzone 0.0.10.in-addr.arpa. { primary 127.0.0.1; }\nsubnet 10.0.0.0 netmask 255.255.255.0 { host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; } }\n",
			[]string{"S-ddns-zone error S-ddns-zone:" + sub + "/domain"}},
		{"ddns-updates off", "ddns-update-style standard;\nupdate-static-leases on;\nddns-updates off;\n" + ddnsSub, nil},
		// A fixed-address host's lease is static: no DNS update unless
		// update-static-leases is true for it (server/ddns.c:234-245).
		{"static leases absent", "ddns-update-style standard;\n" + ddnsSub, nil},
		{"static leases off", "ddns-update-style standard;\nupdate-static-leases off;\n" + ddnsSub, nil},
		{"static leases on in subnet", "ddns-update-style standard;\nsubnet 10.0.0.0 netmask 255.255.255.0 { update-static-leases on; option domain-name \"example.org\"; host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; } }\n",
			[]string{"S-ddns-zone error S-ddns-zone:" + sub + "/forward", "S-ddns-zone error S-ddns-zone:" + sub + "/reverse"}},
		{"style none", ddnsSub, nil},
		{"ddns-domainname wins", ddnsBase + "ddns-domainname \"other.org.\";\n" + ddnsSub,
			[]string{"S-ddns-zone error S-ddns-zone:" + sub + "/forward"}},
		{"ddns-rev-domainname", ddnsBase + "ddns-rev-domainname \"rev.example.\";\n" + ddnsSub,
			[]string{"S-ddns-zone error S-ddns-zone:" + sub + "/reverse"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { eq(t, uniq(t, c.src), c.want) })
	}
}

// dhcpd reads ddns-update-style from the global scope only, at startup
// (server/dhcpd.c:1250-1261); a value in any other scope is ignored.
// Import refuses one in a subnet (L2-no-effect), so the model is edited
// after import, as an API edit could.
func TestDDNSStyleGlobalOnly(t *testing.T) {
	m := load(t, "update-static-leases on;\n"+ddnsSub)
	sub := m.Global.Body[1].(*model.Subnet)
	sub.Body = append([]model.SubnetItem{&model.Param{Name: "ddns-update-style", Args: []model.Value{model.Identifier("standard")}}}, sub.Body...)
	eq(t, ids(DDNSZones(m)), nil)
}

// ns10: reservations only in .30 and .40, both with forward and reverse
// zones; client IDs are unique and twins share MACs only with client IDs.
func TestNS10Unique(t *testing.T) {
	b, err := os.ReadFile("../../../testdata/conf/ns10-anon.conf")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, uniq(t, string(b)), nil)
}

// A value dhcpd computes at run time cannot be judged (common/parse.c:4903-4918):
// S-ddns-zone reports that it cannot decide, once per subnet, instead of a
// finding of its own.
func TestDDNSZonesComputed(t *testing.T) {
	const sub = "Global/Subnet(10.0.0.0 255.255.255.0)#0"
	const e = `concat("dyn-", binary-to-ascii(10, 8, "-", leased-address))`
	for _, name := range []string{"ddns-hostname", "ddns-domainname", "ddns-rev-domainname", "update-static-leases", "ddns-updates"} {
		t.Run(name, func(t *testing.T) {
			base := ddnsBase
			if name == "update-static-leases" {
				base = strings.Replace(base, "update-static-leases on;\n", "", 1)
			}
			got := uniq(t, base+name+" = "+e+";\n"+ddnsSub)
			eq(t, got, []string{"S-computed-param warning S-computed-param:" + sub + "/S-ddns-zone"})
		})
	}
	t.Run("message", func(t *testing.T) {
		m := load(t, ddnsBase+"ddns-hostname = "+e+";\n"+ddnsSub)
		fs := DDNSZones(m)
		if len(fs) != 1 || fs[0].Msg != "S-ddns-zone cannot decide: ddns-hostname is set by an expression that dhcpd computes at run time" || fs[0].Source == "" {
			t.Fatalf("%+v", fs)
		}
	})
}

// Only a computed value the outcome depends on is reported, and only for the
// host it affects: other hosts keep their own findings.
func TestDDNSZonesComputedPerHost(t *testing.T) {
	const sub = "Global/Subnet(10.0.0.0 255.255.255.0)#0"
	const e = `concat("dyn-", binary-to-ascii(10, 8, "-", leased-address))`
	const warn = "S-computed-param warning S-computed-param:" + sub + "/S-ddns-zone"
	hostA := "host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; }\n"
	hostB := "host b { hardware ethernet 00:11:22:33:44:56; fixed-address 10.0.0.6; ddns-hostname = " + e + "; }\n"
	subnet := func(body string) string {
		return "subnet 10.0.0.0 netmask 255.255.255.0 { option domain-name \"example.org\"; " + body + " }\n"
	}
	cases := []struct {
		name, src string
		want      []string
	}{
		{"decidable error kept beside warning", "ddns-update-style standard;\nupdate-static-leases on;\nzone 0.0.10.in-addr.arpa. { primary 127.0.0.1; }\n" + subnet(hostA+hostB),
			[]string{"S-ddns-zone error S-ddns-zone:" + sub + "/forward", warn}},
		{"option domain-name computed", ddnsBase + "subnet 10.0.0.0 netmask 255.255.255.0 { option domain-name = " + e + "; " + hostA + " }\n", []string{warn}},
		{"ddns-updates off literal", "ddns-update-style standard;\nupdate-static-leases on;\nddns-updates off;\nddns-hostname = " + e + ";\n" + ddnsSub, nil},
		{"no update-static-leases", "ddns-update-style standard;\nddns-hostname = " + e + ";\n" + ddnsSub, nil},
		{"ddns-updates off, update-static-leases computed", "ddns-update-style standard;\nddns-updates off;\nupdate-static-leases = " + e + ";\n" + ddnsSub, nil},
		{"ddns-updates computed, update-static-leases off", "ddns-update-style standard;\nddns-updates = " + e + ";\nupdate-static-leases off;\n" + ddnsSub, nil},
		{"ddns-updates computed, update-static-leases unset", "ddns-update-style standard;\nddns-updates = " + e + ";\n" + ddnsSub, nil},
		{"ddns-updates computed, update-static-leases on", ddnsBase + "ddns-updates = " + e + ";\n" + ddnsSub, []string{warn}},
		{"update-static-leases computed, ddns-updates unset", "ddns-update-style standard;\nupdate-static-leases = " + e + ";\n" + ddnsSub, []string{warn}},
		{"host literal overrides computed", ddnsBase + "ddns-hostname = " + e + ";\n" +
			subnet("host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; ddns-hostname \"a\"; }"), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { eq(t, uniq(t, c.src), c.want) })
	}
}
