package semantic

import (
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/model"
)

// Value is the effective value of one parameter or option for a host or
// pool.
//
// Value is the canonical text: an option's values in dhcpd.conf syntax
// (list members ", "-separated, record elements " "-separated), an "="
// expression as expr.Format writes it, a parameter's arguments
// " "-separated ("true" for one with none) and a permit's verb ("allow",
// "deny", "ignore"). Secrets are never shown: model.Secret's canonical
// text is model.Redacted.
//
// From is the path of the statement that set it, in model.CommentAnchors
// form; a prepend or append joins the paths of every contributing
// statement with " + ", in the order of their parts in Value.
//
// Conditional is true when the value is reached only through an if,
// elsif, else, switch, on commit or class scope: it is the candidate dhcpd
// would apply if that branch runs. Value holds a single candidate: a
// definite value followed by a conditional replace reports only the
// conditional one (the definite fallback is not kept), and a conditional
// default followed by an unconditional default stays conditional, though
// one of the two always applies (a note for leg 6).
//
// Op is the statement keyword of the defining statement as written
// ("option", "supersede", "default", "prepend", "append", "send"); a
// parameter or permit is a supersede of its server option and reports
// "supersede".
type Value struct {
	Value       string
	From        string
	Conditional bool
	Op          string
	// Computed is true for a parameter set by "= expression": dhcpd
	// computes its value at run time (common/parse.c:4903-4918), so Value
	// is the expression text, not a value a check can judge.
	Computed bool
}

// Effective returns the value of every parameter and option that dhcpd
// 4.4.3-P1 applies to target (a *model.Host or *model.Pool of m), keyed by
// name: a parameter or server-space option by its bare name
// ("default-lease-time", which "option server.default-lease-time" shares,
// server/confpars.c:778), any other option as "space.name", the dhcp space
// included ("dhcp.routers"), so no option key can collide with a
// parameter. (equiv's change names drop "dhcp."; these keys do not.)
//
// The scopes run in Chain's order, earliest first, each body top to
// bottom, every statement applied to one option state as set_option does
// (common/options.c:2364-2450, called for every option statement by
// execute_statements, common/execute.c:310-342):
//   - option, supersede and send replace (:2381-2384); option is parsed as
//     supersede (common/parse.c:2200-2210), and so is a parameter
//     (common/parse.c:2714-2727) and an allow/deny/ignore permit outside a
//     pool's own body (common/parse.c:2214-2220);
//   - default sets only when nothing has (:2373-2378);
//   - prepend and append save when unset (:2387-2393) and otherwise
//     concatenate before or after the set value (:2411-2420): a list
//     option gets the joined list, any other the text
//     "concat(new, old)" / "concat(old, new)".
//
// Conditional values: a statement inside if/elsif/else or switch
// (common/execute.c:133-200), in a class or subclass scope (which classes
// match is a run-time question, server/dhcp.c:2268-2276) or in an on
// commit body is conditional. An unconditional replace makes the value
// definite again; a conditional one replaces the candidate and makes it
// conditional; a default after a conditional value keeps the conditional
// candidate; a prepend or append is conditional when either part is.
//
// Classes run last matched first (server/dhcp.c:2268-2276). classify fills
// packet->classes in declaration order (server/confpars.c:2575-2583,
// server/class.c:73, :200), a matching subclass in its parent class's
// place; so the list is applied in reverse of that order and the first
// declared class's (or its subclass's) candidate wins. A class with a
// match or spawn with expression is never itself matched, only its
// subclasses (server/class.c:86-133). A subclass runs its class's
// statements first, its group being cloned from the class's
// (server/confpars.c:2416, common/memory.c:145).
//
// on commit bodies run on DHCPACK into the reply options after every scope
// (server/dhcp.c:3167-3170), so they are applied last, conditionally. Only
// the last on commit reached runs: an on statement releases the stored body
// before keeping its own (common/execute.c:118-125), so an unconditionally
// reached on commit drops the earlier ones, while a conditional one keeps
// them as fallback candidates. on
// expiry and on release bodies only run later with no reply to build
// (common/execute.c:84-125 stores them in the lease's on_star) and are left
// out. The authoritative flag is a group field, not a statement
// (server/confpars.c:682-697), and is left out, as are pool permits and
// declarations (range, fixed-address, ...). So is the ddns-updates of a guard
// against line breaks in client names (lineBreakGuards): it holds only for a
// client that sends one, and as a candidate it would read as DDNS off for all.
func Effective(m *model.Model, target any) (map[string]Value, error) {
	chain, err := Chain(m, target)
	if err != nil {
		return nil, err
	}
	return effectiveOf(m, chain, lineBreakGuards(m))
}

// effectiveOf is Effective over the scopes of chain, without the statements
// at the paths of skip.
func effectiveOf(m *model.Model, chain []Scope, skip map[string]bool) (map[string]Value, error) {
	e := &evaluator{out: map[string]*slot{}, formats: userFormats(m), skip: skip}
	for _, sc := range chain {
		if sc.Kind != KindConditionalClasses {
			e.body(sc.Key, regionItems(sc.Node), false, sc.Kind == KindPool)
			continue
		}
		cl := sc.Node.([]Scope)
		for _, c := range slices.Backward(matchOrder(cl)) {
			if c.Kind == KindSubclass {
				if k, ok := classOf(cl, c.Node.(*model.Subclass)); ok {
					e.body(k.Key, regionItems(k.Node), true, false)
				}
			}
			if k, ok := c.Node.(*model.Class); ok && submatch(k) {
				continue
			}
			e.body(c.Key, regionItems(c.Node), true, false)
		}
	}
	for i := 0; i < len(e.commits); i++ {
		e.body(e.commits[i].path, e.commits[i].items, true, false)
	}
	if e.err != nil {
		return nil, e.err
	}
	out := make(map[string]Value, len(e.out))
	for k, s := range e.out {
		out[k] = s.Value
	}
	return out, nil
}

// slot is one option's state: its Value and, for a list option set from
// values, the values themselves so prepend and append can join lists.
type slot struct {
	Value
	vals []model.Value
}

// pending is an on commit body deferred to the end.
type pending struct {
	path  string
	items []any
}

// evaluator applies statements to the option state.
type evaluator struct {
	out     map[string]*slot
	formats map[string]string
	commits []pending
	skip    map[string]bool // paths of statements left out
	err     error
}

// body applies the statements of one body whose path is path; cond marks
// a body reached only conditionally, pool a pool's own body (where a
// permit is a pool permit, not an option).
func (e *evaluator) body(path string, its []any, cond, pool bool) {
	seen := map[string]int{}
	for _, it := range its {
		seg := model.Segment(it)
		p := path + "/" + seg + "#" + strconv.Itoa(seen[seg])
		seen[seg]++
		switch n := it.(type) {
		case *model.Option:
			e.option(n, p, cond)
		case *model.Param:
			if e.skip[p] {
				continue
			}
			en, k, ok := catalogue.Lookup(strings.Fields(n.Name), false)
			if !ok || en.Kind != catalogue.Parameter || k != len(strings.Fields(n.Name)) || n.Name == "authoritative" {
				continue
			}
			if n.Expr != nil {
				s, err := expr.Format(n.Expr, expr.Data)
				if err != nil {
					if e.err == nil {
						e.err = err
					}
					continue
				}
				e.apply(n.Name, model.OpSupersede, s, nil, p, true, true)
				continue
			}
			v := "true"
			if len(n.Args) > 0 {
				v = joinValues("", n.Args)
			}
			e.apply(n.Name, model.OpSupersede, v, nil, p, cond, false)
		case *model.Permit:
			en, _, ok := catalogue.Lookup(strings.Fields(n.Keyword), false)
			if !ok || en.ServerOption == "" || pool {
				continue
			}
			verb, _, _ := strings.Cut(n.Keyword, " ")
			e.apply(en.ServerOption, model.OpSupersede, verb, nil, p, cond, false)
		case *model.If:
			e.body(p, items(n.Body), true, false)
			for i, ei := range n.Elsifs {
				e.body(p+"/Elsif#"+strconv.Itoa(i), items(ei.Body), true, false)
			}
			if n.Else != nil {
				e.body(p+"/Else", items(n.Else.Body), true, false)
			}
		case *model.Switch:
			e.body(p, items(n.Body), true, false)
		case *model.On:
			if slices.Contains(n.Events, "commit") {
				if !cond {
					e.commits = e.commits[:0]
				}
				e.commits = append(e.commits, pending{p, items(n.Body)})
			}
		}
	}
}

// option applies one option statement.
func (e *evaluator) option(o *model.Option, path string, cond bool) {
	key := o.Space + "." + o.Name
	if o.Space == "server" {
		key = o.Name
	}
	if o.Expr != nil {
		s, err := expr.Format(o.Expr, expr.Data)
		if err != nil {
			if e.err == nil {
				e.err = err
			}
			return
		}
		e.apply(key, o.Op, s, nil, path, cond, true)
		return
	}
	format := e.format(o.Space, o.Name)
	var vals []model.Value
	if isList(format) {
		vals = o.Values
	}
	e.apply(key, o.Op, joinValues(format, o.Values), vals, path, cond, false)
}

// apply runs set_option (common/options.c:2364-2450) for key: text is the
// new value's canonical text, vals its values when it is a list.
func (e *evaluator) apply(key string, op model.OptionOp, text string, vals []model.Value, path string, cond, computed bool) {
	old, set := e.out[key]
	nv := &slot{Value: Value{Value: text, From: path, Conditional: cond, Op: string(op), Computed: computed}, vals: vals}
	switch op {
	case model.OpDefault:
		if set {
			return
		}
	case model.OpPrepend, model.OpAppend:
		if !set {
			break
		}
		first, second := nv, old
		if op == model.OpAppend {
			first, second = old, nv
		}
		nv.From = first.From + " + " + second.From
		nv.Conditional = cond || old.Conditional
		nv.Computed = computed || old.Computed
		if first.vals != nil && second.vals != nil {
			nv.vals = slices.Concat(first.vals, second.vals)
			nv.Value.Value = first.Value.Value + ", " + second.Value.Value
		} else {
			nv.vals = nil
			nv.Value.Value = "concat(" + first.Value.Value + ", " + second.Value.Value + ")"
		}
	}
	e.out[key] = nv
}

// format returns the dhcpd format string of option space.name: a
// definition in the file, else the built-in one, else "".
func (e *evaluator) format(space, name string) string {
	if f, ok := e.formats[space+"."+name]; ok {
		return f
	}
	if o, ok := catalogue.BuiltinOption(space, name); ok {
		return o.Format
	}
	return ""
}

// userFormats returns the format of every option the file defines.
func userFormats(m *model.Model) map[string]string {
	out := map[string]string{}
	if m == nil || m.Global == nil {
		return out
	}
	for _, it := range m.Global.Body {
		if d, ok := it.(*model.OptionDefinition); ok {
			out[d.Space+"."+d.Name] = d.Format
		}
	}
	return out
}

// isList reports a format whose values form a list: a trailing 'A' (the
// record repeats) or 'a' (the last element repeats).
func isList(format string) bool { return strings.ContainsAny(format, "Aa") }

// joinValues writes vs in dhcpd.conf syntax for format: for a repeating
// record of k elements, each record's values " "-separated and records
// ", "-separated; for a one-element list, ", "-separated; otherwise
// " "-separated.
func joinValues(format string, vs []model.Value) string {
	strs := make([]string, len(vs))
	for i, v := range vs {
		strs[i] = v.Canonical()
	}
	k := formatElems(format)
	switch {
	case strings.Contains(format, "A") && k > 1 && len(strs)%k == 0:
		var recs []string
		for i := 0; i < len(strs); i += k {
			recs = append(recs, strings.Join(strs[i:i+k], " "))
		}
		return strings.Join(recs, ", ")
	case isList(format) && k == 1:
		return strings.Join(strs, ", ")
	}
	return strings.Join(strs, " ")
}

// formatElems counts the value elements of a dhcpd format string: every
// letter but the 'a', 'o' and 'A' modifiers and the empty 'Z', an 'E' or
// 'N' with its ".".-terminated space or enumeration name, and "Dc" as one.
func formatElems(format string) int {
	k := 0
	for i := 0; i < len(format); i++ {
		switch c := format[i]; c {
		case 'a', 'o', 'A', 'Z':
		case 'E', 'N':
			if j := strings.IndexByte(format[i:], '.'); j > 0 {
				i += j
			}
			k++
		case 'D':
			if i+1 < len(format) && format[i+1] == 'c' {
				i++
			}
			k++
		default:
			k++
		}
	}
	return k
}

// matchOrder returns the class list in the order classify fills
// packet->classes: classes in declaration order (server/confpars.c:2575-2583,
// walked by check_collection, server/class.c:73), each subclass in its
// parent class's place (class.c:200). A subclass whose class is not
// declared keeps its own place.
func matchOrder(cl []Scope) []Scope {
	var out []Scope
	for _, c := range cl {
		switch c.Kind {
		case KindClass:
			out = append(out, c)
			for _, d := range cl {
				if sc, ok := d.Node.(*model.Subclass); ok && d.Kind == KindSubclass && sc.Class == c.Node.(*model.Class).Name {
					out = append(out, d)
				}
			}
		case KindSubclass:
			if _, ok := classOf(cl, c.Node.(*model.Subclass)); !ok {
				out = append(out, c)
			}
		}
	}
	return out
}

// submatch reports a class with a match or spawn with expression: dhcpd
// never makes the packet a member of it, only of its subclasses
// (server/class.c:86-133), so its own scope does not run.
func submatch(k *model.Class) bool {
	for _, it := range k.Body {
		if x, ok := it.(*model.ClassExpr); ok && (x.Keyword == "match" || x.Keyword == "spawn with") {
			return true
		}
	}
	return false
}

// classOf returns the class scope a subclass belongs to.
func classOf(cl []Scope, sc *model.Subclass) (Scope, bool) {
	for _, c := range cl {
		if k, ok := c.Node.(*model.Class); ok && c.Kind == KindClass && k.Name == sc.Class {
			return c, true
		}
	}
	return Scope{}, false
}

// regionItems returns the statements of a scope's region.
func regionItems(node any) []any {
	switch n := node.(type) {
	case *model.Global:
		return items(n.Body)
	case *model.SharedNetwork:
		return items(n.Body)
	case *model.Subnet:
		return items(n.Body)
	case *model.Group:
		return items(n.Body)
	case *model.Pool:
		return items(n.Body)
	case *model.Host:
		return items(n.Body)
	case *model.Class:
		return items(n.Body)
	case *model.Subclass:
		return items(n.Body)
	}
	return nil
}
