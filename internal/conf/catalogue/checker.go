package catalogue

import (
	"maps"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

// Fixed messages of the option checks; none carries input text.
const (
	msgNoOptionName  = "expecting an option name"
	msgUnknownOption = "not a known option"
	msgUnknownSpace  = "not a known option space"
	msgUndefined     = "option is used before its definition"
	msgBare          = "expected a value"
	msgNoEffect      = "no effect in this scope"
	msgDefScope      = "option definitions are allowed only at global scope"
	msgSpaceScope    = "option space declarations are allowed only at global scope"
)

// Checker applies the catalogue with per-file option context: the option
// spaces and definitions a file makes extend the catalogue for the rest of
// that file, in file order. A Checker is not safe for concurrent use.
type Checker struct {
	reg      *Registry
	later    map[string]pos.Pos // Check only: global definitions by "space\x00name", first position
	funcs    map[string]int     // functions the file defines, by lower-case name, with their arity
	hasCheck bool               // the file has a check expression (see classFlags)
	out      []Finding
}

// NewChecker returns a Checker whose Registry holds only the built-in option
// spaces and options.
func NewChecker() *Checker {
	return &Checker{reg: NewRegistry()}
}

// Check applies the catalogue to a parsed file and returns findings in file
// order. Expressions in statements and block headers are checked; the
// bodies of conditional and event blocks are skipped, define bodies are
// walked. Check starts from a fresh Registry and applies the file's option
// spaces and definitions in order; that Registry, and the file's defined
// functions, stay in the Checker, so CheckStatement afterwards sees them.
func (c *Checker) Check(f *cst.File) []Finding {
	c.reg = NewRegistry()
	c.later = prescan(f.Items)
	c.funcs, c.hasCheck = exprPrescan(f.Items)
	c.out = nil
	c.walk(f.Items, Global, declFrame)
	out := c.out
	c.later, c.out = nil, nil
	return out
}

// CheckStatement checks one statement (block=false) or block header
// (block=true) in scope, in the same order as the file walk, and returns its
// findings, positioned at the first word (expression findings at the
// offending token). It is the per-statement check for
// edits, and a pre-check only: it runs against a clone of the Registry of the
// last Check (the built-ins before any Check) and never changes the Checker,
// so concurrent calls are safe once no Check is running. Position-dependent
// rules (an option used before its definition) and repeats ("may appear only
// once per scope") need Check over the whole, rendered file; the repeat state
// is fresh on every call here. A definition or space declaration is validated
// against the clone but not kept, and with no file context an option defined
// later is reported as unknown, not as used before its definition.
func (c *Checker) CheckStatement(words []lexer.Token, block bool, scope Scope) []Finding {
	if len(words) == 0 {
		return nil
	}
	child := &Checker{reg: c.reg.clone(), funcs: c.funcs, hasCheck: c.hasCheck}
	child.item(words, block, words[0].Pos, scope, map[any]bool{}, declFrame)
	return child.out
}

// Registry returns the Registry built by the last Check (the built-ins before
// any Check). It is the Checker's own, not a copy: use it read-only, and not
// while a Check runs.
func (c *Checker) Registry() *Registry { return c.reg }

// clone returns an independent copy of r.
func (r *Registry) clone() *Registry {
	return &Registry{spaces: maps.Clone(r.spaces), opts: maps.Clone(r.opts), codes: maps.Clone(r.codes)}
}

// optKey is the prescan and repeat key of an option name.
func optKey(space, name string) string { return space + "\x00" + name }

// splitOptionName splits "[space.]name" as parse_option_name does
// (common/parse.c:1173-1218); a bare name is in the dhcp space. dhcpd hashes
// space and option names case-insensitively (do_case_hash,
// common/tables.c:35-38), so both are folded to lower case.
func splitOptionName(s string) (space, name string, ok bool) {
	s = strings.ToLower(s)
	sp, n, dotted := strings.Cut(s, ".")
	if !dotted {
		return "dhcp", s, s != ""
	}
	return sp, n, sp != "" && n != "" && !strings.Contains(n, ".")
}

// prescan records the position of the first global option definition of each
// name, so a use before it can be told apart from an unknown option. Two edges
// are accepted: a use whose space is declared only later is reported as
// L3-unknown-option (the space lookup fails first), and a later definition
// that the Registry refuses still makes an earlier use L3-undefined.
func prescan(items []cst.Item) map[string]pos.Pos {
	m := map[string]pos.Pos{}
	for _, it := range items {
		st, ok := it.(*cst.Statement)
		if !ok {
			continue
		}
		w := st.Words()
		if len(w) < 3 || !kw(w[0], "option") || w[1].Kind != lexer.Word || !kw(w[2], "code") {
			continue
		}
		if sp, n, ok := splitOptionName(w[1].Text); ok {
			if _, seen := m[optKey(sp, n)]; !seen {
				m[optKey(sp, n)] = w[0].Pos
			}
		}
	}
	return m
}

func (c *Checker) add(check CheckID, p pos.Pos, kw string, sc Scope, msg string) {
	c.out = append(c.out, Finding{Check: check, Pos: p, Keyword: kw, Scope: sc, Msg: msg})
}

func (c *Checker) placement(p pos.Pos, kw string, sc, allowed Scope) {
	c.out = append(c.out, Finding{Check: CheckPlacement, Pos: p, Keyword: kw, Scope: sc,
		Allowed: allowed, Msg: "allowed in: " + allowed.String()})
}

// walk checks the items of one scope instance; fr is the expression
// context of its statements.
func (c *Checker) walk(items []cst.Item, scope Scope, fr frame) {
	seen := map[any]bool{}
	for _, it := range items {
		switch n := it.(type) {
		case *cst.Statement:
			c.item(n.Words(), false, n.Pos(), scope, seen, fr)
		case *cst.Block:
			e := c.item(n.HeaderWords(), true, n.Pos(), scope, seen, fr)
			if e == nil || e.Unsupported != "" || e.Kind == Deferred {
				continue
			}
			if e.Kind == Executable {
				// A define body runs where the function is called; the
				// bodies of if, elsif, else, switch and on are not walked.
				if e.Keyword == "define" {
					c.walk(n.Body, scope, defineFrame)
				}
				continue
			}
			if bs, deferred, ok := BlockScope(n); ok && !deferred {
				c.walk(n.Body, bs, declFrame)
			}
		}
	}
}

// item checks one statement or block header in expression context fr and
// returns its entry, or nil when it was not found.
func (c *Checker) item(w []lexer.Token, block bool, p pos.Pos, scope Scope, seen map[any]bool, fr frame) *Entry {
	texts := make([]string, len(w))
	for i, t := range w {
		texts[i] = t.Text
	}
	e, n, ok := Lookup(texts, block)
	if !ok {
		c.add(CheckUnknown, p, "", scope, "not a dhcpd statement")
		return nil
	}
	if block && e.Keyword == "failover peer" && len(texts) > 3 && strings.EqualFold(texts[3], "state") {
		c.add(CheckUnsupported, p, e.Keyword, scope, "failover peer state blocks belong to the lease file")
		return nil
	}
	if e.Kind == OptionStatement {
		c.option(e, w[n:], p, scope, seen, fr)
		return e
	}
	switch {
	case e.Unsupported != "":
		c.add(CheckUnsupported, p, e.Keyword, scope, e.Unsupported)
	case e.NoEffect&scope != 0:
		c.add(CheckNoEffect, p, e.Keyword, scope, msgNoEffect)
	case e.Allowed&scope == 0:
		c.placement(p, e.Keyword, scope, e.Allowed)
	case e.Kind == Deferred:
		// Arguments and bodies belong to the expression layer.
	case e.Kind == Executable:
		c.executable(e, w[n:], p, scope, fr)
	default:
		if want, ok := classExpr[e.Keyword]; ok {
			c.whole(w[n:], want, want, c.classFlags(), p, e.Keyword, scope, msgSemi)
		} else if args := e.ArgsIn(scope); args != nil {
			if err := args(w[n:]); err != nil {
				c.add(CheckArgs, p, e.Keyword, scope, err.Error())
				return e
			}
		}
		c.repeat(repeatKey(e, scope), e.Repeatable, p, e.Keyword, scope, seen)
	}
	return e
}

// option checks an option, supersede, default, prepend or append statement;
// rest are the words after the keyword, fr the expression context.
func (c *Checker) option(e *Entry, rest []lexer.Token, p pos.Pos, scope Scope, seen map[any]bool, fr frame) {
	kwd := e.Keyword
	// "default;" and "default:" are the switch default, valid only in a switch
	// body (common/parse.c:2233-2237, :2295).
	if kwd == "default" && (len(rest) == 0 || rest[0].Kind != lexer.Word) {
		c.placement(p, kwd, scope, 0)
		return
	}
	if e.Allowed&scope == 0 {
		c.placement(p, kwd, scope, e.Allowed)
		return
	}
	if kwd == "option" && len(rest) > 0 && kw(rest[0], "space") {
		c.spaceDecl(rest, p, scope)
		return
	}
	if kwd == "option" && len(rest) > 1 && kw(rest[1], "code") {
		c.definition(rest, p, scope)
		return
	}
	if len(rest) == 0 || rest[0].Kind != lexer.Word {
		c.add(CheckUnknownOption, p, kwd, scope, msgNoOptionName)
		return
	}
	space, name, ok := splitOptionName(rest[0].Text)
	if !ok {
		c.add(CheckUnknownOption, p, kwd, scope, msgNoOptionName)
		return
	}
	sp, ok := c.reg.Space(space)
	if !ok {
		c.add(CheckUnknownOption, p, kwd, scope, msgUnknownSpace)
		return
	}
	if sp.Unsupported != "" {
		c.add(CheckOptionUnsupported, p, kwd, scope, sp.Unsupported)
		return
	}
	o, ok := c.reg.Option(space, name)
	if !ok {
		if at, later := c.later[optKey(space, name)]; later && before(p, at) {
			c.add(CheckUndefined, p, kwd, scope, msgUndefined)
		} else {
			c.add(CheckUnknownOption, p, kwd, scope, msgUnknownOption)
		}
		return
	}
	// From here the name is resolved: findings carry the statement and the
	// catalogue's canonical name, never the input spelling.
	stmt := kwd
	kwd = stmt + " " + canonName(space, name)
	// A server option keeps the rules of the parameter it stores (leg 3 notes
	// §3, item 2).
	var param *Entry
	if space == "server" {
		if pe, n, ok := Lookup([]string{name}, false); ok && n == 1 && pe.Kind == Parameter && pe.Keyword == name {
			param = pe
		}
	}
	switch {
	case o.Unsupported != "":
		c.add(CheckOptionUnsupported, p, kwd, scope, o.Unsupported)
		return
	case param != nil && param.Unsupported != "":
		c.add(CheckOptionUnsupported, p, kwd, scope, param.Unsupported)
		return
	case o.NoEffect&scope != 0 || (param != nil && param.NoEffect&scope != 0):
		c.add(CheckOptionNoEffect, p, kwd, scope, msgNoEffect)
		return
	case param != nil && param.Allowed&scope == 0:
		c.placement(p, kwd, scope, param.Allowed)
		return
	}
	value := rest[1:]
	if len(value) == 0 {
		// Unless the format is zero-length, parse_option_statement eats the
		// ";" and parse_semi then wants a second one, so dhcpd rejects a bare
		// option (common/parse.c:4924; corpus fixture value:bare@global).
		if !strings.HasPrefix(o.Format, "Z") {
			c.add(CheckValue, p, kwd, scope, msgBare)
		}
		return
	}
	// option, supersede and default set one saved value per scope; prepend
	// and append combine with it (execute.c:310-342, set_option at
	// options.c:2373-2400), so only the first three count for repeats.
	sets := stmt == "option" || stmt == "supersede" || stmt == "default"
	repeatable := param != nil && param.Repeatable
	if value[0].Kind == lexer.Equals {
		// "NAME = expression" is always a data expression, whatever the
		// option's format (parse_option_statement, common/parse.c:4903-4907
		// parse_data_expression; probed: a numeric expression for an integer
		// option is rejected).
		c.whole(value[1:], expr.Data, expr.Data, fr.flags, value[0].Pos, kwd, scope, msgSemi)
		if sets {
			c.repeat(optKey(space, name), repeatable, p, kwd, scope, seen)
		}
		return
	}
	// The value is read by parse_option_data with the option's format
	// (common/parse.c:4920), also for a server option: its plain form has its
	// own parser, so "option server.authoritative true;" takes a boolean (format
	// "f") where "authoritative;" takes none (corpus fixture
	// option:server.authoritative@global).
	g, err := FormatGrammar(o.Format, c.knownSpace)
	if err != nil {
		c.add(CheckValue, p, kwd, scope, err.Error())
		return
	}
	if err := g(value); err != nil {
		c.add(CheckValue, p, kwd, scope, err.Error())
		return
	}
	if sets {
		c.repeat(optKey(space, name), repeatable, p, kwd, scope, seen)
	}
}

// canonName is the canonical spelling of an option name: bare in the dhcp
// space, "space.name" elsewhere.
func canonName(space, name string) string {
	if space == "dhcp" {
		return name
	}
	return space + "." + name
}

// repeatKey is the per-scope repeat key of a non-option entry. A parameter
// is a supersede of its server option (server/confpars.c:778), so it shares
// the key of "option server.NAME".
// A permit that stores a server option (allow/deny/ignore bootp, ...) shares
// the key of that option, except in a pool, where it is a pool permit.
func repeatKey(e *Entry, scope Scope) any {
	if e.Kind == Parameter {
		return optKey("server", e.Keyword)
	}
	if e.Kind == Permit && e.ServerOption != "" && scope != Pool {
		return optKey("server", e.ServerOption)
	}
	return e
}

// repeat records key in the scope instance's seen set and reports L2-repeat
// when it was already there and is not repeatable. For options the key is
// "space\x00name": a second option, supersede or default replaces or is
// dropped in favour of the saved value (options.c:2373-2379, save_option at
// options.c:2838-2842), so the earlier or later statement has no effect.
func (c *Checker) repeat(key any, repeatable bool, p pos.Pos, kwd string, scope Scope, seen map[any]bool) {
	if seen[key] && !repeatable {
		c.add(CheckRepeat, p, kwd, scope, "may appear only once per scope")
	}
	seen[key] = true
}

// knownSpace reports whether the Registry knows the option space name.
func (c *Checker) knownSpace(name string) bool {
	_, ok := c.reg.Space(name)
	return ok
}

// spaceDecl checks "option space …" (server/confpars.c:717-727: global only)
// and adds the space to the Registry.
func (c *Checker) spaceDecl(rest []lexer.Token, p pos.Pos, scope Scope) {
	if scope != Global {
		c.add(CheckScope, p, "option", scope, msgSpaceScope)
		return
	}
	s, err := ParseOptionSpace(rest)
	if err == nil {
		s.Name = strings.ToLower(s.Name)
		err = c.reg.DefineSpace(s)
	}
	if err != nil {
		c.add(CheckDefinition, p, "option", scope, err.Error())
	}
}

// definition checks "option [space.]NAME code N = TYPE"
// (server/confpars.c:733-759: global only) and adds it to the Registry.
func (c *Checker) definition(rest []lexer.Token, p pos.Pos, scope Scope) {
	if scope != Global {
		c.add(CheckScope, p, "option", scope, msgDefScope)
		return
	}
	space, name, code, format, err := ParseOptionDefinition(rest)
	if err == nil {
		err = c.reg.Define(&Option{Space: strings.ToLower(space), Name: strings.ToLower(name),
			Code: code, Format: format})
	}
	if err != nil {
		c.add(CheckDefinition, p, "option", scope, err.Error())
	}
}

// before reports whether a comes before b in the file.
func before(a, b pos.Pos) bool {
	return a.Line < b.Line || (a.Line == b.Line && a.Col < b.Col)
}
