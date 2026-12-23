package semantic

import (
	"strings"
	"testing"
)

// TestDDNSClientNames (issue #149): each case was run against dhcpd 4.4.3-P1
// with clients sending line breaks, except the reservation and computed ones.
func TestDDNSClientNames(t *testing.T) {
	const (
		on    = "ddns-update-style standard;\n"
		pool  = "subnet 10.0.0.0 netmask 255.255.255.0 { pool { range 10.0.0.10 10.0.0.20; } }\n"
		named = `ddns-hostname = concat("dyn-", binary-to-ascii(10, 8, "-", leased-address));` + "\n"
		deny  = "deny client-updates;\n"
		both  = `option host-name ~= "[\n\r]" or option fqdn.fqdn ~= "[\n\r]"`
		class = lineBreakGuard + "\n"
		ifg   = "if " + both + " { ddns-updates off; }\n"
		host  = "host h { hardware ethernet 02:00:00:00:00:01; fixed-address 10.0.0.5; }\n"
		plain = "subnet 10.0.0.0 netmask 255.255.255.0 { }\n"
		onSub = "subnet 10.0.0.0 netmask 255.255.255.0 { ddns-updates on; range 10.0.0.10 10.0.0.20; }\n"
	)
	for _, c := range []struct{ name, src, where string }{
		{"DDNS off", pool, ""},
		{"pool", on + pool, "(a pool of subnet 10.0.0.0/24)"},
		{"range without a pool", on + onSub, "(the range of subnet 10.0.0.0/24)"},
		{"no dynamic range", on + plain, ""},
		{"ddns-updates off", on + "ddns-updates off;\n" + pool, ""},
		{"named, client updates allowed", on + named + pool, "(a pool of subnet 10.0.0.0/24)"},
		{"named, client updates denied", on + named + deny + pool, ""},
		{"named, client updates ignored", on + named + "ignore client-updates;\n" + pool, ""},
		{"denied, not named", on + deny + pool, "(a pool of subnet 10.0.0.0/24)"},
		{"named after the client", on + "ddns-hostname = option host-name;\n" + deny + pool, "(a pool of subnet 10.0.0.0/24)"},
		{"class guard", on + class + pool, ""},
		{"class guard, on in the subnet", on + class + onSub, ""},
		{"if guard", on + ifg + pool, ""},
		{"if guard undone by the subnet", on + ifg + onSub, "(the range of subnet 10.0.0.0/24)"},
		{"guard without the domain part", on + strings.Replace(class, "fqdn.fqdn", "fqdn.hostname", 1) + pool, "(a pool of subnet 10.0.0.0/24)"},
		{"guard for both at once only", on + strings.Replace(class, " or ", " and ", 1) + pool, "(a pool of subnet 10.0.0.0/24)"},
		{"guard for another character", on + strings.Replace(class, `[\n\r]`, "[x]", 1) + pool, "(a pool of subnet 10.0.0.0/24)"},
		{"guard that leaves DDNS on", on + strings.Replace(class, "updates off", "updates on", 1) + pool, "(a pool of subnet 10.0.0.0/24)"},
		{"reservation, static leases off", on + plain + host, ""},
		{"reservation", on + "update-static-leases on;\n" + plain + host, "(reservation h)"},
		{"both", on + "update-static-leases on;\n" + pool + host, "(a pool of subnet 10.0.0.0/24 and 1 more)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fs := DDNSClientNames(load(t, c.src))
			if c.where == "" {
				if len(fs) != 0 {
					t.Errorf("unexpected: %+v", fs)
				}
				return
			}
			if len(fs) != 1 || fs[0].Severity != Warning || !strings.Contains(fs[0].Msg, c.where) || !strings.Contains(fs[0].Msg, lineBreakGuard) {
				t.Errorf("got %+v, want %s", fs, c.where)
			}
		})
	}
}

// TestLineBreakGuardKeepsRecords: a guard turns DDNS off only for a client
// that sends a line break, so what Mooring expects of the others stays.
func TestLineBreakGuardKeepsRecords(t *testing.T) {
	body := sub(hostBlock("h1", "fixed-address 10.0.1.5;"))
	want, un := recs(t, dnsHead+body)
	if len(want) != 2 || len(un) != 0 {
		t.Fatalf("%q %q", want, un)
	}
	const cond = `if option host-name ~= "[\n\r]" or option fqdn.fqdn ~= "[\n\r]" { ddns-updates off; }` + "\n"
	for _, guard := range []string{lineBreakGuard + "\n", cond} {
		got, un := recs(t, dnsHead+guard+body)
		eq(t, got, want)
		eq(t, un, nil)
	}
	// Any other conditional statement keeps its effect.
	if got, _ := recs(t, dnsHead+strings.Replace(cond, "host-name", "user-class", 1)+body); len(got) != 0 {
		t.Errorf("another if is taken for a guard: %q", got)
	}
}
