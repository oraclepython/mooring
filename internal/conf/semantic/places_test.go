package semantic

import (
	"net/netip"
	"testing"
)

func TestPlaces(t *testing.T) {
	m := load(t, `
subnet 10.0.0.0 netmask 255.255.255.0 { pool { range 10.0.0.10 10.0.0.20; } }
subnet 10.0.1.0 netmask 255.255.255.0 { range 10.0.1.5; }
host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.2; }
host b { hardware ethernet 00:11:22:33:44:56; fixed-address 10.0.1.2; }
group g { shared-network sn { subnet 10.0.2.0 netmask 255.255.255.0 { } } }
`)
	subs, rs, hs, nets := Places(m)
	var got []string
	for _, s := range subs {
		got = append(got, s.Path+" | "+s.ID)
	}
	for _, r := range rs {
		got = append(got, r.ID+" "+r.Low.String()+"-"+r.High.String())
	}
	for _, h := range hs {
		got = append(got, h.Path+" | "+h.ID+" "+h.Host.Name)
	}
	const s0, s1 = "Global/Subnet(10.0.0.0 255.255.255.0)#0", "Global/Subnet(10.0.1.0 255.255.255.0)#0"
	for _, n := range nets {
		got = append(got, n.Path+" | "+n.ID+" "+n.Network.Name)
	}
	const s2 = "Global/Group(g)#0/SharedNetwork(sn)#0/Subnet(10.0.2.0 255.255.255.0)#0"
	eq(t, got, []string{
		s0 + " | " + s0, s1 + " | " + s1, s2 + " | " + s2,
		s0 + "/Range#0 10.0.0.10-10.0.0.20", s1 + "/Range#0 10.0.1.5-10.0.1.5",
		"Global/Host(a)#0 | Host(a) a", "Global/Host(b)#0 | Host(b) b",
		"Global/Group(g)#0/SharedNetwork(sn)#0 | Global/Group(g)#0/SharedNetwork(sn)#0 sn",
	})
	if rs[1].High != netip.MustParseAddr("10.0.1.5") {
		t.Fatal("High of a one-address range must equal Low")
	}
}
