package api

import (
	"cmp"
	"net/netip"
	"slices"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/store"
)

// span is an inclusive run of IPv4 addresses as numbers.
type span struct{ lo, hi uint32 }

// spanOf is the span of r: one address when High is not set; false for a
// range that is not IPv4 or whose High is below Low.
func spanOf(r *model.Range) (span, bool) {
	if !r.Low.Is4() {
		return span{}, false
	}
	lo := r.Low.As4()
	l := uint32(lo[0])<<24 | uint32(lo[1])<<16 | uint32(lo[2])<<8 | uint32(lo[3])
	if !r.High.Is4() {
		return span{l, l}, true
	}
	hi := r.High.As4()
	h := uint32(hi[0])<<24 | uint32(hi[1])<<16 | uint32(hi[2])<<8 | uint32(hi[3])
	if h < l {
		return span{}, false
	}
	return span{l, h}, true
}

// distinct is the number of different addresses in ss: overlapping and
// adjacent spans are merged, so an address counts once.
func distinct(ss []span) int {
	s := slices.Clone(ss)
	slices.SortFunc(s, func(a, b span) int { return cmp.Compare(a.lo, b.lo) })
	var n uint64
	var cur span
	open := false
	for _, x := range s {
		switch {
		case !open:
			cur, open = x, true
		case uint64(x.lo) <= uint64(cur.hi)+1:
			cur.hi = max(cur.hi, x.hi)
		default:
			n += uint64(cur.hi) - uint64(cur.lo) + 1
			cur = x
		}
	}
	if open {
		n += uint64(cur.hi) - uint64(cur.lo) + 1
	}
	return int(n)
}

// subnetUsage counts, per subnet id of m: size (addresses in the prefix),
// pool (distinct addresses in the ranges of the subnet body and of its
// pools; ranges that overlap count once), reserved (distinct fixed addresses of the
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
		var spans []span
		for _, it := range n.Body {
			switch x := it.(type) {
			case *model.Range:
				if sp, ok := spanOf(x); ok {
					spans = append(spans, sp)
				}
			case *model.Pool:
				for _, pi := range x.Body {
					if r, ok := pi.(*model.Range); ok {
						if sp, ok := spanOf(r); ok {
							spans = append(spans, sp)
						}
					}
				}
			}
		}
		u["pool"] = distinct(spans)
		out[n.ID] = u
	}
	return out
}
