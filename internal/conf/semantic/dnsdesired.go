package semantic

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/dnsclient"
)

const (
	srcDDNSTTL = "server/ddns.c:397-421, includes/dhcpd.h:865-869 (TTL is ddns-ttl; else min(default-lease-time/2, 3600) " +
		"for a literal default-lease-time; else DEFAULT_DDNS_TTL = MAX_DEFAULT_DDNS_TTL = 3600), dhcpd 4.4.3-P1"
	maxDDNSTTL = 3600
)

// Reasons a reserved host's records are not tracked.
const (
	reasonNoFixed   = "no fixed address"
	reasonNameFixed = "fixed address is a name"
	reasonComputed  = "computed at run time"
	reasonDDNSOff   = "DDNS off"
	reasonNoZone    = "no zone covers the name"
)

// DesiredRecord is one A or PTR record a reservation should have.
type DesiredRecord struct {
	HostID string           // model.Host.ID (the reservation's entity id)
	Record dnsclient.Record // Name/Value fqdn, lower case, trailing dot; A value dotted quad
	Zone   string           // the declared zone holding it, fqdn lower case with trailing dot
}

// Untracked is a reserved host whose records Mooring cannot compute.
type Untracked struct{ HostID, Name, Reason string }

// ZoneConf is one zone block of the config.
type ZoneConf struct{ Name, Primary, KeyName string }

// dnsTTL is the TTL dhcpd gives the host's records (srcDDNSTTL); comp is
// true when an expression decides it.
func dnsTTL(eff map[string]Value) (ttl uint32, comp bool) {
	if v, ok := eff["ddns-ttl"]; ok {
		if v.Computed {
			return maxDDNSTTL, true
		}
		if n, err := strconv.ParseUint(strings.TrimSpace(v.Value), 10, 32); err == nil {
			return uint32(n), false
		}
	}
	if v, ok := eff["default-lease-time"]; ok {
		if v.Computed {
			return maxDDNSTTL, true
		}
		if n, err := strconv.ParseUint(strings.TrimSpace(v.Value), 10, 32); err == nil {
			return uint32(min(n/2, maxDDNSTTL)), false
		}
	}
	return maxDDNSTTL, false
}

// DNSDesired computes the A and PTR records every reserved host should
// have, with the declared zone holding each, and the hosts it cannot
// compute (reasons above). With DDNS off globally both are empty. Output
// is sorted by zone, name, type, value; untracked by name, reason. The
// error is an Effective failure, wrapped with the host name.
func DNSDesired(m *model.Model) ([]DesiredRecord, []Untracked, error) {
	if !globalDDNS(m) {
		return nil, nil, nil
	}
	zones := map[string]bool{}
	walk(m, func(v *visit) {
		if z, ok := v.it.(*model.Zone); ok {
			zones[dnsName(z.Name)] = true
		}
	}, func(*visit) {})
	var out []DesiredRecord
	var un []Untracked
	for _, f := range facts(m) {
		bad := func(reason string) { un = append(un, Untracked{f.h.ID, f.h.Name, reason}) }
		if !f.fa {
			bad(reasonNoFixed)
			continue
		}
		nameFixed := false
		for _, it := range f.h.Body {
			if fa, ok := it.(*model.FixedAddress); ok {
				for _, a := range fa.Addrs {
					if _, ok := a.(model.Addr); !ok {
						nameFixed = true
					}
				}
			}
		}
		if nameFixed {
			bad(reasonNameFixed)
			if len(f.addrs) == 0 {
				continue // not placed in a subnet; Effective would refuse
			}
		}
		eff, err := Effective(m, f.h)
		if err != nil {
			return nil, nil, fmt.Errorf("host %s: %w", f.h.Name, err)
		}
		d := hostDDNSOf(f, eff)
		// A computed value decides first; an unset ddns-hostname means
		// dhcpd takes the client's name, so it is computed too, but only
		// when DDNS is on for the host (a closed gate is the better reason).
		if d.computed != "" || (d.skip == "" && (d.ttlComp || d.hostname == "")) {
			bad(reasonComputed)
			continue
		}
		if d.skip != "" {
			bad(d.skip)
			continue
		}
		if d.domain == "" {
			bad(reasonNoZone)
			continue
		}
		uncovered := false
		fz, ok := coveringZone(zones, d.fwd)
		if !ok {
			uncovered = true
		}
		var v4 []string
		for _, a := range f.addrs {
			if strings.Contains(a, ".") {
				v4 = append(v4, a)
			}
		}
		if ok {
			for _, a := range v4 {
				out = append(out, DesiredRecord{f.h.ID, dnsclient.Record{Name: d.fwd + ".", Type: "A", Value: a, TTL: d.ttl}, fz + "."})
			}
		}
		for _, rn := range d.revs {
			rz, ok := coveringZone(zones, rn)
			if !ok {
				uncovered = true
				continue
			}
			out = append(out, DesiredRecord{f.h.ID, dnsclient.Record{Name: rn + ".", Type: "PTR", Value: d.fwd + ".", TTL: d.ttl}, rz + "."})
		}
		if uncovered {
			bad(reasonNoZone)
		}
	}
	slices.SortFunc(out, func(a, b DesiredRecord) int {
		return cmp.Or(cmp.Compare(a.Zone, b.Zone), cmp.Compare(a.Record.Name, b.Record.Name),
			cmp.Compare(a.Record.Type, b.Record.Type), cmp.Compare(a.Record.Value, b.Record.Value))
	})
	slices.SortFunc(un, func(a, b Untracked) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Reason, b.Reason))
	})
	return out, un, nil
}

// DNSZones lists the zone blocks of the config with their primary and key
// names, sorted by name.
func DNSZones(m *model.Model) []ZoneConf {
	var out []ZoneConf
	walk(m, func(v *visit) {
		z, ok := v.it.(*model.Zone)
		if !ok {
			return
		}
		zc := ZoneConf{Name: dnsName(z.Name) + "."}
		for _, it := range z.Body {
			p, ok := it.(*model.Param)
			if !ok || len(p.Args) == 0 {
				continue
			}
			switch p.Name {
			case "primary":
				zc.Primary = strings.Trim(p.Args[0].Canonical(), `"`)
			case "key":
				zc.KeyName = strings.Trim(p.Args[0].Canonical(), `"`)
			}
		}
		out = append(out, zc)
	}, func(*visit) {})
	slices.SortFunc(out, func(a, b ZoneConf) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// FixedAddresses is every IPv4 literal fixed address of every host in m,
// tracked by DNSDesired or not; sorted and unique.
func FixedAddresses(m *model.Model) []string {
	set := map[string]bool{}
	for _, f := range facts(m) {
		for _, a := range f.addrs {
			if strings.Contains(a, ".") {
				set[a] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for a := range set {
		out = append(out, a)
	}
	slices.Sort(out)
	return out
}
