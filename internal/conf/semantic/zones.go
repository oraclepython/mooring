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
// declared zone. DDNS is on when the global ddns-update-style is set and
// not none (globalDDNS); a reserved host counts only when its effective
// update-static-leases is true (server/ddns.c:234-245). dhcpd would otherwise skip the update with only a log
// line, so Mooring reports it (spec §2.2, an error). It gives one finding
// per subnet and direction, in declaration order. A host whose name dhcpd
// takes from the client (no ddns-hostname, host-name or use-host-decl-names
// at configuration time) is judged by its domain alone.
func DDNSZones(m *model.Model) []Finding {
	zones := map[string]bool{}
	subPath := map[*model.Subnet]string{}
	subID := map[*model.Subnet]string{}
	var subs []*model.Subnet
	walk(m, func(v *visit) {
		switch it := v.it.(type) {
		case *model.Zone:
			zones[dnsName(it.Name)] = true
		case *model.Subnet:
			subPath[it] = v.path
			subID[it] = v.id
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
	if !globalDDNS(m) {
		return nil
	}
	computed := map[*model.Subnet]string{} // subnet -> first computed parameter its hosts read
	bad := map[*model.Subnet][3]bool{}     // forward, reverse missing, no domain
	for _, f := range facts(m) {
		sub, ok := HostSubnet(m, f.h)
		if !ok || len(f.addrs) == 0 {
			continue
		}
		eff, err := Effective(m, f.h)
		if err != nil {
			continue
		}
		// A computed value is reported only when the outcome depends on it:
		// the gates first, then the forward and reverse names.
		var comp string
		note := func(k string) {
			if comp == "" {
				comp = k
			}
		}
		for _, k := range []string{"ddns-updates", "update-static-leases"} {
			if eff[k].Computed {
				note(k)
			}
		}
		if comp != "" {
			computed[sub] = firstNonEmpty(computed[sub], comp)
			continue
		}
		if !ddnsOn(eff) || !isTrue(eff["update-static-leases"]) {
			continue
		}
		b := bad[sub]
		fwdKnown := true
		dom := dnsName(eff["ddns-domainname"].Value)
		switch {
		case eff["ddns-domainname"].Computed:
			note("ddns-domainname")
			fwdKnown = false
		case dom == "" && eff["dhcp.domain-name"].Computed:
			note("dhcp.domain-name")
			fwdKnown = false
		case dom == "":
			dom = dnsName(eff["dhcp.domain-name"].Value)
		}
		if fwdKnown && eff["ddns-hostname"].Computed && dom != "" {
			note("ddns-hostname")
			fwdKnown = false
		}
		if fwdKnown {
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
		}
		revKnown := !eff["ddns-rev-domainname"].Computed
		if !revKnown {
			note("ddns-rev-domainname")
		}
		if comp != "" {
			computed[sub] = firstNonEmpty(computed[sub], comp)
		}
		if !revKnown {
			bad[sub] = b
			continue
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
			out = append(out, Finding{ID: string(CheckDDNSZone) + ":" + subID[s] + "/domain", Check: CheckDDNSZone, Severity: Error,
				Path: subPath[s], Msg: "DDNS is on but no domain is set, so forward updates are skipped", Source: srcDDNSFwd})
		}
		if b[0] {
			out = append(out, Finding{ID: string(CheckDDNSZone) + ":" + subID[s] + "/forward", Check: CheckDDNSZone, Severity: Error,
				Path: subPath[s], Msg: "DDNS is on but a reserved host's forward name falls under no declared zone", Source: srcDDNSFwd})
		}
		if b[1] {
			out = append(out, Finding{ID: string(CheckDDNSZone) + ":" + subID[s] + "/reverse", Check: CheckDDNSZone, Severity: Error,
				Path: subPath[s], Msg: "DDNS is on but a reserved host's reverse name falls under no declared zone", Source: srcDDNSRev})
		}
		if name, ok := computed[s]; ok {
			out = append(out, Finding{ID: string(CheckComputedParam) + ":" + subID[s] + "/" + string(CheckDDNSZone), Check: CheckComputedParam, Severity: Warning,
				Path: subPath[s], Msg: string(CheckDDNSZone) + " cannot decide: " + name + " is set by an expression that dhcpd computes at run time", Source: srcComputed})
		}
	}
	return out
}

// firstNonEmpty returns a, or b when a is empty.
func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// globalDDNS reports whether ddns-update-style, read from the global
// scope only, is set and not none. dhcpd reads it once at startup from the
// root group (server/dhcpd.c:1250-1261; default none); a value in any other
// scope is ignored. The last global statement wins (supersede).
func globalDDNS(m *model.Model) bool {
	st := ""
	for _, it := range m.Global.Body {
		if p, ok := it.(*model.Param); ok && p.Name == "ddns-update-style" && len(p.Args) > 0 {
			st = joinValues("", p.Args)
		}
	}
	return st != "" && st != "none"
}

// ddnsOn reports whether eff leaves DDNS updates on: ddns-updates not off
// (on by default).
func ddnsOn(eff map[string]Value) bool {
	v, ok := eff["ddns-updates"]
	return !ok || isTrue(v)
}

// isTrue reports whether a boolean statement's value is true (on or true).
// A fixed-address host's lease is static, and dhcpd skips its DNS update
// unless update-static-leases is true for it (server/ddns.c:234-245).
func isTrue(v Value) bool { return v.Value == "on" || v.Value == "true" }

// dnsName lowercases s, strips quotes and the trailing dot.
func dnsName(s string) string {
	return strings.TrimSuffix(strings.ToLower(strings.Trim(s, `"`)), ".")
}
