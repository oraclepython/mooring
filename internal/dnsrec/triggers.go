package dnsrec

import (
	"sort"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/semantic"
)

// ZonesChanged: the zones holding a desired record that differs between before
// and after for some HostID (added, removed or changed), sorted, unique.
func ZonesChanged(before, after []semantic.DesiredRecord) []string {
	type key struct{ host, zone, name, typ, value string }
	k := func(r semantic.DesiredRecord) key {
		return key{r.HostID, r.Zone, r.Record.Name, r.Record.Type, r.Record.Value}
	}
	b, a := map[key]bool{}, map[key]bool{}
	for _, r := range before {
		b[k(r)] = true
	}
	for _, r := range after {
		a[k(r)] = true
	}
	zones := map[string]bool{}
	for _, r := range before {
		if !a[k(r)] {
			zones[r.Zone] = true
		}
	}
	for _, r := range after {
		if !b[k(r)] {
			zones[r.Zone] = true
		}
	}
	var out []string
	for z := range zones {
		out = append(out, z)
	}
	sort.Strings(out)
	return out
}

// HostFor: the HostID whose desired A value equals ip, or whose desired A name
// equals name (fqdn, case-insensitive, trailing dot optional) or whose first
// label equals name; "" if none.
func HostFor(desired []semantic.DesiredRecord, ip, name string) string {
	n := strings.TrimSuffix(strings.ToLower(name), ".")
	for _, r := range desired {
		if r.Record.Type != "A" {
			continue
		}
		if ip != "" && r.Record.Value == ip {
			return r.HostID
		}
		if n == "" {
			continue
		}
		fq := strings.TrimSuffix(strings.ToLower(r.Record.Name), ".")
		if fq == n || strings.SplitN(fq, ".", 2)[0] == n {
			return r.HostID
		}
	}
	return ""
}
