package semantic

import (
	"fmt"
	"testing"
)

const dnsHead = "ddns-update-style standard;\nupdate-static-leases on;\nkey k { algorithm hmac-sha256; secret \"c2VjcmV0\"; }\n" +
	"zone wired.example. { primary 192.0.2.1; key k; }\nzone 0.10.in-addr.arpa. { primary 192.0.2.1; key k; }\n"

func hostBlock(name, body string) string {
	return "host " + name + " { hardware ethernet 00:11:22:33:44:55; " + body + " }\n"
}

func recs(t *testing.T, src string) ([]string, []string) {
	t.Helper()
	d, u, err := DNSDesired(load(t, src))
	if err != nil {
		t.Fatal(err)
	}
	var a, b []string
	for _, r := range d {
		a = append(a, fmt.Sprintf("%t %s %s %s %d", r.HostID != "", r.Zone, r.Record.Name, r.Record.Type+" "+r.Record.Value, r.Record.TTL))
	}
	for _, x := range u {
		b = append(b, x.Name+": "+x.Reason)
	}
	return a, b
}

const oneSub = "subnet 10.0.0.0 netmask 255.255.0.0 { ddns-domainname \"wired.example\"; ddns-hostname \"h1\"; %s }\n"

func sub(body string) string { return fmt.Sprintf(oneSub, body) }

func TestDNSDesiredOne(t *testing.T) {
	a, u := recs(t, dnsHead+sub(hostBlock("h1", "fixed-address 10.0.1.5;")))
	eq(t, a, []string{
		"true 0.10.in-addr.arpa. 5.1.0.10.in-addr.arpa. PTR h1.wired.example. 3600",
		"true wired.example. h1.wired.example. A 10.0.1.5 3600",
	})
	eq(t, u, nil)
}

func TestDNSDesiredTwoAddrs(t *testing.T) {
	a, u := recs(t, dnsHead+sub(hostBlock("h1", "fixed-address 10.0.1.5, 10.0.1.6;")))
	if len(a) != 4 || len(u) != 0 {
		t.Fatalf("%q %q", a, u)
	}
}

func TestDNSDesiredZonesPerSubnet(t *testing.T) {
	src := dnsHead + "zone wifi.example. { primary 192.0.2.1; key k; }\n" +
		"subnet 10.0.0.0 netmask 255.255.255.0 { ddns-domainname \"wired.example\"; ddns-hostname \"a\"; host a { hardware ethernet 00:11:22:33:44:01; fixed-address 10.0.0.5; } }\n" +
		"subnet 10.0.1.0 netmask 255.255.255.0 { ddns-domainname \"wifi.example\"; ddns-hostname \"b\"; host b { hardware ethernet 00:11:22:33:44:02; fixed-address 10.0.1.5; } }\n"
	a, u := recs(t, src)
	eq(t, a, []string{
		"true 0.10.in-addr.arpa. 5.0.0.10.in-addr.arpa. PTR a.wired.example. 3600",
		"true 0.10.in-addr.arpa. 5.1.0.10.in-addr.arpa. PTR b.wifi.example. 3600",
		"true wifi.example. b.wifi.example. A 10.0.1.5 3600",
		"true wired.example. a.wired.example. A 10.0.0.5 3600",
	})
	eq(t, u, nil)
}

func TestDNSDesiredUntracked(t *testing.T) {
	cases := []struct {
		name, src string
		wantRecs  int
		want      string
	}{
		{"no fixed", dnsHead + sub(hostBlock("h1", "")), 0, "h1: no fixed address"},
		{"name", dnsHead + sub(hostBlock("h1", "fixed-address foo.example.com;")), 0, "h1: fixed address is a name"},
		{"mixed", dnsHead + sub(hostBlock("h1", "fixed-address 10.0.1.5, foo.example.com;")), 2, "h1: fixed address is a name"},
		{"expr", dnsHead + sub(hostBlock("h1", "ddns-hostname = concat(\"a\", \"b\"); fixed-address 10.0.1.5;")), 0, "h1: computed at run time"},
		{"hostname unset", dnsHead + "subnet 10.0.0.0 netmask 255.255.0.0 { ddns-domainname \"wired.example\"; " + hostBlock("h1", "fixed-address 10.0.1.5;") + "}\n", 0, "h1: computed at run time"},
		{"ddns off", dnsHead + sub(hostBlock("h1", "ddns-updates off; fixed-address 10.0.1.5;")), 0, "h1: DDNS off"},
		{"static leases off", dnsHead + sub(hostBlock("h1", "update-static-leases off; fixed-address 10.0.1.5;")), 0, "h1: DDNS off"},
		{"ddns off, static leases computed", dnsHead + sub(hostBlock("h1", "ddns-updates off; update-static-leases = concat(\"o\", \"n\"); fixed-address 10.0.1.5;")), 0, "h1: DDNS off"},
		{"no domain", dnsHead + "subnet 10.0.0.0 netmask 255.255.0.0 { ddns-hostname \"h1\"; " + hostBlock("h1", "fixed-address 10.0.1.5;") + "}\n", 0, "h1: no zone covers the name"},
		{"reverse uncovered", "ddns-update-style standard;\nupdate-static-leases on;\nzone wired.example. { primary 192.0.2.1; }\n" + sub(hostBlock("h1", "fixed-address 10.0.1.5;")), 1, "h1: no zone covers the name"},
		{"forward uncovered", "ddns-update-style standard;\nupdate-static-leases on;\nzone 0.10.in-addr.arpa. { primary 192.0.2.1; }\n" + sub(hostBlock("h1", "fixed-address 10.0.1.5;")), 1, "h1: no zone covers the name"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, u := recs(t, c.src)
			if len(a) != c.wantRecs {
				t.Fatalf("records %q", a)
			}
			eq(t, u, []string{c.want})
		})
	}
}

func TestDNSDesiredLongestZone(t *testing.T) {
	src := "ddns-update-style standard;\nupdate-static-leases on;\nzone example. { primary 192.0.2.1; }\nzone wired.example. { primary 192.0.2.1; }\nzone 10.in-addr.arpa. { primary 192.0.2.1; }\n" +
		sub(hostBlock("h1", "fixed-address 10.0.1.5;"))
	d, _, _ := DNSDesired(load(t, src))
	for _, r := range d {
		if r.Record.Type == "A" && r.Zone != "wired.example." {
			t.Fatalf("zone %s", r.Zone)
		}
	}
	if len(d) != 2 {
		t.Fatal(d)
	}
}

func TestDNSDesiredTTL(t *testing.T) {
	for _, c := range []struct {
		body string
		want uint32
	}{{"ddns-ttl 600;", 600}, {"default-lease-time 1800;", 900}, {"default-lease-time 86400;", 3600}, {"", 3600}} {
		d, _, err := DNSDesired(load(t, dnsHead+sub(c.body+hostBlock("h1", "fixed-address 10.0.1.5;"))))
		if err != nil || len(d) != 2 || d[0].Record.TTL != c.want || d[1].Record.TTL != c.want {
			t.Fatalf("%q: %v %v", c.body, d, err)
		}
	}
}

func TestDNSDesiredHostnameOverride(t *testing.T) {
	d, _, _ := DNSDesired(load(t, dnsHead+sub(hostBlock("old-name", "ddns-hostname \"new\"; fixed-address 10.0.1.5;"))))
	if len(d) != 2 || d[1].Record.Name != "new.wired.example." {
		t.Fatal(d)
	}
}

func TestDNSDesiredOff(t *testing.T) {
	d, u, err := DNSDesired(load(t, "update-static-leases on;\n"+sub(hostBlock("h1", "fixed-address 10.0.1.5;"))))
	if err != nil || len(d) != 0 || len(u) != 0 {
		t.Fatal(d, u, err)
	}
}

func TestDNSZones(t *testing.T) {
	z := DNSZones(load(t, dnsHead))
	if len(z) != 2 || z[0] != (ZoneConf{"0.10.in-addr.arpa.", "192.0.2.1", "k"}) || z[1] != (ZoneConf{"wired.example.", "192.0.2.1", "k"}) {
		t.Fatalf("%v", z)
	}
}

func TestFixedAddresses(t *testing.T) {
	// DDNS off and a name-fixed host: still every IPv4 literal, sorted, unique.
	src := "subnet 10.0.0.0 netmask 255.255.0.0 { }\n" +
		hostBlock("h2", "fixed-address 10.0.1.6, 10.0.1.5;") +
		"host h3 { hardware ethernet 00:11:22:33:44:66; fixed-address 10.0.1.5, example.org; }\n"
	eq(t, FixedAddresses(load(t, src)), []string{"10.0.1.5", "10.0.1.6"})
}
