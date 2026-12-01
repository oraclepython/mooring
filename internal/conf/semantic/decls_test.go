package semantic

import (
	"os"
	"testing"
)

// peerUse is a pool naming failover peer "p", so S-peer-unused stays out
// of the way.
const peerUse = `subnet 10.0.0.0 netmask 255.255.255.0 { pool { failover peer "p"; range 10.0.0.10 10.0.0.20; } }
`

// peerOf is failover peer "p" with body.
func peerOf(body string) string { return `failover peer "p" { ` + body + " }\n" }

// The failover peer declarations dhcpd -t refuses (probe 2026-12-01): no
// peer address; a primary (the default role, the last role statement
// winning) without split or hba, or without a non-zero mclt; a secondary
// with split or hba. It accepts no address, no max-response-delay or
// max-unacked-updates, a secondary with mclt or load balance max seconds.
func TestPeerIncomplete(t *testing.T) {
	const bad = "S-peer-incomplete error S-peer-incomplete:Global/FailoverPeer(p)#0"
	cases := []struct {
		name, body string
		bad        bool
	}{
		{"primary full", "primary; address 10.0.0.1; port 647; peer address 10.0.0.2; peer port 647; max-response-delay 60; max-unacked-updates 10; mclt 3600; split 128; load balance max seconds 3;", false},
		{"primary minimal", "primary; peer address 10.0.0.2; mclt 3600; split 128;", false},
		{"primary hba", "primary; peer address 10.0.0.2; mclt 3600; hba ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00;", false},
		{"primary split 0", "primary; peer address 10.0.0.2; mclt 3600; split 0;", false},
		{"no role is primary", "peer address 10.0.0.2; mclt 3600; split 128;", false},
		{"secondary minimal", "secondary; peer address 10.0.0.2;", false},
		{"secondary mclt", "secondary; peer address 10.0.0.2; mclt 3600;", false},
		{"secondary load balance", "secondary; peer address 10.0.0.2; load balance max seconds 3;", false},
		{"primary then secondary", "primary; secondary; peer address 10.0.0.2;", false},
		{"no peer address", "primary; address 10.0.0.1; mclt 3600; split 128;", true},
		{"empty", "", true},
		{"primary no split", "primary; peer address 10.0.0.2; mclt 3600;", true},
		{"primary load balance only", "primary; peer address 10.0.0.2; mclt 3600; load balance max seconds 3;", true},
		{"primary no mclt", "primary; peer address 10.0.0.2; split 128;", true},
		{"primary mclt 0", "primary; peer address 10.0.0.2; mclt 0; split 128;", true},
		{"no role no split", "peer address 10.0.0.2;", true},
		{"secondary then primary", "secondary; primary; peer address 10.0.0.2;", true},
		{"secondary split", "secondary; peer address 10.0.0.2; split 128;", true},
		{"secondary hba", "secondary; peer address 10.0.0.2; hba ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00;", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var want []string
			if c.bad {
				want = []string{bad}
			}
			eq(t, ids(Declarations(load(t, peerOf(c.body)+peerUse))), want)
		})
	}
}

// Two failover peers of one name, wherever declared (global scope or a
// shared network): dhcpd -t refuses the file ("redeclaration of failover
// peer"). Names compare by exact bytes, so "p" and "P" are two peers.
func TestPeerDup(t *testing.T) {
	const sec = "secondary; peer address 10.0.0.2;"
	dup := "S-peer-dup error S-peer-dup:Global/FailoverPeer(p)#1"
	eq(t, ids(Declarations(load(t, peerOf(sec)+peerOf(sec)+peerUse))), []string{dup})
	eq(t, ids(Declarations(load(t, peerOf(sec)+`failover peer "P" { `+sec+" }\n"+peerUse+
		`subnet 10.1.0.0 netmask 255.255.255.0 { pool { failover peer "P"; range 10.1.0.10 10.1.0.20; } }`))), nil)
	eq(t, ids(Declarations(load(t, peerOf(sec)+"shared-network sn { "+peerOf(sec)+peerUse+"}\n"))),
		[]string{"S-peer-dup error S-peer-dup:Global/SharedNetwork(sn)#0/FailoverPeer(p)#0"})
}

// A class with both match and spawn with sets its submatch twice: dhcpd -t
// refuses ("can't override existing submatch/spawn"). match if is not a
// submatch.
func TestClassSubmatch(t *testing.T) {
	eq(t, ids(Declarations(load(t, `class "c" { match hardware; spawn with hardware; }`))),
		[]string{`S-class-submatch error S-class-submatch:Global/Class(c class)#0`})
	for _, ok := range []string{
		`class "c" { match hardware; }`,
		`class "c" { spawn with hardware; }`,
		`class "c" { match if exists user-class; spawn with hardware; }`,
	} {
		eq(t, ids(Declarations(load(t, ok))), nil)
	}
}

// A subclass of a class with no match or spawn with is never matched:
// dhcpd looks subclasses up through the class's submatch and accepts the
// file (probe 2026-12-01). A warning.
func TestSubclassDead(t *testing.T) {
	const dead = `S-subclass-dead warning S-subclass-dead:Subclass(c 01:00:00:5e:00:53:01)`
	sub := "\nsubclass \"c\" 1:00:00:5e:00:53:01;\n"
	eq(t, ids(Declarations(load(t, `class "c" { match if exists user-class; }`+sub))), []string{dead})
	eq(t, ids(Declarations(load(t, `class "c" { }`+sub))), []string{dead})
	eq(t, ids(Declarations(load(t, `class "c" { match hardware; }`+sub))), nil)
	eq(t, ids(Declarations(load(t, `class "c" { spawn with hardware; }`+sub))), nil)
}

// ns10 has no failover peer or class: Declarations finds nothing on it.
func TestNS10Declarations(t *testing.T) {
	b, err := os.ReadFile("../../../testdata/conf/ns10-anon.conf")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, ids(Declarations(load(t, string(b)))), nil)
}
