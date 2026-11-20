package expr

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/lexer"
)

// Format prints n as canonical dhcpd expression text that Parse reads back
// to an equal tree (see Equal). Binary operators are surrounded by spaces
// and every operand that is itself a binary operator is parenthesised, so
// the result never depends on dhcpd's idiosyncratic precedence
// (common/tree.c op_precedence). Keywords use their canonical spelling,
// strings are escaped the way dhcpd's read_string decodes them (printable
// ASCII as is, everything else as a three-digit octal escape), hex data is
// lower-case colon-hex and numbers are decimal. Paren nodes are not
// reproduced.
//
// dhcpd reads a digit string as a number in a numeric context and as hex
// data elsewhere, and the context of an operand depends on its neighbours
// and on how the chain was regrouped. Where parentheses would change that
// (only possible next to an operand of unknown type, a variable), Format
// falls back to the text that keeps the tree's own Paren nodes and leaves
// everything else bare, as the tree was parsed, if that re-parses in more
// contexts.
func Format(n Node) string {
	s := render(n, false)
	if !hasBinary(n) {
		return s
	}
	f := render(n, true)
	if f == s {
		return s
	}
	ws, wf := contexts(s, n), contexts(f, n)
	if wf&^ws != 0 {
		return f
	}
	return s
}

// render writes n; faithful keeps Paren nodes and leaves binary operands
// bare, as a parse of the text would have produced n.
func render(n Node, faithful bool) string {
	var b strings.Builder
	write(&b, n, faithful)
	return b.String()
}

// hasBinary reports whether a Binary occurs in n.
func hasBinary(n Node) bool {
	switch n := n.(type) {
	case *Binary:
		return true
	case *Paren:
		return hasBinary(n.X)
	case *Not:
		return hasBinary(n.X)
	case *Call:
		for _, a := range n.Args {
			if hasBinary(a) {
				return true
			}
		}
	}
	return false
}

// contexts returns the set of parse contexts, as a bit set of Type values,
// in which text parses completely to a tree equal to n.
func contexts(text string, n Node) (set uint) {
	all, err := lexer.Lex(text)
	if err != nil {
		return 0
	}
	var toks []lexer.Token
	for _, tk := range all {
		if !tk.Kind.IsTrivia() {
			toks = append(toks, tk)
		}
	}
	for _, want := range []Type{Boolean, Data, Numeric, Any, DataOrNumeric} {
		m, rest, err := Parse(toks, want)
		if err == nil && (len(rest) == 0 || len(rest) == 1 && rest[0].Kind == lexer.EOF) && Equal(n, m) {
			set |= 1 << want
		}
	}
	return set
}

// write appends the text of n to b.
func write(b *strings.Builder, n Node, f bool) {
	switch n := n.(type) {
	case *Paren:
		if f {
			b.WriteByte('(')
			write(b, n.X, f)
			b.WriteByte(')')
			return
		}
		write(b, n.X, f)
	case *Binary:
		operand(b, n.L, f)
		b.WriteString(" " + n.Op + " ")
		operand(b, n.R, f)
	case *Not:
		b.WriteString("not ")
		operand(b, n.X, f)
	case *Literal:
		switch n.Kind {
		case LitString:
			quote(b, n.Bytes)
		case LitNumber:
			b.WriteString(strconv.FormatInt(n.Num, 10))
		case LitHex:
			for i, c := range n.Bytes {
				if i > 0 {
					b.WriteByte(':')
				}
				fmt.Fprintf(b, "%02x", c)
			}
		}
	case *OptionRef:
		b.WriteString("option ")
		if n.Space != "" {
			b.WriteString(n.Space + ".")
		}
		b.WriteString(n.Name)
	case *VarRef:
		b.WriteString(n.Name)
	case *Call:
		call(b, n, f)
	}
}

// operand writes n as an operand of an operator or `not`, in parentheses
// when it is a binary expression (unless faithful: then as parsed).
func operand(b *strings.Builder, n Node, f bool) {
	if !f && isBinary(n) {
		b.WriteByte('(')
		write(b, n, f)
		b.WriteByte(')')
		return
	}
	write(b, n, f)
}

// isBinary reports whether n, without Paren wrappers, is a Binary.
func isBinary(n Node) bool {
	_, ok := unparen(n).(*Binary)
	return ok
}

// call writes a keyword form or function call.
func call(b *strings.Builder, c *Call, f bool) {
	b.WriteString(c.Name)
	switch c.Name {
	case "exists", "config-option":
		// These take the option name directly, with no `option` keyword.
		b.WriteByte(' ')
		if o, ok := c.Args[0].(*OptionRef); ok {
			if o.Space != "" {
				b.WriteString(o.Space + ".")
			}
			b.WriteString(o.Name)
			return
		}
		write(b, c.Args[0], f)
		return
	case "check":
		b.WriteByte(' ')
		write(b, c.Args[0], f)
		return
	case "gethostname":
		b.WriteString("()")
		return
	}
	if _, ok := noArg[c.Name]; ok && len(c.Args) == 0 {
		return
	}
	b.WriteByte('(')
	for i, a := range c.Args {
		if i > 0 {
			b.WriteString(", ")
		}
		write(b, a, f)
	}
	b.WriteByte(')')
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
