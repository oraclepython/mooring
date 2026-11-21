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
	classes  map[string]bool    // classes declared so far (Check) or in the last Check's file
	out      []Finding
}

// NewChecker returns a Checker whose Registry holds only the built-in option
// spaces and options.
func NewChecker() *Checker {
	return &Checker{reg: NewRegistry()}
}

// Check applies the catalogue to a parsed file and returns findings in file
// order. Expressions in statements and block headers are checked; the
// bodies of if, elsif, else, on, define and switch are walked with dhcpd's
// executable-statement rules (see Context). Check starts from a fresh
// Registry and applies the file's option spaces and definitions in order;
// that Registry, and the file's defined functions and classes, stay in the
// Checker, so CheckStatement afterwards sees them (add then accepts any
// class of that file, wherever it is declared).
func (c *Checker) Check(f *cst.File) []Finding {
	c.reg = NewRegistry()
	c.later = prescan(f.Items)
	c.funcs, c.hasCheck = exprPrescan(f.Items)
	c.classes = map[string]bool{}
	c.out = nil
	c.walk(f.Items, DeclContext(Global))
	out := c.out
	c.later, c.out = nil, nil
	return out
}

// CheckStatement checks one statement (block=false) or block header
// (block=true) in ctx, in the same order as the file walk, and returns its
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
//
// ctx is DeclContext of the enclosing declaration scope for a statement
// there; inside an executable body it must be BodyContext of each enclosing
// block header in turn, or the executable-statement rules, expression flags
// and define rules are not applied. A zero-value Context (zero Flags) means
// Packet|Lease, the flags of a declaration scope. With ctx.Switch set (a
// switch body), case and default labels at the start of words are checked
// against the case type and the statement after them like any other; the
// label rules that need the whole body (a statement before the first label,
// a repeated value or default) need Check.
func (c *Checker) CheckStatement(words []lexer.Token, block bool, ctx Context) []Finding {
	if len(words) == 0 {
		return nil
	}
	if ctx.Flags == 0 {
		ctx.Flags = declFlags
	}
	child := &Checker{reg: c.reg.clone(), funcs: c.funcs, hasCheck: c.hasCheck, classes: c.classes}
	if ctx.Switch != 0 {
		if rest, ok := child.labels(words, ctx, newSwitchState()); ok {
			if len(rest) == 0 {
				if block {
					child.add(CheckSyntax, words[0].Pos, labelKeyword(words[0]), ctx.Scope, msgCaseStmt)
				}
				return child.out
			}
			words = rest
		}
	}
	child.item(words, block, words[0].Pos, ctx, map[any]bool{})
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
	f := Finding{Check: check, Pos: p, Keyword: kw, Scope: sc, Msg: msg}
	if check == CheckNoMeaning {
		f.Source = noMeaningSources[msg]
	}
	c.out = append(c.out, f)
}

// placement reports L2-placement. No allowed scope means a switch label
// (case, default; or default:), valid only inside a switch body.
func (c *Checker) placement(p pos.Pos, kw string, sc, allowed Scope) {
	msg := "allowed in: " + allowed.String()
	if allowed == 0 {
		msg = msgSwitchLabel
	}
	c.out = append(c.out, Finding{Check: CheckPlacement, Pos: p, Keyword: kw, Scope: sc,
		Allowed: allowed, Msg: msg})
}

// msgNotInBody is the placement message of a statement that dhcpd's
// parse_executable_statement refuses.
const (
	msgNotInBody      = "not allowed inside a conditional or event block"
	msgDefInBody      = "option definitions are not allowed inside a conditional or event block"
	msgSpaceDefInBody = "option space declarations are not allowed inside a conditional or event block"
)

// walk checks the items of one scope or body instance in ctx; repeats are
// per instance, so the branches of an if are checked apart. open tracks
// whether the previous item ends an if chain that else or elsif may
// continue (comments do not break it).
func (c *Checker) walk(items []cst.Item, ctx Context) {
	seen := map[any]bool{}
	open := false
	for _, it := range items {
		switch n := it.(type) {
		case *cst.Statement:
			c.item(n.Words(), false, n.Pos(), ctx, seen)
			open = false
		case *cst.Block:
			open = c.block(n.HeaderWords(), n.Body, n.Pos(), ctx, seen, open)
		}
	}
}

// block checks the block with header w and body in ctx, walking the body
// unless the header is refused, and reports whether it leaves an if chain
// open. An else or elsif with no open chain is L4-pairing: dhcpd parses
// them only as part of an if (common/parse.c:3368-3419), so a stray one
// fails. A class joins dhcpd's class list after its body
// (server/confpars.c:2575), so it is recorded for add after the walk.
func (c *Checker) block(w []lexer.Token, body []cst.Item, p pos.Pos, ctx Context, seen map[any]bool, open bool) bool {
	if len(w) > 0 && !open && (kw(w[0], "else") || kw(w[0], "elsif")) {
		c.add(CheckPairing, p, strings.ToLower(w[0].Text), ctx.Scope, msgPairing)
		return false
	}
	e := c.item(w, true, p, ctx, seen)
	if e == nil || e.Unsupported != "" || e.Kind == Deferred {
		return false
	}
	if e.Kind == Executable {
		if e.Allowed&ctx.Scope == 0 {
			return false
		}
		bctx := BodyContext(ctx, w)
		if e.Keyword == "switch" {
			if bctx.Switch != 0 {
				c.walkSwitch(body, bctx)
			}
			return false
		}
		c.walk(body, bctx)
		return e.Keyword == "if" || e.Keyword == "elsif" || (e.Keyword == "else" && len(w) > 1 && kw(w[1], "if"))
	}
	if _, executable, ok := headerScope(w); ok && !executable {
		c.walk(body, BodyContext(ctx, w))
	}
	if e.Keyword == "class" && len(w) > 1 && w[1].Kind == lexer.String {
		if name, ok := stringValue(w[1]); ok {
			c.classes[name] = true
		}
	}
	return false
}

// BodyContext returns the Context of the body of the block whose header
// words are header, opened in parent: the expression context map the file
// walk uses. A declaration block (subnet, host, class, ...) gives
// DeclContext of its scope. An executable block keeps parent's Scope and
// sets Exec: if, elsif and else inherit parent's Flags and InDefine; define
// sets Packet|Lease and InDefine; on replaces the flags with its events'
// (expiry has no packet, server/mdb.c:1532; commit and release have both,
// server/dhcp.c:3168, server/mdb.c:1764) and, running later, resets
// InDefine; switch inherits and sets Switch to its case type (zero when its
// expression does not parse). Only a switch body is a switch body: Switch is
// zero in every other body. A zero parent.Flags counts as Packet|Lease. An
// unknown header gives parent with Switch zero.
func BodyContext(parent Context, header []lexer.Token) Context {
	if parent.Flags == 0 {
		parent.Flags = declFlags
	}
	sc, executable, ok := headerScope(header)
	if !ok {
		parent.Switch = 0
		return parent
	}
	if !executable {
		return DeclContext(sc)
	}
	body := Context{Scope: parent.Scope, Exec: true, Flags: parent.Flags, InDefine: parent.InDefine}
	switch strings.ToLower(header[0].Text) {
	case "define":
		body.Flags, body.InDefine = declFlags, true
	case "on":
		body.Flags, body.InDefine = onFlags(header[1:]), false
	case "switch":
		if t, ok := switchType(header[1:]); ok {
			body.Switch = t
		}
	}
	return body
}

// onFlags are the flags of an on body: the union over its events; an
// unknown event (already reported) counts as commit.
func onFlags(events []lexer.Token) expr.Context {
	var f expr.Context
	for i, t := range events {
		switch {
		case i%2 == 1:
		case kw(t, "expiry"):
			f |= expr.Lease
		default:
			f |= declFlags
		}
	}
	if f == 0 {
		f = declFlags
	}
	return f
}

// inBody reports whether dhcpd's parse_executable_statement
// (common/parse.c:2095) accepts statement or block e: its own cases, the
// parameter permits of parse_allow_deny, and key and zone blocks.
// Parameters are not listed: they are reached through their server option.
func inBody(e *Entry) bool {
	switch e.Kind {
	case Executable, OptionStatement, Deferred:
		return true
	case Permit:
		return e.ServerOption != ""
	}
	switch e.Keyword {
	case "db-time-format", "parse-vendor-option":
		return e.Form == Statement
	case "key", "zone":
		return e.Form == Block
	}
	return false
}

// bodyItem checks a statement or block header inside an executable body.
// It returns the entry to check as usual, or nil when it is done: a
// parameter is checked as "supersede server.NAME VALUE" (the config_universe
// fallback, common/parse.c:2714-2727, parses it with the option's format),
// and anything else dhcpd refuses is L2-placement. An allow or deny of a
// server option is a parameter here, never a pool permit, so it takes the
// scopes of its ignore form.
func (c *Checker) bodyItem(e *Entry, w []lexer.Token, block bool, p pos.Pos, ctx Context, seen map[any]bool) *Entry {
	if inBody(e) {
		if e.Kind == Permit && !strings.HasPrefix(e.Keyword, "ignore ") {
			_, key, _ := strings.Cut(e.Keyword, " ")
			if ie, _, ok := Lookup([]string{"ignore", key}, false); ok {
				cp := *e
				cp.Allowed, cp.NoEffect = ie.Allowed, ie.NoEffect
				return &cp
			}
		}
		return e
	}
	if !block {
		if _, ok := c.reg.Option("server", strings.ToLower(w[0].Text)); ok {
			sup, _, _ := Lookup([]string{"supersede"}, false)
			name := w[0]
			name.Text = "server." + name.Text
			c.option(sup, append([]lexer.Token{name}, w[1:]...), p, ctx, seen)
			return nil
		}
	}
	c.out = append(c.out, Finding{Check: CheckPlacement, Pos: p, Keyword: e.Keyword, Scope: ctx.Scope, Msg: msgNotInBody})
	return nil
}

// item checks one statement or block header in ctx and returns its entry,
// or nil when it was not found or an executable body refuses it.
func (c *Checker) item(w []lexer.Token, block bool, p pos.Pos, ctx Context, seen map[any]bool) *Entry {
	scope := ctx.Scope
	texts := make([]string, len(w))
	for i, t := range w {
		texts[i] = t.Text
	}
	e, n, ok := Lookup(texts, block)
	if !ok {
		c.add(CheckUnknown, p, "", scope, "not a dhcpd statement")
		return nil
	}
	if ctx.Exec {
		if e = c.bodyItem(e, w, block, p, ctx, seen); e == nil {
			return nil
		}
	}
	if block && e.Keyword == "failover peer" && len(texts) > 3 && strings.EqualFold(texts[3], "state") {
		c.add(CheckUnsupported, p, e.Keyword, scope, "failover peer state blocks belong to the lease file")
		return nil
	}
	if e.Kind == OptionStatement {
		c.option(e, w[n:], p, ctx, seen)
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
		c.executable(e, w[n:], p, ctx)
	default:
		if want, ok := classExpr[e.Keyword]; ok {
			c.whole(w[n:], want, want, c.classFlags(), p, e.Keyword, scope, msgSemi)
		} else if e.Expr && len(w) > n && w[n].Kind == lexer.Equals {
			// "keyword = expression": parse_option_statement reads a data
			// expression whatever the format (see param).
			if e.ExprUnsupported != "" {
				c.add(CheckUnsupported, p, e.Keyword, scope, e.ExprUnsupported)
				return e
			}
			c.whole(w[n+1:], expr.Data, expr.Data, ctx.Flags, w[n].Pos, e.Keyword, scope, msgSemi)
		} else if args := e.ArgsIn(scope); args != nil {
			if err := args(w[n:]); err != nil {
				c.add(CheckArgs, p, e.Keyword, scope, err.Error())
				return e
			}
		}
		c.repeat(repeatKey(e, ctx), e.Repeatable, p, e.Keyword, scope, seen)
	}
	return e
}

// option checks an option, supersede, default, prepend or append statement;
// rest are the words after the keyword.
func (c *Checker) option(e *Entry, rest []lexer.Token, p pos.Pos, ctx Context, seen map[any]bool) {
	kwd, scope := e.Keyword, ctx.Scope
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
	// In an executable body the OPTION case reads an option name and value
	// only (common/parse.c:2200-2213); probed: "no option named space".
	if ctx.Exec && kwd == "option" && len(rest) > 0 && kw(rest[0], "space") {
		c.add(CheckScope, p, kwd, scope, msgSpaceDefInBody)
		return
	}
	if ctx.Exec && kwd == "option" && len(rest) > 1 && kw(rest[1], "code") {
		c.add(CheckScope, p, kwd, scope, msgDefInBody)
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
		if param != nil && param.ExprUnsupported != "" {
			c.add(CheckOptionUnsupported, p, kwd, scope, param.ExprUnsupported)
			return
		}
		// "NAME = expression" is always a data expression, whatever the
		// option's format (parse_option_statement, common/parse.c:4903-4907
		// parse_data_expression; probed: a numeric expression for an integer
		// option is rejected).
		c.whole(value[1:], expr.Data, expr.Data, ctx.Flags, value[0].Pos, kwd, scope, msgSemi)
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
// the key of that option, except in a pool outside an executable body,
// where it is a pool permit.
func repeatKey(e *Entry, ctx Context) any {
	if e.Kind == Parameter {
		return optKey("server", e.Keyword)
	}
	if e.Kind == Permit && e.ServerOption != "" && (ctx.Scope != Pool || ctx.Exec) {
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
