// Package expr parses the dhcp-eval(5) expression language into a typed tree,
// mirroring ISC-DHCP 4.4.3-P1 (common/parse.c parse_expression and
// parse_non_binary). It checks the structure and the context types dhcpd
// checks while parsing; function argument catalogues and "no meaning" rules
// belong to the checker built on top of it.
package expr

import "github.com/oraclepython/mooring/internal/conf/pos"

// Type is the value type of an expression, as dhcpd's expression_context
// classifies it. Any is the type of variable references and function calls,
// whose result dhcpd cannot know while parsing.
type Type uint8

// The expression types.
const (
	Boolean Type = iota
	Data
	Numeric
	Any
	// DataOrNumeric is only a Parse context (dhcpd's context_data_or_numeric,
	// used by `switch`); no node has this type.
	DataOrNumeric
)

// String returns the lower-case type name.
func (t Type) String() string {
	switch t {
	case Boolean:
		return "boolean"
	case Data:
		return "data"
	case Numeric:
		return "numeric"
	case Any:
		return "any"
	case DataOrNumeric:
		return "data-or-numeric"
	}
	return "invalid"
}

// Node is an expression tree node. Every node keeps the position of its
// first token.
type Node interface {
	Pos() pos.Pos
	Type() Type
}

// Call is a keyword form or function: substring, concat, exists, known,
// hardware, extract-int and so on, or a call of a user function (Type Any).
// Name is the lower-case dhcpd keyword. A keyword with no arguments, such as
// `static` or `leased-address`, has no Args.
type Call struct {
	P    pos.Pos
	Name string
	Args []Node
	T    Type
}

// Binary is a binary operator: = != ~= ~~ and or + - * / % & | ^ (the
// operator spelling is in Op).
type Binary struct {
	P    pos.Pos
	Op   string
	L, R Node
}

// Not is the boolean negation `not X`.
type Not struct {
	P pos.Pos
	X Node
}

// Paren is a parenthesised expression. It has the type of its content.
type Paren struct {
	P pos.Pos
	X Node
}

// LitKind says which Literal field is meaningful.
type LitKind uint8

// The literal kinds.
const (
	LitString LitKind = iota // Bytes holds the decoded string bytes
	LitNumber                // Num holds the value
	LitHex                   // Bytes holds the colon-separated hex bytes
)

// Literal is a string, number or colon-hex constant. It stores decoded
// values only, never source text.
type Literal struct {
	P     pos.Pos
	Kind  LitKind
	Bytes []byte
	Num   int64
}

// OptionRef is `option NAME`; Space is empty for the default option space
// (`option dhcp6.name` has Space "dhcp6").
type OptionRef struct {
	P           pos.Pos
	Space, Name string
}

// VarRef is a reference to a variable declared with `set`.
type VarRef struct {
	P    pos.Pos
	Name string
}

// Pos returns the position of the node's first token.
func (n *Call) Pos() pos.Pos { return n.P }

// Pos returns the position of the left operand.
func (n *Binary) Pos() pos.Pos { return n.P }

// Pos returns the position of the `not` keyword.
func (n *Not) Pos() pos.Pos { return n.P }

// Pos returns the position of the opening parenthesis.
func (n *Paren) Pos() pos.Pos { return n.P }

// Pos returns the position of the literal.
func (n *Literal) Pos() pos.Pos { return n.P }

// Pos returns the position of the keyword (`option`, `exists`,
// `config-option`) that introduced the name.
func (n *OptionRef) Pos() pos.Pos { return n.P }

// Pos returns the position of the name.
func (n *VarRef) Pos() pos.Pos { return n.P }

// Type returns the call's result type.
func (n *Call) Type() Type { return n.T }

// Type returns Boolean for comparisons, and, or; Numeric for arithmetic.
func (n *Binary) Type() Type {
	switch n.Op {
	case "+", "-", "*", "/", "%", "&", "|", "^":
		return Numeric
	}
	return Boolean
}

// Type returns Boolean.
func (n *Not) Type() Type { return Boolean }

// Type returns the type of the parenthesised expression.
func (n *Paren) Type() Type { return n.X.Type() }

// Type returns Numeric for numbers and Data for strings and hex.
func (n *Literal) Type() Type {
	if n.Kind == LitNumber {
		return Numeric
	}
	return Data
}

// Type returns Data.
func (n *OptionRef) Type() Type { return Data }

// Type returns Any.
func (n *VarRef) Type() Type { return Any }
