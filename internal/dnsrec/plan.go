// Package dnsrec decides which DNS actions bring a zone in line with the
// applied DHCP config. It is pure: no I/O, deterministic.
package dnsrec

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/miekg/dns"

	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/dnsclient"
)

// Lease is what Plan needs to know about a DHCP lease.
type Lease struct {
	Address string // dotted quad
	Name    string // host name from the lease, may be ""
	Active  bool
	EndedAt time.Time // zero when Active
	MAC     string
}

// Owned is a record Mooring manages (ruling 15d-2); the store keeps the same fields.
type Owned struct{ Zone, Name, Type, Value, HostID string }

// PlanInput is everything Plan needs for one zone.
type PlanInput struct {
	Zone     string
	Desired  []semantic.DesiredRecord // this zone's
	Owned    []Owned                  // this zone's
	Observed []dnsclient.Record       // AXFR result, or per-name results in degraded mode
	Leases   []Lease
	Now      time.Time
	Grace    time.Duration // the stored dynamic_grace_minutes
	// DynamicCleanup is the stored dynamic_cleanup_enabled: false reports a
	// past-grace dyn- record (dynamic_leftover) instead of removing it.
	DynamicCleanup bool
	PerName        bool     // degraded: never emit unattributed
	Reserved       []string // every reserved (fixed) address of the applied model, all zones; filled by the runner
}

// Action is one planned step.
type Action struct {
	Kind   string            // "write" | "overwrite" | "remove" | "report"
	Reason string            // a finding kind
	HostID string            // reservation id when attributable, else ""
	Old    *dnsclient.Record // overwrite/remove/report: the observed record
	New    *dnsclient.Record // write/overwrite: the desired record (with its TTL)
	// Present (write only) holds observed RRs at New's name+type that stay;
	// empty means the RRset must not exist (Absent prerequisite).
	Present []dnsclient.Record
	MAC     string // reserved_name_conflict only
}

// Action kinds.
const (
	KindWrite     = "write"
	KindOverwrite = "overwrite"
	KindRemove    = "remove"
	KindReport    = "report"
)

// Reasons used by Plan (finding kinds).
const (
	ReasonMissing     = "missing_written"
	ReasonWrong       = "wrong_overwritten"
	ReasonLeftover    = "leftover_removed"
	ReasonDynMismatch = "dynamic_mismatch"
	ReasonDynLeftover = "dynamic_leftover_removed"
	// ReasonDynLeftoverKept is the report of a leftover while the clean-up is off.
	ReasonDynLeftoverKept = "dynamic_leftover"
	ReasonReservedName    = "reserved_name_conflict"
	ReasonUnattributed    = "unattributed"
)

type nt struct{ name, typ string }

// Plan returns the actions for one zone, sorted by (Old or New).Name, Type, Value.
func Plan(in PlanInput) []Action {
	var obs []dnsclient.Record
	for _, r := range in.Observed {
		if (r.Type == "A" || r.Type == "PTR") && HostRecord(in.Zone, r.Name) {
			obs = append(obs, r)
		}
	}
	obsBy := map[nt][]dnsclient.Record{}
	for _, r := range obs {
		k := nt{r.Name, r.Type}
		obsBy[k] = append(obsBy[k], r)
	}
	desBy := map[nt][]semantic.DesiredRecord{}
	for _, d := range in.Desired {
		k := nt{d.Record.Name, d.Record.Type}
		desBy[k] = append(desBy[k], d)
	}
	activeBy := map[string]Lease{}
	for _, l := range in.Leases {
		if l.Active {
			if p, ok := activeBy[l.Address]; !ok || l.MAC < p.MAC {
				activeBy[l.Address] = l
			}
		}
	}

	var out []Action
	for k, ds := range desBy {
		slices.SortFunc(ds, func(a, b semantic.DesiredRecord) int { return cmp.Compare(a.Record.Value, b.Record.Value) })
		desVals := map[string]bool{}
		for _, d := range ds {
			desVals[d.Record.Value] = true
		}
		have := map[string]bool{}
		var present, extra []dnsclient.Record
		for _, o := range obsBy[k] {
			if have[o.Value] {
				continue
			}
			have[o.Value] = true
			if desVals[o.Value] {
				present = append(present, o)
			} else {
				extra = append(extra, o)
			}
		}
		slices.SortFunc(present, cmpRec)
		slices.SortFunc(extra, cmpRec)
		var missing []semantic.DesiredRecord
		for _, d := range ds {
			if !have[d.Record.Value] {
				missing = append(missing, d)
			}
		}
		reasonFor := func(x dnsclient.Record, def string) (string, string) {
			if x.Type == "A" {
				if l, ok := activeBy[x.Value]; ok {
					return ReasonReservedName, l.MAC
				}
			}
			return def, ""
		}
		n := min(len(extra), len(missing))
		for i := 0; i < n; i++ {
			why, mac := reasonFor(extra[i], ReasonWrong)
			out = append(out, Action{Kind: KindOverwrite, Reason: why, HostID: missing[i].HostID,
				Old: rp(extra[i]), New: rp(missing[i].Record), MAC: mac})
		}
		for _, m := range missing[n:] {
			out = append(out, Action{Kind: KindWrite, Reason: ReasonMissing, HostID: m.HostID,
				New: rp(m.Record), Present: slices.Clone(present)})
		}
		for _, e := range extra[n:] {
			why, mac := reasonFor(e, ReasonWrong)
			out = append(out, Action{Kind: KindRemove, Reason: why, HostID: ds[0].HostID, Old: rp(e), MAC: mac})
		}
	}

	owned := map[string]string{}
	for _, o := range in.Owned {
		owned[o.Name+"\x00"+o.Type+"\x00"+o.Value] = o.HostID
	}
	for _, r := range obs {
		if _, ok := desBy[nt{r.Name, r.Type}]; ok {
			continue
		}
		if host, ok := owned[r.Name+"\x00"+r.Type+"\x00"+r.Value]; ok {
			out = append(out, Action{Kind: KindRemove, Reason: ReasonLeftover, HostID: host, Old: rp(r)})
			continue
		}
		if addr, ok := dynAddress(r, in.Leases); ok && !slices.Contains(in.Reserved, addr) {
			if _, act := activeBy[addr]; act {
				if matchesDyn(r, addr) {
					continue
				}
				out = append(out, Action{Kind: KindReport, Reason: ReasonDynMismatch, Old: rp(r)})
				continue
			}
			// Only records named dyn-<address> are removal candidates; any
			// other record on a lease address is reported, never removed.
			if matchesDyn(r, addr) {
				var latest time.Time
				seen := false
				for _, l := range in.Leases {
					if l.Address == addr {
						seen = true
						if l.EndedAt.After(latest) {
							latest = l.EndedAt
						}
					}
				}
				if seen && latest.Add(in.Grace).After(in.Now) {
					continue
				}
				// No lease data at all: never remove on absence of evidence.
				if seen || len(in.Leases) > 0 {
					if !in.DynamicCleanup {
						out = append(out, Action{Kind: KindReport, Reason: ReasonDynLeftoverKept, Old: rp(r)})
						continue
					}
					out = append(out, Action{Kind: KindRemove, Reason: ReasonDynLeftover, Old: rp(r)})
					continue
				}
			}
		}
		if !in.PerName {
			out = append(out, Action{Kind: KindReport, Reason: ReasonUnattributed, Old: rp(r)})
		}
	}

	slices.SortStableFunc(out, func(a, b Action) int { return cmpRec(*key(a), *key(b)) })
	return out
}

func key(a Action) *dnsclient.Record {
	if a.Old != nil {
		return a.Old
	}
	return a.New
}

func cmpRec(a, b dnsclient.Record) int {
	return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Value, b.Value))
}

func rp(r dnsclient.Record) *dnsclient.Record { return &r }

// dynLabel returns the dyn-a-b-c-d label for an address.
func dynLabel(addr string) string { return "dyn-" + strings.ReplaceAll(addr, ".", "-") }

// HostRecord reports whether name is a host record Mooring may manage in zone: strictly below the zone apex, with no "_" label (DNS-SD, SRV).
func HostRecord(zone, name string) bool {
	z, n := dns.Fqdn(zone), dns.Fqdn(name)
	if !dns.IsSubDomain(z, n) || dns.CountLabel(n) <= dns.CountLabel(z) {
		return false
	}
	for _, l := range dns.SplitDomainName(n) {
		if strings.HasPrefix(l, "_") {
			return false
		}
	}
	return true
}

func firstLabel(s string) string {
	l, _, _ := strings.Cut(s, ".")
	return l
}

// isDyn reports whether label is dyn-<a>-<b>-<c>-<d> with decimal parts.
func isDyn(label string) bool {
	rest, ok := strings.CutPrefix(label, "dyn-")
	if !ok {
		return false
	}
	parts := strings.Split(rest, "-")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
		for _, c := range p {
			if c < '0' || c > '9' {
				return false
			}
		}
	}
	return true
}

// ptrAddress decodes d.c.b.a.in-addr.arpa. into a.b.c.d.
func ptrAddress(name string) (string, bool) {
	rest, ok := strings.CutSuffix(name, ".in-addr.arpa.")
	if !ok {
		return "", false
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 4 {
		return "", false
	}
	for _, p := range parts {
		if _, err := strconv.ParseUint(p, 10, 8); err != nil {
			return "", false
		}
	}
	return fmt.Sprintf("%s.%s.%s.%s", parts[3], parts[2], parts[1], parts[0]), true
}

func isLeaseAddr(a string, leases []Lease) bool {
	return slices.ContainsFunc(leases, func(l Lease) bool { return l.Address == a })
}

// dynAddress decides whether r looks like a dynamic-lease record and returns its address.
func dynAddress(r dnsclient.Record, leases []Lease) (string, bool) {
	switch r.Type {
	case "A":
		if isDyn(firstLabel(r.Name)) || isLeaseAddr(r.Value, leases) {
			return r.Value, true
		}
	case "PTR":
		addr, ok := ptrAddress(r.Name)
		if ok && (isLeaseAddr(addr, leases) || isDyn(firstLabel(r.Value))) {
			return addr, true
		}
	}
	return "", false
}

func matchesDyn(r dnsclient.Record, addr string) bool {
	if r.Type == "A" {
		return firstLabel(r.Name) == dynLabel(addr)
	}
	return firstLabel(r.Value) == dynLabel(addr)
}
