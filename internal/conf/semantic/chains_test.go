package semantic

import (
	"net/netip"
	"os"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// load imports src and fails the test on error.
func load(t *testing.T, src string) *model.Model {
	t.Helper()
	m, _, err := model.FromFileNoSemantic(src)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	return m
}

// hosts returns every host of m by name, wherever it is declared.
func hosts(m *model.Model) map[string]*model.Host {
	out := map[string]*model.Host{}
	for _, n := range buildIndex(m).order {
		if h, ok := n.v.(*model.Host); ok {
			out[h.Name] = h
		}
	}
	return out
}

// pools returns every pool of m in declaration order.
func pools(m *model.Model) []*model.Pool {
	var out []*model.Pool
	for _, n := range buildIndex(m).order {
		if p, ok := n.v.(*model.Pool); ok {
			out = append(out, p)
		}
	}
	return out
}

// keys renders a chain as "Kind:Key" strings.
func keys(c []Scope) []string {
	var out []string
	for _, s := range c {
		out = append(out, s.Kind.String()+":"+s.Key)
	}
	return out
}

func eq(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("chain:\n got  %q\n want %q", got, want)
	}
}

// A top-level host is placed by its fixed-address (server/mdb.c:735
// find_host_for_network), not by where it is declared; its own chain stops
// at the global scope, which the subnet chain already ran
// (common/execute.c:604-607, server/dhcp.c:2478-2483).
func TestTopLevelHostPlacedByAddress(t *testing.T) {
	m := load(t, `
subnet 10.0.1.0 netmask 255.255.255.0 { }
subnet 10.0.2.0 netmask 255.255.255.0 { }
host a { hardware ethernet 00:00:00:00:00:01; fixed-address 10.0.2.7; }
`)
	h := hosts(m)["a"]
	s, ok := HostSubnet(m, h)
	if !ok || s.Network != netip.MustParseAddr("10.0.2.0") {
		t.Fatalf("HostSubnet = %v, %v", s, ok)
	}
	c, err := Chain(m, h)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, keys(c), []string{
		"global:Global",
		"subnet:Global/Subnet(10.0.2.0 255.255.255.0)#0",
		"host:Global/Host(a)#0",
	})
}

// The most specific subnet wins: find_grouped_subnet scans the shared
// network's subnets narrowest first (server/mdb.c:952,
// server/confpars.c:2722-2746).
func TestHostNarrowestSubnet(t *testing.T) {
	m := load(t, `
subnet 10.0.0.0 netmask 255.255.0.0 { }
subnet 10.0.2.0 netmask 255.255.255.0 { }
host a { hardware ethernet 00:00:00:00:00:01; fixed-address 10.0.2.7; }
`)
	s, ok := HostSubnet(m, hosts(m)["a"])
	if !ok || s.Netmask != netip.MustParseAddr("255.255.255.0") {
		t.Fatalf("HostSubnet = %v, %v", s, ok)
	}
}

// A host in a group in a shared network: the subnet chain runs global ->
// shared network -> subnet; the host chain runs group -> host and stops at
// the shared network, an ancestor of the subnet's group
// (common/execute.c:584-607, the example in its comment).
func TestHostInGroupInSharedNetwork(t *testing.T) {
	m := load(t, `
shared-network lan {
	subnet 10.0.1.0 netmask 255.255.255.0 { }
	group {
		host b { hardware ethernet 00:00:00:00:00:02; fixed-address 10.0.1.9; }
	}
}
`)
	c, err := Chain(m, hosts(m)["b"])
	if err != nil {
		t.Fatal(err)
	}
	eq(t, keys(c), []string{
		"global:Global",
		"shared-network:Global/SharedNetwork(lan)#0",
		"subnet:Global/SharedNetwork(lan)#0/Subnet(10.0.1.0 255.255.255.0)#0",
		"group:Global/SharedNetwork(lan)#0/Group#0",
		"host:Global/SharedNetwork(lan)#0/Group#0/Host(b)#0",
	})
}

// A host that names a group takes that group's scope as its parent
// (server/confpars.c:2184-2199).
func TestHostNamedGroup(t *testing.T) {
	m := load(t, `
group "lab" { }
subnet 10.0.1.0 netmask 255.255.255.0 { }
host c { group "lab"; hardware ethernet 00:00:00:00:00:03; fixed-address 10.0.1.3; }
`)
	c, err := Chain(m, hosts(m)["c"])
	if err != nil {
		t.Fatal(err)
	}
	eq(t, keys(c), []string{
		"global:Global",
		"subnet:Global/Subnet(10.0.1.0 255.255.255.0)#0",
		"group:Global/Group(lab)#0",
		"host:Global/Host(c)#0",
	})
}

// Duplicate group names: after a second same-named group the name finds
// the first, deleted and without a scope (common/memory.c:58-61, :115), so
// the host gets no group (server/confpars.c:2184); a third is registered
// again (common/memory.c:100-104, :115-118). A forward reference does not
// resolve (dhcpd refuses "unknown group").
func TestHostNamedGroupDuplicateAndForward(t *testing.T) {
	m := load(t, `
group "lab" { }
host a { group "lab"; hardware ethernet 00:00:00:00:00:01; fixed-address 10.0.1.1; }
group "lab" { }
subnet 10.0.1.0 netmask 255.255.255.0 { }
host c { group "lab"; hardware ethernet 00:00:00:00:00:03; fixed-address 10.0.1.3; }
host f { group "late"; hardware ethernet 00:00:00:00:00:06; fixed-address 10.0.1.6; }
group "late" { }
group "lab" { }
host d { group "lab"; hardware ethernet 00:00:00:00:00:04; fixed-address 10.0.1.4; }
`)
	c, err := Chain(m, hosts(m)["c"])
	if err != nil {
		t.Fatal(err)
	}
	if got := c[len(c)-2].Kind; got != KindSubnet {
		t.Fatalf("after two groups: %v", keys(c))
	}
	ix := buildIndex(m)
	for h, want := range map[string]string{"a": "Global/Group(lab)#0", "d": "Global/Group(lab)#2"} {
		if g := ix.namedGroup(hosts(m)[h]); g == nil || g.key != want {
			t.Fatalf("host %s: named group %v, want %s", h, g, want)
		}
	}
	if g := ix.namedGroup(hosts(m)["f"]); g != nil {
		t.Fatalf("forward reference resolved to %q", g.key)
	}
	c, err = Chain(m, hosts(m)["f"])
	if err != nil || c[len(c)-1].Kind != KindHost || c[len(c)-2].Kind != KindSubnet {
		t.Fatalf("forward-ref chain %v, %v", keys(c), err)
	}
}

// Classes that may apply are listed once, as conditional, between the pool
// and the host (server/dhcp.c:2269-2276).
func TestClassesConditional(t *testing.T) {
	m := load(t, `
class "k" { match if option vendor-class-identifier = "x"; }
subnet 10.0.1.0 netmask 255.255.255.0 { pool { range 10.0.1.10 10.0.1.20; } }
`)
	p := pools(m)[0]
	c, err := Chain(m, p)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, keys(c), []string{
		"global:Global",
		"subnet:Global/Subnet(10.0.1.0 255.255.255.0)#0",
		"pool:Global/Subnet(10.0.1.0 255.255.255.0)#0/Pool#0",
		"conditional-classes:",
	})
	cl := c[3].Node.([]Scope)
	if len(cl) != 1 || cl[0].Kind != KindClass || cl[0].Key != `Global/Class(k class)#0` {
		t.Fatalf("classes = %v", keys(cl))
	}
}

// A pool's chain: subnet chain, then the pool's own scope, stopping at the
// shared network's group (server/dhcp.c:2260-2266; the pool group is cloned
// from the shared network's, server/confpars.c:1757-1758).
func TestPoolChainInSharedNetwork(t *testing.T) {
	m := load(t, `
shared-network lan {
	subnet 10.0.1.0 netmask 255.255.255.0 { }
	subnet 10.0.2.0 netmask 255.255.255.0 { }
	pool { range 10.0.2.10 10.0.2.20; }
}
`)
	p := pools(m)[0]
	s, ok := PoolSubnet(m, p)
	if !ok || s.Network != netip.MustParseAddr("10.0.2.0") {
		t.Fatalf("PoolSubnet = %v, %v", s, ok)
	}
	c, err := Chain(m, p)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, keys(c), []string{
		"global:Global",
		"shared-network:Global/SharedNetwork(lan)#0",
		"subnet:Global/SharedNetwork(lan)#0/Subnet(10.0.2.0 255.255.255.0)#0",
		"pool:Global/SharedNetwork(lan)#0/Pool#0",
	})
}

// A host whose address lies in no subnet is not placed (dhcpd never
// matches it, server/mdb.c:735-775).
func TestHostOutsideSubnets(t *testing.T) {
	m := load(t, `
subnet 10.0.1.0 netmask 255.255.255.0 { }
host d { hardware ethernet 00:00:00:00:00:04; fixed-address 10.9.9.9; }
host e { hardware ethernet 00:00:00:00:00:05; }
`)
	for _, n := range []string{"d", "e"} {
		h := hosts(m)[n]
		if _, ok := HostSubnet(m, h); ok {
			t.Fatalf("host %s placed", n)
		}
		if _, err := Chain(m, h); err == nil {
			t.Fatalf("Chain(%s): no error", n)
		}
	}
	if _, err := Chain(m, &model.Host{Name: "x"}); err == nil {
		t.Fatal("Chain of a foreign host: no error")
	}
}

// ns10: every host lies in the subnet that holds its fixed-address; 12 in
// .30 and 58 in .40, all top-level, each with a three-scope chain.
func TestNS10HostSubnets(t *testing.T) {
	b, err := os.ReadFile("../../../testdata/conf/ns10-anon.conf")
	if err != nil {
		t.Fatal(err)
	}
	m := load(t, string(b))
	count := map[string]int{}
	for name, h := range hosts(m) {
		s, ok := HostSubnet(m, h)
		if !ok {
			t.Fatalf("host %s not placed", name)
		}
		a := hostAddrs(h)[0]
		if !netip.PrefixFrom(s.Network, maskBits(s.Netmask)).Contains(a) {
			t.Fatalf("host %s: %v not in %v", name, a, s.Network)
		}
		count[s.Network.String()]++
		c, err := Chain(m, h)
		if err != nil || len(c) != 3 || c[2].Kind != KindHost {
			t.Fatalf("host %s chain %v, %v", name, keys(c), err)
		}
	}
	if count["192.168.30.0"] != 12 || count["192.168.40.0"] != 58 || len(count) != 2 {
		t.Fatalf("placement counts %v", count)
	}
	for _, p := range pools(m) {
		if _, err := Chain(m, p); err != nil {
			t.Fatal(err)
		}
	}
}
