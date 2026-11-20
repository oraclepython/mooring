package model

import (
	"net/netip"
	"reflect"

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

// indexComments indexes the comments of f that have an owner. Free comments
// have none; the importer reads them from the CommentGroup items and the
// file's end trivia.
func indexComments(f *cst.File) commentIndex {
	ci := commentIndex{}
	for _, a := range cst.Comments(f) {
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

// freeLines returns the comment texts of trivia tr.
func freeLines(tr cst.Trivia) []string {
	var out []string
	for _, t := range tr {
		if t.Kind == lexer.Comment {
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
// comment.
type section struct {
	comments []Comment
	hosts    []*Host
}

// anchorSections moves each section's comments to the Subnet containing the
// lowest fixed address among its hosts; when none has an address inside a
// subnet, to the first host of the run (the one the comments preceded).
// heads maps each host with section comments to them.
func anchorSections(g *Global, heads map[*Host][]Comment) {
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
	var subnets []*Subnet
	collectSubnets(g.Body, &subnets)
	for _, s := range secs {
		target := any(s.hosts[0])
		if sn := lowestSubnet(s.hosts, subnets); sn != nil {
			target = sn
		}
		addComments(target, s.comments)
	}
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
