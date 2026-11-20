package catalogue

import (
	"errors"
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
// CheckNoMeaning. The number of arguments is checked too.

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
)

var errEvents = errors.New("expected lease events (commit, release, expiry) joined by or")

// frame is the expression context of the statements being walked: the
// things that may be present when they run, and whether they are in a
// define body. Event bodies (Task 4) get their own flags.
type frame struct {
	flags    expr.Context
	inDefine bool
}

// declFrame is the frame of a declaration scope: options and executable
// statements there run while the server answers a packet for a lease
// (server/dhcp.c:2255-2271, 2478; server/bootp.c:156-172).
var declFrame = frame{flags: expr.Packet | expr.Lease}

// defineFrame is the frame of a define body: the call site is unknown.
var defineFrame = frame{flags: expr.Packet | expr.Lease, inDefine: true}

// classExpr are the class substatements that carry an expression, with the
// type dhcpd parses (C:2470 parse_boolean_expression, C:2511
// parse_data_expression).
var classExpr = map[string]expr.Type{"match if": expr.Boolean, "match": expr.Data, "spawn with": expr.Data}

// logPriorities are the optional first argument of log (P:2602-2613).
var logPriorities = map[string]bool{"fatal": true, "error": true, "info": true, "debug": true}

// optionResolver adapts a Registry to expr.OptionResolver.
type optionResolver struct{ r *Registry }

// Option reports whether option space.name is known; an empty space is
// the dhcp space. An option with one integer format is Numeric.
func (o optionResolver) Option(space, name string) (expr.OptionInfo, bool) {
	if space == "" {
		space = "dhcp"
	}
	opt, ok := o.r.Option(strings.ToLower(space), strings.ToLower(name))
	if !ok {
		return expr.OptionInfo{}, false
	}
	t := expr.Data
	if len(opt.Format) == 1 && strings.ContainsAny(opt.Format, "BbSsLlT") {
		t = expr.Numeric
	}
	return expr.OptionInfo{Type: t}, true
}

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
func (c *Checker) executable(e *Entry, rest []lexer.Token, p pos.Pos, scope Scope, fr frame) {
	kwd := e.Keyword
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
		c.whole(rest[2:], expr.Any, expr.Any, fr.flags, p, kwd, scope, msgSemi)
	case "unset":
		if len(rest) != 1 || !isVarName(rest[0]) {
			c.add(CheckSyntax, at(rest, 0, p), kwd, scope, msgVarName)
		}
	case "eval":
		// parse_expression with context_data and no type check (P:2466).
		c.whole(rest, expr.Any, expr.Any, fr.flags, p, kwd, scope, msgSemi)
	case "return":
		// Outside a define, return evaluates into a NULL result (every
		// top-level execute_statements caller passes result=NULL:
		// server/dhcpd.c:1087, server/dhcp.c:1010, 1265, 2255) and the stop
		// guard (common/execute.c:63, 281-291) never fires, so it neither
		// returns nor stops.
		if !fr.inDefine {
			c.add(CheckNoEffect, p, kwd, scope, msgReturn)
			return
		}
		c.whole(rest, expr.Any, expr.Any, fr.flags, p, kwd, scope, msgSemi)
	case "log":
		c.log(rest, p, scope, fr)
	case "if", "elsif":
		c.condition(rest, p, kwd, scope, fr)
	case "else":
		if len(rest) > 0 {
			if !kw(rest[0], "if") {
				c.add(CheckSyntax, rest[0].Pos, kwd, scope, msgElse)
				return
			}
			c.condition(rest[1:], p, kwd, scope, fr)
		}
	case "switch":
		// parse_expression with context_data_or_numeric (P:3209-3218).
		if len(rest) == 0 || rest[0].Kind != lexer.LParen {
			c.add(CheckSyntax, at(rest, 0, p), kwd, scope, msgLParen)
			return
		}
		if tail, ok := c.switchExpr(rest[1:], fr.flags, rest[0].Pos, scope); ok {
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
func (c *Checker) condition(rest []lexer.Token, p pos.Pos, kwd string, scope Scope, fr frame) {
	if len(rest) > 0 && rest[0].Kind == lexer.LParen {
		if tail, ok := c.expression(rest[1:], expr.Boolean, expr.Boolean, fr.flags, rest[0].Pos, kwd, scope); ok {
			c.closeParen(tail, p, kwd, scope, msgLBrace)
		}
		return
	}
	c.whole(rest, expr.Boolean, expr.Boolean, fr.flags, p, kwd, scope, msgLBrace)
}

// log checks "( [PRIORITY ,] data-expression )" (P:2583-2640).
func (c *Checker) log(rest []lexer.Token, p pos.Pos, scope Scope, fr frame) {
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
	if tail, ok := c.expression(body, expr.Data, expr.Data, fr.flags, open, kwd, scope); ok {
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
