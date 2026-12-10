package ns10

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
)

// Name is the profile's name, its key in model.Profiles.
const Name = "ns10"

// The site's DNS servers and client VLANs.
var (
	AdGuard     = netip.MustParseAddr("192.168.10.6")
	Technitium  = netip.MustParseAddr("192.168.10.10")
	ClientVLANs = []netip.Prefix{netip.MustParsePrefix("192.168.30.0/24"), netip.MustParsePrefix("192.168.40.0/24")}
)

// AdsSuffix names the twin of a host: host X and host X+AdsSuffix.
const AdsSuffix = "ads"

// Doc is the profile's data in the revision document.
type Doc struct {
	Subnets map[string]Ranges `json:"subnets"` // key: canonical API subnet key
	// Conflicts holds, by subnet id, the old-key entries that differ from
	// the id entry of the same subnet: ignored by every check and effect,
	// reported by Check, kept by Encode under their old key in subnets until
	// the subnet's ranges are written again (#31).
	Conflicts map[string]Conflict `json:"-"`
}

// Conflict is an ignored entry stored under an old subnet key.
type Conflict struct {
	Key    string
	Ranges Ranges
}

// Ranges are one subnet's static and reservation ranges.
type Ranges struct {
	Static      *Range `json:"static_range,omitempty"`
	Reservation *Range `json:"reservation_range,omitempty"`
}

// Range is an inclusive IPv4 range; its JSON form is "a.b.c.d-e.f.g.h".
// First > Last is representable so the checks can report it.
type Range struct{ First, Last netip.Addr }

const errRange = "range must be <first>-<last> (IPv4)"

// ParseRange parses "first-last" (IPv4 only).
func ParseRange(s string) (Range, error) {
	a, b, ok := strings.Cut(s, "-")
	if !ok {
		return Range{}, errors.New(errRange)
	}
	first, err1 := netip.ParseAddr(a)
	last, err2 := netip.ParseAddr(b)
	if err1 != nil || err2 != nil || !first.Is4() || !last.Is4() {
		return Range{}, errors.New(errRange)
	}
	return Range{first, last}, nil
}

// Contains reports whether a lies in r.
func (r Range) Contains(a netip.Addr) bool {
	return a.Is4() && r.First.Compare(a) <= 0 && a.Compare(r.Last) <= 0
}

// String is "first-last".
func (r Range) String() string { return r.First.String() + "-" + r.Last.String() }

// MarshalText implements encoding.TextMarshaler.
func (r Range) MarshalText() ([]byte, error) { return []byte(r.String()), nil }

// UnmarshalText implements encoding.TextUnmarshaler.
func (r *Range) UnmarshalText(b []byte) error {
	v, err := ParseRange(string(b))
	if err != nil {
		return err
	}
	*r = v
	return nil
}

// Decode reads the profile's data from m; absent data is an empty Doc.
func Decode(m *model.Model) (Doc, error) {
	raw, ok := m.Profiles[Name]
	if !ok {
		return Doc{}, nil
	}
	var d Doc
	if err := json.Unmarshal(raw, &d); err != nil {
		return Doc{}, fmt.Errorf("ns10 profile data: %w", err)
	}
	d.Subnets, d.Conflicts = upgradeKeys(m, d.Subnets)
	return d, nil
}

// upgradeKeys moves the entries keyed by an old subnet key
// ("<network>_<prefix>") to the id of the one subnet of m with that key; an
// entry already under that id wins; when it differs from the old one, the
// old entry is returned as a conflict (equal: nothing is lost, it is
// dropped). A key that is not an id and names no
// subnet, or several, is kept as it is (the orphan check reports it).
func upgradeKeys(m *model.Model, in map[string]Ranges) (map[string]Ranges, map[string]Conflict) {
	if len(in) == 0 {
		return in, nil
	}
	subnets, _, _ := semantic.Places(m)
	byKey := map[string][]string{}
	for _, s := range subnets {
		if s.Subnet.ID != "" {
			byKey[model.SubnetKey(s.Subnet)] = append(byKey[model.SubnetKey(s.Subnet)], s.Subnet.ID)
		}
	}
	out := make(map[string]Ranges, len(in))
	var moved []string
	for k, rs := range in {
		if _, isID := model.ParseID(k); !isID {
			if ids := byKey[k]; len(ids) == 1 {
				moved = append(moved, k)
				continue
			}
		}
		out[k] = rs
	}
	var conflicts map[string]Conflict
	for _, k := range moved {
		id := byKey[k][0]
		cur, ok := out[id]
		switch {
		case !ok:
			out[id] = in[k]
		case !sameRanges(cur, in[k]):
			if conflicts == nil {
				conflicts = map[string]Conflict{}
			}
			conflicts[id] = Conflict{Key: k, Ranges: in[k]}
		}
	}
	return out, conflicts
}

// Encode writes d to m; an empty Doc deletes the entry.
func Encode(m *model.Model, d Doc) error {
	if len(d.Subnets) == 0 && len(d.Conflicts) == 0 {
		delete(m.Profiles, Name)
		return nil
	}
	subnets := maps.Clone(d.Subnets)
	if subnets == nil {
		subnets = map[string]Ranges{}
	}
	for _, c := range d.Conflicts {
		subnets[c.Key] = c.Ranges
	}
	b, err := json.Marshal(struct {
		Subnets map[string]Ranges `json:"subnets"`
	}{subnets})
	if err != nil {
		return err
	}
	if m.Profiles == nil {
		m.Profiles = map[string]json.RawMessage{}
	}
	m.Profiles[Name] = b
	return nil
}

// The checks.
const (
	CheckC2       model.CheckID = "ns10-C2"
	CheckC3       model.CheckID = "ns10-C3"
	CheckRange    model.CheckID = "ns10-range"
	CheckOrphan   model.CheckID = "ns10-orphan"
	CheckPair     model.CheckID = "ns10-pair"
	CheckTwinOnly model.CheckID = "ns10-twin-alone"
	CheckDNS      model.CheckID = "ns10-dns"
	// CheckConflict: old-key and id entries of one subnet differ (#31).
	CheckConflict model.CheckID = "ns10-profile-conflict"

	CheckDDNSHostnameMissing model.CheckID = "ns10-ddns-hostname-missing"
	CheckClientUpdates       model.CheckID = "ns10-client-updates"
	CheckDynNameMissing      model.CheckID = "ns10-dyn-name-missing"
)

// msgC2 and msgPair are the fixed message of each finding kind: no values.
var (
	msgC2 = map[string]string{
		"network":       "fixed address is the subnet's network address",
		"broadcast":     "fixed address is the subnet's broadcast address",
		"gateway":       "fixed address is the subnet's gateway (routers)",
		"static":        "fixed address lies in the static range, outside the reservation range",
		"pool":          "fixed address lies in a pool range, outside the reservation range",
		"outside-range": "fixed address lies outside the reservation range",
	}
	msgPair = map[string]string{
		"ip":       "pair addresses are not an odd address and the next one",
		"mac":      "the pair's base host has no hardware address",
		"cid":      "the pair's ads host has no dhcp-client-identifier",
		"base-dns": "the pair's base host sets domain-name-servers (it should inherit)",
		"ads-dns":  "the pair's ads host does not set domain-name-servers 192.168.10.10",
	}
)

const (
	srcC2    = "dhcpres C2 (ns10 profile)"
	srcC3    = "dhcpres C3 (ns10 profile)"
	srcRange = "ns10 profile: ranges lie strictly inside their subnet"
	srcPair  = "dhcpres pair convention (ns10 profile)"
	srcDNS   = "dhcpres DNS rule (ns10 profile)"

	srcDNSLifecycle = "DNS lifecycle design §8 (ns10 profile)"
)

type finder struct{ out []model.SemanticFinding }

func (f *finder) add(c model.CheckID, sev model.Severity, path, subject, msg, src string) {
	f.out = append(f.out, model.SemanticFinding{ID: string(c) + ":" + subject, Check: c, Severity: sev, Path: path, Msg: msg, Source: src})
}

func u32(a netip.Addr) uint32 {
	b := a.As4()
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

func (r Range) overlaps(o Range) bool {
	return r.First.Compare(o.Last) <= 0 && o.First.Compare(r.Last) <= 0
}

// ovSpan is the overlap of two overlapping ranges: the larger first, the smaller last.
func ovSpan(a, b Range) (netip.Addr, netip.Addr) {
	lo, hi := a.First, a.Last
	if b.First.Compare(lo) > 0 {
		lo = b.First
	}
	if b.Last.Compare(hi) < 0 {
		hi = b.Last
	}
	return lo, hi
}

func (r Range) valid() bool { return r.First.Compare(r.Last) <= 0 }

// ownOption returns the host's own option name directly in its body.
func ownOption(h *model.Host, name string) *model.Option {
	for _, it := range h.Body {
		if o, ok := it.(*model.Option); ok && o.Name == name && (o.Space == "" || o.Space == "dhcp") {
			return o
		}
	}
	return nil
}

func hasHardware(h *model.Host) bool {
	for _, it := range h.Body {
		if _, ok := it.(*model.Hardware); ok {
			return true
		}
	}
	return false
}

// fixedAddrs lists the host's fixed-address entries in order; a host name
// entry is an invalid Addr.
func fixedAddrs(h *model.Host) []netip.Addr {
	var out []netip.Addr
	for _, it := range h.Body {
		if fa, ok := it.(*model.FixedAddress); ok {
			for _, v := range fa.Addrs {
				if a, ok := v.(model.Addr); ok && a.IP.Is4() {
					out = append(out, a.IP)
				} else {
					out = append(out, netip.Addr{})
				}
			}
		}
	}
	return out
}

// firstAddr is the host's first fixed address, if it is IPv4.
func firstAddr(h *model.Host) (netip.Addr, bool) {
	fa := fixedAddrs(h)
	return firstOf(fa), len(fa) > 0 && fa[0].IsValid()
}

func firstOf(fa []netip.Addr) netip.Addr {
	if len(fa) == 0 {
		return netip.Addr{}
	}
	return fa[0]
}

// exactly reports whether the option's own values are exactly want.
func exactly(o *model.Option, want ...netip.Addr) bool {
	if o == nil || len(o.Values) != len(want) {
		return false
	}
	for i, v := range o.Values {
		if a, ok := v.(model.Addr); !ok || a.IP != want[i] {
			return false
		}
	}
	return true
}

// effList splits an effective option value at ", ".
func effList(m *model.Model, h *model.Host, key string) ([]string, error) {
	eff, err := semantic.Effective(m, h)
	if err != nil {
		return nil, err
	}
	v, ok := eff[key]
	if !ok || v.Value == "" {
		return nil, nil
	}
	return strings.Split(v.Value, ", "), nil
}

// Check returns the profile's findings on m.
func Check(m *model.Model) ([]model.SemanticFinding, error) {
	d, err := Decode(m)
	if err != nil {
		return nil, err
	}
	subnets, ranges, hosts := semantic.Places(m)
	f := &finder{}

	keys := map[string]bool{}
	for _, s := range subnets {
		keys[s.Subnet.ID] = true
	}
	for _, key := range slices.Sorted(maps.Keys(d.Subnets)) {
		if !keys[key] {
			f.add(CheckOrphan, model.SeverityError, "Global", key, "profile data names a subnet that does not exist", srcRange)
		}
	}
	// Ranges and overlaps, per subnet in file order.
	for _, s := range subnets {
		key := model.SubnetKey(s.Subnet)
		if c, ok := d.Conflicts[s.Subnet.ID]; ok {
			f.add(CheckConflict, model.SeverityWarning, s.Path, key, "profile data holds ranges for subnet "+key+" under both its id and its old key "+c.Key+"; the ranges under the old key are ignored. Write this subnet's ranges again to drop them.", "issue #31; Mooring's silent-failure rule")
		}
		rs, ok := d.Subnets[s.Subnet.ID]
		if !ok {
			continue
		}
		for _, p := range []struct {
			kind string
			r    *Range
		}{{"static", rs.Static}, {"reservation", rs.Reservation}} {
			if p.r == nil {
				continue
			}
			if !p.r.valid() {
				f.add(CheckRange, model.SeverityError, "Global", key+" "+p.kind, "range is reversed (first after last)", srcRange)
				continue
			}
			if !model.InSubnet(p.r.First, s.Subnet) || !model.InSubnet(p.r.Last, s.Subnet) ||
				p.r.First == s.Subnet.Network || p.r.Last == model.Broadcast(s.Subnet) {
				f.add(CheckRange, model.SeverityError, "Global", key+" "+p.kind, "range is not strictly inside its subnet", srcRange)
				continue
			}
			for _, rp := range ranges {
				if model.InSubnet(rp.Low, s.Subnet) && p.r.overlaps(Range{rp.Low, rp.High}) {
					lo, hi := ovSpan(*p.r, Range{rp.Low, rp.High})
					f.add(CheckC3, model.SeverityError, rp.Path, rp.ID+" "+p.kind, fmt.Sprintf(
						"pool or subnet range %s\u2013%s overlaps the %s range %s\u2013%s of subnet %s at %s\u2013%s",
						rp.Low, rp.High, p.kind, p.r.First, p.r.Last, key, lo, hi), srcC3)
				}
			}
		}
		if rs.Static != nil && rs.Reservation != nil && rs.Static.valid() && rs.Reservation.valid() && rs.Static.overlaps(*rs.Reservation) {
			lo, hi := ovSpan(*rs.Static, *rs.Reservation)
			f.add(CheckC3, model.SeverityError, "Global", key+" static-reservation", fmt.Sprintf(
				"static range %s\u2013%s and reservation range %s\u2013%s of subnet %s overlap at %s\u2013%s",
				rs.Static.First, rs.Static.Last, rs.Reservation.First, rs.Reservation.Last, key, lo, hi), srcC3)
		}
	}

	byName := map[string]semantic.HostPlace{}
	for _, h := range hosts {
		if _, dup := byName[h.Host.Name]; !dup {
			byName[h.Host.Name] = h
		}
	}

	// C2: placement of each fixed address.
	for _, hp := range hosts {
		fas := fixedAddrs(hp.Host)
		if len(fas) == 0 {
			continue // unplaced: no gateway to compute, nothing to place (#15)
		}
		var gw netip.Addr
		if l, err := effList(m, hp.Host, "dhcp.routers"); err != nil {
			return nil, err
		} else if len(l) > 0 {
			gw, _ = netip.ParseAddr(l[0])
		}
		for i, a := range fas {
			if !a.IsValid() {
				continue
			}
			var sp *semantic.SubnetPlace
			for j := range subnets {
				if model.InSubnet(a, subnets[j].Subnet) {
					sp = &subnets[j]
					break
				}
			}
			if sp == nil {
				continue
			}
			rs := d.Subnets[sp.Subnet.ID]
			kind := ""
			if res := rs.Reservation; res != nil && res.valid() {
				if res.Contains(a) {
					continue
				}
				switch {
				case a == sp.Subnet.Network:
					kind = "network"
				case a == model.Broadcast(sp.Subnet):
					kind = "broadcast"
				case a == gw:
					kind = "gateway"
				case rs.Static != nil && rs.Static.Contains(a):
					kind = "static"
				case inAnyRange(ranges, a):
					kind = "pool"
				default:
					kind = "outside-range"
				}
			} else if a == gw {
				kind = "gateway"
			}
			if kind != "" {
				f.add(CheckC2, model.SeverityError, hp.Path, fmt.Sprintf("%s[%d] %s", hp.ID, i, kind), msgC2[kind], srcC2)
			}
		}
	}

	// Pairs.
	adsSide := map[string]bool{} // ads host name -> its own DNS is exactly Technitium
	for _, ap := range hosts {
		x, ok := strings.CutSuffix(ap.Host.Name, AdsSuffix)
		if !ok || x == "" {
			continue
		}
		bp, ok := byName[x]
		if !ok {
			f.add(CheckTwinOnly, model.SeverityWarning, ap.Path, ap.ID, "host has the ads suffix but no base host", srcPair)
			continue
		}
		pairID := bp.ID + "|" + ap.ID
		kinds := func(k string) {
			f.add(CheckPair, model.SeverityWarning, ap.Path, pairID+" "+k, msgPair[k], srcPair)
		}
		ba, bok := firstAddr(bp.Host)
		aa, aok := firstAddr(ap.Host)
		if bok && aok && !(u32(ba)%2 == 1 && aa == ba.Next()) {
			kinds("ip")
		}
		if !hasHardware(bp.Host) {
			kinds("mac")
		}
		if ownOption(ap.Host, "dhcp-client-identifier") == nil {
			kinds("cid")
		}
		if ownOption(bp.Host, "domain-name-servers") != nil {
			kinds("base-dns")
		}
		if exactly(ownOption(ap.Host, "domain-name-servers"), Technitium) {
			adsSide[ap.Host.Name] = true
		} else {
			kinds("ads-dns")
		}
	}

	// DNS.
	for _, hp := range hosts {
		first, ok := firstAddr(hp.Host)
		if !ok {
			continue
		}
		servers, err := effList(m, hp.Host, "dhcp.domain-name-servers")
		if err != nil {
			return nil, err
		}
		for _, s := range servers {
			if a, err := netip.ParseAddr(s); err != nil || (a != AdGuard && a != Technitium) {
				f.add(CheckDNS, model.SeverityWarning, hp.Path, hp.ID+" nonstandard", "host is offered a DNS server other than AdGuard or Technitium", srcDNS)
				break
			}
		}
		vlan := false
		for _, p := range ClientVLANs {
			vlan = vlan || p.Contains(first)
		}
		onlyAdGuard := len(servers) == 1 && servers[0] == AdGuard.String()
		if vlan && !onlyAdGuard && !adsSide[hp.Host.Name] {
			f.add(CheckDNS, model.SeverityWarning, hp.Path, hp.ID+" vlan", "client-VLAN host is not offered exactly AdGuard", srcDNS)
		}
	}
	if err := dnsLifecycle(m, f, subnets, hosts); err != nil {
		return nil, err
	}
	return f.out, nil
}

// globalDDNS reports whether the global ddns-update-style is set and not
// none (a local equivalent of semantic's unexported helper).
func globalDDNS(m *model.Model) bool {
	st := ""
	for _, it := range m.Global.Body {
		if p, ok := it.(*model.Param); ok && p.Name == "ddns-update-style" && len(p.Args) > 0 {
			st = p.Args[0].Canonical()
		}
	}
	return st != "" && st != "none"
}

// ddnsUpdatesOn reports whether eff leaves ddns-updates on (the default).
func ddnsUpdatesOn(eff map[string]semantic.Value) bool {
	v, ok := eff["ddns-updates"]
	return !ok || v.Value == "on" || v.Value == "true"
}

func hasDDNSHostname[T any](body []T) bool {
	for _, it := range body {
		if p, ok := any(it).(*model.Param); ok && p.Name == "ddns-hostname" {
			return true
		}
	}
	return false
}

// dnsLifecycle adds the three DNS lifecycle warnings (design §8).
func dnsLifecycle(m *model.Model, f *finder, subnets []semantic.SubnetPlace, hosts []semantic.HostPlace) error {
	if !globalDDNS(m) {
		return nil
	}
	for _, hp := range hosts {
		fixed := false
		for _, it := range hp.Host.Body {
			if fa, ok := it.(*model.FixedAddress); ok && len(fa.Addrs) > 0 {
				fixed = true
			}
		}
		if fixed && !hasDDNSHostname(hp.Host.Body) {
			f.add(CheckDDNSHostnameMissing, model.SeverityWarning, hp.Path, hp.ID,
				"host "+hp.Host.Name+" has no ddns-hostname; dhcpd would register the client's own name", srcDNSLifecycle)
		}
	}
	globalOn := true
	for _, it := range m.Global.Body {
		if p, ok := it.(*model.Param); ok && p.Name == "ddns-updates" && len(p.Args) > 0 {
			v := p.Args[0].Canonical()
			globalOn = v == "on" || v == "true"
		}
	}
	if globalOn {
		handled := false
		for _, it := range m.Global.Body {
			if p, ok := it.(*model.Permit); ok && (p.Keyword == "deny client-updates" || p.Keyword == "ignore client-updates") {
				handled = true
			}
		}
		if !handled {
			f.add(CheckClientUpdates, model.SeverityWarning, "Global", "global", "dhcpd lets clients write their own A record; use deny client-updates", srcDNSLifecycle)
		}
	}
	pool := func(p *model.Pool, extra []bool, trustEff bool, path, id, where string, i int) error {
		peff, err := semantic.Effective(m, p)
		if err != nil {
			return err
		}
		if !ddnsUpdatesOn(peff) {
			return nil
		}
		_, inherited := peff["ddns-hostname"]
		if !(inherited && trustEff) && !hasDDNSHostname(p.Body) && !slices.Contains(extra, true) {
			f.add(CheckDynNameMissing, model.SeverityWarning, fmt.Sprintf("%s/Pool#%d", path, i), fmt.Sprintf("%s pool#%d", id, i),
				"a pool in "+where+" has no ddns-hostname; dynamic leases get the client's own name", srcDNSLifecycle)
		}
		return nil
	}
	for _, s := range subnets {
		i := 0
		for _, it := range s.Subnet.Body {
			if p, ok := it.(*model.Pool); ok {
				if err := pool(p, []bool{hasDDNSHostname(s.Subnet.Body)}, true, s.Path, s.ID, "subnet "+model.SubnetKey(s.Subnet), i); err != nil {
					return err
				}
				i++
			}
		}
	}
	// Pools directly in a shared-network body. Effective(pool) there also
	// sees the sibling subnets' statements, so its ddns-hostname is not
	// trusted; only the pool's and the shared network's bodies count.
	return walk0(m, pool)
}

// walk0 finds the shared networks of m (at the top level or inside groups)
// and calls pool for each pool directly in one. IDs follow semantic's walk:
// a shared network is named, so it anchors the ids below it.
func walk0(m *model.Model, pool func(p *model.Pool, extra []bool, trustEff bool, path, id, where string, i int) error) error {
	var visit func(body []any, path, anchorID string, seen map[string]int) error
	visit = func(body []any, path, anchorID string, seen map[string]int) error {
		segSeen := map[string]int{}
		for _, it := range body {
			seg := model.Segment(it)
			p := fmt.Sprintf("%s/%s#%d", path, seg, segSeen[seg])
			segSeen[seg]++
			switch n := it.(type) {
			case *model.SharedNetwork:
				id := fmt.Sprintf("%s/%s#%d", anchorID, seg, seen[seg])
				seen[seg]++
				i := 0
				for _, sit := range n.Body {
					if pl, ok := sit.(*model.Pool); ok {
						if err := pool(pl, []bool{hasDDNSHostname(n.Body)}, false, p, id, "shared-network "+n.Name, i); err != nil {
							return err
						}
						i++
					}
				}
			case *model.Group:
				aid, as := anchorID, seen
				if n.Name != "" {
					aid, as = fmt.Sprintf("%s/%s#%d", anchorID, seg, seen[seg]), map[string]int{}
					seen[seg]++
				}
				items := make([]any, len(n.Body))
				for k, g := range n.Body {
					items[k] = g
				}
				if err := visit(items, p, aid, as); err != nil {
					return err
				}
			}
		}
		return nil
	}
	items := make([]any, len(m.Global.Body))
	for k, g := range m.Global.Body {
		items[k] = g
	}
	return visit(items, "Global", "Global", map[string]int{})
}

func inAnyRange(ranges []semantic.RangePlace, a netip.Addr) bool {
	for _, r := range ranges {
		if (Range{r.Low, r.High}).Contains(a) {
			return true
		}
	}
	return false
}

// sameRanges reports whether a and b hold the same ranges (by value).
func sameRanges(a, b Ranges) bool {
	eq := func(x, y *Range) bool { return x == y || x != nil && y != nil && *x == *y }
	return eq(a.Static, b.Static) && eq(a.Reservation, b.Reservation)
}
