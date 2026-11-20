package expr

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// maxCandidates bounds the parenthesisation choices tried for one chain.
const maxCandidates = 1 << 12

// Format prints n as canonical dhcpd expression text that, parsed in
// context ctx (as Parse(toks, ctx) reads it), gives a tree Equal to n. The
// text depends only on the tree and ctx: Paren nodes are ignored.
//
// Binary operators are surrounded by spaces. dhcpd's precedence is not
// arithmetic (common/tree.c op_precedence), so the printer prefers explicit
// parentheses around every nested binary operator. dhcpd reads a digit
// string as a number in a numeric context and as hex data elsewhere, and the
// context of an operand follows the type of the operand before it, so the
// printer computes each operand's context as the parser will and, where
// parentheses would give a literal the wrong reading, leaves the chain bare
// where dhcpd's own grouping reproduces the tree (mixed choices are tried
// in a fixed order). Keywords use their canonical spelling, strings are
// escaped the way dhcpd's read_string decodes them (printable ASCII as is,
// everything else as a three-digit octal escape), hex data is lower-case
// colon-hex and numbers are decimal. Format returns an error when no text
// reads back as n in ctx, for instance a number literal in a data context.
func Format(n Node, ctx Type) (string, error) {
	if err := Validate(n); err != nil {
		return "", err
	}
	f := &formatter{memo: map[memoKey]memoVal{}}
	s, ok := f.typed(n, ctx)
	if !ok {
		return "", fmt.Errorf("expr: no text reads back as this tree in a %s context", ctx)
	}
	return s, nil
}

type memoKey struct {
	n *Binary
	c Type
}

type memoVal struct {
	s  string
	ok bool
}

// formatter holds the memo of binary trees already printed in a context.
type formatter struct {
	memo map[memoKey]memoVal
}

// typed is expr for a position the parser reads with typed(want): the tree
// must have the wanted type (Any and DataOrNumeric accept every type).
func (f *formatter) typed(n Node, want Type) (string, bool) {
	if n == nil || want != Any && want != DataOrNumeric && n.Type() != want && n.Type() != Any {
		return "", false
	}
	return f.expr(n, want)
}

// binaryOps are the binary operators the parser can produce.
var binaryOps = map[string]bool{
	"=": true, "!=": true, "~=": true, "~~": true, "and": true, "or": true,
	"+": true, "*": true, "/": true, "%": true, "&": true, "|": true, "^": true,
}

// opsOK reports whether every binary operator of the tree n, through Binary
// nodes, is one the parser produces and has operand types it accepts.
func opsOK(n Node) bool {
	b, ok := unparen(n).(*Binary)
	if !ok {
		return true
	}
	return binaryOps[b.Op] && opTypeError(b.Op, b.L.Type(), b.R.Type()) == "" && opsOK(b.L) && opsOK(b.R)
}

// expr prints n as a complete expression parsed in context c.
func (f *formatter) expr(n Node, c Type) (string, bool) {
	if n == nil {
		return "", false
	}
	n = unparen(n)
	b, ok := n.(*Binary)
	if !ok {
		return f.leaf(n, c)
	}
	if !opsOK(b) {
		return "", false
	}
	key := memoKey{b, c}
	if v, ok := f.memo[key]; ok {
		return v.s, v.ok
	}
	var out string
	found, count := false, 0
	f.chains(b, true, func(leaves []Node, ops []string) bool {
		if count++; count > maxCandidates {
			return true
		}
		if s, ok := f.try(b, leaves, ops, c); ok {
			out, found = s, true
			return true
		}
		return false
	})
	f.memo[key] = memoVal{out, found}
	return out, found
}

// chains yields every way to write the binary tree n as a chain of operands
// and operators: each nested binary is either a parenthesised operand (a
// *Binary leaf, tried first) or merged bare into the chain. The root is
// always merged. yield returns true to stop; chains then returns true.
func (f *formatter) chains(n Node, root bool, yield func(leaves []Node, ops []string) bool) bool {
	n = unparen(n)
	b, ok := n.(*Binary)
	if !ok {
		return yield([]Node{n}, nil)
	}
	if !root && yield([]Node{b}, nil) {
		return true
	}
	return f.chains(b.L, false, func(ll []Node, lo []string) bool {
		return f.chains(b.R, false, func(rl []Node, ro []string) bool {
			leaves := append(append([]Node{}, ll...), rl...)
			ops := append(append(append([]string{}, lo...), b.Op), ro...)
			return yield(leaves, ops)
		})
	})
}

// try prints the chain if dhcpd regroups it into b and every operand reads
// back in the context the parser gives it.
func (f *formatter) try(b *Binary, leaves []Node, ops []string, c Type) (string, bool) {
	ctxs := make([]Type, len(leaves))
	k := 0
	if !Equal(b, regroup(leaves, ops, ctxs, &k, c, nil, "")) {
		return "", false
	}
	var sb strings.Builder
	for i, l := range leaves {
		if i > 0 {
			sb.WriteString(" " + ops[i-1] + " ")
		}
		if g, ok := l.(*Binary); ok {
			s, ok := f.expr(g, ctxs[i])
			if !ok {
				return "", false
			}
			sb.WriteString("(" + s + ")")
			continue
		}
		s, ok := f.leaf(l, ctxs[i])
		if !ok {
			return "", false
		}
		sb.WriteString(s)
	}
	return sb.String(), true
}

// regroup is the operand grouping of parse_expression (P:4475-4660) over
// already parsed operands: left associative, except that when the pending
// operator's op_val is lower than the next one's the right operand becomes
// the left operand of the next. k is the next operand to read; ctxs[i]
// receives the parse context of operand i as the parser derives it
// (ctx = rhs.Type() while an operator follows, opContext after a regroup).
func regroup(leaves []Node, ops []string, ctxs []Type, k *int, ctx Type, lhs Node, binop string) Node {
	for {
		rhs := leaves[*k]
		ctxs[*k] = ctx
		next := ""
		if *k < len(ops) {
			next = ops[*k]
		}
		*k++
		if next != "" {
			ctx = rhs.Type()
		}
		if lhs == nil {
			if next == "" {
				return rhs
			}
			lhs, binop = rhs, next
			continue
		}
		if next != "" && opVal(binop)-opVal(next) < 0 {
			rhs, next = regroup(leaves, ops, ctxs, k, opContext(next), rhs, next), ""
		}
		if next == "" {
			return &Binary{Op: binop, L: lhs, R: rhs}
		}
		lhs, binop = &Binary{Op: binop, L: lhs, R: rhs}, next
	}
}

// leaf prints a non-binary operand parsed in context c.
func (f *formatter) leaf(n Node, c Type) (string, bool) {
	switch n := unparen(n).(type) {
	case *Literal:
		numeric := c == Numeric || c == DataOrNumeric
		switch n.Kind {
		case LitString:
			var b strings.Builder
			quote(&b, n.Bytes)
			return b.String(), true
		case LitNumber:
			return strconv.FormatInt(n.Num, 10), numeric
		case LitHex:
			if len(n.Bytes) == 0 {
				return "", false
			}
			parts := make([]string, len(n.Bytes))
			for i, x := range n.Bytes {
				parts[i] = fmt.Sprintf("%02x", x)
			}
			// A first byte of two decimal digits is a number token.
			digits := parts[0][0] <= '9' && parts[0][1] <= '9'
			return strings.Join(parts, ":"), !(digits && numeric)
		}
	case *Not:
		if n.X == nil || n.X.Type() != Boolean {
			return "", false
		}
		x := unparen(n.X)
		if _, ok := x.(*Binary); ok {
			s, ok := f.expr(x, Boolean)
			return "not (" + s + ")", ok
		}
		s, ok := f.leaf(x, Boolean)
		return "not " + s, ok
	case *OptionRef:
		return "option " + optName(n), validOption(n)
	case *VarRef:
		// A name of only hex digits (and a lone letter) reads as hex data.
		k, w := scanWord(n.Name)
		return n.Name, n.Name != "" && k == aName && w == len(n.Name) && !isReserved(n.Name) && !isKeyword(strings.ToLower(n.Name))
	case *Call:
		return f.call(n)
	}
	return "", false
}

// validOption reports whether the option reference lexes back: a name of
// letters, digits, underscores and hyphens, with an optional space of the
// same form; the whole reference starts with a letter.
func validOption(o *OptionRef) bool {
	chars := func(w string) bool {
		if w == "" {
			return false
		}
		for i := 0; i < len(w); i++ {
			if !isNameChar(w[i]) {
				return false
			}
		}
		return true
	}
	first := o.Name
	if o.Space != "" {
		first = o.Space
	}
	return chars(o.Name) && (o.Space == "" || chars(o.Space)) && isAlpha(first[0])
}

// optName is [space.]name.
func optName(o *OptionRef) string {
	if o.Space != "" {
		return o.Space + "." + o.Name
	}
	return o.Name
}

// builtinType is the result type of the keyword form name that Call
// holds, when it is one.
func builtinType(name string) (Type, bool) {
	if t, ok := noArg[name]; ok {
		return t, true
	}
	if fa, ok := fixedArgs[name]; ok {
		return fa.typ, true
	}
	switch name {
	case "check", "exists", "defined":
		return Boolean, true
	case "config-option", "concat", "pick-first-value", "encode-int", "gethostname", "gethostbyname":
		return Data, true
	case "extract-int":
		return Numeric, true
	}
	return 0, false
}

// call prints a keyword form or function call, checking its shape (T,
// argument count and types) against what the parser produces.
func (f *formatter) call(c *Call) (string, bool) {
	t, builtin := builtinType(c.Name)
	if builtin && c.T != t {
		return "", false
	}
	for _, a := range c.Args {
		if a == nil {
			return "", false
		}
	}
	switch c.Name {
	case "exists", "config-option":
		// These take the option name directly, with no `option` keyword.
		if len(c.Args) != 1 {
			return "", false
		}
		o, ok := unparen(c.Args[0]).(*OptionRef)
		if !ok {
			return "", false
		}
		return c.Name + " " + optName(o), validOption(o)
	case "defined": // the parser takes any non-reserved name here
		if len(c.Args) != 1 {
			return "", false
		}
		v, ok := unparen(c.Args[0]).(*VarRef)
		if !ok {
			return "", false
		}
		return "defined(" + v.Name + ")", v.Name != "" && !isReserved(v.Name)
	case "check", "gethostbyname":
		if len(c.Args) != 1 {
			return "", false
		}
		l, ok := unparen(c.Args[0]).(*Literal)
		if !ok || l.Kind != LitString || c.Name == "check" && string(l.Bytes) != "default" {
			return "", false
		}
		s, _ := f.leaf(l, Any)
		if c.Name == "check" {
			return c.Name + " " + s, true
		}
		return c.Name + "(" + s + ")", true
	case "gethostname":
		return c.Name + "()", len(c.Args) == 0
	}
	if builtin {
		return f.builtin(c)
	}
	// A call of a user function.
	k, w := scanWord(c.Name)
	if len(c.Args) == 0 || c.T != Any || k != aName || w != len(c.Name) || isReserved(c.Name) || isKeyword(strings.ToLower(c.Name)) {
		return "", false
	}
	return f.args(c, func(int) Type { return Any }, true)
}

// builtin prints the keyword forms with typed argument lists.
func (f *formatter) builtin(c *Call) (string, bool) {
	if _, ok := noArg[c.Name]; ok {
		return c.Name, len(c.Args) == 0
	}
	switch c.Name {
	case "concat":
		return f.args(c, func(int) Type { return Data }, len(c.Args) >= 2)
	case "pick-first-value":
		return f.args(c, func(int) Type { return Data }, len(c.Args) >= 1)
	case "extract-int", "encode-int":
		if len(c.Args) != 2 {
			return "", false
		}
		w, ok := unparen(c.Args[1]).(*Literal)
		if !ok || w.Kind != LitNumber || w.Num != 8 && w.Num != 16 && w.Num != 32 {
			return "", false
		}
		first := Data
		if c.Name == "encode-int" {
			first = Numeric
		}
		s, ok1 := f.typed(c.Args[0], first)
		return c.Name + "(" + s + ", " + strconv.FormatInt(w.Num, 10) + ")", ok1
	}
	fa := fixedArgs[c.Name]
	return f.args(c, func(i int) Type {
		if fa.spec[i] == 'n' {
			return Numeric
		}
		return Data
	}, len(c.Args) == len(fa.spec))
}

// args prints the argument list of c; ctx gives each argument's context
// and, unless it is Any, the type the parser demands. ok is whether the
// argument count is acceptable.
func (f *formatter) args(c *Call, ctx func(int) Type, ok bool) (string, bool) {
	if !ok {
		return "", false
	}
	parts := make([]string, len(c.Args))
	for i, a := range c.Args {
		var s string
		var good bool
		if t := ctx(i); t == Any {
			s, good = f.expr(a, Any)
		} else {
			s, good = f.typed(a, t)
		}
		if !good {
			return "", false
		}
		parts[i] = s
	}
	return c.Name + "(" + strings.Join(parts, ", ") + ")", true
}

// quote writes s as a double-quoted dhcpd string.
func quote(b *strings.Builder, s []byte) {
	b.WriteByte('"')
	for _, c := range s {
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c >= 0x20 && c < 0x7f:
			b.WriteByte(c)
		default:
			fmt.Fprintf(b, "\\%03o", c)
		}
	}
	b.WriteByte('"')
}

// Equal reports whether a and b are the same expression tree, ignoring
// positions and Paren wrappers.
func Equal(a, b Node) bool {
	a, b = unparen(a), unparen(b)
	switch x := a.(type) {
	case nil:
		return b == nil
	case *Call:
		y, ok := b.(*Call)
		if !ok || x.Name != y.Name || x.T != y.T || len(x.Args) != len(y.Args) {
			return false
		}
		for i := range x.Args {
			if !Equal(x.Args[i], y.Args[i]) {
				return false
			}
		}
		return true
	case *Binary:
		y, ok := b.(*Binary)
		return ok && x.Op == y.Op && Equal(x.L, y.L) && Equal(x.R, y.R)
	case *Not:
		y, ok := b.(*Not)
		return ok && Equal(x.X, y.X)
	case *Literal:
		y, ok := b.(*Literal)
		return ok && x.Kind == y.Kind && x.Num == y.Num && bytes.Equal(x.Bytes, y.Bytes)
	case *OptionRef:
		y, ok := b.(*OptionRef)
		return ok && x.Space == y.Space && x.Name == y.Name
	case *VarRef:
		y, ok := b.(*VarRef)
		return ok && x.Name == y.Name
	}
	return false
}

// unparen strips Paren wrappers.
func unparen(n Node) Node {
	for {
		p, ok := n.(*Paren)
		if !ok {
			return n
		}
		n = p.X
	}
}
