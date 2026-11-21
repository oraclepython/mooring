package semantic

import (
	"net/netip"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// CheckDDNSZone is the DDNS zone check (C6).
const CheckDDNSZone CheckID = "S-ddns-zone"

const (
	srcDDNSFwd = "server/ddns.c:248-298 (forward name is ddns-hostname + \".\" + ddns-domainname, defaults server/dhcpd.c:68-74: " +
		"host-name, domain-name; the host declaration name under use-host-decl-names); the update needs a declared zone " +
		"(common/dns.c find_cached_zone, :2554/:2792) or it fails silently at runtime"
	srcDDNSRev = "server/ddns.c:425-470 (reverse name is the reversed address + ddns-rev-domainname, default \"in-addr.arpa.\", " +
		"server/dhcpd.c:74); the update needs a declared zone (common/dns.c find_cached_zone, :2554/:2792) or it fails silently at runtime"
)

// DDNSZones checks, for every subnet holding reservations, that with
// DDNS on each reserved host's forward name and reverse name fall under a
// declared zone. dhcpd would otherwise skip the update with only a log
// line, so Mooring reports it (spec §2.2, an error). It gives one finding
// per subnet and direction, in declaration order. A host whose name dhcpd
// takes from the client (no ddns-hostname, host-name or use-host-decl-names
// at configuration time) is judged by its domain alone.
func DDNSZones(m *model.Model) []Finding {
	zones := map[string]bool{}
	subPath := map[*model.Subnet]string{}
	var subs []*model.Subnet
	walk(m, func(v *visit) {
		switch it := v.it.(type) {
		case *model.Zone:
			zones[dnsName(it.Name)] = true
		case *model.Subnet:
			subPath[it] = v.path
			subs = append(subs, it)
		}
	}, func(*visit) {})
	covered := func(name string) bool {
		for n := name; n != ""; {
			if zones[n] {
				return true
			}
			_, rest, ok := strings.Cut(n, ".")
			if !ok {
				return false
			}
			n = rest
		}
		return false
	}
	bad := map[*model.Subnet][3]bool{} // forward, reverse missing, no domain
	for _, f := range facts(m) {
		sub, ok := HostSubnet(m, f.h)
		if !ok || len(f.addrs) == 0 {
			continue
		}
		eff, err := Effective(m, f.h)
		if err != nil || !ddnsOn(eff) {
			continue
		}
		b := bad[sub]
		dom := dnsName(eff["ddns-domainname"].Value)
		if dom == "" {
			dom = dnsName(eff["dhcp.domain-name"].Value)
		}
		name := dom
		if h := strings.Trim(eff["ddns-hostname"].Value, `"`); h != "" && dom != "" {
			name = dnsName(h + "." + dom)
		}
		switch {
		case dom == "":
			b[2] = true
		case !covered(name):
			b[0] = true
		}
		rev := dnsName(eff["ddns-rev-domainname"].Value)
		if eff["ddns-rev-domainname"].Value == "" {
			rev = "in-addr.arpa"
		}
		for _, a := range f.addrs {
			ip, err := netip.ParseAddr(a)
			if err != nil || !ip.Is4() {
				continue
			}
			o := ip.As4()
			n := strings.Join([]string{strconv.Itoa(int(o[3])), strconv.Itoa(int(o[2])), strconv.Itoa(int(o[1])), strconv.Itoa(int(o[0])), rev}, ".")
			if !covered(n) {
				b[1] = true
			}
		}
		bad[sub] = b
	}
	var out []Finding
	for _, s := range subs {
		b := bad[s]
		if b[2] {
			out = append(out, Finding{ID: string(CheckDDNSZone) + ":" + subPath[s] + "/domain", Check: CheckDDNSZone, Severity: Error,
				Path: subPath[s], Msg: "DDNS is on but no domain is set, so forward updates are skipped", Source: srcDDNSFwd})
		}
		if b[0] {
			out = append(out, Finding{ID: string(CheckDDNSZone) + ":" + subPath[s] + "/forward", Check: CheckDDNSZone, Severity: Error,
				Path: subPath[s], Msg: "DDNS is on but a reserved host's forward name falls under no declared zone", Source: srcDDNSFwd})
		}
		if b[1] {
			out = append(out, Finding{ID: string(CheckDDNSZone) + ":" + subPath[s] + "/reverse", Check: CheckDDNSZone, Severity: Error,
				Path: subPath[s], Msg: "DDNS is on but a reserved host's reverse name falls under no declared zone", Source: srcDDNSRev})
		}
	}
	return out
}

// ddnsOn reports whether eff turns DDNS updates on: ddns-updates not off
// (on by default) and ddns-update-style set and not none (dhcpd's default
// is none, server/dhcpd.c:1261).
func ddnsOn(eff map[string]Value) bool {
	if v, ok := eff["ddns-updates"]; ok && v.Value != "on" && v.Value != "true" {
		return false
	}
	st, ok := eff["ddns-update-style"]
	return ok && st.Value != "none"
}

// dnsName lowercases s, strips quotes and the trailing dot.
func dnsName(s string) string {
	return strings.TrimSuffix(strings.ToLower(strings.Trim(s, `"`)), ".")
}
