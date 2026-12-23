// Package semantic analyses a typed model (internal/conf/model) the way
// dhcpd 4.4.3-P1 reads it: which scopes apply to each host and pool, the
// effective values they produce, and the checks built on them. Source
// citations are to ISC-DHCP 4.4.3-P1.
package semantic

import (
	"errors"
	"fmt"
	"net/netip"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// Kind names the region a Scope stands for.
type Kind uint8

// The scope kinds. KindConditionalClasses is the one place in a chain where
// class scopes may run; its Node lists the candidate classes.
const (
	KindGlobal Kind = iota + 1
	KindSharedNetwork
	KindSubnet
	KindGroup
	KindPool
	KindClass
	KindSubclass
	KindConditionalClasses
	KindHost
)

var kindNames = map[Kind]string{
	KindGlobal: "global", KindSharedNetwork: "shared-network", KindSubnet: "subnet",
	KindGroup: "group", KindPool: "pool", KindClass: "class", KindSubclass: "subclass",
	KindConditionalClasses: "conditional-classes", KindHost: "host",
}

// String returns the kind's dhcpd-style name ("shared-network", "host").
func (k Kind) String() string {
	if s, ok := kindNames[k]; ok {
		return s
	}
	return fmt.Sprintf("Kind(%d)", uint8(k))
}

// Scope is one scope in a chain. Key is the region's path in the form
// model.CommentAnchors uses ("Global/Subnet(10.0.1.0 255.255.255.0)#0"),
// stable across a render and re-import. Node is the region (*model.Global,
// *model.Subnet, ...); for KindConditionalClasses, Key is empty and Node is
// a []Scope of every class and subclass, in declaration order. A
// subclass's group is cloned from its class's (server/confpars.c:2416), so
// a matching subclass also runs its class's statements; Task 2 (effective
// values) must expand a subclass into class then subclass.
type Scope struct {
	Kind Kind
	Key  string
	Node any
}

// ErrNotPlaced reports a host whose fixed-address lies in no declared
// subnet (or that has none), or a pool with no subnet: dhcpd never applies
// a subnet scope to it, so there is no chain.
var ErrNotPlaced = errors.New("semantic: not placed in a subnet")

// ErrNotInModel reports a target that is not a host or pool of the model.
var ErrNotInModel = errors.New("semantic: target is not a host or pool of the model")

// Chain returns the scopes dhcpd evaluates for target (a *model.Host or a
// *model.Pool of m), earliest first; a later scope overrides an earlier
// one. The order is ack_lease's (server/dhcp.c):
//
//  1. the subnet's group chain, global scope first (:2255-2258);
//  2. the pool's group chain, stopped at its shared network's group
//     (:2260-2266);
//  3. the class scopes, last matched first (:2268-2276), listed once as
//     KindConditionalClasses since which classes match is known only at
//     run time;
//  4. the host's group chain, stopped at the pool's group or, with no pool,
//     the subnet's (:2478-2483).
//
// Each group chain runs outermost first and stops at the first scope that
// is an ancestor of (or is) its limiting group, which has already run
// (common/execute.c:584-618, execute_statements_in_scope). A host is
// placed by its fixed-address (HostSubnet) and gets no pool: the lease for
// a fixed address is mocked up with only its subnet (server/dhcp.c:4946,
// mockup_lease). A pool's subnet is PoolSubnet's.
func Chain(m *model.Model, target any) ([]Scope, error) {
	ix := buildIndex(m)
	switch t := target.(type) {
	case *model.Host:
		h := ix.byPtr[t]
		if h == nil {
			return nil, ErrNotInModel
		}
		s := ix.hostSubnet(t)
		if s == nil {
			return nil, ErrNotPlaced
		}
		c := ix.outward(s, nil)
		c = append(c, ix.classes()...)
		return append(c, ix.outward(h, ix.ancestors(s))...), nil
	case *model.Pool:
		p := ix.byPtr[t]
		if p == nil {
			return nil, ErrNotInModel
		}
		s := ix.poolSubnet(p)
		if s == nil {
			return nil, ErrNotPlaced
		}
		c := ix.outward(s, nil)
		c = append(c, ix.outward(p, ix.ancestors(ix.next(p)))...)
		return append(c, ix.classes()...), nil
	}
	return nil, ErrNotInModel
}

// HostSubnet returns the subnet dhcpd places host in: the first address of
// its fixed-address that lies in a declared subnet, the narrowest such
// subnet first, wherever the host block is declared. dhcpd tries each
// fixed address against the subnets of the client's shared network in turn
// (server/mdb.c:735-775 find_host_for_network, via find_grouped_subnet
// :952), whose sibling list is kept narrowest first
// (server/confpars.c:2722-2746). HostSubnet searches every subnet, which
// gives the same answer as long as subnets in different shared networks do
// not overlap; C8 flags any overlap. Only one fixed-address per
// host is accepted (server/confpars.c:590-594). Host names in fixed-address
// need DNS and are not resolved here. ok is false when no address lies in
// a subnet.
func HostSubnet(m *model.Model, host *model.Host) (*model.Subnet, bool) {
	ix := buildIndex(m)
	if ix.byPtr[host] == nil {
		return nil, false
	}
	if s := ix.hostSubnet(host); s != nil {
		return s.v.(*model.Subnet), true
	}
	return nil, false
}

// PoolSubnet returns the subnet of pool: the enclosing subnet, or, for a
// pool declared in a shared network, the subnet of that shared network
// that holds the start of its first range (dhcpd finds each range's subnet
// by address, server/mdb.c:952 find_grouped_subnet, called from
// new_address_range). ok is false when there is none. dhcpd accepts a pool
// whose ranges lie in several subnets of the shared network and then applies
// each address's own subnet; Mooring judges such a pool by the first range's
// subnet only.
func PoolSubnet(m *model.Model, pool *model.Pool) (*model.Subnet, bool) {
	ix := buildIndex(m)
	p := ix.byPtr[pool]
	if p == nil {
		return nil, false
	}
	if s := ix.poolSubnet(p); s != nil {
		return s.v.(*model.Subnet), true
	}
	return nil, false
}

// node is one region of the model with its place in the tree.
type node struct {
	kind   Kind
	key    string
	v      any
	parent *node
	// seq is the region's place in declaration order: its opening for most
	// regions, the end of its block for a group, which is when dhcpd
	// registers a named group (server/confpars.c:3050).
	seq int
}

// index maps the regions of a model to their nodes.
type index struct {
	byPtr   map[any]*node
	order   []*node // every region, in declaration order
	subnets []*node
	groups  map[string][]*node // named groups, by end of block
	seq     int
}

// buildIndex walks m's regions.
func buildIndex(m *model.Model) *index {
	ix := &index{byPtr: map[any]*node{}, groups: map[string][]*node{}}
	if m == nil || m.Global == nil {
		return ix
	}
	root := ix.add(KindGlobal, "Global", m.Global, nil)
	ix.walk(root, m.Global.Body)
	return ix
}

// add records one region.
func (ix *index) add(k Kind, key string, v any, parent *node) *node {
	ix.seq++
	n := &node{kind: k, key: key, v: v, parent: parent, seq: ix.seq}
	ix.byPtr[v] = n
	ix.order = append(ix.order, n)
	return n
}

// walk records the regions in body, a region's Body slice, under parent,
// keying each as model.CommentAnchors does.
func (ix *index) walk(parent *node, body any) {
	seen := map[string]int{}
	for _, it := range items(body) {
		seg := model.Segment(it)
		key := fmt.Sprintf("%s/%s#%d", parent.key, seg, seen[seg])
		seen[seg]++
		switch r := it.(type) {
		case *model.SharedNetwork:
			ix.walk(ix.add(KindSharedNetwork, key, r, parent), r.Body)
		case *model.Subnet:
			n := ix.add(KindSubnet, key, r, parent)
			ix.subnets = append(ix.subnets, n)
			ix.walk(n, r.Body)
		case *model.Group:
			n := ix.add(KindGroup, key, r, parent)
			ix.walk(n, r.Body)
			ix.seq++
			n.seq = ix.seq
			if r.Name != "" {
				ix.groups[r.Name] = append(ix.groups[r.Name], n)
			}
		case *model.Pool:
			ix.walk(ix.add(KindPool, key, r, parent), r.Body)
		case *model.Host:
			ix.add(KindHost, key, r, parent)
		case *model.Class:
			ix.add(KindClass, key, r, parent)
		case *model.Subclass:
			ix.add(KindSubclass, key, r, parent)
		}
	}
}

// items returns the elements of a Body slice (a region's, a host's, a class's or an executable body's).
func items(body any) []any {
	var out []any
	switch b := body.(type) {
	case []model.GlobalItem:
		for _, it := range b {
			out = append(out, it)
		}
	case []model.SharedNetworkItem:
		for _, it := range b {
			out = append(out, it)
		}
	case []model.SubnetItem:
		for _, it := range b {
			out = append(out, it)
		}
	case []model.GroupItem:
		for _, it := range b {
			out = append(out, it)
		}
	case []model.PoolItem:
		for _, it := range b {
			out = append(out, it)
		}
	case []model.HostItem:
		for _, it := range b {
			out = append(out, it)
		}
	case []model.ClassItem:
		for _, it := range b {
			out = append(out, it)
		}
	case []model.SubclassItem:
		for _, it := range b {
			out = append(out, it)
		}
	case []model.ExecItem:
		for _, it := range b {
			out = append(out, it)
		}
	case []model.SwitchItem:
		for _, it := range b {
			out = append(out, it)
		}
	}
	return out
}

// next is the scope dhcpd links n's group to (group->next). It is the
// enclosing region, except:
//   - a pool's group is cloned from its shared network's group, not the
//     subnet's (server/confpars.c:1757-1758); for a subnet outside any
//     shared network, the implicit shared network and the subnet share one
//     group (server/confpars.c:2782-2783), so that is the subnet;
//   - a host that names a group hangs below that group instead
//     (server/confpars.c:2184-2199).
func (ix *index) next(n *node) *node {
	switch n.kind {
	case KindPool:
		if p := n.parent; p.kind == KindSubnet && p.parent.kind == KindSharedNetwork {
			return p.parent
		}
	case KindHost:
		if g := ix.namedGroup(n.v.(*model.Host)); g != nil {
			return g
		}
	}
	return n.parent
}

// namedGroup returns the group a host names with "group "name";", as dhcpd
// resolves it while parsing the host (server/confpars.c:2031
// group_hash_lookup) against the groups of that name whose block ended
// before the host. dhcpd registers the first; the second marks the first
// deleted, drops its scope (common/memory.c:58-61) and is itself never
// registered (common/memory.c:115), so the name now finds a group with no
// scope and the host is not linked to any (server/confpars.c:2184); a third
// removes the deleted entry and is registered (common/memory.c:100-104,
// :115-118), and so on alternately. A reference to a deleted name, a
// forward reference or a missing one is nil; dhcpd refuses the last two
// ("unknown group") and the reference check reports them.
func (ix *index) namedGroup(h *model.Host) *node {
	hn := ix.byPtr[h]
	for _, it := range h.Body {
		if p, ok := it.(*model.Param); ok && p.Name == "group" && len(p.Args) == 1 {
			if t, ok := p.Args[0].(model.Text); ok {
				var live *node
				for i, g := range ix.groups[string(t)] {
					if g.seq < hn.seq {
						live = nil
						if i%2 == 0 {
							live = g
						}
					}
				}
				return live
			}
		}
	}
	return nil
}

// ancestors returns n and every scope above it by next.
func (ix *index) ancestors(n *node) map[*node]bool {
	set := map[*node]bool{}
	for ; n != nil; n = ix.next(n) {
		set[n] = true
	}
	return set
}

// outward returns n's chain by next, outermost first, stopping before the
// first scope in limit (common/execute.c:604-618).
func (ix *index) outward(n *node, limit map[*node]bool) []Scope {
	var rev []Scope
	for ; n != nil && !limit[n]; n = ix.next(n) {
		rev = append(rev, Scope{Kind: n.kind, Key: n.key, Node: n.v})
	}
	out := make([]Scope, len(rev))
	for i, s := range rev {
		out[len(rev)-1-i] = s
	}
	return out
}

// classes returns the KindConditionalClasses scope, or nothing when the
// model declares no class.
func (ix *index) classes() []Scope {
	var cl []Scope
	for _, n := range ix.order {
		if n.kind == KindClass || n.kind == KindSubclass {
			cl = append(cl, Scope{Kind: n.kind, Key: n.key, Node: n.v})
		}
	}
	if cl == nil {
		return nil
	}
	return []Scope{{Kind: KindConditionalClasses, Node: cl}}
}

// hostSubnet is HostSubnet over the index.
func (ix *index) hostSubnet(h *model.Host) *node {
	for _, a := range hostAddrs(h) {
		if s := ix.subnetOf(a, nil); s != nil {
			return s
		}
	}
	return nil
}

// poolSubnet is PoolSubnet over the index.
func (ix *index) poolSubnet(p *node) *node {
	if p.parent.kind == KindSubnet {
		return p.parent
	}
	for _, it := range p.v.(*model.Pool).Body {
		if r, ok := it.(*model.Range); ok {
			return ix.subnetOf(r.Low, p.parent)
		}
	}
	return nil
}

// subnetOf returns the narrowest subnet holding a, among those directly in
// share when share is not nil, else among all (assuming, as HostSubnet
// documents, that subnets of different shared networks do not overlap).
// Narrowest first follows find_grouped_subnet's sibling order
// (server/mdb.c:952, server/confpars.c:2722-2746).
func (ix *index) subnetOf(a netip.Addr, share *node) *node {
	var best *node
	bits := -1
	for _, s := range ix.subnets {
		if share != nil && s.parent != share {
			continue
		}
		sn := s.v.(*model.Subnet)
		b := maskBits(sn.Netmask)
		if b > bits && netip.PrefixFrom(sn.Network, b).Contains(a) {
			best, bits = s, b
		}
	}
	return best
}

// hostAddrs returns the IP addresses of h's first fixed-address.
func hostAddrs(h *model.Host) []netip.Addr {
	var out []netip.Addr
	for _, it := range h.Body {
		if fa, ok := it.(*model.FixedAddress); ok {
			for _, v := range fa.Addrs {
				if a, ok := v.(model.Addr); ok {
					out = append(out, a.IP)
				}
			}
			return out
		}
	}
	return out
}

// maskBits returns the prefix length of a contiguous netmask, or -1.
func maskBits(m netip.Addr) int {
	if !m.Is4() {
		return -1
	}
	b := m.As4()
	v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	n := 0
	for v&0x80000000 != 0 {
		v <<= 1
		n++
	}
	if v != 0 {
		return -1
	}
	return n
}
