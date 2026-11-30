package semantic

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// The reference checks. dhcpd resolves each of these names while parsing,
// against the declarations it has already read, so a missing or forward
// reference makes it refuse the file (probes in the task-3 report).
const (
	CheckRefKey   CheckID = "S-ref-key"
	CheckRefPeer  CheckID = "S-ref-peer"
	CheckRefClass CheckID = "S-ref-class"
	CheckRefGroup CheckID = "S-ref-group"
	// CheckRefGroupDup: the host names a group whose name was declared an
	// even number of times before it; dhcpd -t refuses the file ("unknown
	// group", server/confpars.c:2031-2034; probe: twice refused, once or
	// three times accepted).
	CheckRefGroupDup CheckID = "S-ref-group-dup"
	// CheckPeerUnused: a failover peer that no pool names with its own
	// "failover peer" statement; dhcpd -t refuses the file ("has no
	// referring pools", server/failover.c:74). A shared network naming the
	// peer does not count (corpus sem:S-ref-peer:shared-network-declared).
	CheckPeerUnused CheckID = "S-peer-unused"
)

// visit is one item of the model met by walk: its key path (as
// model.CommentAnchors builds it), its stable ID key (see walk), the item,
// and the visit of the region or body holding it (nil for the global
// scope).
type visit struct {
	path   string
	id     string
	it     any
	up     *visit
	anchor *visit         // the nearest named visit, this one if named
	seen   map[string]int // on a named visit: segments counted below it
}

// walk calls pre for every item of m in declaration order, before the
// items below it, and post after them. It descends into every Body,
// Elsifs and Else, as model.CommentAnchors does.
//
// Each visit's id is the subject key of finding IDs, which leg 6 compares
// with the baseline (R24), so it must not move when unrelated items do. It
// is anchored at the nearest named ancestor (Global, a named group, subnet,
// shared network, class, zone, key or failover peer): the anchor's id, then
// the item's segment with an ordinal counted among that segment's items
// anywhere below the anchor, skipping the anonymous groups, pools, ifs and
// the like in between. Inserting or removing an anonymous region, or a
// sibling of another segment, leaves an ID unchanged; only an item of the
// same segment declared earlier under the same anchor shifts it. A host is
// keyed by its name alone ("Host(b)", declared names being unique: dhcpd
// refuses an exact duplicate) and a subclass by its class and data
// ("Subclass(c 1:00:11:22:33:44:55)"), so moving either between groups
// keeps its ID; a repeat gets "#n" (n > 0). Path stays the full display
// path.
func walk(m *model.Model, pre, post func(v *visit)) {
	if m == nil || m.Global == nil {
		return
	}
	root := &visit{path: "Global", id: "Global", it: m.Global, seen: map[string]int{}}
	root.anchor = root
	walkValue(root, map[string]int{}, pre, post)
}

// child returns the visit of it, held by v, at path; seg is its segment and
// top counts the file-wide keys of hosts and subclasses.
func (v *visit) child(path, seg string, it any, top map[string]int) *visit {
	c := &visit{path: path, it: it, up: v, anchor: v.anchor}
	switch n := it.(type) {
	case *model.Host, *model.Subclass:
		if sc, ok := n.(*model.Subclass); ok {
			seg = "Subclass(" + string(sc.Class) + " " + canonical(sc.Data) + ")"
		}
		c.id = seg
		if k := top[seg]; k > 0 {
			c.id += "#" + strconv.Itoa(k)
		}
		top[seg]++
	default:
		a := v.anchor
		c.id = fmt.Sprintf("%s/%s#%d", a.id, seg, a.seen[seg])
		a.seen[seg]++
	}
	if named(it) {
		c.anchor, c.seen = c, map[string]int{}
	}
	return c
}

// canonical is v's canonical text, "" for none.
func canonical(v model.Value) string {
	if v == nil {
		return ""
	}
	return v.Canonical()
}

// named reports whether it anchors the IDs below it (see walk).
func named(it any) bool {
	switch n := it.(type) {
	case *model.Group:
		return n.Name != ""
	case *model.Host, *model.Subclass, *model.Subnet, *model.SharedNetwork, *model.Class, *model.Zone, *model.Key, *model.FailoverPeer:
		return true
	}
	return false
}

// walkValue visits v and the items below it.
func walkValue(v *visit, top map[string]int, pre, post func(v *visit)) {
	pre(v)
	s := reflect.Indirect(reflect.ValueOf(v.it))
	if s.Kind() == reflect.Struct {
		if f := s.FieldByName("Body"); f.IsValid() && f.Kind() == reflect.Slice {
			seen := map[string]int{}
			for i := range f.Len() {
				it := f.Index(i).Interface()
				seg := model.Segment(it)
				walkValue(v.child(fmt.Sprintf("%s/%s#%d", v.path, seg, seen[seg]), seg, it, top), top, pre, post)
				seen[seg]++
			}
		}
		if f := s.FieldByName("Elsifs"); f.IsValid() {
			for i := range f.Len() {
				walkValue(v.child(fmt.Sprintf("%s/Elsif#%d", v.path, i), "Elsif", f.Index(i).Interface(), top), top, pre, post)
			}
		}
		if f := s.FieldByName("Else"); f.IsValid() && !f.IsNil() {
			walkValue(v.child(v.path+"/Else", "Else", f.Interface(), top), top, pre, post)
		}
	}
	post(v)
}

// refName returns the name a reference or declaration value spells.
func refName(v model.Value) string {
	switch n := v.(type) {
	case model.Text:
		return string(n)
	case model.Identifier:
		return string(n)
	case model.HostName:
		return string(n)
	}
	return v.Canonical()
}

// refRule is one kind of reference: its check, fixed message and cite.
type refRule struct {
	check  CheckID
	msg    string
	source string
}

var (
	ruleKey = refRule{CheckRefKey, "zone names a key that is not declared before it",
		"common/parse.c:2927-2929 (parse_zone: \"unknown key\"; dhcpd refuses the file)"}
	rulePeer = refRule{CheckRefPeer, "pool names a failover peer that is not declared before it",
		"server/confpars.c:1812-1816 (parse_pool_statement: \"failover peer: not found\"; dhcpd refuses the file)"}
	rulePeerShared = refRule{CheckRefPeer, "shared network names a failover peer that is not declared before it",
		"server/confpars.c:934-937 (parse_failover_peer: \"reference to unknown failover peer\"; dhcpd refuses the file)"}
	rulePermit = refRule{CheckRefClass, "permit names a class that is not declared before it",
		"server/confpars.c:1625-1627 (get_permit: \"no such class\"; dhcpd refuses the file)"}
	ruleSubclass = refRule{CheckRefClass, "subclass names a class that is not declared before it",
		"server/confpars.c:2247-2258 (parse_class_declaration: \"no class named\"; dhcpd refuses the file)"}
	ruleAdd = refRule{CheckRefClass, "add names a class that is not declared before it",
		"common/parse.c:2158-2161 (parse_executable_statement: \"class: not found\"; dhcpd refuses the file)"}
	ruleGroup = refRule{CheckRefGroup, "host names a group that is not declared before it",
		"server/confpars.c:2031-2034 (parse_host_declaration: \"unknown group\"; dhcpd refuses the file)"}
	ruleGroupDup = refRule{CheckRefGroupDup, "dhcpd refuses the file (\"unknown group\"): this group name was declared twice before this host",
		"server/confpars.c:2031-2034 (parse_host_declaration: \"unknown group\"); common/memory.c:74-118 (supersede_group: the second " +
			"declaration deletes the first and is not registered); dhcpd -t refuses the file (probe 2026-11-20)"}
	rulePeerUnused = refRule{CheckPeerUnused, "failover peer is named by no pool",
		"server/failover.c:74 (dhcp_failover_startup: \"has no referring pools\"; dhcpd refuses the file)"}
)

// References checks that every key, failover peer, class and group a
// declaration names is declared earlier in the file. A declaration counts
// from the end of its block, which is when dhcpd registers it (for a group,
// server/confpars.c:3050). It also checks that some pool names each
// failover peer (S-peer-unused): a pool naming the peer anywhere in the
// file counts, a forward reference being S-ref-peer's finding. Findings
// come in declaration order, the unused peers last.
func References(m *model.Model) []Finding {
	declared := map[string]bool{}  // namespace + "\x00" + name
	groups := map[string]int{}     // declarations of each group name so far
	poolPeers := map[string]bool{} // the peer names pools name
	var peers []*visit
	var out []Finding
	ref := func(r refRule, ns string, v *visit, args []model.Value) {
		if len(args) == 1 && !declared[ns+"\x00"+nameKey(ns, refName(args[0]))] {
			out = append(out, Finding{
				ID: string(r.check) + ":" + v.id, Check: r.check, Severity: Error,
				Path: v.path, Msg: r.msg, Source: r.source,
			})
		}
	}
	pre := func(v *visit) {
		switch it := v.it.(type) {
		case *model.Param:
			switch {
			case it.Name == "key" && isA[*model.Zone](v.up):
				ref(ruleKey, "key", v, it.Args)
			case it.Name == "failover peer" && isA[*model.Pool](v.up):
				ref(rulePeer, "peer", v, it.Args)
				if len(it.Args) == 1 {
					poolPeers[refName(it.Args[0])] = true
				}
			case it.Name == "failover peer" && isA[*model.SharedNetwork](v.up):
				ref(rulePeerShared, "peer", v, it.Args)
			case it.Name == "group" && isA[*model.Host](v.up):
				ref(ruleGroup, "group", v, it.Args)
				if len(it.Args) == 1 {
					if n := groups[refName(it.Args[0])]; n > 0 && n%2 == 0 {
						out = append(out, Finding{ID: string(ruleGroupDup.check) + ":" + v.id, Check: ruleGroupDup.check,
							Severity: Error, Path: v.path, Msg: ruleGroupDup.msg, Source: ruleGroupDup.source})
					}
				}
			}
		case *model.Permit:
			if strings.HasSuffix(it.Keyword, " members of") {
				ref(rulePermit, "class", v, it.Args)
			}
		case *model.Subclass:
			ref(ruleSubclass, "class", v, []model.Value{it.Class})
		case *model.Add:
			ref(ruleAdd, "class", v, []model.Value{it.Class})
		}
	}
	post := func(v *visit) {
		switch it := v.it.(type) {
		case *model.Key:
			declared["key\x00"+nameKey("key", it.Name)] = true
		case *model.FailoverPeer:
			declared["peer\x00"+string(it.Name)] = true
			peers = append(peers, v)
		case *model.Class:
			declared["class\x00"+string(it.Name)] = true
		case *model.Group:
			if it.Name != "" {
				declared["group\x00"+it.Name] = true
				groups[it.Name]++
			}
		}
	}
	walk(m, pre, post)
	for _, v := range peers {
		if !poolPeers[string(v.it.(*model.FailoverPeer).Name)] {
			r := rulePeerUnused
			out = append(out, Finding{ID: string(r.check) + ":" + v.id, Check: r.check, Severity: Error,
				Path: v.path, Msg: r.msg, Source: r.source})
		}
	}
	return out
}

// nameKey is the form of name that dhcpd's lookup in namespace ns
// compares. Keys are looked up case-insensitively (omapip/auth.c:38-41
// do_case_hash, omapip/hash.c:231-232 casecmp); classes, groups and
// failover peers by exact bytes (server/class.c:240 strcmp,
// common/tables.c:34 do_string_hash, server/failover.c:183 strcmp). Probed
// with dhcpd -t 4.4.3-P1 (task-6 report).
func nameKey(ns, name string) string {
	if ns == "key" {
		return asciiLower(name)
	}
	return name
}

// asciiLower folds ASCII letters only, as dhcpd's casecmp does
// (omapip/hash.c); strings.ToLower would also fold non-ASCII letters.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// isA reports whether v holds an item of type T.
func isA[T any](v *visit) bool {
	if v == nil {
		return false
	}
	_, ok := v.it.(T)
	return ok
}
