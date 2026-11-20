package expr

import (
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

// Source references below are to ISC-DHCP 4.4.3-P1: P is common/parse.c and
// T is common/tree.c, and C is common/conflex.c.
//
// Splitting Words. Mooring's lexer keeps "+ - * / % & | ^ : ." inside Word
// tokens, while dhcpd's conflex (C:262-310) makes each of them a token of its
// own. The parser therefore re-scans the head Word with dhcpd's rules, and
// pushes any unused rest of the Word back as a new Word with an adjusted
// position (Parse returns it in the remaining tokens):
//
//   - a token starting with a letter is a name and runs through
//     [A-Za-z0-9_-] (C:700-722, read_num_or_name). It is "number or name"
//     (hex-only) when every character after the first is a hex digit;
//   - a token starting with a digit or "-" runs through [A-Za-z0-9_-]
//     (C:540-650, read_number). It is a number when all digits, a
//     number-or-name when all hex digits, a name otherwise. A token that is
//     only "-" is a NUMBER too: read_number means to return MINUS for it but
//     tests tokbuf[1], the terminator it has just written (C:687-691), so
//     dhcpd never produces the minus operator and `1 - 2` ends the
//     expression after 1 (probed: rejected). So `1-2` is ONE name, `1 -2`
//     is 1 then the number -2, and `host-name` stays a name;
//   - any other character is a one-character punctuation token. "." and ":"
//     only matter inside option names (taken whole by parseOptionName) and
//     inside colon-separated hex (`01:02`, parse_cshl, P:3454).
//
// Parse errors are *pos.Error with fixed messages; the position is that of
// the offending token, and never contains source text.

const maxDepth = 400

type atomKind uint8

const (
	aEnd     atomKind = iota // end of tokens (EOF)
	aName                    // dhcpd NAME
	aNum                     // dhcpd NUMBER
	aNumName                 // dhcpd NUMBER_OR_NAME
	aPunct                   // any other single character
	aString
	aLParen
	aRParen
	aComma
	aEquals
	aOp // != ~= ~~
	aOther
)

// atom is the dhcpd token at the head of the stream; n is the number of bytes
// of the head lexer token it covers.
type atom struct {
	kind atomKind
	text string
	pos  pos.Pos
	n    int
}

type stream struct {
	cur  lexer.Token
	has  bool
	rest []lexer.Token
}

type parser struct {
	s     stream
	end   pos.Pos
	depth int
	soft  *pos.Error // the last "expression expected" error from nonBinary
}

// Parse parses one expression from toks, which must be the significant
// tokens (trivia dropped), and returns the tokens after it. want is the
// context type as dhcpd's parse_boolean_expression (P:3437),
// parse_data_expression (P:3504) and parse_numeric_expression (P:3531) pass
// it; Any is parse_expression with context_any, and DataOrNumeric is
// context_data_or_numeric as `switch` uses it (P:3210), with no check of the
// result type. A numeric literal is a number
// only in the Numeric context and hex data elsewhere (P:4201).
func Parse(toks []lexer.Token, want Type) (Node, []lexer.Token, error) {
	return parse(toks, want, true)
}

// ParseIn is parse_expression in context ctx with no check of the result
// type, as parse_case_statement parses a case value in the switch's case
// context (P:3263): a string value in a numeric switch parses, and only
// never matches.
func ParseIn(toks []lexer.Token, ctx Type) (Node, []lexer.Token, error) {
	return parse(toks, ctx, false)
}

// parse is Parse, checking the result type only when check is set.
func parse(toks []lexer.Token, want Type, check bool) (Node, []lexer.Token, error) {
	p := &parser{s: stream{rest: toks}, end: pos.Pos{Offset: 0, Line: 1, Col: 1}}
	if n := len(toks); n > 0 {
		last := toks[n-1]
		p.end = last.Pos
		p.end.Offset += len(last.Text)
		p.end.Col += len(last.Text)
	}
	var n Node
	var err error
	if check {
		n, err = p.typed(want)
	} else {
		n, err = p.expr(want, nil, "")
	}
	if err != nil {
		return nil, nil, err
	}
	return n, p.remaining(), nil
}

func (p *parser) remaining() []lexer.Token {
	if p.s.has {
		return append([]lexer.Token{p.s.cur}, p.s.rest...)
	}
	return p.s.rest
}

func (p *parser) errAt(at pos.Pos, msg string) *pos.Error {
	return &pos.Error{Pos: at, Msg: msg}
}

// load makes the head token the first non-trivia token.
func (p *parser) load() {
	for !p.s.has && len(p.s.rest) > 0 {
		t := p.s.rest[0]
		p.s.rest = p.s.rest[1:]
		if !t.Kind.IsTrivia() {
			p.s.cur, p.s.has = t, true
		}
	}
}

func isAlpha(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isXDigit(c byte) bool {
	return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}
func isNameChar(c byte) bool { return isAlpha(c) || isDigit(c) || c == '_' || c == '-' }

// scanWord classifies the dhcpd token at the start of w (non-empty).
func scanWord(w string) (atomKind, int) {
	c := w[0]
	switch {
	case isAlpha(c):
		kind := aNumName
		n := 1
		for ; n < len(w) && isNameChar(w[n]); n++ {
			if !isXDigit(w[n]) {
				kind = aName
			}
		}
		return kind, n
	case isDigit(c) || c == '-':
		kind := aNum
		n := 1
		for ; n < len(w); n++ {
			d := w[n]
			if kind == aNum && isDigit(d) {
				continue
			}
			if kind != aName && isXDigit(d) {
				kind = aNumName
				continue
			}
			if n == 2 && isXDigit(d) && w[0] == '0' && (w[1] == 'x' || w[1] == 'X') {
				kind = aNumName
				continue
			}
			if isNameChar(d) {
				kind = aName
				continue
			}
			break
		}
		return kind, n
	}
	n := 1
	for n < len(w) && w[n]&0xC0 == 0x80 { // keep a UTF-8 sequence whole
		n++
	}
	return aPunct, n
}

func (p *parser) peek() atom {
	p.load()
	if !p.s.has {
		return atom{kind: aEnd, pos: p.end}
	}
	t := p.s.cur
	switch t.Kind {
	case lexer.Word:
		k, n := scanWord(t.Text)
		return atom{k, t.Text[:n], t.Pos, n}
	case lexer.String:
		return atom{aString, t.Text, t.Pos, len(t.Text)}
	case lexer.LParen:
		return atom{aLParen, t.Text, t.Pos, len(t.Text)}
	case lexer.RParen:
		return atom{aRParen, t.Text, t.Pos, len(t.Text)}
	case lexer.Comma:
		return atom{aComma, t.Text, t.Pos, len(t.Text)}
	case lexer.Equals:
		return atom{aEquals, t.Text, t.Pos, len(t.Text)}
	case lexer.Op:
		return atom{aOp, t.Text, t.Pos, len(t.Text)}
	case lexer.EOF:
		return atom{aEnd, t.Text, t.Pos, 0}
	}
	return atom{aOther, t.Text, t.Pos, len(t.Text)}
}

// skip consumes the atom a, which must be the result of peek.
func (p *parser) skip(a atom) {
	if a.kind == aEnd {
		return
	}
	if a.n >= len(p.s.cur.Text) {
		p.s.has = false
		return
	}
	t := p.s.cur
	t.Text = t.Text[a.n:]
	t.Pos.Offset += a.n
	t.Pos.Col += a.n
	p.s.cur = t
}

func (p *parser) expect(k atomKind, msg string) (atom, error) {
	a := p.peek()
	if a.kind != k {
		return a, p.errAt(a.pos, msg)
	}
	p.skip(a)
	return a, nil
}

// typed is parse_boolean/data/numeric_expression: parse_expression in the
// wanted context, then the result must have that type, or be Any (a variable
// reference or function call, P:3447, 3511, 3538).
func (p *parser) typed(want Type) (Node, error) {
	n, err := p.expr(want, nil, "")
	if err != nil {
		return nil, err
	}
	if want != Any && want != DataOrNumeric && n.Type() != want && n.Type() != Any {
		return nil, p.errAt(n.Pos(), "expecting a "+want.String()+" expression")
	}
	return n, nil
}

// opVal is T:3119 op_val; a smaller value binds tighter.
func opVal(op string) int {
	switch op {
	case "=", "!=", "~=", "~~":
		return 4
	case "and", "or":
		return 3
	case "+", "-":
		return 2
	case "*", "/", "%":
		return 1
	}
	return 100 // & | ^ (the "need sane precedences" group)
}

// opContext is T:3216 op_context for the binary operators.
func opContext(op string) Type {
	switch op {
	case "=", "!=", "~=", "~~":
		return Data
	case "and", "or":
		return Boolean
	}
	return Numeric
}

// peekOp reads a binary operator, returning "" when the next token is not
// one. The returned stream state is the state after the operator. The
// spellings are the cases at P:4533-4600; "!" and "~" may be followed by a
// separate "=" or "~" token as in dhcpd.
func (p *parser) peekOp() (op string, after stream, err error) {
	a := p.peek()
	save := p.s
	defer func() { after, p.s = p.s, save }()
	switch a.kind {
	case aOp:
		p.skip(a)
		return a.text, p.s, nil
	case aEquals:
		p.skip(a)
		return "=", p.s, nil
	case aName:
		if l := strings.ToLower(a.text); l == "and" || l == "or" {
			p.skip(a)
			return l, p.s, nil
		}
	case aPunct:
		switch a.text {
		case "+", "*", "/", "%", "&", "|", "^":
			p.skip(a)
			return a.text, p.s, nil
		case "!": // P:4533
			p.skip(a)
			b := p.peek()
			if b.kind != aEquals {
				return "", p.s, p.errAt(b.pos, "! in boolean context without =")
			}
			p.skip(b)
			return "!=", p.s, nil
		case "~": // P:4547
			p.skip(a)
			b := p.peek()
			switch {
			case b.kind == aPunct && b.text == "~":
				p.skip(b)
				return "~~", p.s, nil
			case b.kind == aEquals:
				p.skip(b)
				return "~=", p.s, nil
			}
			return "", p.s, p.errAt(b.pos, "expecting ~= or ~~ operator")
		}
	}
	return "", p.s, nil
}

// expr is parse_expression (P:4463). lhs and binop are the already parsed
// left operand and its operator when called to continue a subexpression.
// The loop follows P:4475-4660: it is left associative, except that when the
// pending operator's op_val is lower than the next one's (T:3200 op_precedence,
// used at P:4633) the right operand becomes the left operand of the next.
func (p *parser) expr(ctx Type, lhs Node, binop string) (Node, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxDepth {
		return nil, p.errAt(p.peek().pos, "expression too deeply nested")
	}
	for {
		rhs, err := p.nonBinary(ctx)
		if err != nil {
			if lhs != nil && err == error(p.soft) {
				return nil, p.errAt(p.soft.Pos, "expecting right-hand side")
			}
			return nil, err
		}
		next, after, err := p.peekOp()
		if err != nil {
			return nil, err
		}
		if next != "" {
			ctx = rhs.Type()
		}
		if lhs == nil {
			if next == "" {
				return rhs, nil
			}
			lhs, binop = rhs, next
			p.s = after
			continue
		}
		if binop != "" && next != "" && opVal(binop)-opVal(next) < 0 {
			p.s = after
			sub, err := p.expr(opContext(next), rhs, next)
			if err != nil {
				return nil, err
			}
			rhs, next = sub, ""
		}
		if binop != "" {
			if err := p.checkTypes(binop, lhs, rhs); err != nil {
				return nil, err
			}
		}
		if next == "" {
			return &Binary{P: lhs.Pos(), Op: binop, L: lhs, R: rhs}, nil
		}
		p.s = after
		lhs = &Binary{P: lhs.Pos(), Op: binop, L: lhs, R: rhs}
		binop = next
	}
}

// checkTypes is the operand check at P:4663-4733.
func (p *parser) checkTypes(op string, lhs, rhs Node) error {
	if msg := opTypeError(op, lhs.Type(), rhs.Type()); msg != "" {
		return p.errAt(rhs.Pos(), msg)
	}
	return nil
}

// opTypeError is the operand check at P:4663-4733 for operator op with
// operand types lt and rt; it returns the error message, or "" when the
// operands are fine.
func opTypeError(op string, lt, rt Type) string {
	if rt != Any && lt != Any && rt != lt {
		return "illegal expression relating different types"
	}
	switch op {
	case "=", "!=":
		if rt == Boolean {
			return "expecting data/numeric expression"
		}
	case "~~": // iregex_match has no case in the C switch
	case "~=":
		if rt != Data {
			return "expecting data expression"
		}
	case "and", "or":
		if rt != Boolean && rt != Any {
			return "expecting boolean expressions"
		}
	default:
		if rt != Numeric && rt != Any {
			return "expecting numeric expressions"
		}
	}
	return ""
}

// A keyword that takes no arguments, with its result type (P:3657-3668,
// 3974-4030, and the constants at P:4225-4303).
var noArg = map[string]Type{
	"static": Boolean, "known": Boolean,
	"hardware": Data, "leased-address": Data, "filename": Data,
	"server-name": Data, "null": Data, "host-decl-name": Data,
	"client-state": Numeric, "lease-time": Numeric,
	"booting": Numeric, "reboot": Numeric, "select": Numeric,
	"request": Numeric, "bound": Numeric, "renew": Numeric, "rebind": Numeric,
	"ns-formerr": Numeric, "ns-noerror": Numeric, "ns-notauth": Numeric,
	"ns-notimp": Numeric, "ns-notzone": Numeric, "ns-nxdomain": Numeric,
	"ns-nxrrset": Numeric, "ns-refused": Numeric, "ns-servfail": Numeric,
	"ns-yxdomain": Numeric, "ns-yxrrset": Numeric,
}

// A keyword whose arguments are a parenthesised list: d is a data
// expression, n a numeric one. The cases are at P:3671-3890 (substring,
// suffix, lcase, ucase, binary-to-ascii, reverse), P:4030 (packet) and
// P:4390 (v6relay).
var fixedArgs = map[string]struct {
	spec string
	typ  Type
}{
	"substring": {"dnn", Data}, "suffix": {"dn", Data}, "lcase": {"d", Data},
	"ucase": {"d", Data}, "binary-to-ascii": {"nndd", Data},
	"reverse": {"nd", Data}, "packet": {"nn", Data}, "v6relay": {"nd", Data},
}

func (p *parser) nonBinaryDepth() error {
	p.depth++
	if p.depth > maxDepth {
		return p.errAt(p.peek().pos, "expression too deeply nested")
	}
	return nil
}

// nonBinary is parse_non_binary (P:3554). Source lines per form are given
// at each case.
func (p *parser) nonBinary(ctx Type) (Node, error) {
	if err := p.nonBinaryDepth(); err != nil {
		return nil, err
	}
	defer func() { p.depth-- }()
	a := p.peek()
	switch a.kind {
	case aString: // P:4057
		p.skip(a)
		b, ok := decodeString(a.text)
		if !ok {
			return nil, p.errAt(a.pos, "invalid string escape")
		}
		return &Literal{P: a.pos, Kind: LitString, Bytes: b}, nil
	case aLParen: // P:3620
		p.skip(a)
		x, err := p.expr(ctx, nil, "")
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(aRParen, "right paren expected"); err != nil {
			return nil, err
		}
		return &Paren{P: a.pos, X: x}, nil
	case aNum: // P:4201
		if ctx == Numeric || ctx == DataOrNumeric {
			// dhcpd reads a number with atoi (P:4201), so a lone "-" is 0
			// (probed: encode-int(-, 8) passes dhcpd -t).
			if a.text == "-" {
				p.skip(a)
				return &Literal{P: a.pos, Kind: LitNumber, Num: 0}, nil
			}
			v, err := strconv.ParseInt(a.text, 10, 64)
			if err != nil {
				return nil, p.errAt(a.pos, "number out of range")
			}
			p.skip(a)
			return &Literal{P: a.pos, Kind: LitNumber, Num: v}, nil
		}
		return p.hexData()
	case aNumName: // P:4214
		if _, ok := p.keywordKind(a); !ok && !isReserved(a.text) {
			return p.hexData()
		}
	case aName:
	default:
		return nil, p.noExpr(a)
	}
	return p.name(a)
}

// keywordKind reports whether the name is one of the keywords this parser
// handles; the names dhcpd tokenises as keywords but that are not
// expression forms are variable names here.
func (p *parser) keywordKind(a atom) (string, bool) {
	l := strings.ToLower(a.text)
	return l, isKeyword(l)
}

// isKeyword reports whether the lower-case name is a keyword form this
// parser handles.
func isKeyword(l string) bool {
	if _, ok := noArg[l]; ok {
		return true
	}
	if _, ok := fixedArgs[l]; ok {
		return true
	}
	switch l {
	case "check", "not", "exists", "concat", "pick-first-value", "pick", "option",
		"config-option", "extract-int", "encode-int", "defined",
		"gethostname", "gethostbyname", "and", "or", "encapsulate":
		return true
	}
	return false
}

// isReserved reports whether intern() makes the word a keyword token (see
// reserved); such a word is not NAME or NUMBER_OR_NAME.
func isReserved(w string) bool {
	_, ok := reserved[strings.ToLower(w)]
	return ok
}

func (p *parser) noExpr(a atom) error {
	p.soft = p.errAt(a.pos, "expression expected")
	return p.soft
}

// name handles a NAME token: a keyword form, a variable reference or a
// function call (P:4375-4460, the default case).
func (p *parser) name(a atom) (Node, error) {
	l, kw := p.keywordKind(a)
	if kw {
		switch l {
		case "and", "or", "encapsulate": // no case in parse_non_binary
			return nil, p.noExpr(a)
		}
		p.skip(a)
		return p.keyword(l, a)
	}
	if isReserved(a.text) { // P:4396: keyword tokens are not names
		return nil, p.noExpr(a)
	}
	p.skip(a)
	if b := p.peek(); b.kind == aLParen { // P:4396
		p.skip(b)
		call := &Call{P: a.pos, Name: a.text, T: Any}
		for {
			x, err := p.expr(Any, nil, "")
			if err != nil {
				return nil, err
			}
			call.Args = append(call.Args, x)
			c := p.peek()
			if c.kind != aComma {
				break
			}
			p.skip(c)
		}
		if _, err := p.expect(aRParen, "right paren expected"); err != nil {
			return nil, err
		}
		return call, nil
	}
	return &VarRef{P: a.pos, Name: a.text}, nil
}

// keyword parses the rest of keyword form l, whose keyword token a has
// been consumed.
func (p *parser) keyword(l string, a atom) (Node, error) {
	if t, ok := noArg[l]; ok {
		return &Call{P: a.pos, Name: l, T: t}, nil
	}
	if f, ok := fixedArgs[l]; ok {
		args, err := p.argList(f.spec)
		if err != nil {
			return nil, err
		}
		return &Call{P: a.pos, Name: l, Args: args, T: f.typ}, nil
	}
	switch l {
	case "check": // P:3573
		s, err := p.expect(aString, "string expected")
		if err != nil {
			return nil, err
		}
		b, ok := decodeString(s.text)
		if !ok {
			return nil, p.errAt(s.pos, "invalid string escape")
		}
		if string(b) != "default" { // P:3580: the only collection (P:33)
			return nil, p.errAt(s.pos, "unknown collection")
		}
		return &Call{P: a.pos, Name: l, T: Boolean, Args: []Node{&Literal{P: s.pos, Kind: LitString, Bytes: b}}}, nil
	case "not": // P:3596: the operand is a non-binary boolean
		x, err := p.nonBinary(Boolean)
		if err != nil {
			return nil, err
		}
		if x.Type() != Boolean {
			return nil, p.errAt(x.Pos(), "boolean expression expected")
		}
		return &Not{P: a.pos, X: x}, nil
	case "exists": // P:3640
		o, err := p.parseOptionName(a.pos)
		if err != nil {
			return nil, err
		}
		return &Call{P: a.pos, Name: l, T: Boolean, Args: []Node{o}}, nil
	case "option": // P:3954
		return p.parseOptionName(a.pos)
	case "config-option": // P:3955
		o, err := p.parseOptionName(a.pos)
		if err != nil {
			return nil, err
		}
		return &Call{P: a.pos, Name: l, T: Data, Args: []Node{o}}, nil
	case "concat": // P:3804: two or more data expressions
		return p.list(a, l, 2)
	case "pick-first-value", "pick": // P:3916 and conflex.c:564: one or more
		return p.list(a, "pick-first-value", 1)
	case "extract-int", "encode-int": // P:4064, P:4134
		return p.intWidth(a, l)
	case "defined": // P:4304
		if _, err := p.expect(aLParen, "left paren expected"); err != nil {
			return nil, err
		}
		v := p.peek()
		if v.kind != aName && v.kind != aNumName || isReserved(v.text) {
			return nil, p.errAt(v.pos, "variable name expected")
		}
		p.skip(v)
		if _, err := p.expect(aRParen, "right paren expected"); err != nil {
			return nil, err
		}
		return &Call{P: a.pos, Name: l, T: Boolean, Args: []Node{&VarRef{P: v.pos, Name: v.text}}}, nil
	case "gethostname": // P:4331
		if _, err := p.expect(aLParen, "left paren expected"); err != nil {
			return nil, err
		}
		if _, err := p.expect(aRParen, "right paren expected"); err != nil {
			return nil, err
		}
		return &Call{P: a.pos, Name: l, T: Data}, nil
	case "gethostbyname": // P:4346
		if _, err := p.expect(aLParen, "left paren expected"); err != nil {
			return nil, err
		}
		s, err := p.expect(aString, "string expected")
		if err != nil {
			return nil, err
		}
		b, ok := decodeString(s.text)
		if !ok {
			return nil, p.errAt(s.pos, "invalid string escape")
		}
		if _, err := p.expect(aRParen, "right paren expected"); err != nil {
			return nil, err
		}
		return &Call{P: a.pos, Name: l, T: Data, Args: []Node{&Literal{P: s.pos, Kind: LitString, Bytes: b}}}, nil
	}
	return nil, p.noExpr(a)
}

// argList parses "(" arg {"," arg} ")" where each arg is typed by spec.
func (p *parser) argList(spec string) ([]Node, error) {
	if _, err := p.expect(aLParen, "left paren expected"); err != nil {
		return nil, err
	}
	var args []Node
	for i := range len(spec) {
		if i > 0 {
			if _, err := p.expect(aComma, "comma expected"); err != nil {
				return nil, err
			}
		}
		t := Data
		if spec[i] == 'n' {
			t = Numeric
		}
		x, err := p.typed(t)
		if err != nil {
			return nil, err
		}
		args = append(args, x)
	}
	if _, err := p.expect(aRParen, "right paren expected"); err != nil {
		return nil, err
	}
	return args, nil
}

// list parses "(" data {"," data} ")" with at least min items.
func (p *parser) list(a atom, name string, min int) (Node, error) {
	if _, err := p.expect(aLParen, "left paren expected"); err != nil {
		return nil, err
	}
	call := &Call{P: a.pos, Name: name, T: Data}
	for {
		x, err := p.typed(Data)
		if err != nil {
			return nil, err
		}
		call.Args = append(call.Args, x)
		c := p.peek()
		if c.kind != aComma {
			if len(call.Args) < min {
				return nil, p.errAt(c.pos, "comma expected")
			}
			break
		}
		p.skip(c)
	}
	if _, err := p.expect(aRParen, "right paren expected"); err != nil {
		return nil, err
	}
	return call, nil
}

// intWidth parses extract-int (numeric result, data argument) and
// encode-int (data result, numeric argument): "(" expr "," 8|16|32 ")".
func (p *parser) intWidth(a atom, name string) (Node, error) {
	argT, resT := Data, Numeric
	if name == "encode-int" {
		argT, resT = Numeric, Data
	}
	if _, err := p.expect(aLParen, "left paren expected"); err != nil {
		return nil, err
	}
	x, err := p.typed(argT)
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(aComma, "comma expected"); err != nil {
		return nil, err
	}
	w, err := p.expect(aNum, "number expected")
	if err != nil {
		return nil, err
	}
	v, _ := strconv.Atoi(w.text)
	if v != 8 && v != 16 && v != 32 {
		return nil, p.errAt(w.pos, "width must be 8, 16 or 32")
	}
	if _, err := p.expect(aRParen, "right paren expected"); err != nil {
		return nil, err
	}
	return &Call{P: a.pos, Name: name, T: resT, Args: []Node{x, &Literal{P: w.pos, Kind: LitNumber, Num: int64(v)}}}, nil
}

// hexData is parse_cshl (P:3454): colon-separated hex bytes. The first
// token is the head of the stream.
func (p *parser) hexData() (Node, error) {
	first := p.peek().pos
	var out []byte
	for {
		a := p.peek()
		if a.kind != aNum && a.kind != aNumName {
			return nil, p.errAt(a.pos, "hexadecimal byte expected")
		}
		v, err := strconv.ParseUint(a.text, 16, 8)
		if err != nil {
			return nil, p.errAt(a.pos, "invalid hex byte")
		}
		p.skip(a)
		out = append(out, byte(v))
		if c := p.peek(); c.kind == aPunct && c.text == ":" {
			p.skip(c)
			continue
		}
		return &Literal{P: first, Kind: LitHex, Bytes: out}, nil
	}
}

// parseOptionName reads `[space.]name` from the head Word (the whole name,
// dots included, is one Mooring Word) and leaves any rest of the Word.
func (p *parser) parseOptionName(kw pos.Pos) (Node, error) {
	p.load()
	t := p.s.cur
	if !p.s.has || t.Kind != lexer.Word || !isAlpha(t.Text[0]) {
		return nil, p.errAt(p.peek().pos, "option name expected")
	}
	n := 1
	for n < len(t.Text) && (isNameChar(t.Text[n]) || t.Text[n] == '.') {
		n++
	}
	space, name := "", t.Text[:n]
	if i := strings.IndexByte(name, '.'); i >= 0 {
		space, name = name[:i], name[i+1:]
	}
	if name == "" || strings.Contains(name, ".") {
		return nil, p.errAt(t.Pos, "option name expected")
	}
	p.skip(atom{kind: aName, n: n})
	return &OptionRef{P: kw, Space: space, Name: name}, nil
}

// decodeString decodes a quoted String token the way dhcpd's read_string
// does (C:520-640): \t \r \n \b, \NNN octal with a first digit 0-3, \xHH,
// and any other escaped character is itself.
func decodeString(tok string) ([]byte, bool) {
	s := tok[1 : len(tok)-1]
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' {
			out = append(out, c)
			continue
		}
		i++
		if i >= len(s) {
			return nil, false
		}
		switch c = s[i]; c {
		case 't':
			out = append(out, '\t')
		case 'r':
			out = append(out, '\r')
		case 'n':
			out = append(out, '\n')
		case 'b':
			out = append(out, '\b')
		case '0', '1', '2', '3':
			if i+2 >= len(s) {
				return nil, false
			}
			v := int(c - '0')
			for _, d := range []byte{s[i+1], s[i+2]} {
				if d < '0' || d > '7' {
					return nil, false
				}
				v = v*8 + int(d-'0')
			}
			i += 2
			out = append(out, byte(v))
		case 'x':
			if i+2 >= len(s) {
				return nil, false
			}
			v, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
			if err != nil || !isXDigit(s[i+1]) || !isXDigit(s[i+2]) {
				return nil, false
			}
			i += 2
			out = append(out, byte(v))
		default:
			out = append(out, c)
		}
	}
	return out, true
}
