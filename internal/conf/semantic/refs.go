package semantic

import (
	"fmt"
	"reflect"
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
	// even number of times before it; dhcpd accepts it and links the host
	// to no group (see namedGroup).
	CheckRefGroupDup CheckID = "S-ref-group-dup"
)

// visit is one item of the model met by walk: its key path (as
// model.CommentAnchors builds it), the item, and the visit of the region
// or body holding it (nil for the global scope).
type visit struct {
	path string
	it   any
	up   *visit
}

// walk calls pre for every item of m in declaration order, before the
// items below it, and post after them. It descends into every Body,
// Elsifs and Else, as model.CommentAnchors does.
func walk(m *model.Model, pre, post func(v *visit)) {
	if m == nil || m.Global == nil {
		return
	}
	walkValue(&visit{path: "Global", it: m.Global}, pre, post)
}

// walkValue visits v and the items below it.
func walkValue(v *visit, pre, post func(v *visit)) {
	pre(v)
	s := reflect.Indirect(reflect.ValueOf(v.it))
	if s.Kind() == reflect.Struct {
		if f := s.FieldByName("Body"); f.IsValid() && f.Kind() == reflect.Slice {
			seen := map[string]int{}
			for i := range f.Len() {
				it := f.Index(i).Interface()
				seg := model.Segment(it)
				walkValue(&visit{path: fmt.Sprintf("%s/%s#%d", v.path, seg, seen[seg]), it: it, up: v}, pre, post)
				seen[seg]++
			}
		}
		if f := s.FieldByName("Elsifs"); f.IsValid() {
			for i := range f.Len() {
				walkValue(&visit{path: fmt.Sprintf("%s/Elsif#%d", v.path, i), it: f.Index(i).Interface(), up: v}, pre, post)
			}
		}
		if f := s.FieldByName("Else"); f.IsValid() && !f.IsNil() {
			walkValue(&visit{path: v.path + "/Else", it: f.Interface(), up: v}, pre, post)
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
	rulePermit = refRule{CheckRefClass, "permit names a class that is not declared before it",
		"server/confpars.c:1625-1627 (get_permit: \"no such class\"; dhcpd refuses the file)"}
	ruleSubclass = refRule{CheckRefClass, "subclass names a class that is not declared before it",
		"server/confpars.c:2247-2258 (parse_class_declaration: \"no class named\"; dhcpd refuses the file)"}
	ruleAdd = refRule{CheckRefClass, "add names a class that is not declared before it",
		"common/parse.c:2158-2161 (parse_executable_statement: \"class: not found\"; dhcpd refuses the file)"}
	ruleGroup = refRule{CheckRefGroup, "host names a group that is not declared before it",
		"server/confpars.c:2031-2034 (parse_host_declaration: \"unknown group\"; dhcpd refuses the file)"}
	ruleGroupDup = refRule{CheckRefGroupDup, "host gets no group: a second group of this name deleted the first and was not registered",
		"common/memory.c:58-61, :115 (supersede_group); server/confpars.c:2031, :2184 (the host finds the deleted group and is linked to none)"}
)

// References checks that every key, failover peer, class and group a
// declaration names is declared earlier in the file. A declaration counts
// from the end of its block, which is when dhcpd registers it (for a group,
// server/confpars.c:3050). Findings come in declaration order.
func References(m *model.Model) []Finding {
	declared := map[string]bool{} // namespace + "\x00" + name
	groups := map[string]int{}    // declarations of each group name so far
	var out []Finding
	ref := func(r refRule, ns string, v *visit, args []model.Value) {
		if len(args) == 1 && !declared[ns+"\x00"+nameKey(ns, refName(args[0]))] {
			out = append(out, Finding{
				ID: string(r.check) + ":" + v.path, Check: r.check, Severity: Error,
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
			case it.Name == "group" && isA[*model.Host](v.up):
				ref(ruleGroup, "group", v, it.Args)
				if len(it.Args) == 1 {
					if n := groups[refName(it.Args[0])]; n > 0 && n%2 == 0 {
						out = append(out, Finding{ID: string(ruleGroupDup.check) + ":" + v.path, Check: ruleGroupDup.check,
							Severity: Warning, Path: v.path, Msg: ruleGroupDup.msg, Source: ruleGroupDup.source})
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
