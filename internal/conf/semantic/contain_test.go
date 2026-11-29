package semantic

import "testing"

// Containment: S-subnet-mask and S-range-outside are dhcpd refusals
// (probes mask, range, poolsh), C1/C8 are silent or a warning in dhcpd
// (probes host, subov, subeq), C3 is "lease declared twice" (probe poolov).
func TestContainment(t *testing.T) {
	const s0 = "Global/Subnet(10.0.0.0 255.255.255.0)#0"
	cases := []struct {
		name, src string
		want      []string
	}{
		{"mask", `subnet 10.0.0.1 netmask 255.255.255.0 { }`,
			[]string{"S-subnet-mask error S-subnet-mask:Global/Subnet(10.0.0.1 255.255.255.0)#0"}},
		{"range", `subnet 10.0.0.0 netmask 255.255.255.0 { range 10.0.0.10 10.0.1.20; }`,
			[]string{"S-range-outside error S-range-outside:" + s0 + "/Range#0"}},
		{"pool range", `subnet 10.0.0.0 netmask 255.255.255.0 { pool { range 10.0.1.10; } }`,
			[]string{"S-range-outside error S-range-outside:" + s0 + "/Range#0"}},
		{"shared pool", `shared-network s { subnet 10.0.0.0 netmask 255.255.255.0 { } pool { range 10.9.0.10 10.9.0.20; } }`,
			[]string{"S-range-outside error S-range-outside:Global/SharedNetwork(s)#0/Range#0"}},
		{"host", "subnet 10.0.0.0 netmask 255.255.255.0 { }\nhost h { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5, 10.5.0.5; }",
			[]string{"S-host-outside error S-host-outside:Host(h)/FixedAddress#0[1]"}},
		{"host name", "subnet 10.0.0.0 netmask 255.255.255.0 { }\nhost h { hardware ethernet 00:11:22:33:44:55; fixed-address h.example.com; }",
			[]string{"S-host-unresolved warning S-host-unresolved:Host(h)/FixedAddress#0[0]"}},
		{"subnet overlap", "subnet 10.0.0.0 netmask 255.255.0.0 { }\nsubnet 10.0.1.0 netmask 255.255.255.0 { }",
			[]string{"S-subnet-overlap error S-subnet-overlap:Global/Subnet(10.0.0.0 255.255.0.0)#0|Global/Subnet(10.0.1.0 255.255.255.0)#0"}},
		{"pool overlap", `subnet 10.0.0.0 netmask 255.255.255.0 { pool { range 10.0.0.10 10.0.0.20; } range 10.0.0.20; }`,
			[]string{"S-pool-overlap error S-pool-overlap:" + s0 + "/Range#0|" + s0 + "/Range#1"}},
		{"empty shared network", `shared-network s { }`,
			[]string{"S-sharednet-empty error S-sharednet-empty:Global/SharedNetwork(s)#0"}},
		{"shared network with a pool only", `shared-network s { pool { range 10.0.0.10; } }`,
			[]string{"S-sharednet-empty error S-sharednet-empty:Global/SharedNetwork(s)#0", "S-range-outside error S-range-outside:Global/SharedNetwork(s)#0/Range#0"}},
		{"pool without range", `subnet 10.0.0.0 netmask 255.255.255.0 { pool { } }`,
			[]string{"S-pool-no-range error S-pool-no-range:" + s0 + "/Pool#0"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { eq(t, ids(Containment(load(t, c.src))), c.want) })
	}
}
