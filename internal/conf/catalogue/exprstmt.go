package catalogue

import (
	"errors"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

// Statements that carry expressions (leg 4). Source references are to
// ISC-DHCP 4.4.3-P1 common/parse.c (P) and server/confpars.c (C).
//
// dhcpd resolves a call of a user function at run time (expr_funcall keeps
// only the name, P:4424; the binding is looked up when the call is
// evaluated), so a call may come before its define in the file. A call of a
// name that is neither a dhcpd function nor defined anywhere in the file
// never yields a value: the evaluator logs "no such function" and returns 0
// (T:539-551; bindings come only from define, T:552-555), so it is
// CheckNoMeaning. The number of arguments is checked too: a wrong count is
// CheckNoMeaning as well, because the call then yields no value
// (T:590-606).

// Fixed messages of the expression statements; none carries input text.
const (
	msgExprExpected = "expression expected"
	msgSemi         = "semicolon expected"
	msgVarName      = "expecting a variable name"
	msgEqual        = "expecting ="
	msgLParen       = "left parenthesis expected"
	msgRParen       = "right parenthesis expected"
	msgLBrace       = "left brace expected"
	msgElse         = "expecting if or a body after else"
	msgFuncHeader   = "expecting a function name and a parenthesised list of parameter names"
	msgReturn       = "return outside a define body neither returns nor stops; use eval"
	msgBoolSwitch   = "a boolean switch never matches a case; only default runs"
	msgLogFatal     = "log (fatal, …) stops dhcpd; not supported"
	msgNoFunc       = "no such function; the call never yields a value"
	msgWrongType    = "expression has the wrong type"
	msgArity        = "wrong number of arguments"
	msgUserArity    = "wrong number of arguments for the defined function; the call never yields a value"
	msgPairing      = "else or elsif must directly follow an if or elsif block"
	msgBeforeCase   = "a statement before the first case of a switch never runs"
	msgDupCase      = "an earlier case has the same value; this case never matches"
	msgDupDefault   = "only the first default of a switch is used"
	msgHexCase      = "expecting hexadecimal number"
	msgColon        = "colon expected"
	msgCaseType     = "case value type differs from the switch; it never matches"
	msgSwitchLabel  = "only allowed as a label inside a switch"
	msgCaseStmt     = "expecting a statement after the case label"
	msgUnknownClass = "the class is not declared before this statement"
)

var errEvents = errors.New("expected lease events (commit, release, expiry) joined by or")

// declFlags are the flags of a declaration scope: options and executable
// statements there run while the server answers a packet for a lease
// (server/dhcp.c:2255-2271, 2478; server/bootp.c:156-172). A define body has
// them too: the call site is unknown.
const declFlags = expr.Packet | expr.Lease

// noMeaningSources maps each fixed L4-no-meaning message (one with no
// "source:" text of its own) to the dhcpd source that proves the construct
// has no effect; it is the Source of those findings.
var noMeaningSources = map[string]string{
	msgNoFunc:     "common/tree.c:539-551",
	msgUserArity:  "common/tree.c:590-606",
	msgBoolSwitch: "common/tree.c:2250-2265; common/execute.c:1084-1116",
	msgCaseType:   "common/execute.c:1054-1098; common/tree.c:2204, 2292",
	msgBeforeCase: "common/execute.c:1042-1116",
	msgDupCase:    "common/execute.c:1042-1116",
	msgDupDefault: "common/execute.c:1108-1113",
}

// DeclContext is the Context of the statements of declaration scope sc
// (Global for the top level): not executable, flags Packet|Lease.
func DeclContext(sc Scope) Context { return Context{Scope: sc, Flags: declFlags} }

// classExpr are the class substatements that carry an expression, with the
// type dhcpd parses (C:2470 parse_boolean_expression, C:2511
// parse_data_expression).
var classExpr = map[string]expr.Type{"match if": expr.Boolean, "match": expr.Data, "spawn with": expr.Data}

// logPriorities are the optional first argument of log (P:2602-2613).
var logPriorities = map[string]bool{"fatal": true, "error": true, "info": true, "debug": true}

// optionResolver adapts a Registry to expr.OptionResolver.
type optionResolver struct{ r *Registry }

// Option reports whether option space.name is known; an empty space is
// the dhcp space.
func (o optionResolver) Option(space, name string) bool {
	if space == "" {
		space = "dhcp"
	}
	_, ok := o.r.Option(strings.ToLower(space), strings.ToLower(name))
	return ok
}

// Resolver returns r as an expr.OptionResolver: option names resolve as
// the checker resolves them (an empty space is the dhcp space).
func (r *Registry) Resolver() expr.OptionResolver { return optionResolver{r} }

// onEvents is the header grammar of on: one or more of commit, release and
// expiry joined by or (P:3106-3145 parse_on_statement).
func onEvents() Grammar {
	return func(ts []lexer.Token) error {
		for i, t := range ts {
			if i%2 == 1 {
				if !kw(t, "or") {
					return errEvents
				}
				continue
			}
			if !kw(t, "commit") && !kw(t, "release") && !kw(t, "expiry") {
				return errEvents
			}
		}
		if len(ts)%2 == 0 {
			return errEvents
		}
		return nil
	}
}

// exprPrescan returns the arity of each function a define block declares
// anywhere in items, and whether any `check "NAME"` expression (the word
// check followed by a string, P:3573) appears: a check expression
// gives class matching a lease (server/class.c:87, 110), so then class
// match expressions may use lease functions.
func exprPrescan(items []cst.Item) (funcs map[string]int, check bool) {
	funcs = map[string]int{}
	var scan func([]cst.Item)
	scan = func(items []cst.Item) {
		for _, it := range items {
			var w []lexer.Token
			switch n := it.(type) {
			case *cst.Statement:
				w = n.Words()
			case *cst.Block:
				w = n.HeaderWords()
				if len(w) > 0 && kw(w[0], "define") {
					if name, arity, ok := funcHeader(w[1:]); ok {
						funcs[name] = arity
					}
				}
				scan(n.Body)
			}
			for i, t := range w {
				if t.Kind == lexer.Word && kw(t, "check") && i+1 < len(w) && w[i+1].Kind == lexer.String {
					check = true
				}
			}
		}
	}
	scan(items)
	return funcs, check
}

// funcHeader parses "NAME ( [PARAM {, PARAM}] )" of a define block
// (P:2316-2387) and returns the lower-case name and the parameter count.
func funcHeader(ts []lexer.Token) (string, int, bool) {
	if len(ts) < 3 || !isVarName(ts[0]) || ts[1].Kind != lexer.LParen || ts[len(ts)-1].Kind != lexer.RParen {
		return "", 0, false
	}
	params := ts[2 : len(ts)-1]
	if len(params) == 0 {
		return strings.ToLower(ts[0].Text), 0, true
	}
	for i, t := range params {
		if i%2 == 1 && t.Kind != lexer.Comma || i%2 == 0 && !isVarName(t) {
			return "", 0, false
		}
	}
	if len(params)%2 == 0 {
		return "", 0, false
	}
	return strings.ToLower(ts[0].Text), (len(params) + 1) / 2, true
}

// isVarName reports whether t is one dhcpd NAME or NUMBER_OR_NAME token.
func isVarName(t lexer.Token) bool {
	return t.Kind == lexer.Word && expr.IsVariableName(t.Text)
}

// classFlags is the frame of a class match or spawn expression:
// classify_client passes no lease (server/class.c:58), check_collection
// passes the caller's (server/class.c:87, 110).
func (c *Checker) classFlags() expr.Context {
	if c.hasCheck {
		return expr.Packet | expr.Lease
	}
	return expr.Packet
}

// executable checks an Executable statement or block header; rest are the
// words after the keyword.
func (c *Checker) executable(e *Entry, rest []lexer.Token, p pos.Pos, ctx Context) {
	kwd, scope := e.Keyword, ctx.Scope
	switch kwd {
	case "execute":
		f, _ := expr.Lookup("execute")
		c.add(CheckExprUnsupported, p, kwd, scope, f.Unsupported)
	case "set", "define":
		if e.Form == Block {
			if _, _, ok := funcHeader(rest); !ok {
				c.add(CheckSyntax, p, kwd, scope, msgFuncHeader)
			}
			return
		}
		if len(rest) == 0 || !isVarName(rest[0]) {
			c.add(CheckSyntax, at(rest, 0, p), kwd, scope, msgVarName)
			return
		}
		if len(rest) < 2 || rest[1].Kind != lexer.Equals {
			c.add(CheckSyntax, at(rest, 1, p), kwd, scope, msgEqual)
			return
		}
		c.whole(rest[2:], expr.Any, expr.Any, ctx.Flags, p, kwd, scope, msgSemi)
	case "unset":
		if len(rest) != 1 || !isVarName(rest[0]) {
			c.add(CheckSyntax, at(rest, 0, p), kwd, scope, msgVarName)
		}
	case "eval":
		// parse_expression with context_data and no type check (P:2466).
		c.whole(rest, expr.Any, expr.Any, ctx.Flags, p, kwd, scope, msgSemi)
	case "return":
		// Outside a define, return evaluates into a NULL result (every
		// top-level execute_statements caller passes result=NULL:
		// server/dhcpd.c:1087, server/dhcp.c:1010, 1265, 2255) and the stop
		// guard (common/execute.c:63, 281-291) never fires, so it neither
		// returns nor stops.
		if !ctx.InDefine {
			c.add(CheckNoEffect, p, kwd, scope, msgReturn)
			return
		}
		c.whole(rest, expr.Any, expr.Any, ctx.Flags, p, kwd, scope, msgSemi)
	case "log":
		c.log(rest, p, scope, ctx.Flags)
	case "if", "elsif":
		c.condition(rest, p, kwd, scope, ctx.Flags)
	case "else":
		if len(rest) > 0 {
			if !kw(rest[0], "if") {
				c.add(CheckSyntax, rest[0].Pos, kwd, scope, msgElse)
				return
			}
			c.condition(rest[1:], p, kwd, scope, ctx.Flags)
		}
	case "add":
		if err := e.ArgsIn(scope)(rest); err != nil {
			c.add(CheckArgs, p, kwd, scope, err.Error())
			return
		}
		if name, ok := stringValue(rest[0]); !ok || !c.classes[name] {
			c.add(CheckUnknownClass, p, kwd, scope, msgUnknownClass)
		}
	case "switch":
		// parse_expression with context_data_or_numeric (P:3209-3218).
		if len(rest) == 0 || rest[0].Kind != lexer.LParen {
			c.add(CheckSyntax, at(rest, 0, p), kwd, scope, msgLParen)
			return
		}
		if tail, ok := c.switchExpr(rest[1:], ctx.Flags, rest[0].Pos, scope); ok {
			c.closeParen(tail, p, kwd, scope, msgLBrace)
		}
	default:
		if args := e.ArgsIn(scope); args != nil {
			if err := args(rest); err != nil {
				c.add(CheckArgs, p, kwd, scope, err.Error())
			}
		}
	}
}

// switchExpr checks a switch expression. dhcpd accepts a boolean one
// (P:3209-3218; cases are then parsed numeric, P:3231-3233), but
// evaluate_numeric_expression yields nothing for boolean operators
// (T:2250-2265), so no case matches and only default runs
// (common/execute.c:1084-1116): that is CheckNoMeaning.
func (c *Checker) switchExpr(ts []lexer.Token, flags expr.Context, p pos.Pos, scope Scope) ([]lexer.Token, bool) {
	const kwd = "switch"
	if len(ts) == 0 {
		c.add(CheckSyntax, p, kwd, scope, msgExprExpected)
		return nil, false
	}
	n, tail, err := expr.Parse(ts, expr.DataOrNumeric)
	if err != nil {
		c.parseError(err, ts, kwd, scope)
		return nil, false
	}
	want := expr.DataOrNumeric
	if n.Type() == expr.Boolean {
		c.add(CheckNoMeaning, n.Pos(), kwd, scope, msgBoolSwitch)
		want = expr.Boolean
	}
	c.problems(n, want, flags, kwd, scope)
	return tail, true
}

// at is the position of ts[i], or p when ts is shorter.
func at(ts []lexer.Token, i int, p pos.Pos) pos.Pos {
	if i < len(ts) {
		return ts[i].Pos
	}
	return p
}

// condition checks an if or elsif condition: a boolean expression, which
// may be wrapped in parentheses that then end it (P:3314-3346).
func (c *Checker) condition(rest []lexer.Token, p pos.Pos, kwd string, scope Scope, flags expr.Context) {
	if len(rest) > 0 && rest[0].Kind == lexer.LParen {
		if tail, ok := c.expression(rest[1:], expr.Boolean, expr.Boolean, flags, rest[0].Pos, kwd, scope); ok {
			c.closeParen(tail, p, kwd, scope, msgLBrace)
		}
		return
	}
	c.whole(rest, expr.Boolean, expr.Boolean, flags, p, kwd, scope, msgLBrace)
}

// log checks "( [PRIORITY ,] data-expression )" (P:2583-2640).
func (c *Checker) log(rest []lexer.Token, p pos.Pos, scope Scope, flags expr.Context) {
	const kwd = "log"
	if len(rest) == 0 || rest[0].Kind != lexer.LParen {
		c.add(CheckSyntax, at(rest, 0, p), kwd, scope, msgLParen)
		return
	}
	open, body := rest[0].Pos, rest[1:]
	if len(body) > 1 && body[0].Kind == lexer.Word && logPriorities[strings.ToLower(body[0].Text)] && body[1].Kind == lexer.Comma {
		// log (fatal, …) calls log_fatal, which exits dhcpd
		// (common/execute.c:506-521): at global scope it runs at start-up
		// and makes dhcpd -t fail (server/dhcpd.c:830, 855, 1087);
		// elsewhere it stops the server on the first matching packet.
		if kw(body[0], "fatal") {
			c.add(CheckExprUnsupported, p, kwd, scope, msgLogFatal)
		}
		open, body = body[1].Pos, body[2:]
	}
	if tail, ok := c.expression(body, expr.Data, expr.Data, flags, open, kwd, scope); ok {
		c.closeParen(tail, p, kwd, scope, msgSemi)
	}
}

// closeParen requires tail to be exactly ")"; after reports anything past it.
func (c *Checker) closeParen(tail []lexer.Token, p pos.Pos, kwd string, scope Scope, after string) {
	switch {
	case len(tail) == 0 || tail[0].Kind != lexer.RParen:
		c.add(CheckSyntax, at(tail, 0, p), kwd, scope, msgRParen)
	case len(tail) > 1:
		c.add(CheckSyntax, tail[1].Pos, kwd, scope, after)
	}
}

// whole checks that ts is one expression and nothing else; trailing is the
// message for words after it.
func (c *Checker) whole(ts []lexer.Token, ctx, want expr.Type, flags expr.Context, p pos.Pos, kwd string, scope Scope, trailing string) {
	if tail, ok := c.expression(ts, ctx, want, flags, p, kwd, scope); ok && len(tail) > 0 {
		c.add(CheckSyntax, tail[0].Pos, kwd, scope, trailing)
	}
}

// expression parses one expression from ts in dhcpd's parse context ctx,
// checks it where a value of type want is required, reports problems under
// kwd, and returns the tokens after it. ok is false when it did not parse;
// p is the position reported when ts is empty.
func (c *Checker) expression(ts []lexer.Token, ctx, want expr.Type, flags expr.Context, p pos.Pos, kwd string, scope Scope) ([]lexer.Token, bool) {
	if len(ts) == 0 {
		c.add(CheckSyntax, p, kwd, scope, msgExprExpected)
		return nil, false
	}
	n, tail, err := expr.Parse(ts, ctx)
	if err != nil {
		c.parseError(err, ts, kwd, scope)
		return nil, false
	}
	c.problems(n, want, flags, kwd, scope)
	return tail, true
}

// parseError reports a parse error of the expression in ts: L4-type for
// dhcpd's type checks, L4-syntax otherwise.
func (c *Checker) parseError(err error, ts []lexer.Token, kwd string, scope Scope) {
	var pe *pos.Error
	if !errors.As(err, &pe) {
		c.add(CheckSyntax, ts[0].Pos, kwd, scope, msgExprExpected)
		return
	}
	check := CheckSyntax
	if typeError(pe.Msg) {
		check = CheckType
	}
	c.add(check, pe.Pos, kwd, scope, pe.Msg)
}

// problems checks n where want is required and reports what expr.Check finds.
func (c *Checker) problems(n expr.Node, want expr.Type, flags expr.Context, kwd string, scope Scope) {
	for _, pr := range expr.Check(n, want, flags, optionResolver{c.reg}, c.funcs) {
		c.problem(n, pr, kwd, scope)
	}
}

// typeError reports whether a parser message is one of dhcpd's type checks
// (P:3447, 3511, 3538 and the operand checks at P:4663-4733).
func typeError(msg string) bool {
	switch msg {
	case "illegal expression relating different types", "expecting data/numeric expression",
		"expecting data expression", "expecting boolean expressions", "expecting numeric expressions",
		"boolean expression expected":
		return true
	}
	return strings.HasPrefix(msg, "expecting a ") && strings.HasSuffix(msg, " expression")
}

// problem reports one expr.Problem of the expression rooted at root.
func (c *Checker) problem(root expr.Node, pr expr.Problem, kwd string, scope Scope) {
	switch pr.Kind {
	case expr.TypeMismatch:
		c.add(CheckType, pr.Pos, kwd, scope, msgWrongType)
	case expr.ArityMismatch:
		c.add(CheckType, pr.Pos, kwd, scope, msgArity)
	case expr.UserArity:
		// dhcpd accepts the call; it yields no value (common/tree.c:590-606).
		c.add(CheckNoMeaning, pr.Pos, kwd, scope, msgUserArity)
	case expr.UnknownFunction:
		c.add(CheckNoMeaning, pr.Pos, kwd, scope, msgNoFunc)
	case expr.UnknownOption:
		c.add(CheckUnknownOption, pr.Pos, kwd, scope, msgUnknownOption)
	case expr.NoMeaning:
		name := funcAt(root, pr.Pos)
		f, _ := expr.Lookup(name)
		msg := "the function has no value here"
		if f != nil {
			msg = f.Name + " has no value here; source: " + f.Source
		}
		c.add(CheckNoMeaning, pr.Pos, kwd, scope, msg)
	case expr.Unsupported:
		msg := "not supported by Mooring"
		if f, ok := expr.Lookup(funcAt(root, pr.Pos)); ok && f.Unsupported != "" {
			msg = f.Unsupported
		}
		c.add(CheckExprUnsupported, pr.Pos, kwd, scope, msg)
	default:
		c.add(CheckSyntax, pr.Pos, kwd, scope, msgWrongType)
	}
}

// funcAt returns the catalogue name of the call or option reference at p
// in the tree rooted at n ("option" for an option reference), or "".
func funcAt(n expr.Node, p pos.Pos) string {
	switch n := n.(type) {
	case *expr.Call:
		if n.P == p {
			return n.Name
		}
		for _, a := range n.Args {
			if s := funcAt(a, p); s != "" {
				return s
			}
		}
	case *expr.OptionRef:
		if n.P == p {
			return "option"
		}
	case *expr.Binary:
		if s := funcAt(n.L, p); s != "" {
			return s
		}
		return funcAt(n.R, p)
	case *expr.Not:
		return funcAt(n.X, p)
	case *expr.Paren:
		return funcAt(n.X, p)
	}
	return ""
}

// stringValue decodes a String token, as dhcpd compares class names.
func stringValue(t lexer.Token) (string, bool) {
	n, _, err := expr.Parse([]lexer.Token{t}, expr.Data)
	if lit, ok := n.(*expr.Literal); err == nil && ok && lit.Kind == expr.LitString {
		return string(lit.Bytes), true
	}
	return "", false
}

// switchType returns the type of the case values of a switch whose header
// words after the keyword are w: data when the switch expression is a data
// expression (is_data_expression, T:3048-3075), numeric otherwise
// (the call in parse_switch_statement, P:3233). ok is false when the expression
// does not parse (already reported).
func switchType(w []lexer.Token) (expr.Type, bool) {
	if len(w) == 0 || w[0].Kind != lexer.LParen {
		return 0, false
	}
	n, _, err := expr.Parse(w[1:], expr.DataOrNumeric)
	if err != nil {
		return 0, false
	}
	if n.Type() == expr.Data {
		return expr.Data, true
	}
	return expr.Numeric, true
}

// switchState is the label state of one switch body.
type switchState struct {
	labelled   bool            // a case or default label came before
	hasDefault bool            // a default label came before
	values     map[string]bool // literal case values so far
}

func newSwitchState() *switchState { return &switchState{values: map[string]bool{}} }

// SplitLabel splits a switch body item's words into the case or default
// label at their start and the words after it. A label is "default:",
// "default :", or "case" up to the first word ending in ":" (the colon may
// be a word of its own or end the value's last word, "case 1:"); a case with
// no colon is all label. ok is false when words start with no label (a bare
// default is not one). dhcpd parses each label as a statement of its own
// (common/parse.c:3238-3289).
func SplitLabel(words []lexer.Token) (label, rest []lexer.Token, ok bool) {
	switch {
	case len(words) == 0:
		return nil, nil, false
	case words[0].Kind == lexer.Word && strings.EqualFold(words[0].Text, "default:"):
		return words[:1], words[1:], true
	case kw(words[0], "default") && len(words) > 1 && words[1].Kind == lexer.Word && words[1].Text == ":":
		return words[:2], words[2:], true
	case !kw(words[0], "case"):
		return nil, nil, false
	}
	for i := 1; i < len(words); i++ {
		if words[i].Kind == lexer.Word && strings.HasSuffix(words[i].Text, ":") {
			return words[:i+1], words[i+1:], true
		}
	}
	return words, nil, true
}

// labels checks the case and default labels at the start of w, a switch
// body item, and returns the words after them; ok is false when w starts
// with no label. Labels may follow each other ("case 1: case 2: STATEMENT"):
// each is a statement of its own (common/parse.c:3254-3289) and execution
// runs on past it (common/execute.c:1042-1116).
func (c *Checker) labels(w []lexer.Token, ctx Context, st *switchState) ([]lexer.Token, bool) {
	label, rest, ok := SplitLabel(w)
	if !ok {
		return w, false
	}
	for {
		c.caseLabel(label, ctx, st)
		next, r, more := SplitLabel(rest)
		if !more {
			return rest, true
		}
		label, rest = next, r
	}
}

// walkSwitch checks the body of a switch; ctx.Switch is its case type.
// dhcpd parses it as executable statements with case labels
// (common/parse.c:3238, :3254); Mooring's lexer keeps ":" in words, so a
// label and the statement after it are one CST item, split here. The
// statement is checked like any statement of an executable body in ctx.
// Execution starts after the first matching case, or the first default
// (common/execute.c:1042-1116), so a statement before the first label, a
// repeated literal value and a second default are CheckNoMeaning.
func (c *Checker) walkSwitch(items []cst.Item, ctx Context) {
	seen := map[any]bool{}
	st := newSwitchState()
	open, broken := false, false
	for _, it := range items {
		var w []lexer.Token
		var body []cst.Item
		block := false
		switch n := it.(type) {
		case *cst.Statement:
			w = n.Words()
		case *cst.Block:
			w, body, block = n.HeaderWords(), n.Body, true
		default:
			continue
		}
		if len(w) == 0 {
			continue
		}
		if rest, ok := c.labels(w, ctx, st); ok {
			// A label after break starts a separate path, so repeats are
			// counted apart, like the branches of an if.
			if broken {
				seen = map[any]bool{}
			}
			open, broken = false, false
			if len(rest) == 0 {
				if block {
					c.add(CheckSyntax, w[0].Pos, labelKeyword(w[0]), ctx.Scope, msgCaseStmt)
				}
				continue
			}
			w = rest
		} else if !st.labelled {
			texts := make([]string, len(w))
			for i, tok := range w {
				texts[i] = tok.Text
			}
			kwd := ""
			if e, _, ok := Lookup(texts, block); ok {
				kwd = e.Keyword
			}
			c.add(CheckNoMeaning, w[0].Pos, kwd, ctx.Scope, msgBeforeCase)
		}
		if block {
			open = c.block(w, body, w[0].Pos, ctx, seen, open)
		} else {
			c.item(w, false, w[0].Pos, ctx, seen)
			open, broken = false, kw(w[0], "break")
		}
	}
}

// labelKeyword is "case" or "default" for the first word of a label.
func labelKeyword(t lexer.Token) string {
	if kw(t, "case") {
		return "case"
	}
	return "default"
}

// caseLabel checks label, one case or default label as SplitLabel returns
// it, in the switch body ctx. dhcpd parses a case value in the case context
// ctx.Switch (parse_case_statement, P:3263) but does not check its type; a
// value of another type never matches, because find_matching_case evaluates
// each case with the switch's evaluator (common/execute.c:1054-1098), which
// returns 0 for it (T:2204 numeric in a data switch, T:2292 data in a
// numeric switch), so it is CheckNoMeaning. Repeats are counted per switch
// body, apart only after a break. In a data switch a hex value takes the
// colon as one more separator (parse_cshl, P:3454), so dhcpd fails (probed).
func (c *Checker) caseLabel(label []lexer.Token, ctx Context, st *switchState) {
	scope, t := ctx.Scope, ctx.Switch
	if !kw(label[0], "case") {
		c.defaultLabel(label[0].Pos, scope, st)
		return
	}
	const kwd = "case"
	st.labelled = true
	value, colon := append([]lexer.Token(nil), label[1:]...), false
	if n := len(value); n > 0 && value[n-1].Kind == lexer.Word && strings.HasSuffix(value[n-1].Text, ":") {
		colon = true
		if v := value[n-1]; len(v.Text) > 1 {
			v.Text = v.Text[:len(v.Text)-1]
			value[n-1] = v
		} else {
			value = value[:n-1]
		}
	}
	if len(value) == 0 {
		c.add(CheckSyntax, label[0].Pos, kwd, scope, msgExprExpected)
		return
	}
	n, tail, err := expr.ParseIn(value, t)
	if err != nil {
		c.parseError(err, value, kwd, scope)
		return
	}
	if len(tail) > 0 {
		c.add(CheckSyntax, tail[0].Pos, kwd, scope, msgColon)
		return
	}
	if !colon {
		c.add(CheckSyntax, value[len(value)-1].Pos, kwd, scope, msgColon)
		return
	}
	lit, isLit := n.(*expr.Literal)
	if t == expr.Data && isLit && lit.Kind != expr.LitString {
		c.add(CheckSyntax, n.Pos(), kwd, scope, msgHexCase)
		return
	}
	before := len(c.out)
	if got := n.Type(); got != t && got != expr.Any {
		c.add(CheckNoMeaning, n.Pos(), kwd, scope, msgCaseType)
	}
	c.problems(n, expr.Any, ctx.Flags, kwd, scope)
	if isLit && len(c.out) == before {
		key := string(lit.Bytes)
		if lit.Kind == expr.LitNumber {
			key = "#" + strconv.FormatInt(lit.Num, 10)
		}
		if st.values[key] {
			c.add(CheckNoMeaning, label[0].Pos, kwd, scope, msgDupCase)
		}
		st.values[key] = true
	}
}

// defaultLabel records a default label; only the first is ever selected
// (common/execute.c:1108-1113).
func (c *Checker) defaultLabel(p pos.Pos, scope Scope, st *switchState) {
	st.labelled = true
	if st.hasDefault {
		c.add(CheckNoMeaning, p, "default", scope, msgDupDefault)
	}
	st.hasDefault = true
}
