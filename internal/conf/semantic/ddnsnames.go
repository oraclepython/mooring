package semantic

import (
	"net/netip"
	"strconv"
	"strings"
)

// hostDDNS is what dhcpd would use for one reserved host's DNS update.
type hostDDNS struct {
	stop     bool     // a gate is computed or closed: nothing more is known
	skip     string   // "" or why no update: "DDNS off"
	computed string   // first parameter set by an expression that decides the outcome, "" if none
	domain   string   // forward domain, dnsName form ("" = none)
	hostname string   // ddns-hostname, dnsName form ("" = dhcpd takes the client's name)
	fwd      string   // forward name (the domain alone when hostname is empty), "" when unknown or no domain
	fwdKnown bool     // the forward name is decided (not computed)
	revs     []string // reverse names, one per IPv4 fixed address, in address order
	revKnown bool
	ttl      uint32 // effective ddns-ttl, see dnsTTL
	ttlComp  bool   // ddns-ttl or default-lease-time is an expression
}

// hostDDNSOf computes the names dhcpd would use for host f with effective
// parameters eff. The gates (ddns-updates, update-static-leases) are
// judged first: a literal gate that turns DDNS off (an unset
// update-static-leases is off) sets skip and stops, even if the other gate
// is computed; otherwise a computed gate sets computed and stops.
func hostDDNSOf(f hostFacts, eff map[string]Value) hostDDNS {
	var r hostDDNS
	note := func(k string) {
		if r.computed == "" {
			r.computed = k
		}
	}
	updates, static := eff["ddns-updates"], eff["update-static-leases"]
	if (!updates.Computed && !ddnsOn(eff)) || (!static.Computed && !isTrue(static)) {
		r.skip, r.stop = "DDNS off", true
		return r
	}
	for _, k := range []string{"ddns-updates", "update-static-leases"} {
		if eff[k].Computed {
			note(k)
		}
	}
	if r.computed != "" {
		r.stop = true
		return r
	}
	r.fwdKnown = true
	dom := dnsName(eff["ddns-domainname"].Value)
	switch {
	case eff["ddns-domainname"].Computed:
		note("ddns-domainname")
		r.fwdKnown = false
	case dom == "" && eff["dhcp.domain-name"].Computed:
		note("dhcp.domain-name")
		r.fwdKnown = false
	case dom == "":
		dom = dnsName(eff["dhcp.domain-name"].Value)
	}
	if r.fwdKnown && eff["ddns-hostname"].Computed && dom != "" {
		note("ddns-hostname")
		r.fwdKnown = false
	}
	r.domain = dom
	if r.fwdKnown {
		r.hostname = dnsName(eff["ddns-hostname"].Value)
		r.fwd = dom
		if r.hostname != "" && dom != "" {
			r.fwd = r.hostname + "." + dom
		}
	}
	r.revKnown = !eff["ddns-rev-domainname"].Computed
	if !r.revKnown {
		note("ddns-rev-domainname")
	} else {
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
			r.revs = append(r.revs, strings.Join([]string{strconv.Itoa(int(o[3])), strconv.Itoa(int(o[2])), strconv.Itoa(int(o[1])), strconv.Itoa(int(o[0])), rev}, "."))
		}
	}
	r.ttl, r.ttlComp = dnsTTL(eff)
	return r
}

// coveringZone returns the longest declared zone (zones holds dnsName
// forms) that is name or a parent of it.
func coveringZone(zones map[string]bool, name string) (string, bool) {
	for n := name; n != ""; {
		if zones[n] {
			return n, true
		}
		_, rest, ok := strings.Cut(n, ".")
		if !ok {
			return "", false
		}
		n = rest
	}
	return "", false
}
