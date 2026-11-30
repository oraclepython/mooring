// Package equiv is the semantic diff between two models (leg-5a design §2):
// what GET /draft/diff shows, and what proves that import and every render
// lose nothing. Two models are equivalent when dhcpd behaves the same with
// either; text layout, spelling of values and the order of declarations
// whose order dhcpd does not depend on are not differences.
//
// Each region's body is compared item by item. An item is identified by its
// type, its identity key and its ordinal among earlier siblings with the
// same type and key (as model.CommentAnchors does), so a path such as
// "Global/Subnet(10.0.0.0 255.255.255.0)#0/Pool(10.0.0.10-10.0.0.20)#0"
// names the same item in both models. Matched items are compared field by
// field (values with Value.Equal, expressions with expr.Equal), then their
// comments by kind and text, then their bodies.
//
// Order. The item types fall into two collections per body, decided from
// the ISC-DHCP 4.4.3-P1 source:
//
//   - Keyed sets, whose order dhcpd does not use (orderFree): hosts, subnets,
//     shared networks, zones and subclasses.
//     The citations are on orderFree. Such an item is reported as Moved only
//     when it crosses an order-sensitive item (the set of order-sensitive
//     items before it changes): a declaration can depend on a statement
//     read before it (an option definition, a class, "authoritative"), so
//     the diff stays conservative there.
//   - Sequences, everything else: keys, failover peers, groups (resolved by
//     name at parse time), classes, pools, and every statement of a
//     scope (options, parameters, permits, ranges, if, switch, on, set,
//     define, log, ...). Items left out of the longest common subsequence of
//     the two orders are reported as Moved.
//
// Hosts are a set except where dhcpd chains them: hosts that share a
// hardware address, client identifier or host-identifier value are kept in
// declaration order and the first that fits wins (hostChains).
//
// Output carries canonical values only: Secret values print as
// model.Redacted, and no source text beyond the model's own values and
// comments appears in a Change.
package equiv

import (
	"fmt"
	"net/netip"
	"reflect"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/model"
)

// ChangeKind says what happened to the item at a Change's Path.
type ChangeKind int

// Change kinds.
const (
	// Added: the item is only in the second model.
	Added ChangeKind = iota
	// Removed: the item is only in the first model.
	Removed
	// Changed: the item is in both, with different values or comments.
	Changed
	// Moved: the item is in both, at a place where dhcpd's behaviour
	// depends on the order.
	Moved
)

var kindNames = [...]string{"added", "removed", "changed", "moved"}

// String returns the lower-case name of the kind.
func (k ChangeKind) String() string {
	if k >= 0 && int(k) < len(kindNames) {
		return kindNames[k]
	}
	return "ChangeKind(" + strconv.Itoa(int(k)) + ")"
}

// Change is one semantic difference. Path names the item as described in
// the package comment; a comment change ends in "/comment(kind)". Old and
// New are canonical texts (empty for the missing side of Added and
// Removed); for Moved they say what the item follows in each model.
type Change struct {
	Path     string
	Kind     ChangeKind
	Old, New string
}

// String formats the change on one line.
func (c Change) String() string {
	return fmt.Sprintf("%s %s: %q -> %q", c.Kind, c.Path, c.Old, c.New)
}

// Diff returns the semantic differences from a to b, in a deterministic
// order: depth first along a's items, each body's additions after its
// other changes, then the host chain moves. Nil models compare as empty. It
// returns an error, and no changes, when either model's global region is
// malformed (model.ValidateItem: a nil item, value or operand, an absent
// required field, an expression nested too deep).
func Diff(a, b *model.Model) ([]Change, error) {
	for _, m := range []*model.Model{a, b} {
		if g := globalOf(m); g != nil {
			if err := model.ValidateItem(g); err != nil {
				return nil, fmt.Errorf("equiv: %w", err)
			}
		}
	}
	d := &differ{moved: map[string]bool{}}
	va, vb := versionOf(a), versionOf(b)
	if va != vb {
		d.add("Version", Changed, strconv.Itoa(va), strconv.Itoa(vb))
	}
	d.node("Global", reflect.ValueOf(globalOf(a)), reflect.ValueOf(globalOf(b)))
	d.hostChains(a, b)
	return d.out, nil
}

func versionOf(m *model.Model) int {
	if m == nil {
		return 0
	}
	return m.Version
}

func globalOf(m *model.Model) *model.Global {
	if m == nil || m.Global == nil {
		return &model.Global{}
	}
	return m.Global
}

// differ accumulates the changes.
type differ struct {
	out   []Change
	moved map[string]bool
}

func (d *differ) add(path string, k ChangeKind, old, new string) {
	if k == Moved {
		if d.moved[path] {
			return
		}
		d.moved[path] = true
	}
	d.out = append(d.out, Change{Path: path, Kind: k, Old: old, New: new})
}

// structural fields are compared by node, not as values.
var structural = map[string]bool{"Comments": true, "Body": true, "Elsifs": true, "Else": true}

// mooringOnly fields are Mooring's own, never in dhcpd.conf: a group's ID
// (model/groupid.go). The diff ignores them.
var mooringOnly = map[reflect.Type]string{reflect.TypeFor[model.Group](): "ID"}

// mooringField reports whether field name of struct type t is Mooring's
// own (mooringOnly).
func mooringField(t reflect.Type, name string) bool {
	f, ok := mooringOnly[t]
	return ok && f == name
}

// node compares two matched items or regions (pointers to the same struct
// type) at path: their own fields, comments, body, elsif and else branches.
func (d *differ) node(path string, a, b reflect.Value) {
	sa, sb := a.Elem(), b.Elem()
	if !sameFields(sa, sb) {
		d.add(path, Changed, canon(a), canon(b))
	}
	if f := sa.FieldByName("Comments"); f.IsValid() {
		d.comments(path, f.Interface().([]model.Comment), sb.FieldByName("Comments").Interface().([]model.Comment))
	}
	if f := sa.FieldByName("Body"); f.IsValid() {
		d.body(path, elems(f), elems(sb.FieldByName("Body")))
	}
	if f := sa.FieldByName("Elsifs"); f.IsValid() {
		// Branches are tried in order (common/execute.c, if statement):
		// matched by index.
		g := sb.FieldByName("Elsifs")
		for i := range max(f.Len(), g.Len()) {
			p := fmt.Sprintf("%s/Elsif#%d", path, i)
			switch {
			case i >= g.Len():
				d.add(p, Removed, canon(f.Index(i)), "")
			case i >= f.Len():
				d.add(p, Added, "", canon(g.Index(i)))
			default:
				d.node(p, f.Index(i), g.Index(i))
			}
		}
	}
	if f := sa.FieldByName("Else"); f.IsValid() {
		g := sb.FieldByName("Else")
		p := path + "/Else"
		switch {
		case f.IsNil() && g.IsNil():
		case g.IsNil():
			d.add(p, Removed, "else", "")
		case f.IsNil():
			d.add(p, Added, "", "else")
		default:
			d.node(p, f, g)
		}
	}
}

// elems returns the items of a Body slice as pointers.
func elems(f reflect.Value) []reflect.Value {
	out := make([]reflect.Value, f.Len())
	for i := range out {
		out[i] = f.Index(i).Elem()
	}
	return out
}

// comments compares two comment lists kind by kind, by text and order
// (dhcpres §6.2: text, kind and anchor; the anchor is path).
func (d *differ) comments(path string, a, b []model.Comment) {
	for k := model.Before; k <= model.Interior; k++ {
		ta, tb := commentText(a, k), commentText(b, k)
		if ta == tb {
			continue
		}
		kind := Changed
		switch {
		case ta == "":
			kind = Added
		case tb == "":
			kind = Removed
		}
		d.add(path+"/comment("+k.String()+")", kind, ta, tb)
	}
}

func commentText(cs []model.Comment, k model.CommentKind) string {
	var lines []string
	for _, c := range cs {
		if c.Kind == k {
			lines = append(lines, c.Text)
		}
	}
	return strings.Join(lines, "\n")
}

// orderFree reports whether dhcpd's behaviour does not depend on the order
// of items of this type among their siblings (a keyed set):
//
//   - Host: entered in hash tables by name, hardware address and client
//     identifier (server/mdb.c:230-305, 354-379); declaration order counts
//     only within a chain of hosts with the same identifier, which
//     hostChains compares.
//   - Subnet: enter_subnet keeps the global list sorted, inner subnets
//     first (server/mdb.c:1014-1046), and find_subnet/find_grouped_subnet
//     match by network (server/mdb.c:932-970).
//   - SharedNetwork: holds its subnets and statements; nothing looks it up
//     by name.
//   - Zone: enter_dns_zone hashes by name (common/dns.c:640-661) and DDNS
//     finds it at run time (common/dns.c:684).
//   - Subclass: entered in its class's hash by match data
//     (server/confpars.c:2360) and found by lookup (server/class.c:118).
//
// Every other type is a sequence:
//
//   - Key, FailoverPeer, Group: resolved by name at parse time, so each
//     must precede its users: a zone's key (common/parse.c:2927-2929,
//     "unknown key"), a pool's failover peer (server/confpars.c:1812-1816),
//     a host's named group (server/confpars.c:2031-2034); a parse warning
//     makes the read fail (server/confpars.c:260, 321, DHCP_R_BADPARSE).
//   - Class: also resolved by name at parse time by subclass
//     (server/confpars.c:2247-2258), "allow members of"
//     (server/confpars.c:3463) and "add" (common/parse.c:2158). Classes
//     join their collection in declaration order
//     (server/confpars.c:2581-2583), are matched in that order
//     (server/class.c:74), and the matches are kept in that order
//     (server/class.c:199-200) for statement execution
//     (server/dhcp.c:2270) and billing (server/dhcp.c:2566).
//   - Pool: pools join their shared network in declaration order
//     (server/confpars.c:1900-1904) and allocate_lease walks them in that
//     order, an earlier pool winning a tie (server/dhcp.c:4990-5084).
//   - Statements: execute_statements runs a scope's statements in order
//     (common/execute.c:774), so options, set, if, switch, on, log and
//     define depend on it; parameters, permits and ranges are kept as
//     sequences too, being unsure is a reason to report a reorder.
func orderFree(it reflect.Value) bool {
	switch it.Interface().(type) {
	case *model.Host, *model.Subnet, *model.SharedNetwork, *model.Zone,
		*model.Subclass, *model.FreeComment:
		// A FreeComment is not configuration; its anchor is the
		// order-sensitive items before it.
		return true
	}
	return false
}

// segment names an item within its body: type and identity key.
func segment(it reflect.Value) string {
	name := it.Elem().Type().Name()
	var key string
	switch x := it.Interface().(type) {
	case *model.Host:
		key = x.Name
	case *model.SharedNetwork:
		key = x.Name
	case *model.Subnet:
		key = x.Network.String() + " " + x.Netmask.String()
	case *model.Group:
		key = x.Name
	case *model.Class:
		key = x.Name.Canonical()
	case *model.Subclass:
		key = x.Class.Canonical() + " " + valueText(x.Data)
	case *model.Key:
		key = x.Name
	case *model.Zone:
		key = x.Name
	case *model.FailoverPeer:
		key = x.Name.Canonical()
	case *model.Pool:
		var rs []string
		for _, it := range x.Body {
			if r, ok := it.(*model.Range); ok {
				rs = append(rs, r.Low.String()+"-"+r.High.String())
			}
		}
		key = strings.Join(rs, ",")
	case *model.Param:
		key = x.Name
	case *model.Permit:
		key = x.Keyword
		for _, v := range x.Args {
			key += " " + valueText(v)
		}
	case *model.Option:
		key = qualified(x.Space, x.Name)
	case *model.OptionDefinition:
		key = qualified(x.Space, x.Name)
	case *model.OptionSpace:
		key = x.Name
	case *model.Range:
		key = x.Low.String() + "-" + x.High.String()
	case *model.HostIdentifier:
		key = qualified(x.Space, x.Name)
	case *model.ClassExpr:
		key = x.Keyword
	case *model.Set:
		key = x.Name
	case *model.Unset:
		key = x.Name
	case *model.Define:
		key = x.Name
	case *model.Verbatim:
		if len(x.Words) > 0 {
			key = x.Words[0]
		}
	}
	if key == "" {
		return name
	}
	return name + "(" + key + ")"
}

// qualified names an option; the dhcp space is the default and is left out.
func qualified(space, name string) string {
	space, name = strings.ToLower(space), strings.ToLower(name)
	if space == "" || space == "dhcp" {
		return name
	}
	return space + "." + name
}

// ids returns each item's id: segment and ordinal among its body's earlier
// items with the same segment.
func ids(items []reflect.Value) []string {
	seen := map[string]int{}
	out := make([]string, len(items))
	for i, it := range items {
		s := segment(it)
		out[i] = s + "#" + strconv.Itoa(seen[s])
		seen[s]++
	}
	return out
}

// body compares two bodies at path.
func (d *differ) body(path string, a, b []reflect.Value) {
	ia, ib := ids(a), ids(b)
	inA, inB := index(ia), index(ib)
	moved := d.moves(a, b, ia, ib, inA, inB)
	for i, id := range ia {
		p := path + "/" + id
		j, ok := inB[id]
		if !ok {
			d.add(p, Removed, canon(a[i]), "")
			continue
		}
		if m, ok := moved[id]; ok {
			d.add(p, Moved, m[0], m[1])
		}
		d.node(p, a[i], b[j])
	}
	for j, id := range ib {
		if _, ok := inA[id]; !ok {
			d.add(path+"/"+id, Added, "", canon(b[j]))
		}
	}
}

func index(ids []string) map[string]int {
	m := make(map[string]int, len(ids))
	for i, id := range ids {
		m[id] = i
	}
	return m
}

// moves returns the items of a body that moved, with what each follows in
// a and in b. Order-sensitive items in both bodies are moved when they are
// outside the longest common subsequence of the two orders; order-free
// items when the set of common order-sensitive items before them differs.
func (d *differ) moves(a, b []reflect.Value, ia, ib []string, inA, inB map[string]int) map[string][2]string {
	common := func(items []reflect.Value, ids []string, other map[string]int) []string {
		var out []string
		for i, id := range ids {
			if _, ok := other[id]; ok && !orderFree(items[i]) {
				out = append(out, id)
			}
		}
		return out
	}
	sa, sb := common(a, ia, inB), common(b, ib, inA)
	keep := lcs(sa, sb)
	after := func(items []reflect.Value, ids []string, other map[string]int) map[string]string {
		m := map[string]string{}
		prev := "start"
		for i, id := range ids {
			m[id] = prev
			if _, ok := other[id]; ok && !orderFree(items[i]) {
				prev = "after " + id
			}
		}
		return m
	}
	afA, afB := after(a, ia, inB), after(b, ib, inA)
	out := map[string][2]string{}
	for _, id := range sa {
		if !keep[id] {
			out[id] = [2]string{afA[id], afB[id]}
		}
	}
	// Order-free items: the common sensitive items before one in a are the
	// first p of sa; in b the set before it is the same exactly when it has
	// p members and the largest of their positions in sa is p-1.
	pos := index(sa)
	countA := map[string]int{}
	n := 0
	for i, id := range ia {
		if _, ok := inB[id]; !ok {
			continue
		}
		if orderFree(a[i]) {
			countA[id] = n
		} else {
			n++
		}
	}
	n, hi := 0, -1
	for j, id := range ib {
		if _, ok := inA[id]; !ok {
			continue
		}
		if !orderFree(b[j]) {
			n++
			hi = max(hi, pos[id])
			continue
		}
		if p, ok := countA[id]; ok && (p != n || hi != n-1) {
			out[id] = [2]string{afA[id], afB[id]}
		}
	}
	return out
}

// lcs returns the members of a longest common subsequence of a and b (both
// without repeats), preferring a's earlier items on ties.
func lcs(a, b []string) map[string]bool {
	n, m := len(a), len(b)
	t := make([][]int, n+1)
	for i := range t {
		t[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				t[i][j] = t[i+1][j+1] + 1
			} else {
				t[i][j] = max(t[i+1][j], t[i][j+1])
			}
		}
	}
	keep := map[string]bool{}
	for i, j := 0, 0; i < n && j < m; {
		switch {
		case a[i] == b[j]:
			keep[a[i]] = true
			i++
			j++
		case t[i+1][j] >= t[i][j+1]:
			i++
		default:
			j++
		}
	}
	return keep
}

// hostRef is a host, its path and the identifiers dhcpd chains it by.
type hostRef struct {
	path string
	ids  []string
}

// hostChains reports hosts whose order changed within a chain: hosts with
// the same hardware address (server/mdb.c:298-305), client identifier
// (server/mdb.c:354-379) or host-identifier value (server/mdb.c:420-434)
// are kept in declaration order, and find_host_for_network takes the first
// whose fixed address fits (server/mdb.c:744-770).
func (d *differ) hostChains(a, b *model.Model) {
	ca, cb := chains(globalOf(a)), chains(globalOf(b))
	var keys []string
	seen := map[string]bool{}
	for _, h := range hostsOf(globalOf(a)) {
		for _, k := range h.ids {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}
	for _, k := range keys {
		pa, pb := ca[k], cb[k]
		inA, inB := index(pa), index(pb)
		var sa, sb []string
		for _, p := range pa {
			if _, ok := inB[p]; ok {
				sa = append(sa, p)
			}
		}
		for _, p := range pb {
			if _, ok := inA[p]; ok {
				sb = append(sb, p)
			}
		}
		keep := lcs(sa, sb)
		for _, p := range sa {
			if !keep[p] {
				d.add(p, Moved, k+" chain position "+strconv.Itoa(index(sa)[p]), k+" chain position "+strconv.Itoa(index(sb)[p]))
			}
		}
	}
}

// chains maps each host identifier to the paths of its hosts in order.
func chains(g *model.Global) map[string][]string {
	m := map[string][]string{}
	for _, h := range hostsOf(g) {
		for _, k := range h.ids {
			m[k] = append(m[k], h.path)
		}
	}
	return m
}

// hostsOf returns every host in g in model order with its path.
func hostsOf(g *model.Global) []hostRef {
	var out []hostRef
	var walk func(path string, body []reflect.Value)
	walk = func(path string, body []reflect.Value) {
		for i, id := range ids(body) {
			p := path + "/" + id
			if h, ok := body[i].Interface().(*model.Host); ok {
				out = append(out, hostRef{p, hostIDs(h)})
			}
			if f := body[i].Elem().FieldByName("Body"); f.IsValid() {
				walk(p, elems(f))
			}
		}
	}
	walk("Global", elems(reflect.ValueOf(g.Body)))
	return out
}

// hostIDs returns the identifiers dhcpd chains host h by.
func hostIDs(h *model.Host) []string {
	var out []string
	for _, it := range h.Body {
		switch x := it.(type) {
		case *model.Hardware:
			out = append(out, "hardware "+x.MAC.Canonical())
		case *model.Param:
			if x.Name == "uid" {
				out = append(out, "uid "+values(x.Args))
			}
		case *model.Option:
			if qualified(x.Space, x.Name) == "dhcp-client-identifier" {
				out = append(out, "uid "+join(values(x.Values), exprText(x.Expr)))
			}
		case *model.HostIdentifier:
			out = append(out, "host-identifier "+qualified(x.Space, x.Name)+" "+values(x.Values))
		}
	}
	return out
}

var (
	valueType = reflect.TypeFor[model.Value]()
	nodeType  = reflect.TypeFor[expr.Node]()
)

// sameFields reports whether two structs of the same type have equal
// non-structural fields: values by Value.Equal (a changed secret is a
// change), expressions by expr.Equal.
func sameFields(a, b reflect.Value) bool {
	if a.Type() != b.Type() {
		return false
	}
	for i := range a.NumField() {
		f := a.Type().Field(i)
		if !f.IsExported() || structural[f.Name] || mooringField(a.Type(), f.Name) {
			continue
		}
		if !sameValue(a.Field(i), b.Field(i)) {
			return false
		}
	}
	return true
}

func sameValue(x, y reflect.Value) bool {
	switch {
	case x.Type() == nodeType:
		return expr.Equal(asNode(x), asNode(y))
	case x.Type().Implements(valueType):
		if x.Kind() == reflect.Interface && (x.IsNil() || y.IsNil()) {
			return x.IsNil() == y.IsNil()
		}
		return x.Interface().(model.Value).Equal(y.Interface().(model.Value))
	case x.Kind() == reflect.Slice:
		if x.Len() != y.Len() {
			return false
		}
		for i := range x.Len() {
			if !sameValue(x.Index(i), y.Index(i)) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(x.Interface(), y.Interface())
}

func asNode(v reflect.Value) expr.Node {
	if v.IsNil() {
		return nil
	}
	return v.Interface().(expr.Node)
}

// canon returns the canonical text of item or region it, without comments
// and body: its type, then its fields. Secrets print as model.Redacted.
func canon(it reflect.Value) string {
	switch x := it.Interface().(type) {
	case *model.FreeComment:
		return strings.Join(x.Lines, "\n")
	case *model.Param:
		return join(x.Name, values(x.Args))
	case *model.Permit:
		return join(x.Keyword, values(x.Args))
	case *model.Option:
		return join(string(x.Op), qualified(x.Space, x.Name), values(x.Values), exprText(x.Expr))
	case *model.Hardware:
		return "hardware " + x.MAC.Canonical()
	case *model.FixedAddress:
		return "fixed-address " + values(x.Addrs)
	case *model.Verbatim:
		return strings.Join(x.Words, " ")
	}
	s := it.Elem()
	parts := []string{strings.ToLower(s.Type().Name())}
	for i := range s.NumField() {
		f := s.Type().Field(i)
		if f.IsExported() && !structural[f.Name] && !mooringField(s.Type(), f.Name) {
			parts = append(parts, fieldText(f.Name, s.Field(i)))
		}
	}
	return join(parts...)
}

// fieldText is the canonical text of one field.
func fieldText(name string, v reflect.Value) string {
	switch {
	case v.Type() == nodeType:
		return exprText(asNode(v))
	case v.Type().Implements(valueType):
		if v.Kind() == reflect.Interface && v.IsNil() {
			return ""
		}
		return v.Interface().(model.Value).Canonical()
	}
	switch x := v.Interface().(type) {
	case string:
		return x
	case bool:
		if x {
			return strings.ToLower(name)
		}
		return ""
	case int:
		return strconv.Itoa(x)
	case netip.Addr:
		if !x.IsValid() {
			return ""
		}
		return x.String()
	case []string:
		return strings.Join(x, " ")
	case []model.Value:
		return values(x)
	}
	return ""
}

func values(vs []model.Value) string {
	parts := make([]string, len(vs))
	for i, v := range vs {
		parts[i] = valueText(v)
	}
	return strings.Join(parts, " ")
}

func valueText(v model.Value) string {
	if v == nil {
		return ""
	}
	return v.Canonical()
}

// exprText is the canonical text of an expression; one with no text in an
// untyped context prints as "<expression>".
func exprText(n expr.Node) string {
	if n == nil {
		return ""
	}
	s, err := expr.Format(n, expr.Any)
	if err != nil {
		return "<expression>"
	}
	return s
}

// join joins the non-empty parts with spaces.
func join(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " ")
}
