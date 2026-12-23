package semantic

import (
	"fmt"
	"strings"
	"testing"
)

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

// TestHostOutsideMessage (issue #171): the refusal names the address and the
// declared subnets, at most eight of them.
func TestHostOutsideMessage(t *testing.T) {
	const host = "host h { hardware ethernet 02:00:00:00:00:01; fixed-address 10.9.0.5; }"
	var many strings.Builder
	for i := range 10 {
		fmt.Fprintf(&many, "subnet 10.0.%d.0 netmask 255.255.255.0 { }\n", i)
	}
	for _, c := range []struct{ src, want string }{
		{"subnet 10.0.0.0 netmask 255.255.255.0 { }\nsubnet 10.0.1.0 netmask 255.255.255.128 { }\n",
			"fixed address 10.9.0.5 is in none of the declared subnets (10.0.0.0/24, 10.0.1.0/25)"},
		{"", "fixed address 10.9.0.5 is in no subnet: none is declared"},
		{many.String(), "fixed address 10.9.0.5 is in none of the declared subnets (10.0.0.0/24, 10.0.1.0/24, 10.0.2.0/24, 10.0.3.0/24, 10.0.4.0/24, 10.0.5.0/24, 10.0.6.0/24, 10.0.7.0/24 and 2 more)"},
	} {
		fs := Containment(load(t, c.src+host))
		if len(fs) != 1 || fs[0].Check != CheckHostOutside || fs[0].Msg != c.want {
			t.Errorf("got %+v\nwant %s", fs, c.want)
		}
	}
}

// S-host-scope (issue #25): a host's fixed addresses must lie in the subnet
// (or the shared network's own subnets) the host is declared in.
func TestHostScope(t *testing.T) {
	const a = "subnet 192.0.2.0 netmask 255.255.255.0 {"
	const b = "subnet 198.51.100.0 netmask 255.255.255.0 { }\n"
	const hw = "hardware ethernet 00:11:22:33:44:55; "
	const e = "S-host-scope error S-host-scope:Host(h)/FixedAddress#0"
	cases := []struct {
		name, src string
		want      []string
	}{
		{"inside", a + " host h { " + hw + "fixed-address 192.0.2.5; } }", nil},
		{"foreign subnet", b + a + " host h { " + hw + "fixed-address 198.51.100.5; } }", []string{e + "[0]"}},
		{"in no subnet", a + " host h { " + hw + "fixed-address 203.0.113.5; } }", nil},
		{"global", b + a + " }\nhost h { " + hw + "fixed-address 198.51.100.5; }", nil},
		{"group in subnet", b + a + " group { host h { " + hw + "fixed-address 198.51.100.5; } } }", []string{e + "[0]"}},
		{"two inside", a + " host h { " + hw + "fixed-address 192.0.2.5, 192.0.2.6; } }", nil},
		{"one outside", b + a + " host h { " + hw + "fixed-address 192.0.2.5, 198.51.100.5; } }", []string{e + "[1]"}},
		{"sibling subnet", "shared-network s { " + a + " host h { " + hw + "fixed-address 198.51.100.5; } } " + b + "}", []string{e + "[0]"}},
		{"directly in shared network", "shared-network s { " + a + " } " + b + " host h { " + hw + "fixed-address 198.51.100.5; } }", nil},
		{"netmask edge in", "subnet 192.0.2.0 netmask 255.255.255.128 { host h { " + hw + "fixed-address 192.0.2.127; } }\nsubnet 192.0.2.128 netmask 255.255.255.128 { }", nil},
		{"netmask edge out", "subnet 192.0.2.0 netmask 255.255.255.128 { host h { " + hw + "fixed-address 192.0.2.128; } }\nsubnet 192.0.2.128 netmask 255.255.255.128 { }", []string{e + "[0]"}},
		{"host name", a + " host h { " + hw + "fixed-address h.example.com; } }", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			for _, f := range Containment(load(t, c.src)) {
				if f.Check == CheckHostScope {
					got = append(got, ids([]Finding{f})...)
					for _, w := range []string{"h", f.Msg} {
						if !strings.Contains(f.Msg, w) {
							t.Errorf("message %q lacks %q", f.Msg, w)
						}
					}
				}
			}
			eq(t, got, c.want)
		})
	}
}
