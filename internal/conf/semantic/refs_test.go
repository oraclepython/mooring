package semantic

import (
	"os"
	"strings"
	"testing"
)

// clean declares every name before its use and keeps every address inside
// its subnet; dhcpd -t accepts it (probe "ok", task-3 report).
const clean = `key k { algorithm hmac-md5; secret "AAAA"; }
zone z.example. { primary 127.0.0.1; key k; }
class "c" { match hardware; }
subclass "c" 1:00:11:22:33:44:55;
group "g" { }
on commit { add "c"; }
failover peer "p" { primary; address 127.0.0.1; port 647; peer address 127.0.0.2; peer port 647; max-response-delay 60; max-unacked-updates 10; mclt 3600; split 128; load balance max seconds 3; }
host h { group "g"; hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5, 10.1.0.5; }
subnet 10.0.0.0 netmask 255.255.255.0 {
	pool { failover peer "p"; deny dynamic bootp clients; allow members of "c"; range 10.0.0.10 10.0.0.20; }
	range 10.0.0.30 10.0.0.40;
	range 10.0.0.41;
}
subnet 10.1.0.0 netmask 255.255.255.0 { }
shared-network s {
	subnet 10.2.0.0 netmask 255.255.255.0 { }
	pool { range 10.2.0.10 10.2.0.20; }
}
`

// ids renders findings as "check severity id" lines.
func ids(fs []Finding) []string {
	var out []string
	for _, f := range fs {
		if f.Msg == "" || f.Source == "" || f.Path == "" || !strings.HasPrefix(f.ID, string(f.Check)+":") {
			out = append(out, "malformed "+f.ID)
		}
		out = append(out, string(f.Check)+" "+f.Severity.String()+" "+f.ID)
	}
	return out
}

func checkAll(t *testing.T, src string) []string {
	t.Helper()
	m := load(t, src)
	return ids(append(References(m), Containment(m)...))
}

func TestChecksClean(t *testing.T) {
	eq(t, checkAll(t, clean), nil)
}

// Each reference dhcpd resolves while parsing: missing or declared after
// its user, dhcpd -t refuses the file (probes key, keyfwd, peer, peerfwd,
// cls, sub, add, grp, grpfwd).
func TestReferences(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"key", `zone z.example. { primary 127.0.0.1; key k; }`,
			"S-ref-key error S-ref-key:Global/Zone(z.example.)#0/Param(key)#0"},
		{"key forward", "zone z.example. { primary 127.0.0.1; key k; }\nkey k { algorithm hmac-md5; secret \"AAAA\"; }",
			"S-ref-key error S-ref-key:Global/Zone(z.example.)#0/Param(key)#0"},
		{"peer", `subnet 10.0.0.0 netmask 255.255.255.0 { pool { failover peer "p"; range 10.0.0.10 10.0.0.20; } }`,
			"S-ref-peer error S-ref-peer:Global/Subnet(10.0.0.0 255.255.255.0)#0/Param(failover peer)#0"},
		{"peer forward", "subnet 10.0.0.0 netmask 255.255.255.0 { pool { failover peer \"p\"; deny dynamic bootp clients; range 10.0.0.10 10.0.0.20; } }\nfailover peer \"p\" { primary; address 127.0.0.1; port 647; peer address 127.0.0.2; peer port 647; max-response-delay 60; max-unacked-updates 10; mclt 3600; split 128; load balance max seconds 3; }",
			"S-ref-peer error S-ref-peer:Global/Subnet(10.0.0.0 255.255.255.0)#0/Param(failover peer)#0"},
		// server/confpars.c:934-937: a peer reference in a shared network
		// must name a declared peer ("reference to unknown failover peer").
		{"peer in shared network", `shared-network s { failover peer "p"; subnet 10.0.0.0 netmask 255.255.255.0 { } }`,
			"S-ref-peer error S-ref-peer:Global/SharedNetwork(s)#0/Param(failover peer)#0"},
		{"permit", `subnet 10.0.0.0 netmask 255.255.255.0 { pool { allow members of "c"; range 10.0.0.10 10.0.0.20; } }`,
			"S-ref-class error S-ref-class:Global/Subnet(10.0.0.0 255.255.255.0)#0/Permit(allow members of)#0"},
		{"subclass", `subclass "c" 1:00:11:22:33:44:55;`,
			"S-ref-class error S-ref-class:Subclass(c 01:00:11:22:33:44:55)"},
		{"group", `host h { group "g"; hardware ethernet 00:11:22:33:44:55; }`,
			"S-ref-group error S-ref-group:Host(h)/Param(group)#0"},
		{"group forward", "host h { group \"g\"; hardware ethernet 00:11:22:33:44:55; }\ngroup \"g\" { }",
			"S-ref-group error S-ref-group:Host(h)/Param(group)#0"},
		{"group deleted by a duplicate", "group \"g\" { }\ngroup \"g\" { }\nhost h { group \"g\"; hardware ethernet 00:11:22:33:44:55; }",
			"S-ref-group-dup error S-ref-group-dup:Host(h)/Param(group)#0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { eq(t, ids(References(load(t, c.src))), []string{c.want}) })
	}
}

// A failover peer that no pool names: dhcpd -t refuses the file
// (server/failover.c:74). A shared network naming it does not count
// (corpus sem:S-ref-peer:shared-network-declared); names compare by exact
// bytes.
func TestPeerUnused(t *testing.T) {
	const peer = `failover peer "p" { primary; address 127.0.0.1; port 647; peer address 127.0.0.2; peer port 647; max-response-delay 60; max-unacked-updates 10; mclt 3600; split 128; load balance max seconds 3; }
`
	const unused = "S-peer-unused error S-peer-unused:Global/FailoverPeer(p)#0"
	cases := []struct {
		name, src string
		want      []string
	}{
		{"alone", peer, []string{unused}},
		{"pool names it", peer + `subnet 10.0.0.0 netmask 255.255.255.0 { pool { failover peer "p"; range 10.0.0.10 10.0.0.20; } }`, nil},
		{"shared network only", peer + `shared-network s { failover peer "p"; subnet 10.0.0.0 netmask 255.255.255.0 { pool { range 10.0.0.10 10.0.0.20; } } }`,
			[]string{unused}},
		{"pool in shared network", peer + `shared-network s { subnet 10.0.0.0 netmask 255.255.255.0 { } pool { failover peer "p"; range 10.0.0.10 10.0.0.20; } }`, nil},
		{"another peer named", peer + strings.ReplaceAll(peer, `"p"`, `"q"`) +
			`subnet 10.0.0.0 netmask 255.255.255.0 { pool { failover peer "q"; range 10.0.0.10 10.0.0.20; } }`, []string{unused}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { eq(t, ids(References(load(t, c.src))), c.want) })
	}
}

// Import already refuses an add of an unknown class (L4-unknown-class), so
// this model is built by removing the class after import, as an API edit
// could.
func TestReferencesAdd(t *testing.T) {
	m := load(t, "class \"c\" { match hardware; }\non commit { add \"c\"; }")
	eq(t, ids(References(m)), nil)
	m.Global.Body = m.Global.Body[1:]
	eq(t, ids(References(m)), []string{"S-ref-class error S-ref-class:Global/Add#0"})
}

// The ns10 fixture resolves every reference and keeps every address in place.
func TestNS10ReferencesContainment(t *testing.T) {
	b, err := os.ReadFile("../../../testdata/conf/ns10-anon.conf")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, checkAll(t, string(b)), nil)
}

// Key names fold ASCII case only, like dhcpd's casecmp: an ASCII case
// variant is the same key, a non-ASCII one is a different key.
func TestKeyNameFolding(t *testing.T) {
	mk := func(decl, use string) string {
		return "key \"" + decl + "\" { algorithm hmac-md5; secret \"AAAA\"; }\nzone z.example. { primary 127.0.0.1; key \"" + use + "\"; }"
	}
	eq(t, ids(References(load(t, mk("Kk", "kK")))), nil)
	if got := ids(References(load(t, mk("\u00c9", "\u00e9")))); len(got) != 1 || !strings.HasPrefix(got[0], "S-ref-key error") {
		t.Errorf("non-ASCII case variants must differ: %v", got)
	}
}
