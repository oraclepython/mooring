package semantic

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// The containment checks. S-subnet-mask, S-range-outside, S-pool-overlap,
// S-sharednet-empty and S-pool-no-range are refusals of dhcpd;
// S-host-outside (C1) and S-subnet-overlap (C8) are
// dhcpres rules over files dhcpd accepts silently or with only a log line.
const (
	CheckSubnetMask     CheckID = "S-subnet-mask"
	CheckRangeOutside   CheckID = "S-range-outside"
	CheckHostOutside    CheckID = "S-host-outside"
	CheckHostUnresolved CheckID = "S-host-unresolved"
	CheckHostScope      CheckID = "S-host-scope"
	CheckSubnetOverlap  CheckID = "S-subnet-overlap"
	CheckPoolOverlap    CheckID = "S-pool-overlap"
	CheckShareEmpty     CheckID = "S-sharednet-empty"
	CheckPoolNoRange    CheckID = "S-pool-no-range"
)

// The cites of the containment checks.
const (
	srcSubnetMask = "server/confpars.c:2818-2830 (parse_subnet_declaration: \"bad subnet number/mask combination\"; dhcpd refuses the file)"
	srcRangeNet   = "server/mdb.c:824-835 (new_address_range: \"bad range, address not in subnet\"; dhcpd exits)"
	srcRangeShare = "server/confpars.c:3833-3843 (parse_address_range: \"address range not on network\"; dhcpd refuses the file)"
	srcHost       = "dhcpres C1; dhcpd accepts it silently and never offers the address (server/mdb.c:756-776 find_host_for_network)"
	srcHostScope  = "dhcpd accepts it silently: it places the host by its fixed address (server/mdb.c find_host_for_network) but evaluates the host's options in the scope it is declared in (server/dhcp.c ack_lease, execute_statements_in_scope on the host's group); issue #25"
	srcHostName   = "dhcpres C1; dhcpd resolves a host name by DNS when it uses the host (server/mdb.c:748-754)"
	srcSubnetOv   = "dhcpres C8; dhcpd accepts it and only logs \"subnet overlaps subnet\" (server/mdb.c:996)"
	srcShareEmpty = "server/confpars.c:2656 (parse_shared_net_declaration: \"empty shared-network decl\"; dhcpd refuses the file)"
	srcPoolRange  = "server/confpars.c:1910 (parse_pool_statement: \"Pool declaration with no address range.\"; dhcpd refuses the file)"
	srcPoolOv     = "dhcpres C3; dhcpd refuses the file: \"lease is declared twice\" (server/mdb.c:908-912)"
)

// ipv4Range is one range statement with its bounds in order.
type ipv4Range struct {
	path, id string
	low, top uint32
}

// subnetAt is one subnet with its path and the shared network holding it
// directly (nil when none).
type subnetAt struct {
	path  string
	id    string
	s     *model.Subnet
	share *visit
}

// Containment checks that each subnet's number fits its mask, each shared
// network declares a subnet, each pool a range, each range lies in its
// subnet, each host's fixed addresses lie in declared subnets
// (C1), and that no two subnets (C8) and no two ranges (C3) overlap.
// Findings come in declaration order: per-item checks first, then the
// overlapping pairs.
func Containment(m *model.Model) []Finding {
	var out []Finding
	add := func(c CheckID, sev Severity, path, id, msg, src string) {
		out = append(out, Finding{ID: string(c) + ":" + id, Check: c, Severity: sev, Path: path, Msg: msg, Source: src})
	}
	var subnets []subnetAt
	var ranges []ipv4Range
	var hosts []*visit
	walk(m, func(v *visit) {
		switch it := v.it.(type) {
		case *model.Subnet:
			var share *visit
			if isA[*model.SharedNetwork](v.up) {
				share = v.up
			}
			subnets = append(subnets, subnetAt{v.path, v.id, it, share})
			if u32(it.Network)&u32(it.Netmask) != u32(it.Network) {
				add(CheckSubnetMask, Error, v.path, v.id, "subnet number has bits outside its netmask", srcSubnetMask)
			}
		case *model.Range:
			r := ipv4Range{path: v.path, id: v.id, low: u32(it.Low), top: u32(it.Low)}
			if it.High.IsValid() {
				r.top = u32(it.High)
			}
			if r.top < r.low {
				r.low, r.top = r.top, r.low
			}
			ranges = append(ranges, r)
			if s, src := rangeSubnet(v, it.Low, subnets); s == nil || !inNet(r.low, s) || !inNet(r.top, s) {
				add(CheckRangeOutside, Error, v.path, v.id, "range is not inside its subnet", src)
			}
		case *model.Host:
			hosts = append(hosts, v)
		case *model.SharedNetwork:
			// Only its own subnets count: a subnet in a group inside it is
			// a shared network of its own (S-subnet-group-sharednet).
			if !slices.ContainsFunc(it.Body, func(x model.SharedNetworkItem) bool { _, ok := x.(*model.Subnet); return ok }) {
				add(CheckShareEmpty, Error, v.path, v.id, "shared network declares no subnet", srcShareEmpty)
			}
		case *model.Pool:
			if !slices.ContainsFunc(it.Body, func(x model.PoolItem) bool { _, ok := x.(*model.Range); return ok }) {
				add(CheckPoolNoRange, Error, v.path, v.id, "pool declares no range", srcPoolRange)
			}
		}
	}, func(*visit) {})
	for _, hv := range hosts {
		seen := 0
		host := hv.it.(*model.Host)
		var declSub *model.Subnet
		var declShare *visit
		for p := hv.up; p != nil && declSub == nil && declShare == nil; p = p.up {
			switch x := p.it.(type) {
			case *model.Subnet:
				declSub = x
			case *model.SharedNetwork:
				declShare = p
			}
		}
		for _, it := range host.Body {
			fa, ok := it.(*model.FixedAddress)
			if !ok {
				continue
			}
			seg := fmt.Sprintf("/%s#%d", model.Segment(fa), seen)
			path := hv.path + seg
			seen++
			for i, a := range fa.Addrs {
				id := fmt.Sprintf("%s%s[%d]", hv.id, seg, i)
				ip, ok := a.(model.Addr)
				switch {
				case !ok:
					add(CheckHostUnresolved, Warning, path, id, "fixed-address is a host name; placement can't be checked without DNS", srcHostName)
				case !inAnySubnet(u32(ip.IP), subnets):
					add(CheckHostOutside, Error, path, id, outsideMsg(ip.IP, subnets), srcHost)
				case declSub != nil && !inNet(u32(ip.IP), declSub):
					add(CheckHostScope, Error, path, id, fmt.Sprintf("host %s is declared in subnet %s but its fixed address %s is not in that subnet; declare it in its own subnet or at global",
						host.Name, strings.Replace(model.SubnetKey(declSub), "_", "/", 1), ip.IP), srcHostScope)
				case declShare != nil && !inShare(u32(ip.IP), declShare, subnets):
					add(CheckHostScope, Error, path, id, fmt.Sprintf("host %s is declared in shared network %s but its fixed address %s is in none of its subnets; declare it in its own subnet or at global",
						host.Name, declShare.it.(*model.SharedNetwork).Name, ip.IP), srcHostScope)
				}
			}
		}
	}
	for i, a := range subnets {
		for _, b := range subnets[i+1:] {
			if inNet(u32(a.s.Network), b.s) || inNet(u32(b.s.Network), a.s) {
				add(CheckSubnetOverlap, Error, b.path, a.id+"|"+b.id, "subnet overlaps an earlier subnet", srcSubnetOv)
			}
		}
	}
	for i, a := range ranges {
		for _, b := range ranges[i+1:] {
			if a.low <= b.top && b.low <= a.top {
				add(CheckPoolOverlap, Error, b.path, a.id+"|"+b.id, "range overlaps an earlier range", srcPoolOv)
			}
		}
	}
	return out
}

// rangeSubnet returns the subnet a range at v belongs to, with the cite of
// the check that applies: the enclosing subnet, or for a pool directly in
// a shared network the first subnet of that network holding low, declared
// before the pool (server/confpars.c:3829-3836); nil when there is none.
func rangeSubnet(v *visit, low netip.Addr, subnets []subnetAt) (*model.Subnet, string) {
	up := v.up
	if isA[*model.Pool](up) {
		up = up.up
	}
	if s, ok := up.it.(*model.Subnet); ok {
		return s, srcRangeNet
	}
	for _, s := range subnets {
		if s.share == up && inNet(u32(low), s.s) {
			return s.s, srcRangeNet
		}
	}
	return nil, srcRangeShare
}

// inShare reports whether a lies in one of the subnets held directly by the
// shared network at share.
func inShare(a uint32, share *visit, subnets []subnetAt) bool {
	for _, s := range subnets {
		if s.share == share && inNet(a, s.s) {
			return true
		}
	}
	return false
}

// inAnySubnet reports whether a lies in one of subnets.
func inAnySubnet(a uint32, subnets []subnetAt) bool {
	for _, s := range subnets {
		if inNet(a, s.s) {
			return true
		}
	}
	return false
}

// outsideMsg says that ip lies in no declared subnet, and names up to eight
// of them (issue #171).
func outsideMsg(ip netip.Addr, subnets []subnetAt) string {
	if len(subnets) == 0 {
		return fmt.Sprintf("fixed address %s is in no subnet: none is declared", ip)
	}
	const limit = 8
	var names []string
	for _, s := range subnets[:min(limit, len(subnets))] {
		names = append(names, strings.Replace(model.SubnetKey(s.s), "_", "/", 1))
	}
	more := ""
	if n := len(subnets) - limit; n > 0 {
		more = fmt.Sprintf(" and %d more", n)
	}
	return fmt.Sprintf("fixed address %s is in none of the declared subnets (%s%s)", ip, strings.Join(names, ", "), more)
}

// inNet reports whether a lies in s, as dhcpd's subnet_number test does.
func inNet(a uint32, s *model.Subnet) bool {
	return a&u32(s.Netmask) == u32(s.Network)
}

// u32 returns an IPv4 address as a number (0 for anything else).
func u32(a netip.Addr) uint32 {
	if !a.Is4() {
		return 0
	}
	b := a.As4()
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}
