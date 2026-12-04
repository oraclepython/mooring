package model

import (
	"maps"
	"net/netip"
	"reflect"
	"slices"

	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/lexer"
)

// Comment anchoring for import (leg-5a design §1):
//
//   - before, inline and trailing comments go to the item or region the
//     CST attaches them to;
//   - interior comments (inside a statement's words) go to that item; a
//     comment inside a block header (an Allman-style header followed by
//     "{" on a later line, leg-1 §9) is the block's inline comment;
//   - free comment groups become FreeComment items at their place in
//     Global's body (the parser makes them only at the top level);
//   - section comments go to the Subnet that contains the lowest-address
//     host of the run of hosts they head (dhcpres §5.8), or to the host
//     they precede when no subnet contains it (see anchorSections).

// cstKinds maps the CST comment kinds to the model's.
var cstKinds = [...]CommentKind{
	cst.Before: Before, cst.Inline: Inline, cst.Trailing: Trailing,
	cst.Free: Free, cst.Section: Section, cst.Interior: Interior,
}

// commentIndex holds the file's attached comments by owner, in file order.
type commentIndex map[cst.Item][]cst.Attached

// indexComments indexes the comments of f that have an owner, except those
// at the offsets in skip (the id markers). Free comments
// have none; the importer reads them from the CommentGroup items and the
// file's end trivia.
func indexComments(f *cst.File, skip map[int]bool) commentIndex {
	ci := commentIndex{}
	for _, a := range cst.Comments(f) {
		if skip[a.Comment.Pos.Offset] {
			continue
		}
		if a.Owner != nil {
			ci[a.Owner] = append(ci[a.Owner], a)
		}
	}
	return ci
}

// of returns the model comments of owner, and apart from them its section
// comments (only a top-level host has any).
func (ci commentIndex) of(owner cst.Item) (cs, section []Comment) {
	_, isBlock := owner.(*cst.Block)
	for _, a := range ci[owner] {
		k := cstKinds[a.Kind]
		if isBlock && a.Kind == cst.Interior {
			k = Inline
		}
		c := Comment{Text: a.Comment.Text, Kind: k}
		if k == Section {
			section = append(section, c)
		} else {
			cs = append(cs, c)
		}
	}
	return cs, section
}

// freeLines returns the comment texts of trivia tr, without the comments
// at the offsets in skip (the id markers).
func freeLines(tr cst.Trivia, skip map[int]bool) []string {
	var out []string
	for _, t := range tr {
		if t.Kind == lexer.Comment && !skip[t.Pos.Offset] {
			out = append(out, t.Text)
		}
	}
	return out
}

// addComments appends cs to the Comments field of item or region it.
func addComments(it any, cs []Comment) {
	if len(cs) == 0 {
		return
	}
	f := reflect.ValueOf(it).Elem().FieldByName("Comments")
	f.Set(reflect.AppendSlice(f, reflect.ValueOf(cs)))
}

// section is one group of section comments and the run of top-level hosts
// it heads: from the host it precedes up to the next host with section
// comments or the next top-level item that is neither a host nor a free
// comment. target is where its comments go.
type section struct {
	comments []Comment
	hosts    []*Host
	target   any
}

// anchorSections moves each section's comments to the Subnet containing the
// lowest fixed address among its hosts; when none has an address inside a
// subnet, to the first host of the run (the one the comments preceded).
// heads maps each host with section comments to them.
//
// cands maps hosts to free groups that may be their section group (see
// importer.sectionGroups). A candidate is kept only when that is a fixed
// point of render (D6): its host is the first top-level host, in model
// order, with a fixed address in the subnet it resolves to, and that subnet
// gets no other section group. Rejecting one candidate can change the runs
// of the others, so the check repeats until none is rejected; kept groups
// leave Global's body, rejected ones stay free.
func anchorSections(g *Global, heads map[*Host][]Comment, cands map[*Host]*FreeComment) {
	var subnets []*Subnet
	collectSubnets(g.Body, &subnets)
	var secs []*section
	for {
		all := maps.Clone(heads)
		for h, fc := range cands {
			for _, l := range fc.Lines {
				all[h] = append(all[h], Comment{Text: l, Kind: Section})
			}
		}
		secs = sectionsOf(g, all, subnets)
		rejected := false
		for _, s := range secs {
			h := s.hosts[0]
			if cands[h] == nil {
				continue
			}
			if sn, ok := s.target.(*Subnet); ok && (firstHostIn(g, sn) != h || targets(secs, sn) > 1) {
				delete(cands, h)
				rejected = true
			}
		}
		if !rejected {
			break
		}
	}
	if len(cands) > 0 {
		kept := map[*FreeComment]bool{}
		for _, fc := range cands {
			kept[fc] = true
		}
		g.Body = slices.DeleteFunc(g.Body, func(it GlobalItem) bool {
			fc, ok := it.(*FreeComment)
			return ok && kept[fc]
		})
	}
	for _, s := range secs {
		addComments(s.target, s.comments)
	}
}

// sectionsOf lists the sections of g's body that heads gives, each with its
// target.
func sectionsOf(g *Global, heads map[*Host][]Comment, subnets []*Subnet) []*section {
	var secs []*section
	var cur *section
	for _, it := range g.Body {
		switch it := it.(type) {
		case *FreeComment:
		case *Host:
			if cs, ok := heads[it]; ok {
				cur = &section{comments: cs}
				secs = append(secs, cur)
			}
			if cur != nil {
				cur.hosts = append(cur.hosts, it)
			}
		default:
			cur = nil
		}
	}
	for _, s := range secs {
		s.target = any(s.hosts[0])
		if sn := lowestSubnet(s.hosts, subnets); sn != nil {
			s.target = sn
		}
	}
	return secs
}

// firstHostIn is the first top-level host of g with a fixed address in sn,
// the host the renderer writes sn's section comments above.
func firstHostIn(g *Global, sn *Subnet) *Host {
	for _, it := range g.Body {
		if h, ok := it.(*Host); ok && hostInSubnet(h, sn) {
			return h
		}
	}
	return nil
}

// hostInSubnet reports whether h has a fixed address in sn's network.
func hostInSubnet(h *Host, sn *Subnet) bool {
	for _, it := range h.Body {
		if fa, ok := it.(*FixedAddress); ok {
			for _, v := range fa.Addrs {
				if a, ok := v.(Addr); ok && subnetContains(sn, a.IP) {
					return true
				}
			}
		}
	}
	return false
}

// targets counts the sections of secs whose target is t.
func targets(secs []*section, t any) int {
	n := 0
	for _, s := range secs {
		if s.target == t {
			n++
		}
	}
	return n
}

// lowestSubnet returns the first subnet containing the lowest fixed address
// of hosts, or nil.
func lowestSubnet(hosts []*Host, subnets []*Subnet) *Subnet {
	var low netip.Addr
	for _, h := range hosts {
		for _, it := range h.Body {
			fa, ok := it.(*FixedAddress)
			if !ok {
				continue
			}
			for _, v := range fa.Addrs {
				if a, ok := v.(Addr); ok && (!low.IsValid() || a.IP.Less(low)) {
					low = a.IP
				}
			}
		}
	}
	if !low.IsValid() {
		return nil
	}
	for _, s := range subnets {
		if subnetContains(s, low) {
			return s
		}
	}
	return nil
}

// subnetContains reports whether a lies in s's network.
func subnetContains(s *Subnet, a netip.Addr) bool {
	if !s.Network.Is4() || !s.Netmask.Is4() || !a.Is4() {
		return false
	}
	n, m, x := s.Network.As4(), s.Netmask.As4(), a.As4()
	for i := range 4 {
		if n[i]&m[i] != x[i]&m[i] {
			return false
		}
	}
	return true
}

// collectSubnets appends every Subnet in items and the regions nested in
// them, in model order.
func collectSubnets[T Item](items []T, out *[]*Subnet) {
	for _, it := range items {
		switch r := any(it).(type) {
		case *Subnet:
			*out = append(*out, r)
			collectSubnets(r.Body, out)
		case *SharedNetwork:
			collectSubnets(r.Body, out)
		case *Pool:
			collectSubnets(r.Body, out)
		case *Group:
			collectSubnets(r.Body, out)
		}
	}
}
