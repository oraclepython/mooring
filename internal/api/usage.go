package api

import (
	"net/netip"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/store"
)

// rangeSize is the number of addresses in r: 1 when High is not set.
func rangeSize(r *model.Range) int {
	if !r.Low.Is4() {
		return 0
	}
	if !r.High.Is4() {
		return 1
	}
	lo, hi := r.Low.As4(), r.High.As4()
	l := uint32(lo[0])<<24 | uint32(lo[1])<<16 | uint32(lo[2])<<8 | uint32(lo[3])
	h := uint32(hi[0])<<24 | uint32(hi[1])<<16 | uint32(hi[2])<<8 | uint32(hi[3])
	if h < l {
		return 0
	}
	return int(h-l) + 1
}

// subnetUsage counts, per subnet id of m: size (addresses in the prefix),
// pool (addresses in the ranges of the subnet body and of its pools; ranges
// that overlap are counted twice), reserved (distinct fixed addresses of the
// hosts of m inside the prefix) and leased (leases of the subnet that are
// not over at now).
func subnetUsage(m *model.Model, leases []store.LeaseRow, now time.Time) map[string]map[string]int {
	out := map[string]map[string]int{}
	if m == nil {
		return out
	}
	var fixed []netip.Addr
	for _, h := range findHosts(m) {
		for _, it := range h.host.Body {
			if fa, ok := it.(*model.FixedAddress); ok {
				for _, v := range fa.Addrs {
					if a, err := netip.ParseAddr(v.Canonical()); err == nil {
						fixed = append(fixed, a)
					}
				}
			}
		}
	}
	leased := map[string]int{}
	for _, l := range leases {
		if l.Ends == nil || l.Ends.After(now) {
			leased[l.SubnetID]++
		}
	}
	for _, sa := range findSubnets(m) {
		n := sa.subnet
		u := map[string]int{"size": 0, "pool": 0, "reserved": 0, "leased": leased[n.ID]}
		pfx, hasPrefix := prefixOf(n)
		if hasPrefix {
			u["size"] = 1 << (32 - pfx.Bits())
			seen := map[netip.Addr]bool{}
			for _, a := range fixed {
				if pfx.Contains(a) && !seen[a] {
					seen[a] = true
					u["reserved"]++
				}
			}
		}
		for _, it := range n.Body {
			switch x := it.(type) {
			case *model.Range:
				u["pool"] += rangeSize(x)
			case *model.Pool:
				for _, pi := range x.Body {
					if r, ok := pi.(*model.Range); ok {
						u["pool"] += rangeSize(r)
					}
				}
			}
		}
		out[n.ID] = u
	}
	return out
}
